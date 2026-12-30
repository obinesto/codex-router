package intelligence

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"time"

	"codex-router/internal/config"
)

type ProviderStatus struct {
	Name                 string     `json:"name"`
	Availability         string     `json:"availability"`
	Action               string     `json:"action,omitempty"`
	CooldownUntil        *time.Time `json:"cooldownUntil,omitempty"`
	DailyRequestsLeft    *int       `json:"localDailyRequestsLeft,omitempty"`
	DailyTokensLeft      *int       `json:"localDailyTokensLeft,omitempty"`
	ProviderRequestsLeft *int       `json:"providerRequestsLeft,omitempty"`
	ProviderTokensLeft   *int       `json:"providerTokensLeft,omitempty"`
}

// Suggestions use fixed text only, never a provider-supplied error message.
func action(reason string) string {
	switch reason {
	case "credentials", "missing-key":
		return "Check the provider key with codex-router --config and restart the client."
	case "billing", "insufficient-credits":
		return "Check payment or credit availability with the provider."
	case "restricted", "model-unavailable":
		return "Check access to the configured model."
	case "rate-limit", "daily-quota", "quota-exhausted", "provider-request-limit", "provider-token-limit":
		return "Wait for the provider reset. See --status for the cooldown."
	case "minute-request-budget", "minute-token-budget", "daily-request-budget", "daily-token-budget":
		return "Wait for the local window to reset or review your configured limits."
	case "network", "server-error", "timeout":
		return "Check connectivity and provider availability."
	case "invalid-request", "malformed":
		return "Check the provider configuration and API compatibility."
	case "quota-state-unavailable":
		return "Check access to the router's user cache."
	case "moderation":
		return "Review the provider restriction before continuing."
	}
	return ""
}

type Snapshot struct {
	Mode      string           `json:"mode"`
	Notice    string           `json:"notice,omitempty"`
	Preferred string           `json:"preferred,omitempty"`
	Secondary string           `json:"secondary,omitempty"`
	Active    string           `json:"lastActive,omitempty"`
	Failover  string           `json:"reason,omitempty"`
	Fallback  bool             `json:"nativeFallback"`
	Recovery  bool             `json:"recovered"`
	Updated   *time.Time       `json:"observedAt,omitempty"`
	Providers []ProviderStatus `json:"providers"`
}

// Status reads the last shared observation without making a provider call.
func (m *Manager) Status(w io.Writer) error {
	return json.NewEncoder(w).Encode(m.Snapshot())
}

func (m *Manager) Snapshot() Snapshot {
	cfg := m.config
	output := Snapshot{Mode: cfg.Mode, Fallback: true}
	if output.Mode == "" {
		output.Mode = "off"
	}
	if cfg.StoredKeys && cfg.Enabled() {
		keys := config.Keys{Groq: providerKey(cfg, config.Groq), Gemini: providerKey(cfg, config.Gemini)}
		output.Notice = keys.Notice()
	}
	var data state
	var err error
	if cfg.Enabled() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		data, err = m.store.access(ctx, nil)
		if err != nil {
			output.Failover = "quota-state-unavailable"
		}
		if err == nil && !data.Updated.IsZero() {
			output.Active, output.Failover, output.Fallback, output.Recovery, output.Updated = data.Active, data.Failover, data.Fallback, data.Recovery, &data.Updated
		}
	}
	now := m.clock()
	for _, name := range []string{config.Groq, config.Gemini} {
		p := cfg.Provider(name)
		h := data.Providers[name]
		h.Day.refresh(now, 24*time.Hour)
		s := ProviderStatus{Name: name}
		if p.RequestsPerDay > 0 {
			left := max(0, p.RequestsPerDay-h.Day.Requests)
			s.DailyRequestsLeft = &left
		}
		if p.TokensPerDay > 0 {
			left := max(0, p.TokensPerDay-h.Day.Tokens)
			s.DailyTokensLeft = &left
		}
		if h.Requests.Until.After(now) {
			s.ProviderRequestsLeft = &h.Requests.Remaining
		}
		if h.Tokens.Until.After(now) {
			s.ProviderTokensLeft = &h.Tokens.Remaining
		}
		switch {
		case !cfg.Enabled() || !p.Enabled || !slices.Contains(cfg.ProviderOrder(), name):
			s.Availability = "disabled"
		case providerKey(cfg, name) == "":
			s.Availability = "missing-key"
		case err != nil:
			s.Availability = "quota-state-unavailable"
		default:
			var until time.Time
			s.Availability, until = h.availability(p, now, 1)
			if s.Availability == "" {
				s.Availability = "eligible"
			} else if until.After(now) {
				s.CooldownUntil = &until
			}
		}
		s.Action = action(s.Availability)
		output.Providers = append(output.Providers, s)
	}
	for _, name := range cfg.ProviderOrder() {
		if cfg.Enabled() && cfg.Provider(name).Enabled {
			if output.Preferred == "" {
				output.Preferred = name
			} else {
				output.Secondary = name
			}
		}
	}
	if output.Mode != config.Automatic || output.Active == "" || providerKey(cfg, output.Active) == "" {
		output.Fallback = true
	}
	return output
}
