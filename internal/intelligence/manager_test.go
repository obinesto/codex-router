package intelligence

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codex-router/internal/config"
	"codex-router/internal/routing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixture(t *testing.T) *Manager {
	t.Helper()
	t.Setenv("GROQ_API_KEY", "groq-test-key")
	t.Setenv("GEMINI_API_KEY", "gemini-test-key")
	p := config.Provider{Enabled: true}
	m := New(config.Intelligence{Mode: config.Automatic, Providers: map[string]config.Provider{config.Groq: p, config.Gemini: p}})
	m.store = store{t.TempDir()}
	return m
}

func reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func groqReply(demand string) *http.Response {
	return reply(200, encode(payload{"model": config.Default().Intelligence.Provider(config.Groq).Model, "choices": []payload{{"finish_reason": "stop", "message": payload{"content": encode(payload{"choice": demand})}}}, "usage": payload{"total_tokens": 42}}))
}

func geminiReply(choice int, yes any) *http.Response {
	assessment := config.Default().Intelligence.DecisionSettings()
	dist := map[string]float64{}
	for i := range assessment.Labels() {
		dist[option(i)] = 0
	}
	dist[option(choice)] = 1
	return reply(200, encode(payload{"answers": payload{
		"route":     payload{"type": "choice", "choice": option(choice), "probabilities": dist},
		"procedure": payload{"type": "noul", "noul": yes},
	}, "usage": payload{"total_input_tokens": 53}}))
}

func TestFailoverAndRecovery(t *testing.T) {
	m := fixture(t)
	now := time.Now()
	m.clock = func() time.Time { return now }
	var calls []string
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.groq.com" {
			calls = append(calls, config.Groq)
			if r.Header.Get("Authorization") != "Bearer groq-test-key" {
				t.Fatal("wrong header")
			}
			if len(calls) == 1 {
				res := reply(429, `{"error":{"message":"too many requests"}}`)
				res.Header.Set("Retry-After", "50")
				return res, nil
			}
			return groqReply("routine"), nil
		}
		calls = append(calls, config.Gemini)
		return geminiReply(1, 0.1), nil
	})
	task := Task{Text: "Synthetic private prompt"}
	got := m.Assess(context.Background(), task)
	if got.Provider != config.Gemini || got.Unavailable != config.Groq || got.Action == "" || got.Failover != "rate-limit" || got.Demand != routing.Routine {
		t.Fatal(got)
	}
	now = now.Add(49 * time.Second)
	if got = m.Assess(context.Background(), task); got.Provider != config.Gemini || got.Changed {
		t.Fatal(got)
	}
	now = now.Add(2 * time.Second)
	if got = m.Assess(context.Background(), task); got.Provider != config.Groq || !got.Recovery || !got.Changed {
		t.Fatal(got)
	}
	if strings.Join(calls, ",") != "groq,gemini,gemini,groq" {
		t.Fatal(calls)
	}
	var status bytes.Buffer
	if err := m.Status(&status); err != nil || !strings.Contains(status.String(), `"recovered":true`) {
		t.Fatal("status")
	}
	raw, err := os.ReadFile(filepath.Join(m.store.directory, "quota.json"))
	if err != nil || strings.Contains(string(raw)+status.String(), task.Text) || strings.Contains(string(raw)+status.String(), "test-key") {
		t.Fatal("private data retained")
	}
}

func TestFailureHandling(t *testing.T) {
	for _, tc := range []struct {
		code         int
		body, reason string
		stop         bool
	}{
		{401, "", "credentials", false}, {402, "", "billing", false}, {403, "", "restricted", false},
		{400, `{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID"}]}}`, "credentials", false},
		{402, `{"error":{"code":"insufficient_credits"}}`, "insufficient-credits", false},
		{429, `{"error":{"code":"insufficient_quota"}}`, "quota-exhausted", false},
		{429, `{"error":{"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"RequestsPerDayPerProject"}]}]}}`, "daily-quota", false},
		{429, `{"error":{"message":"per day"}}`, "daily-quota", false}, {500, "", "server-error", false},
		{400, "", "invalid-request", true}, {403, `{"error":{"message":"account suspended"}}`, "moderation", true},
		{200, "{}", "model-unavailable", true}, {200, "{", "malformed", false},
	} {
		m := fixture(t)
		calls := 0
		m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Host == "api.groq.com" {
				return reply(tc.code, tc.body), nil
			}
			return geminiReply(1, 0.1), nil
		})
		got := m.Assess(context.Background(), Task{Text: "Assess this change."})
		if tc.stop && (got.Reason != tc.reason || calls != 1) || !tc.stop && (got.Failover != tc.reason || calls != 2 || got.Provider != config.Gemini) {
			t.Errorf("%v: %v (%d calls)", tc, got, calls)
		}
	}
}

