package intelligence

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"codex-router/internal/config"
	"codex-router/internal/routing"
)

func TestConfiguredAssessment(t *testing.T) {
	for _, provider := range []string{config.Groq, config.Gemini} {
		m := fixture(t)
		c := config.Default().Intelligence
		c.Order = []string{provider}
		c.Assessment.Instructions = "Configured synthetic instructions."
		c.Assessment.Choices[routing.Focused] = "Configured focused description."
		c.Providers[provider] = config.Provider{Enabled: true, Model: "configured-provider-model"}
		m.config = c
		m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{"configured-provider-model", "Configured synthetic instructions.", "Configured focused description."} {
				if !bytes.Contains(body, []byte(text)) {
					t.Fatal("configured intelligence data missing from request")
				}
			}
			if provider == config.Gemini {
				return geminiReply(0, 0.99), nil
			}
			return reply(200, encode(payload{"model": "configured-provider-model", "choices": []payload{{"finish_reason": "stop", "message": payload{"content": `{"choice":"focused"}`}}}})), nil
		})
		if got := m.Assess(context.Background(), Task{Text: "Replace the supplied label."}); got.Demand != routing.Focused || got.Provider != provider {
			t.Fatal(got)
		}
	}
}

func TestGeminiProcedureGate(t *testing.T) {
	for _, tt := range []struct {
		text   string
		choice int
		yes    any
		want   routing.Demand
	}{
		{"Prepare the implementation plan.", 0, 0.99, routing.Unclear},
		{"Prepare the implementation plan.", 0, 0.1, routing.Unclear},
		{"Replace the label with the supplied literal.", 0, 0.98, routing.Focused},
		{"Use the specified replacement.", 0, 0.5, routing.Unclear},
		{"Use the specified replacement.", 0, nil, routing.Unclear},
		{"Use the specified replacement.", 0, 1.1, routing.Unclear},
		{"Review the tenant authorization rule.", 3, 0.02, routing.Consequential},
		{"Review the tenant authorization rule.", 3, 0.97, routing.Unclear},
		{"Missing information.", 4, 0.03, routing.Unclear},
	} {
		m := fixture(t)
		m.config.Order = []string{config.Gemini, config.Groq}
		m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "generativelanguage.googleapis.com" || r.Header.Get("x-goog-api-key") != "gemini-test-key" {
				t.Fatal("wrong provider")
			}
			b, _ := io.ReadAll(r.Body)
			if !bytes.Contains(b, []byte(m.config.DecisionSettings().Procedure.Question)) || !bytes.Contains(b, []byte(m.config.DecisionSettings().Instructions)) {
				t.Fatal("missing question")
			}
			return geminiReply(tt.choice, tt.yes), nil
		})
		if got := m.Assess(context.Background(), Task{Text: tt.text}); got.Demand != tt.want || got.Provider != config.Gemini {
			t.Errorf("case %q: %v", tt.text, got)
		}
	}
}

func TestStrictGroqResponse(t *testing.T) {
	for _, text := range []string{
		`{"choice":"focused","choice":"routine"}`, `{"choice":"routine","extra":1}`, `{"choice":"L"}`,
		`{"choice":"focused"}{}`, `{"choice":"mechanical"}`, `{"choice":"moderate"}`,
	} {
		var r response
		_ = json.Unmarshal([]byte(encode(payload{"choices": []payload{{"finish_reason": "stop", "message": payload{"content": text}}}})), &r)
		if r.groq(config.Default().Intelligence.DecisionSettings()) != "" {
			t.Fatal("invalid response accepted")
		}
	}
}

func TestDecisionContract(t *testing.T) {
	assessment := config.Default().Intelligence.DecisionSettings()
	for index, label := range assessment.Labels() {
		var r response
		if err := json.NewDecoder(groqReply(string(label)).Body).Decode(&r); err != nil {
			t.Fatal(err)
		}
		if r.groq(assessment) != label {
			t.Fatalf("Groq rejected %s", label)
		}
		yes := 0.01
		if label == routing.Focused {
			yes = 0.99
		}
		if err := json.NewDecoder(geminiReply(index, yes).Body).Decode(&r); err != nil {
			t.Fatal(err)
		}
		if r.gemini(Task{Text: "Use the supplied value."}, assessment) != label {
			t.Fatalf("Gemini rejected %s", label)
		}
		if yes > 0.9 {
			if r.gemini(Task{Text: "Prepare the implementation plan."}, assessment) != routing.Unclear {
				t.Fatal("planning must abstain")
			}
			if err := json.NewDecoder(geminiReply(index, 0.1).Body).Decode(&r); err != nil {
				t.Fatal(err)
			}
			if r.gemini(Task{Text: "Use the supplied value."}, assessment) != routing.Unclear {
				t.Fatal("procedure rejection must abstain")
			}
		}
	}
}
