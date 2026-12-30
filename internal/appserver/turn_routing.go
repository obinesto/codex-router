package appserver

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"codex-router/internal/routing"
)

// pickRoute recognizes directives only at the start of the first text input.
func pickRoute(routes map[string]route, text string) (selection route, task string, matched bool, err error) {
	if !strings.HasPrefix(text, "#") {
		return route{}, text, false, nil
	}
	token, task := takeWord(text)
	if selection, ok := routes[token]; ok {
		return selection, task, true, nil
	}
	switch token {
	case "#minimal", "#economy", "#standard", "#balanced", "#quality", "#deep":
		return route{}, task, true, fmt.Errorf("%s has no configured route", token)
	default:
		return route{}, text, false, nil
	}
}

// Resolve structured controls and pins before considering hosted inference.
func (a *adapter) adaptiveTurn(ctx context.Context, child, client io.Writer, header envelope, turn clientTurn, prompt string, line []byte) error {
	threadID := stringValue(turn.params["threadId"])
	s := a.session(threadID)
	command, text := takeWord(prompt)
	var task *routing.Classification
	var intent turnIntent
	input := routing.Input{Session: s.routing, ServiceTier: s.serviceTier,
		NativeSelected: s.nativeControl || turnNativeSelection(turn.params)}
	if !input.Session.Current.Valid() && s.requested.Valid() && s.routing.Previous != nil {
		input.Session.Current = s.requested
	}
	if tier := stringValue(turn.params["serviceTier"]); tier != "" {
		input.ServiceTier = tier
	}
	explicit := true
	switch command {
	case "#classify":
		if !a.adaptive.Enabled {
			explicit, text = false, turn.text
			break
		}
		name, rest := takeWord(text)
		classification, known := a.adaptive.Classifications[name]
		if !known {
			return writeRouteError(client, header, "unknown classification profile")
		}
		task, text = &classification, rest
	case "#pin":
		if !a.adaptive.Enabled {
			explicit, text = false, turn.text
			break
		}
		name, rest := takeWord(text)
		target, known := a.routes["#"+name]
		if !known {
			return writeRouteError(client, header, "unknown manual route to pin")
		}
		intent.pin, input.Explicit, text = &target, target, rest
	case "#unpin":
		if !a.adaptive.Enabled {
			explicit, text = false, turn.text
			break
		}
		intent.pin, input.Session.Pin = &route{}, route{}
	default:
		explicit, text = false, turn.text
	}
	if header.Method != "turn/start" || s.active != "" || s.queued != "" {
		if explicit {
			return writeRouteError(client, header, "routing controls require a new turn")
		}
		_, err := child.Write(line)
		return err
	}
	if explicit && (len(turn.textItem) == 0 || strings.TrimSpace(text) == "" && len(turn.input) <= 1) {
		return writeRouteError(client, header, "enter a task after the routing control")
	}
	input.Task = task
	input.Catalog.Provider = s.provider
	decision := routing.Select(a.adaptive, input)
	explicitRoute := input.Explicit.Valid() || input.Session.Pin.Valid()
	if s.provider != "" && (explicitRoute || decision.Reason == "no-compatible-qualified-route") {
		target := input.Explicit.Model
		if target == "" {
			target = input.Session.Pin.Model
		}
		catalog, err := a.readCatalog(ctx, child, header.JSONRPC, s.provider, target)
		if err != nil {
			decision = routing.Decision{Source: "native", Reason: "catalog-unavailable", Fallback: "native", Objective: a.adaptive.Objective}
		} else {
			input.Catalog = catalog
			decision = routing.Select(a.adaptive, input)
		}
	}
	if explicitRoute && !decision.Route.Valid() {
		return writeRouteError(client, header, "pinned route is unavailable or incompatible; use #unpin before the next task")
	}
	if !explicit && !explicitRoute && a.hosted.Enabled() && !strings.HasPrefix(command, "#") {
		decision = a.intelligentTurn(ctx, child, header, turn, s, input)
		if ctx.Err() != nil {
			return writeRouteError(client, header, "turn cancelled before dispatch")
		}
	}
	intent.context = a.contextText(turn, text)
	if explicit {
		if err := turn.replaceText(text); err != nil {
			return writeRouteError(client, header, err.Error())
		}
	}
	if decision.Route.Valid() {
		if err := turn.applyRoute(decision.Route); err != nil {
			if decision.Source == "intelligence" {
				_, err = child.Write(line)
				return err
			}
			return writeRouteError(client, header, err.Error())
		}
	}
	intent.selected, intent.next, intent.escalation = decision.Route, decision.Next, decision.Escalation
	if !a.trackTurn(threadID, string(header.ID), intent) && (decision.Route.Valid() || intent.pin != nil) {
		if decision.Source == "intelligence" {
			_, err := child.Write(line)
			return err
		}
		return writeRouteError(client, header, "routing state is unavailable for this turn")
	}
	if explicit || decision.Route.Valid() {
		switch command {
		case "#pin":
			decision.Source, decision.Reason = "pin", "set-session-pin"
		case "#unpin":
			decision.Source, decision.Reason = "pin", "clear-session-pin"
		}
		a.logDecision(decision)
		return writeJSONLine(child, turn.message)
	}
	_, err := child.Write(line)
	return err
}

func (a *adapter) logDecision(decision routing.Decision) {
	if !a.adaptive.Diagnostics || a.diagnostics == nil {
		return
	}
	if decision.Objective == "" {
		decision.Objective = a.adaptive.Objective
		if decision.Objective == "" {
			decision.Objective = routing.Balanced
		}
	}
	_ = writeJSONLine(a.diagnostics, decision)
}

func takeWord(text string) (string, string) {
	end := strings.IndexFunc(text, unicode.IsSpace)
	if end < 0 {
		return text, ""
	}
	_, size := utf8.DecodeRuneInString(text[end:])
	if strings.HasPrefix(text[end:], "\r\n") {
		size = 2
	}
	return text[:end], text[end+size:]
}
