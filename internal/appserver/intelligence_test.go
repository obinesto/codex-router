package appserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codex-router/internal/config"
	"codex-router/internal/intelligence"
	"codex-router/internal/routing"
)

type assessFunc func(context.Context, intelligence.Task) intelligence.Assessment

func (f assessFunc) Assess(ctx context.Context, task intelligence.Task) intelligence.Assessment {
	return f(ctx, task)
}

func TestConfiguredDemandTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex-router.json")
	t.Setenv("CODEX_ROUTER_CONFIG", path)
	for _, model := range []string{"configured-first", "configured-second"} {
		c := config.Default()
		c.Adaptive.DemandProfiles["openai"][routing.Focused] = routing.DemandProfile{
			Route: routing.Route{Model: model, Effort: "medium"}, MinimumQuality: routing.Moderate,
		}
		data, err := c.JSON()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		loaded, err := config.Load("")
		if err != nil {
			t.Fatal(err)
		}
		a := adapter{adaptive: loaded.Adaptive, hosted: loaded.Intelligence, privatePrefix: "private-",
			assessor: assessFunc(func(context.Context, intelligence.Task) intelligence.Assessment {
				return intelligence.Assessment{Demand: routing.Focused, Provider: config.Groq}
			}),
		}
		var client, forwarded bytes.Buffer
		child := writerFunc(func(line []byte) (int, error) {
			var frame envelope
			if err := json.Unmarshal(line, &frame); err != nil {
				t.Fatal(err)
			}
			if frame.Method == "model/list" {
				return len(line), a.serverLine([]byte(fmt.Sprintf(`{"id":%s,"result":{"data":[{"model":%q,"supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}]}}`, frame.ID, model)), &client)
			}
			if frame.Method == "turn/start" {
				forwarded.Write(line)
			}
			return len(line), nil
		})
		if err := a.clientLine(context.Background(), []byte(`{"id":1,"method":"thread/start","params":{}}`), child, &client); err != nil {
			t.Fatal(err)
		}
		if err := a.serverLine([]byte(`{"id":1,"result":{"thread":{"id":"same-thread"},"modelProvider":"openai","model":"native","reasoningEffort":"high"}}`), &client); err != nil {
			t.Fatal(err)
		}
		if err := a.clientLine(context.Background(), []byte(`{"id":2,"method":"turn/start","params":{"threadId":"same-thread","input":[{"type":"text","text":"Replace the supplied label."}],"collaborationMode":{"mode":"plan","settings":{"model":"native","reasoning_effort":"high","developer_instructions":"keep"}}}}`), child, &client); err != nil {
			t.Fatal(err)
		}
		got := readTurn(forwarded.Bytes())
		if stringValue(got.params["model"]) != model || stringValue(got.params["effort"]) != "medium" ||
			!bytes.Contains(forwarded.Bytes(), []byte(`"threadId":"same-thread"`)) ||
			!bytes.Contains(forwarded.Bytes(), []byte(`"mode":"plan"`)) ||
			!bytes.Contains(forwarded.Bytes(), []byte(`"developer_instructions":"keep"`)) {
			t.Fatal("configured route or collaboration settings were not applied")
		}
	}
}

func TestManualExecutionProfiles(t *testing.T) {
	cfg := config.Default()
	for name, pair := range cfg.Routes {
		t.Run(name, func(t *testing.T) {
			a := adapter{routes: cfg.Routes, adaptive: cfg.Adaptive, hosted: cfg.Intelligence, privatePrefix: "private-",
				assessor: assessFunc(func(context.Context, intelligence.Task) intelligence.Assessment {
					t.Fatal("manual directive requested inference")
					return intelligence.Assessment{}
				}),
			}
			var client, forwarded bytes.Buffer
			child := writerFunc(func(line []byte) (int, error) {
				var frame envelope
				if err := json.Unmarshal(line, &frame); err != nil {
					return 0, err
				}
				if frame.Method == "model/list" {
					reply := fmt.Sprintf(`{"id":%s,"result":{"data":[{"model":%q,"supportedReasoningEfforts":[{"reasoningEffort":%q}]}]}}`, frame.ID, pair.Model, pair.Effort)
					return len(line), a.serverLine([]byte(reply), &client)
				}
				return forwarded.Write(line)
			})
			line := fmt.Sprintf(`{"id":1,"method":"turn/start","params":{"threadId":"same","input":[{"type":"text","text":%q}]}}`, name+" Explain the label.")
			if err := a.clientLine(context.Background(), []byte(line), child, &client); err != nil {
				t.Fatal(err)
			}
			got := readTurn(forwarded.Bytes())
			if got.text != "Explain the label." || stringValue(got.params["model"]) != pair.Model ||
				stringValue(got.params["effort"]) != pair.Effort || client.Len() != 0 {
				t.Fatal("manual selection did not reach Codex")
			}
		})
	}
}

