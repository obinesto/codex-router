package appserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestUnchangedFrames(t *testing.T) {
	a := adapter{routes: map[string]route{"#quality": {Model: "frontier", Effort: "high"}}, privatePrefix: "private-"}
	ordinary := []string{
		" {\"id\":1,\"method\":\"turn/start\",\"params\":{\"input\":[{\"type\":\"text\",\"text\":\"ordinary #quality prompt\"}]}}\r\n",
		`{"id":7,"method":"turn/start","params":{"input":[{"type":"text","text":"\\#quality prompt"}]}}` + "\n",
		`{"method":"turn/interrupt","id":2,"params":{"threadId":"A","turnId":"T"}}` + "\n",
		`{"method":"future/unknown","params":{"large":900719925474099312345}}` + "\r\n",
		`{"id":32,"result":{"decision":"decline"}}` + "\n",
		`{"id":33,"method":"account/login/start","params":{"apiKey":"SYNTHETIC-CREDENTIAL"}}` + "\n",
		"{malformed\n",
		strings.Repeat("x", 100000) + "\n",
		"partial final line",
	}
	want := strings.Join(ordinary, "")
	var child, client bytes.Buffer
	if err := relayLines(strings.NewReader(want), func(line []byte) error {
		return a.clientLine(context.Background(), line, &child, &client)
	}); err != nil || child.String() != want || client.Len() != 0 {
		t.Fatal("client frames did not pass through byte-for-byte")
	}
	if err := relayLines(strings.NewReader(want), func(line []byte) error {
		return a.serverLine(line, &client)
	}); err != nil || client.String() != want {
		t.Fatal("server frames did not pass through byte-for-byte")
	}
}

func TestApplyRoutePreservesInput(t *testing.T) {
	a := adapter{routes: map[string]route{"#deep": {Model: "frontier", Effort: "high"}}, vscode: true, privatePrefix: "private-"}
	var client bytes.Buffer
	var sent []json.RawMessage
	child := writerFunc(func(line []byte) (int, error) {
		var msg envelope
		if err := json.Unmarshal(line, &msg); err != nil {
			return 0, err
		}
		if msg.Method == "model/list" {
			reply := []byte(`{"id":` + string(msg.ID) + `,"result":{"data":[{"model":"frontier","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}}`)
			return len(line), a.serverLine(reply, &client)
		}
		sent = append(sent, bytes.Clone(line))
		return len(line), nil
	})
	line := `{"id":"turn-1","method":"turn/start","future":true,"params":{"threadId":"same","approvalPolicy":"on-request","collaborationMode":{"mode":"plan","settings":{"developer_instructions":"keep","model":"old","reasoning_effort":"low"}},"input":[{"type":"localImage","path":"a.png"},{"type":"text","text":"\\#deep  é @file","text_elements":[{"byteRange":{"start":11,"end":16},"placeholder":"@file"}]},{"type":"skill","name":"existing","path":"SKILL.md"}]}}`
	if err := a.clientLine(context.Background(), []byte(line), child, &client); err != nil {
		t.Fatal(err)
	}
	if client.Len() != 0 || len(sent) != 1 {
		t.Fatalf("expected a routed turn without an exposed private response; client response %q", client.String())
	}
	want := `{"id":"turn-1","method":"turn/start","future":true,"params":{"threadId":"same","approvalPolicy":"on-request","model":"frontier","effort":"high","collaborationMode":{"mode":"plan","settings":{"developer_instructions":"keep","model":"frontier","reasoning_effort":"high"}},"input":[{"type":"localImage","path":"a.png"},{"type":"text","text":" é @file","text_elements":[{"byteRange":{"start":4,"end":9},"placeholder":"@file"}]},{"type":"skill","name":"existing","path":"SKILL.md"}]}}`
	var actual, expected any
	if err := json.Unmarshal(sent[0], &actual); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("got %s\nwant %s", sent[0], want)
	}
}

func TestRejectsUnsupportedRoutes(t *testing.T) {
	for _, test := range []struct {
		model, effort, directive, catalog, message string
	}{
		{"", "", "#quality", "[]", "no configured route"},
		{"SYNTHETIC-CONFIG-SECRET", "low", "#quality", "[]", "does not advertise model"},
		{"known", "high", "#quality", `[{"model":"known","supportedReasoningEfforts":[{"reasoningEffort":"low"}]}]`, "does not advertise effort"},
		{"hidden", "low", "#quality", `[{"model":"hidden","hidden":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"}]}]`, "does not advertise model"},
	} {
		t.Run(test.message+test.model, func(t *testing.T) {
			a := adapter{routes: map[string]route{}, privatePrefix: "private-"}
			if test.model != "" {
				a.routes[test.directive] = route{Model: test.model, Effort: test.effort}
			}
			var client bytes.Buffer
			child := writerFunc(func(line []byte) (int, error) {
				var message envelope
				_ = json.Unmarshal(line, &message)
				if message.Method != "model/list" {
					t.Fatalf("rejected turn reached Codex: %s", message.Method)
				}
				reply := []byte(`{"id":` + string(message.ID) + `,"result":{"data":` + test.catalog + `}}`)
				return len(line), a.serverLine(reply, &client)
			})
			line := `{"id":5,"method":"turn/start","params":{"input":[{"type":"text","text":"` + test.directive + ` SYNTHETIC-PROMPT"}]}}`
			if err := a.clientLine(context.Background(), []byte(line), child, &client); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(client.String(), test.message) || !strings.Contains(client.String(), `"id":5`) {
				t.Errorf("unexpected rejection: %s", client.String())
			}
			if strings.Contains(client.String(), "SYNTHETIC-CONFIG-SECRET") ||
				strings.Contains(client.String(), "SYNTHETIC-PROMPT") {
				t.Fatal("route rejection exposed configured or prompt content")
			}
		})
	}
}

func TestLateCatalogReplyAndReadFailure(t *testing.T) {
	a := adapter{privatePrefix: "private-"}
	var client bytes.Buffer
	if err := a.serverLine([]byte(`{"id":"private-1","result":{}}`), &client); err != nil || client.Len() != 0 {
		t.Fatal("late private reply reached the client")
	}
	line := []byte(`{"id":"private-1","method":"future/serverRequest","params":{}}`)
	if err := a.serverLine(line, &client); err != nil || !bytes.Equal(client.Bytes(), line) {
		t.Fatal("server request was affected by reply filtering")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.validateProviderRoute(ctx, io.Discard, "", "", route{Model: "fake", Effort: "low"}); err == nil {
		t.Fatal("cancelled lookup should fail")
	}
	want := errors.New("write failure")
	if err := relayLines(strings.NewReader("line\n"), func([]byte) error { return want }); !errors.Is(err, want) {
		t.Fatal("relay lost the write error")
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
