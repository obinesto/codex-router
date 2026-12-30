package intelligence

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"codex-router/internal/config"
	"codex-router/internal/routing"
)

// Manager has no conversation state. Each relay owns one manager and shares
// only provider health and quota reservations with other processes.
type Manager struct {
	config config.Intelligence
	store  store
	client *http.Client
	clock  func() time.Time
	mu     sync.Mutex
	last   string
}

func New(cfg config.Intelligence) *Manager {
	return &Manager{config: cfg, store: userStore(), clock: time.Now, client: &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type Assessment struct {
	Demand      routing.Demand `json:"demand,omitempty"`
	Provider    string         `json:"provider,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Failover    string         `json:"failover,omitempty"`
	Unavailable string         `json:"unavailable,omitempty"`
	Action      string         `json:"action,omitempty"`
	Recovery    bool           `json:"recovery,omitempty"`
	Changed     bool           `json:"-"`
}

func providerKey(c config.Intelligence, name string) string {
	p := c.Provider(name)
	if !p.Enabled || !slices.Contains(c.ProviderOrder(), name) {
		return ""
	}
	key := p.APIKey
	if !c.StoredKeys {
		key = strings.TrimSpace(os.Getenv(p.KeyEnv))
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return ""
	}
	return key
}

// Screen before retaining history as well as before dispatch. This rejects
// common secret formats, but cannot identify arbitrary confidential prose.
var sensitive = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(?:gsk_|sk-|AIza|gh[pousr]_|github_pat_|xox[baprs]-|AKIA|eyJ)[A-Za-z0-9_-]{8,}|\bbearer\s+\S+|(?:\b|_)(?:authorization|cookie|password|passphrase|secret|api[_ -]?key|(?:access|refresh)[_ -]?token)\b\s*["']?\s*[:=]\s*\S+|<(?:system|developer|hidden_instructions)\b|\[system\]|<\|(?:system|developer)\|>)`)

func Safe(c config.Intelligence, text string) bool {
	if len(text) > 4096 || strings.TrimSpace(text) == "" || sensitive.MatchString(text) {
		return false
	}
	for _, name := range c.ProviderOrder() {
		if key := providerKey(c, name); key != "" && strings.Contains(text, key) {
			return false
		}
	}
	return true
}

func (m *Manager) Assess(ctx context.Context, task Task) Assessment {
	cfg := m.config
	if !cfg.Enabled() || cfg.Validate() != nil || !Safe(cfg, task.Text) || len(task.Context) > cfg.ContextLimit() || task.Context != "" && !Safe(cfg, task.Context) {
		return Assessment{Reason: "ineligible"}
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Deadline())
	defer cancel()
	var answer Assessment
	order := cfg.ProviderOrder()
	for i, name := range order {
		p := cfg.Provider(name)
		if !p.Enabled {
			continue
		}
		if ctx.Err() != nil {
			answer.Reason = "deadline"
			break
		}
		key := providerKey(cfg, name)
		if key == "" {
			answer.Unavailable = name
			answer.Reason = "missing-key"
			continue
		}
		body := requestBody(cfg, name, p.Model, task)
		// Reserve for the encoded input plus the bounded completion and protocol
		// overhead. Settle against reported usage when available.
		estimate := len(body) + 512
		started := m.clock()
		var unavailable string
		_, err := m.store.access(ctx, func(s *state) {
			h := s.Providers[name]
			unavailable = h.reserve(p, started, estimate)
			s.Providers[name] = h
		})
		if err != nil {
			answer.Unavailable = name
			answer.Reason = "quota-state-unavailable"
			break
		}
		if unavailable != "" {
			answer.Unavailable = name
			answer.Reason = unavailable
			if unavailable == "moderation" {
				break
			}
			continue
		}
		requestCtx := ctx
		cancelRequest := func() {}
		// Leave room for the second provider without extending the turn deadline.
		if i == 0 && len(order) == 2 && providerKey(cfg, order[1]) != "" {
			deadline, _ := ctx.Deadline()
			requestCtx, cancelRequest = context.WithTimeout(ctx, time.Until(deadline)*2/3)
		}
		r := m.request(requestCtx, name, key, body, task)
		cancelRequest()
		now := m.clock()
		// A cancelled or timed-out request still consumes the reservation.
		settle, done := ctx, func() {}
		if ctx.Err() != nil {
			settle, done = context.WithTimeout(context.WithoutCancel(ctx), 100*time.Millisecond)
		}
		_, err = m.store.access(settle, func(s *state) {
			h := s.Providers[name]
			h.finish(now, p, r, estimate, started)
			s.Providers[name] = h
			if r.reason != "" && h.Blocked.After(now) {
				r.reason = h.Reason
			}
			if r.reason == "" {
				answer.Recovery = s.Active != "" && s.Active != name && answer.Reason == ""
				s.Active = name
				s.Failover = answer.Reason
				s.Recovery = answer.Recovery
				if r.demand == routing.Unclear && answer.Reason == "" {
					s.Failover = "unclear"
				}
				s.Fallback = r.demand == routing.Unclear
				s.Updated = now
			}
		})
		done()
		if err != nil {
			answer.Unavailable = name
			answer.Reason = "quota-state-unavailable"
			break
		}
		if r.reason == "" {
			answer.Provider, answer.Demand, answer.Failover, answer.Reason = name, r.demand, answer.Reason, ""
			break
		}
		answer.Reason = r.reason
		answer.Unavailable = name
		if r.stop || ctx.Err() != nil {
			break
		}
	}
	if answer.Provider == "" {
		if answer.Reason == "" {
			answer.Reason = "disabled"
		}
		statusCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 100*time.Millisecond)
		_, _ = m.store.access(statusCtx, func(s *state) {
			s.Active, s.Failover, s.Fallback, s.Recovery, s.Updated = "", answer.Reason, true, false, m.clock()
		})
		done()
	}
	answer.Action = action(answer.Reason)
	if answer.Failover != "" {
		answer.Action = action(answer.Failover)
	}
	m.mu.Lock()
	next := answer.Provider + ":" + answer.Reason + ":" + answer.Failover
	if answer.Demand == routing.Unclear {
		next += ":unclear"
	}
	answer.Changed = m.last != next
	m.last = next
	m.mu.Unlock()
	return answer
}