func TestIntelligentTurns(t *testing.T) {
	var diagnostics, client bytes.Buffer
	a := adapter{hosted: config.Intelligence{Mode: config.Automatic, Diagnostics: true}, vscode: true, diagnostics: &diagnostics,
		privatePrefix: "private-", routes: map[string]route{"#economy": {Model: "economy-model", Effort: "low"}}, adaptive: routing.Config{Enabled: true, DemandProfiles: map[string]map[routing.Demand]routing.DemandProfile{
			"openai": {
				routing.Focused:       {Route: routing.Route{Model: "economy-model", Effort: "low"}, MinimumQuality: routing.Low},
				routing.Consequential: {Route: routing.Route{Model: "consequential-model", Effort: "high"}, MinimumQuality: routing.High},
			},
		}}}
	var tasks []intelligence.Task
	a.assessor = assessFunc(func(_ context.Context, task intelligence.Task) intelligence.Assessment {
		tasks = append(tasks, task)
		demand := routing.Focused
		if strings.Contains(task.Context, "ledger") {
			demand = routing.Consequential
		}
		if task.Text == "ambiguous" {
			demand = routing.Unclear
		}
		return intelligence.Assessment{Demand: demand, Provider: "groq", Changed: true}
	})
	var forwarded []byte
	child := writerFunc(func(line []byte) (int, error) {
		var frame envelope
		if json.Unmarshal(line, &frame) != nil {
			t.Fatal("invalid frame")
		}
		if frame.Method == "model/list" {
			reply := fmt.Sprintf(`{"id":%s,"result":{"data":[{"model":"economy-model","inputModalities":["text"],"supportedReasoningEfforts":[{"reasoningEffort":"low"}]},{"model":"consequential-model","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}}`, frame.ID)
			return len(line), a.serverLine([]byte(reply), &client)
		}
		forwarded = bytes.Clone(line)
		return len(line), nil
	})
	send := func(frame string) {
		t.Helper()
		forwarded = nil
		if err := a.clientLine(context.Background(), []byte(frame), child, &client); err != nil {
			t.Fatal(err)
		}
		if forwarded == nil {
			t.Fatal("turn not sent")
		}
	}
	reply := func(frame string) {
		t.Helper()
		if err := a.serverLine([]byte(frame), &client); err != nil {
			t.Fatal(err)
		}
	}
	complete := func(id int, thread string) {
		reply(fmt.Sprintf(`{"id":%d,"result":{"turn":{"id":"t%d"}}}`, id, id))
		reply(fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":%q,"turn":{"id":"t%d","status":"completed"}}}`, thread, id))
	}
	for i, thread := range []string{"one", "two"} {
		send(fmt.Sprintf(`{"id":%d,"method":"thread/start","params":{}}`, i))
		reply(fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":%q},"modelProvider":"openai","model":"incumbent-model","reasoningEffort":"medium"}}`, i, thread))
	}
	turn := func(id int, thread, text string) string {
		return fmt.Sprintf(`{"id":%d,"method":"turn/start","params":{"threadId":%q,"input":[{"type":"text","text":%q,"text_elements":[]}],"model":"incumbent-model","effort":"medium","collaborationMode":{"mode":"plan","settings":{"model":"incumbent-model","reasoning_effort":"medium","developer_instructions":"keep-private"}}}}`, id, thread, text)
	}
	send(turn(10, "one", "Update a label"))
	got := readTurn(forwarded)
	if stringValue(got.params["model"]) != "economy-model" || !bytes.Contains(forwarded, []byte(`"mode":"plan"`)) || !bytes.Contains(forwarded, []byte("keep-private")) || got.text != "Update a label" {
		t.Fatal("plan or text was changed")
	}
	complete(10, "one")
	send(turn(11, "two", "Check the ledger"))
	complete(11, "two")
	send(turn(12, "one", "Continue"))
	if stringValue(readTurn(forwarded).params["model"]) != "economy-model" {
		t.Fatal("wrong first context")
	}
	complete(12, "one")
	send(turn(13, "two", "Continue"))
	if stringValue(readTurn(forwarded).params["model"]) != "consequential-model" || tasks[3].Context != "Check the ledger" {
		t.Fatal("wrong second context")
	}
	complete(13, "two")
	a.hosted.Mode = "off"
	send(turn(14, "two", "Disabled routing"))
	if string(forwarded) != turn(14, "two", "Disabled routing") || len(tasks) != 4 {
		t.Fatal("disabled routing changed the turn or requested inference")
	}
	complete(14, "two")
	a.hosted.Mode = config.Automatic
	send(turn(15, "one", "ambiguous"))
	if string(forwarded) != turn(15, "one", "ambiguous") || len(tasks) != 5 {
		t.Fatal("abstention")
	}
	complete(15, "one")
	send(turn(16, "one", "#economy edit"))
	complete(16, "one")
	send(turn(17, "one", "#pin economy pin"))
	complete(17, "one")
	send(turn(18, "one", "Pinned"))
	complete(18, "one")
	send(turn(19, "one", "#unpin clear"))
	complete(19, "one")
	send(`{"method":"thread/resume","id":20,"params":{"threadId":"one"}}`)
	reply(`{"id":20,"result":{"thread":{"id":"one"},"modelProvider":"openai","model":"incumbent-model","reasoningEffort":"medium"}}`)
	for i, frame := range []string{turn(21, "one", "Continue"), strings.ReplaceAll(turn(22, "one", "Change"), "incumbent-model", "native"),
		strings.Replace(turn(23, "one", "Edit"), `"text_elements":[]`, `"text_elements":[{}]`, 1),
		strings.Replace(turn(24, "one", "Edit"), `"text_elements":[]}`, `"text_elements":[]},{"type":"localImage","path":"private"}`, 1),
		turn(25, "one", "api key: confidential"),
		strings.Replace(turn(26, "one", "Edit"), `"reasoning_effort":"medium"`, `"reasoning_effort":"high"`, 1),
		strings.Replace(turn(27, "one", "Edit"), `"settings":{`, `"settings":null,"other":{`, 1),
	} {
		send(frame)
		if string(forwarded) != frame || len(tasks) != 5 {
			t.Fatalf("unexpected inference for %d", i)
		}
		complete(21+i, "one")
	}
	a.vscode = false
	send(turn(28, "one", "Terminal native"))
	complete(28, "one")
	if len(tasks) != 5 {
		t.Fatal("native control ignored")
	}
	a.adaptive.OverrideNative = true
	send(turn(29, "one", "Terminal override"))
	if len(tasks) != 6 || stringValue(readTurn(forwarded).params["model"]) != "economy-model" {
		t.Fatal("overrideNative ignored")
	}
	if strings.Contains(diagnostics.String(), "Disabled routing") || strings.Contains(diagnostics.String(), "keep-private") || strings.Contains(diagnostics.String(), "ledger") {
		t.Fatal("private diagnostics")
	}
}

func TestInterruptPendingAssessment(t *testing.T) {
	a := adapter{hosted: config.Intelligence{Mode: config.Automatic}}
	a.sessions.thread("one").provider = "openai"
	started := make(chan struct{})
	a.assessor = assessFunc(func(ctx context.Context, _ intelligence.Task) intelligence.Assessment {
		close(started)
		<-ctx.Done()
		return intelligence.Assessment{}
	})
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	var child, client bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- a.relayClient(context.Background(), reader, &child, &client) }()
	fmt.Fprintln(writer, `{"id":1,"method":"turn/start","params":{"threadId":"one","input":[{"type":"text","text":"ordinary task"}]}}`)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("assessment did not start")
	}
	fmt.Fprintln(writer, `{"id":2,"method":"turn/interrupt","params":{"threadId":"one","turnId":"any"}}`)
	writer.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("interrupt did not cancel")
	}
	if strings.Contains(child.String(), "ordinary task") || !strings.Contains(child.String(), "turn/interrupt") || !strings.Contains(client.String(), "cancelled") {
		t.Fatal("wrong cancellation behavior")
	}
}
