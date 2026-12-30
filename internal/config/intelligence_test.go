package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeEnvironment(t *testing.T) {
	cfg := Intelligence{Providers: map[string]Provider{Groq: {KeyEnv: "ROUTER_GROQ"}}}
	env := []string{"router_groq=mock", "GEMINI_API_KEY=mock", "PATH=ok"}
	got := cfg.NativeEnv(env)
	if len(got) != 1 || got[0] != "PATH=ok" || env[0] != "router_groq=mock" {
		t.Fatal("native environment leakage")
	}
}

func TestIntelligenceConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("CODEX_ROUTER_CONFIG", path)
	for _, tc := range []struct {
		body           string
		valid, enabled bool
	}{
		{`{}`, true, false},
		{`null`, false, false},
		{`{} {}`, false, false},
		{`{"routes":{"auto":{"unknown":true}}}`, false, false},
		{`{"routes":{"intelligence":{"mode":"off"}}}`, true, false},
		{`{"routes":{"intelligence":{"mode":"automatic","providers":{"groq":{"enabled":true}}}}}`, true, true},
		{`{"routes":{"intelligence":{"mode":"automatic","providers":{"groq":{"enabled":true,"requestsPerDay":100000,"tokensPerDay":2000000000}}}}}`, true, true},
		{`{"routes":{"intelligence":{"mode":"automatic","providers":{"groq":{"enabled":true,"requestsPerDay":-1}}}}}`, false, false},
		{`{"routes":{"intelligence":{"mode":"automatic","order":["gemini"],"providers":{"gemini":{"enabled":true}}}}}`, true, true},
		{`{"routes":{"intelligence":{"mode":"unsupported"}}}`, false, false},
		{`{"routes":{"intelligence":{"mode":"automatic","providers":{"groq":{"model":"other"}}}}}`, true, true},
		{`{"routes":{"intelligence":{"mode":"automatic","providers":{"groq":{"apiKey":"test"}}}}}`, false, false},
	} {
		if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load("")
		if (err == nil) != tc.valid || err == nil && cfg.RoutingEnabled() != tc.enabled {
			t.Fatal("unexpected configuration validation")
		}
	}
}
