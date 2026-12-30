package appserver

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"codex-router/internal/intelligence"
	"codex-router/internal/routing"
)

func (a *adapter) tracking() bool { return a.adaptive.Enabled || a.hosted.Enabled() }

func (a *adapter) eligibleText(t clientTurn) bool {
	if !a.hosted.Enabled() || len(t.input) != 1 || t.textItem == nil || !utf8.ValidString(t.text) || !intelligence.Safe(a.hosted, t.text) {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(t.text), "/") {
		return false
	}
	for key, raw := range t.textItem {
		switch key {
		case "type", "text":
		case "text_elements":
			var elements []json.RawMessage
			if json.Unmarshal(raw, &elements) != nil || len(elements) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (a *adapter) contextText(t clientTurn, text string) string {
	if !a.eligibleText(t) || len(text) > a.hosted.ContextLimit() || !intelligence.Safe(a.hosted, text) {
		return ""
	}
	return text
}

// VS Code can repeat a composer selection on every turn. Treat only the
// observed, unchanged pair as implicit. Explicit settings updates still win.
func (a *adapter) nativeControl(t clientTurn, s threadSession) bool {
	if s.nativeControl {
		return true
	}
	top, nested := nativeSelections(t.params)
	if top == (route{}) && nested == (route{}) {
		return false
	}
	if !a.vscode || !s.composer.Valid() {
		return true
	}
	return (top != (route{}) && top != s.composer) || (nested != (route{}) && nested != s.composer)
}

func (a *adapter) intelligentTurn(ctx context.Context, child io.Writer, header envelope, t clientTurn, s threadSession, in routing.Input) routing.Decision {
	native := routing.Decision{Source: "native", Reason: "ineligible", Fallback: "native"}
	if a.assessor == nil || s.provider != "openai" || !a.eligibleText(t) {
		return native
	}
	followUp, err := regexp.MatchString(a.hosted.DecisionSettings().FollowUpPattern, t.text)
	if err != nil {
		return native
	}
	if s.context == "" && (followUp || s.resumed && len(strings.Fields(t.text)) <= 3) {
		return native
	}
	in.NativeSelected = a.nativeControl(t, s)
	if in.NativeSelected && !a.adaptive.OverrideNative {
		return native
	}
	if _, _, err := t.collaborationSettings(); err != nil {
		return native
	}
	ctx, cancel := context.WithTimeout(ctx, a.hosted.Deadline())
	defer cancel()
	result := a.assessor.Assess(ctx, intelligence.Task{Text: t.text, Context: s.context})
	decision := native
	if result.Demand.Valid() && result.Demand != routing.Unclear && ctx.Err() == nil {
		catalog, err := a.readCatalog(ctx, child, header.JSONRPC, s.provider, "")
		if err == nil && ctx.Err() == nil {
			in.Catalog = catalog
			decision = routing.SelectDemand(a.adaptive, in, result.Demand)
		} else {
			decision.Reason = "catalog-unavailable"
		}
	} else if result.Demand == routing.Unclear {
		decision.Reason = "unclear"
	} else {
		decision.Reason = "provider-unavailable"
	}
	if a.hosted.Diagnostics && a.diagnostics != nil && (result.Changed || decision.Reason == "catalog-unavailable" || decision.Reason == "no-compatible-qualified-route") {
		_ = writeJSONLine(a.diagnostics, struct {
			Mode       string                  `json:"mode"`
			Assessment intelligence.Assessment `json:"assessment"`
			Route      route                   `json:"route"`
			Fallback   string                  `json:"fallback,omitempty"`
		}{a.hosted.Mode, result, decision.Route, decision.Fallback})
	}
	if ctx.Err() != nil {
		return native
	}
	return decision
}
