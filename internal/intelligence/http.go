package intelligence

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"codex-router/internal/config"
	"codex-router/internal/routing"
)

type result struct {
	demand     routing.Demand
	reason     string
	headers    http.Header
	tokens     int
	stop       bool
	retryDelay time.Duration
}

func failure(code int, body []byte) result {
	var errBody struct {
		Error struct {
			Code    any    `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				Type       string `json:"@type"`
				Reason     string `json:"reason"`
				RetryDelay string `json:"retryDelay"`
				Violations []struct {
					QuotaID     string `json:"quotaId"`
					QuotaMetric string `json:"quotaMetric"`
				} `json:"violations"`
			} `json:"details"`
		}
	}
	_ = json.Unmarshal(body, &errBody)
	e := errBody.Error
	codeText, _ := e.Code.(string)
	signals := strings.ToLower(codeText + " " + e.Type + " " + e.Status)
	var retry time.Duration
	for _, v := range e.Details {
		signals += " " + strings.ToLower(v.Reason)
		switch v.Type {
		case "type.googleapis.com/google.rpc.RetryInfo":
			if d, err := time.ParseDuration(v.RetryDelay); err == nil && d > retry {
				retry = d
			}
		case "type.googleapis.com/google.rpc.QuotaFailure":
			signals += " quota_exceeded"
			for _, limit := range v.Violations {
				signals += " " + strings.ToLower(limit.QuotaID+" "+limit.QuotaMetric)
			}
		}
	}
	r := result{retryDelay: retry}
	// Only fixed operational codes leave this function. Provider messages
	// can contain sensitive request data and are never persisted or logged.
	msg := signals + " " + strings.ToLower(e.Message)
	switch {
	case code == 451 || strings.Contains(msg, "moderation") || strings.Contains(msg, "suspended") || strings.Contains(msg, "abuse") || strings.Contains(msg, "content_filter") || strings.Contains(msg, "safety") || strings.Contains(msg, "policy violation"):
		r.reason, r.stop = "moderation", true
	case code == 401 || strings.Contains(signals, "unauthenticated") || strings.Contains(msg, "api_key_invalid") || strings.Contains(msg, "invalid api key"):
		r.reason = "credentials"
	case strings.Contains(msg, "insufficient_credits") || strings.Contains(msg, "insufficient credits") || strings.Contains(msg, "credit_balance_too_low"):
		r.reason = "insufficient-credits"
	case code == 402 || strings.Contains(signals, "billing") || strings.Contains(msg, "payment required") || strings.Contains(msg, "billing disabled"):
		r.reason = "billing"
	case code == 429 || strings.Contains(signals, "resource_exhausted") || strings.Contains(signals, "quota_exceeded") || strings.Contains(signals, "insufficient_quota") || strings.Contains(signals, "rate_limit_exceeded"):
		r.reason = "rate-limit"
		if strings.Contains(msg, "per day") || strings.Contains(msg, "daily") || strings.Contains(msg, "perday") || strings.Contains(msg, "rpd") || strings.Contains(msg, "tpd") {
			r.reason = "daily-quota"
		} else if strings.Contains(signals, "insufficient_quota") {
			r.reason = "quota-exhausted"
		}
	case code == 403 || strings.Contains(signals, "permission_denied") || strings.Contains(signals, "api_key_service_blocked"):
		r.reason = "restricted"
	case code == 404:
		r.reason = "model-unavailable"
	case code == 408:
		r.reason = "timeout"
	case code >= 500:
		r.reason = "server-error"
	default:
		r.reason, r.stop = "invalid-request", true
	}
	return r
}

func (m *Manager) request(ctx context.Context, name, key, body string, task Task) result {
	endpoint := "https://api.groq.com/openai/v1/chat/completions"
	if name == config.Gemini {
		endpoint = "https://generativelanguage.googleapis.com/v1beta/decisions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return result{reason: "invalid-request", stop: true}
	}
	// Disable automatic request replay on reused connections.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	if name == config.Groq {
		req.Header.Set("Authorization", "Bearer "+key)
	} else {
		req.Header.Set("x-goog-api-key", key)
	}
	res, err := m.client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return result{reason: "cancelled", stop: true}
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return result{reason: "timeout"}
		}
		return result{reason: "network"}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return result{reason: "cancelled", stop: true, headers: res.Header}
		}
		if ctx.Err() != nil {
			return result{reason: "timeout", headers: res.Header}
		}
		return result{reason: "network", headers: res.Header}
	}
	if res.StatusCode != http.StatusOK {
		r := failure(res.StatusCode, data)
		r.headers = res.Header
		return r
	}
	var reply response
	r := result{headers: res.Header}
	if len(data) > 65536 || json.Unmarshal(data, &reply) != nil {
		r.reason = "malformed"
		return r
	}
	r.tokens = reply.Usage.Total
	if r.tokens == 0 && name == config.Gemini {
		r.tokens = reply.Usage.Input + reply.Usage.Output
	}
	if reply.Model != nil && *reply.Model != m.config.Provider(name).Model || reply.Model == nil && name == config.Groq {
		r.reason, r.stop = "model-unavailable", true
		return r
	}
	if name == config.Groq {
		if len(reply.Choices) == 1 && reply.Choices[0].Message.Refusal != "" {
			r.reason, r.stop = "moderation", true
			return r
		}
		if len(reply.Choices) == 1 && reply.Choices[0].Finish == "content_filter" {
			r.reason, r.stop = "moderation", true
			return r
		}
		r.demand = reply.groq(m.config.DecisionSettings())
	} else {
		r.demand = reply.gemini(task, m.config.DecisionSettings())
	}
	if !r.demand.Valid() {
		r.reason = "malformed"
	}
	return r
}
