// Package appserver relays Codex App Server streams and applies routing decisions.
package appserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"sync"

	"codex-router/internal/config"
	"codex-router/internal/intelligence"
	"codex-router/internal/routing"
)

type route = routing.Route

type object map[string]json.RawMessage

type envelope struct {
	Method  string          `json:"method"`
	ID      json.RawMessage `json:"id"`
	JSONRPC string          `json:"jsonrpc,omitempty"`
}

type adapter struct {
	routes        map[string]route
	vscode        bool
	privatePrefix string
	sequence      uint64 // used by the client input goroutine only
	adaptive      routing.Config
	diagnostics   io.Writer
	hosted        config.Intelligence
	assessor      interface {
		Assess(context.Context, intelligence.Task) intelligence.Assessment
	}

	mu       sync.Mutex
	pending  *catalogRequest
	sessions sessionStore
}

func (a *adapter) clientLine(ctx context.Context, line []byte, child, client io.Writer) error {
	var header envelope
	if json.Unmarshal(line, &header) != nil || !validID(header.ID) {
		_, err := child.Write(line)
		return err
	}
	if header.Method != "turn/start" && header.Method != "turn/steer" {
		if a.tracking() {
			a.trackThreadRequest(header, line)
		}
		_, err := child.Write(line)
		return err
	}

	turn := readTurn(line)
	if a.hosted.Enabled() && header.Method == "turn/steer" {
		a.discardContext(stringValue(turn.params["threadId"]))
	}
	prompt := turn.text
	// VS Code can serialize a leading hash as a Markdown escape.
	if a.vscode && strings.HasPrefix(prompt, `\#`) {
		prompt = prompt[1:]
	}
	selection, text, directed, routeErr := pickRoute(a.routes, prompt)
	if a.tracking() && !directed {
		return a.adaptiveTurn(ctx, child, client, header, turn, prompt, line)
	}
	if !directed {
		_, err := child.Write(line)
		return err
	}
	switch {
	case header.Method != "turn/start":
		return writeRouteError(client, header, "directives require a new turn; finish or interrupt the current turn first")
	case routeErr != nil:
		return writeRouteError(client, header, routeErr.Error())
	case strings.TrimSpace(text) == "" && len(turn.input) == 1:
		return writeRouteError(client, header, "enter a task after the directive")
	}

	if err := turn.apply(selection, text); err != nil {
		return writeRouteError(client, header, err.Error())
	}
	provider := ""
	if a.tracking() {
		provider = a.session(stringValue(turn.params["threadId"])).provider
	}
	if err := a.validateProviderRoute(ctx, child, header.JSONRPC, provider, selection); err != nil {
		return writeRouteError(client, header, err.Error())
	}
	if a.tracking() {
		a.trackTurn(stringValue(turn.params["threadId"]), string(header.ID), turnIntent{selected: selection, context: a.contextText(turn, text)})
	}
	a.logDecision(routing.Decision{Route: selection, Source: "directive", Reason: "explicit-user-control"})
	return writeJSONLine(child, turn.message)
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 {
		return false
	}
	switch id[0] {
	case '"':
		return true
	default:
		_, err := strconv.ParseInt(string(id), 10, 64)
		return err == nil
	}
}

func (a *adapter) serverLine(line []byte, client io.Writer) error {
	if bytes.Contains(line, []byte(a.privatePrefix)) {
		var response struct {
			Method string          `json:"method"`
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &response) == nil && response.Method == "" &&
			strings.HasPrefix(response.ID, a.privatePrefix) && (response.Result != nil || response.Error != nil) {
			a.mu.Lock()
			if a.pending != nil && a.pending.id == response.ID {
				select {
				case a.pending.reply <- response.Result:
				default:
				}
			}
			a.mu.Unlock()
			return nil // Also consume a private reply that arrived after its timeout.
		}
	}
	if a.tracking() {
		a.observeSession(line)
	}
	_, err := client.Write(line)
	return err
}

func writeRouteError(w io.Writer, header envelope, message string) error {
	return writeJSONLine(w, struct {
		ID      json.RawMessage `json:"id"`
		JSONRPC string          `json:"jsonrpc,omitempty"`
		Error   map[string]any  `json:"error"`
	}{header.ID, header.JSONRPC, map[string]any{"code": -32602, "message": "Codex Router: " + message}})
}

func writeJSONLine(w io.Writer, value any) error {
	return json.NewEncoder(w).Encode(value)
}

func stringValue(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

// Callers supply only JSON primitives and fragments from a decoded frame.
func rawJSON(value any) json.RawMessage {
	data, _ := json.Marshal(value)
	return data
}
