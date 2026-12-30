package intelligence

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"codex-router/internal/config"
)

func (w *window) refresh(now time.Time, duration time.Duration) {
	if !w.Until.After(now) {
		*w = window{Until: now.Add(duration)}
	}
}

// Status and dispatch use the same eligibility rules. Only reserve consumes quota.
func (h *health) availability(p config.Provider, now time.Time, tokens int) (string, time.Time) {
	if h.Blocked.After(now) {
		return h.Reason, h.Blocked
	}
	h.Minute.refresh(now, time.Minute)
	h.Day.refresh(now, 24*time.Hour)
	if p.RequestsPerDay > 0 && h.Day.Requests >= p.RequestsPerDay {
		return "daily-request-budget", h.Day.Until
	}
	if p.TokensPerDay > 0 && tokens > p.TokensPerDay-h.Day.Tokens {
		return "daily-token-budget", h.Day.Until
	}
	if p.RequestsPerMinute > 0 && h.Minute.Requests >= p.RequestsPerMinute {
		return "minute-request-budget", h.Minute.Until
	}
	if p.TokensPerMinute > 0 && tokens > p.TokensPerMinute-h.Minute.Tokens {
		return "minute-token-budget", h.Minute.Until
	}
	if h.Requests.Until.After(now) && h.Requests.Remaining < 1 {
		return "provider-request-limit", h.Requests.Until
	}
	if h.Tokens.Until.After(now) && h.Tokens.Remaining < tokens {
		return "provider-token-limit", h.Tokens.Until
	}
	return "", time.Time{}
}

func (h *health) reserve(p config.Provider, now time.Time, tokens int) string {
	if reason, _ := h.availability(p, now, tokens); reason != "" {
		return reason
	}
	h.Minute.Requests++
	h.Day.Requests++
	h.Minute.Tokens += tokens
	h.Day.Tokens += tokens
	if h.Requests.Until.After(now) {
		h.Requests.Remaining--
	}
	if h.Tokens.Until.After(now) {
		h.Tokens.Remaining -= tokens
	}
	return ""
}

func reset(value string, now time.Time) time.Time {
	if value == "" {
		return time.Time{}
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 && seconds <= 604800 {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	if d, err := time.ParseDuration(value); err == nil && d >= 0 {
		return now.Add(d)
	}
	if t, err := http.ParseTime(value); err == nil {
		return t
	}
	return time.Time{}
}

func (l *limit) observe(headers http.Header, kind string, now time.Time, duration time.Duration) {
	n, err := strconv.Atoi(headers.Get("X-RateLimit-Remaining-" + kind))
	if err != nil || n < 0 {
		return
	}
	until := reset(headers.Get("X-RateLimit-Reset-"+kind), now)
	if !until.After(now) {
		until = now.Add(duration)
	}
	if l.Until.After(now) && l.Remaining < n {
		return
	}
	*l = limit{until, n}
}

func (h *health) finish(now time.Time, p config.Provider, r result, estimate int, started time.Time) {
	if r.tokens > 0 && r.tokens <= 1000000000 {
		// Release this completed request's unused reservation. Other requests
		// keep their reservations until their own responses arrive.
		if h.Tokens.Until.After(now) && started.Before(h.Tokens.Until) {
			h.Tokens.Remaining += estimate - r.tokens
		}
		if !started.Before(h.Minute.Until.Add(-time.Minute)) {
			h.Minute.Tokens += r.tokens - estimate
		}
		if !started.Before(h.Day.Until.Add(-24 * time.Hour)) {
			h.Day.Tokens += r.tokens - estimate
		}
	}
	h.Requests.observe(r.headers, "requests", now, 24*time.Hour)
	h.Tokens.observe(r.headers, "tokens", now, time.Minute)
	if h.Changed.After(started) && h.Blocked.After(now) {
		return
	}
	h.Changed = now
	h.Reason = r.reason
	h.Blocked = time.Time{}
	if r.reason == "" || r.reason == "cancelled" {
		return
	}
	// Provider hints take precedence over the generic configured cooldown.
	retry := reset(strings.TrimSpace(r.headers.Get("Retry-After")), now)
	if r.retryDelay > 0 && now.Add(r.retryDelay).After(retry) {
		retry = now.Add(r.retryDelay)
	}
	switch r.reason {
	case "daily-quota", "rate-limit", "quota-exhausted":
		if h.Requests.Until.After(now) && h.Requests.Remaining == 0 {
			h.Reason = "provider-request-limit"
			if h.Requests.Until.After(retry) {
				retry = h.Requests.Until
			}
		} else if r.reason == "rate-limit" && h.Tokens.Until.After(now) && h.Tokens.Remaining == 0 {
			h.Reason = "provider-token-limit"
			if h.Tokens.Until.After(retry) {
				retry = h.Tokens.Until
			}
		}
	}
	if retry.After(now) {
		h.Blocked = retry
		return
	}
	switch r.reason {
	case "billing", "insufficient-credits", "restricted", "invalid-request", "model-unavailable", "moderation", "daily-quota", "quota-exhausted":
		h.Blocked = now.Add(24 * time.Hour)
	default:
		h.Blocked = now.Add(time.Duration(p.CooldownSeconds) * time.Second)
	}
}
