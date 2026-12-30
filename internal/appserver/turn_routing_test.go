package appserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"codex-router/internal/routing"
)

func TestTurnRoutingControls(t *testing.T) {
	var client, diagnostics bytes.Buffer
	profile := routing.Classification{Category: routing.Implement, Complexity: 1, Ambiguity: 1,
		Scope: 1, Architecture: 1, Security: 1, DataIntegrity: 1, Context: 1, Confidence: 90, Transition: "new"}
	continued := profile
	continued.Transition = "continue"
	a := adapter{privatePrefix: "catalog-private-", diagnostics: &diagnostics,
		routes: map[string]route{"#fast": {Model: "small", Effort: "low"}},
		adaptive: routing.Config{Enabled: true, Diagnostics: true, OverrideNative: true,
			Classifications: map[string]routing.Classification{"routine": profile, "continue": continued},
			Metadata: map[string]map[string]routing.ModelInfo{"custom": {"small": {
				Source: routing.Configured, Efforts: map[string]routing.EffortInfo{"low": {Quality: 1}},
			}}},
		}}
	var forwarded object
	var catalogCalls int
	forward := writerFunc(func(line []byte) (int, error) {
		var frame object
		if err := json.Unmarshal(line, &frame); err != nil {
			t.Fatal(err)
		}
		if stringValue(frame["method"]) == "model/list" {
			var params object
			_ = json.Unmarshal(frame["params"], &params)
			if stringValue(params["modelProvider"]) != "custom" {
				t.Fatal("catalog was not scoped to the native provider")
			}
			catalogCalls++
			response := fmt.Sprintf(`{"id":%s,"result":{"data":[{"model":"small","supportedReasoningEfforts":[{"reasoningEffort":"low"}]}]}}`, frame["id"])
			return len(line), a.serverLine([]byte(response), &client)
		}
		forwarded = frame
		return len(line), nil
	})
	send := func(frame string) {
		t.Helper()
		forwarded = nil
		if err := a.clientLine(context.Background(), []byte(frame), forward, &client); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(frame string) {
		t.Helper()
		if err := a.serverLine([]byte(frame), &client); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"first", "second"} {
		send(fmt.Sprintf(`{"method":"thread/resume","id":%d,"params":{"threadId":%q}}`, i, id))
		reply(fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":%q},"modelProvider":"custom","model":"native","reasoningEffort":"high"}}`, i, id))
	}

	// Explicit classification updates both argument forms and preserves the
	// original ID, Plan mode, unrelated settings, and a structured attachment.
	send(`{"method":"turn/start","id":10,"params":{"threadId":"first","collaborationMode":{"mode":"plan","settings":{"model":"native","reasoning_effort":"high","developer_instructions":"keep"}},"input":[{"type":"text","text":"#classify routine SYNTHETIC-PROMPT","text_elements":[{"byteRange":{"start":18,"end":34},"placeholder":"SYNTHETIC-PROMPT"}]},{"type":"localImage","path":"attachment.png"}]}}`)
	var got object
	if err := json.Unmarshal(forwarded["params"], &got); err != nil {
		t.Fatal(err)
	}
	if stringValue(got["model"]) != "small" || stringValue(got["effort"]) != "low" ||
		stringValue(got["threadId"]) != "first" || !bytes.Contains(got["collaborationMode"], []byte(`"reasoning_effort":"low"`)) ||
		!bytes.Contains(got["collaborationMode"], []byte(`"mode":"plan"`)) || !bytes.Contains(got["collaborationMode"], []byte(`"developer_instructions":"keep"`)) ||
		!bytes.Contains(got["input"], []byte(`"start":0`)) || !bytes.Contains(got["input"], []byte("attachment.png")) ||
		bytes.Contains(got["input"], []byte("#classify")) {
		t.Fatalf("wrong adapted turn: %s", forwarded["params"])
	}
	if a.session("first").routing.Previous != nil {
		t.Fatal("request was treated as observed completion")
	}
	reply(`{"id":10,"result":{"turn":{"id":"turn-10"}}}`)
	reply(`{"method":"turn/completed","params":{"threadId":"first","turn":{"id":"turn-10","status":"interrupted"}}}`)
	if a.session("first").routing.Previous != nil {
		t.Fatal("interrupted work was retained as a successful classification")
	}
	send(`{"method":"turn/start","id":11,"params":{"threadId":"first","input":[{"type":"text","text":"#classify continue Continue"}]}}`)
	if bytes.Contains(forwarded["params"], []byte(`"model"`)) || catalogCalls != 1 {
		t.Fatal("stateless continuation should use native settings without a catalog request")
	}
	reply(`{"id":11,"error":{"code":-1}}`)

	send(`{"method":"turn/start","id":12,"params":{"threadId":"first","input":[{"type":"text","text":"#pin fast Do this"}]}}`)
	reply(`{"id":12,"result":{"turn":{"id":"turn-12"}}}`)
	reply(`{"method":"turn/completed","params":{"threadId":"first","turn":{"id":"turn-12","status":"completed"}}}`)
	send(`{"method":"turn/start","id":13,"params":{"threadId":"second","input":[{"type":"text","text":"Ordinary"}]}}`)
	if bytes.Contains(forwarded["params"], []byte(`"model"`)) || a.session("second").routing.Pin.Valid() {
		t.Fatal("pin leaked to another thread")
	}
	send(`{"method":"turn/start","id":14,"params":{"threadId":"first","input":[{"type":"text","text":"Ordinary"}]}}`)
	if !bytes.Contains(forwarded["params"], []byte(`"model":"small"`)) {
		t.Fatal("pin did not apply on a later prompt")
	}
	reply(`{"id":14,"error":{"code":-1}}`)
	send(`{"method":"turn/start","id":15,"params":{"threadId":"first","input":[{"type":"text","text":"#unpin Next task"}]}}`)
	reply(`{"id":15,"result":{"turn":{"id":"turn-15"}}}`)
	if a.session("first").routing.Pin.Valid() || bytes.Contains(forwarded["params"], []byte(`"model"`)) {
		t.Fatal("unpin should leave the next task's native settings alone")
	}
	reply(`{"method":"turn/completed","params":{"threadId":"first","turn":{"id":"turn-15","status":"completed"}}}`)
	send(`{"method":"turn/start","id":16,"params":{"threadId":"first","input":[{"type":"text","text":"#classify routine Complete this"}]}}`)
	reply(`{"method":"turn/started","params":{"threadId":"first","turn":{"id":"turn-16"}}}`)
	reply(`{"method":"turn/completed","params":{"threadId":"first","turn":{"id":"turn-16","status":"completed"}}}`)
	reply(`{"id":16,"result":{"turn":{"id":"turn-16"}}}`)
	if state := a.session("first"); state.routing.Previous == nil || state.active != "" || state.queued != "" {
		t.Fatal("fast completion did not retain classification or clear activity")
	}
	a.adaptive.OverrideNative = false
	send(`{"method":"thread/settings/update","id":17,"params":{"threadId":"first","model":"native","effort":"high"}}`)
	reply(`{"id":17,"result":{}}`)
	send(`{"method":"turn/start","id":18,"params":{"threadId":"first","input":[{"type":"text","text":"#classify routine Use native selection"}]}}`)
	if bytes.Contains(forwarded["params"], []byte(`"model"`)) || !a.session("first").nativeControl {
		t.Fatal("accepted native model control did not take precedence")
	}
	if strings.Contains(diagnostics.String(), "SYNTHETIC-PROMPT") ||
		strings.Contains(diagnostics.String(), "attachment.png") || strings.Contains(diagnostics.String(), "private-") {
		t.Fatal("diagnostics leaked input or internal IDs")
	}
}

func TestSessionBound(t *testing.T) {
	var store sessionStore
	for i := range sessionLimit + 5 {
		store.thread(fmt.Sprint(i))
	}
	if len(store.threads) != sessionLimit || store.threads["0"] != nil {
		t.Fatal("session limit did not evict inactive state")
	}
}
