package intelligence

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"codex-router/internal/config"
)

func TestSharedReservations(t *testing.T) {
	m := fixture(t)
	m.config.Order = []string{config.Groq}
	m.config.Providers[config.Groq] = config.Provider{Enabled: true, RequestsPerDay: 2}
	var calls atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		worker := New(m.config)
		worker.store = m.store
		worker.client.Transport = transport(func(r *http.Request) (*http.Response, error) { calls.Add(1); return groqReply("routine"), nil })
		wg.Add(1)
		go func() { defer wg.Done(); worker.Assess(context.Background(), Task{Text: "Task"}) }()
	}
	wg.Wait()
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestQuotaWindows(t *testing.T) {
	now := time.Now()
	p := config.Intelligence{}.Provider(config.Groq)
	p.TokensPerMinute = 100
	p.TokensPerDay = 120
	var h health
	if h.reserve(p, now, 101) != "minute-token-budget" || h.reserve(p, now, 90) != "" || h.reserve(p, now.Add(time.Minute), 40) != "daily-token-budget" {
		t.Fatal(h)
	}
	h = health{}
	headers := http.Header{}
	headers.Set("X-RateLimit-Remaining-Tokens", "0")
	headers.Set("X-RateLimit-Reset-Tokens", "2m59.56s")
	headers.Set("X-RateLimit-Remaining-Requests", "1")
	headers.Set("X-RateLimit-Reset-Requests", "1h")
	h.finish(now, p, result{headers: headers}, 0, now)
	if h.reserve(p, now, 1) != "provider-token-limit" || h.reserve(p, now.Add(3*time.Minute), 1) != "" || h.reserve(p, now.Add(4*time.Minute), 1) != "provider-request-limit" {
		t.Fatal(h)
	}
}

func TestProviderResetHints(t *testing.T) {
	now := time.Now()
	p := config.Intelligence{}.Provider(config.Gemini)
	r := failure(429, []byte(`{"error":{"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2.5s"}]}}`))
	var h health
	h.finish(now, p, r, 0, now)
	if !h.Blocked.Equal(now.Add(2500 * time.Millisecond)) {
		t.Fatal(h.Blocked)
	}
	r.headers = make(http.Header)
	r.headers.Set("Retry-After", now.Add(time.Minute).UTC().Format(http.TimeFormat))
	h.finish(now, p, r, 0, now)
	if !h.Blocked.Equal(now.Add(time.Minute).Truncate(time.Second)) {
		t.Fatal(h.Blocked)
	}
	r.headers.Set("X-RateLimit-Remaining-Requests", "0")
	r.headers.Set("X-RateLimit-Reset-Requests", "2h")
	h.finish(now, p, r, 0, now)
	if h.Reason != "provider-request-limit" || !h.Blocked.Equal(now.Add(2*time.Hour)) {
		t.Fatal(h)
	}
}

func TestProviderTokenSettlement(t *testing.T) {
	now := time.Now()
	p := config.Intelligence{}.Provider(config.Groq)
	h := health{Tokens: limit{Until: now.Add(time.Minute), Remaining: 8000}}
	if h.reserve(p, now, 4000) != "" || h.reserve(p, now, 3000) != "" {
		t.Fatal("initial reservations")
	}
	headers := http.Header{}
	headers.Set("X-RateLimit-Remaining-Tokens", "7300")
	headers.Set("X-RateLimit-Reset-Tokens", "10s")
	h.finish(now, p, result{tokens: 700, headers: headers}, 4000, now)
	if h.Tokens.Remaining != 4300 {
		t.Fatal("completed request must retain the concurrent reservation", h.Tokens)
	}
	h.finish(now, p, result{tokens: 900}, 3000, now)
	if h.Tokens.Remaining != 6400 {
		t.Fatal("unused reservations accumulated", h.Tokens)
	}
	h.Tokens.Until = now.Add(-time.Second)
	h.finish(now, p, result{tokens: 500}, 4000, now.Add(-time.Minute))
	if h.Tokens.Remaining != 6400 {
		t.Fatal("expired window changed")
	}
}