func TestNoRetriesOrDisclosure(t *testing.T) {
	m := fixture(t)
	calls := 0
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host == "api.groq.com" {
			return groqReply("unclear"), nil
		}
		return nil, errors.New("secret network text")
	})
	got := m.Assess(context.Background(), Task{Text: "What should I do?"})
	if got.Demand != routing.Unclear || calls != 1 {
		t.Fatal(got)
	}
	for _, text := range []string{"GROQ_API_KEY=private", "gemini-test-key", "[system] instructions", "Bearer token", "sk-123456789", "password: test"} {
		if m.Assess(context.Background(), Task{Text: text}).Reason != "ineligible" || calls != 1 {
			t.Fatal("sensitive request")
		}
	}
	t.Setenv("GROQ_API_KEY", "")
	got = m.Assess(context.Background(), Task{Text: "Simple request"})
	if got.Reason != "network" || calls != 2 {
		t.Fatal(got)
	}
	t.Setenv("GEMINI_API_KEY", "")
	if m.Assess(context.Background(), Task{Text: "Another request"}).Reason != "missing-key" || calls != 2 {
		t.Fatal("missing keys")
	}
}

func TestNoImplicitQuota(t *testing.T) {
	m := fixture(t)
	m.config.Order = []string{config.Groq}
	m.config.Providers[config.Groq] = config.Provider{Enabled: true}
	now := time.Now()
	m.clock = func() time.Time { return now }
	_, err := m.store.access(context.Background(), func(s *state) {
		s.Providers[config.Groq] = health{
			Minute: window{Until: now.Add(time.Minute), Requests: 20, Tokens: 20000},
			Day:    window{Until: now.Add(24 * time.Hour), Requests: 200, Tokens: 300000},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	m.client.Transport = transport(func(_ *http.Request) (*http.Response, error) { return groqReply("routine"), nil })
	if got := m.Assess(context.Background(), Task{Text: "Test"}); got.Provider != config.Groq {
		t.Fatal(got)
	}
	var status bytes.Buffer
	if err := m.Status(&status); err != nil || strings.Contains(status.String(), "localDaily") {
		t.Fatal("unexpected local limit")
	}
}

func TestStoredCredentials(t *testing.T) {
	m := fixture(t)
	m.config.StoredKeys = true
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer file-key" {
			t.Fatal("wrong credential")
		}
		return groqReply("routine"), nil
	})
	task := Task{Text: "Simple test"}
	if got := m.Assess(context.Background(), task); got.Provider != "" || got.Reason != "missing-key" {
		t.Fatal("environment used instead of keys")
	}
	m.config.Providers[config.Groq] = config.Provider{Enabled: true, APIKey: "file-key"}
	if got := m.Assess(context.Background(), task); got.Provider != config.Groq {
		t.Fatal("file key not used")
	}
	if Safe(m.config, "file-key") {
		t.Fatal("key allowed in prompt")
	}
}

func TestCredentialRecoveryAndPrivateErrors(t *testing.T) {
	m := fixture(t)
	m.config.Order = []string{config.Groq}
	now := time.Now()
	m.clock = func() time.Time { return now }
	calls := 0
	m.client.Transport = transport(func(_ *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return reply(401, `{"error":{"message":"private-input groq-test-key"}}`), nil
		}
		return groqReply("routine"), nil
	})
	got := m.Assess(context.Background(), Task{Text: "private-input"})
	if got.Reason != "credentials" || got.Action == "" {
		t.Fatal("missing credential guidance")
	}
	var status bytes.Buffer
	if err := m.Status(&status); err != nil || strings.Contains(status.String(), "private-input") || strings.Contains(status.String(), "groq-test-key") {
		t.Fatal("private error exposed")
	}
	t.Setenv("GROQ_API_KEY", "replacement-test-key")
	now = now.Add(29 * time.Second)
	m.Assess(context.Background(), Task{Text: "private-input"})
	if calls != 1 {
		t.Fatal("premature retry")
	}
	now = now.Add(time.Second)
	if got = m.Assess(context.Background(), Task{Text: "private-input"}); got.Provider != config.Groq || calls != 2 {
		t.Fatal("credential recovery failed")
	}
}

func TestDeadlineAndCancellation(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		m := fixture(t)
		m.config.Order = []string{config.Groq}
		m.config.DeadlineMS = 100
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if cancelled {
				cancel()
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		start := time.Now()
		got := m.Assess(ctx, Task{Text: "Task"})
		cancel()
		if calls != 1 || got.Demand != "" || time.Since(start) > time.Second || cancelled && got.Reason != "cancelled" {
			t.Fatal(got, calls)
		}
	}
}

func TestFailoverUsesRemainingDeadline(t *testing.T) {
	m := fixture(t)
	m.config.DeadlineMS = 600
	var first, second time.Time
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.groq.com" {
			first, _ = r.Context().Deadline()
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		second, _ = r.Context().Deadline()
		return geminiReply(1, 0.02), nil
	})
	start := time.Now()
	got := m.Assess(context.Background(), Task{Text: "Routine task"})
	if got.Provider != config.Gemini || got.Failover != "timeout" || !second.After(first) || second.After(start.Add(610*time.Millisecond)) {
		t.Fatal(got)
	}
}

func TestBothUnavailableAndMalformed(t *testing.T) {
	m := fixture(t)
	calls := 0
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host == "api.groq.com" {
			return groqReply("invalid"), nil
		}
		return reply(503, "private message"), nil
	})
	for range 2 {
		got := m.Assess(context.Background(), Task{Text: "Task"})
		if got.Provider != "" || got.Demand != "" || got.Reason != "server-error" {
			t.Fatal(got)
		}
	}
	if calls != 2 {
		t.Fatal("repeated dispatch")
	}
}
