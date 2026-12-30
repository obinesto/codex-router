package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"codex-router/internal/routing"
)

func TestFactoryProfiles(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 6 || len(cfg.Intelligence.DecisionSettings().Labels()) != 5 {
		t.Fatal("expected six manual routes and four active demand levels")
	}
	profiles := cfg.Adaptive.DemandProfiles["openai"]
	if len(profiles) != 4 {
		t.Fatal("expected four automatic profiles")
	}
	for _, test := range []struct {
		directive string
		route     routing.Route
		demand    routing.Demand
		floor     routing.Level
	}{
		{"#minimal", routing.Route{Model: "gpt-6-luna", Effort: "medium"}, "", routing.Low},
		{"#economy", routing.Route{Model: "gpt-6.1-terra", Effort: "medium"}, routing.Focused, routing.Low},
		{"#standard", routing.Route{Model: "gpt-6.2-sol", Effort: "low"}, "", routing.Moderate},
		{"#balanced", routing.Route{Model: "gpt-6.2-sol", Effort: "medium"}, routing.Routine, routing.Moderate},
		{"#quality", routing.Route{Model: "gpt-6.2-sol", Effort: "high"}, routing.Difficult, routing.High},
		{"#deep", routing.Route{Model: "gpt-6.3-astra", Effort: "high"}, routing.Consequential, routing.High},
	} {
		if cfg.Routes[test.directive] != test.route {
			t.Fatalf("unexpected manual profile for %s", test.directive)
		}
		if test.demand != "" && profiles[test.demand] != (routing.DemandProfile{Route: test.route, MinimumQuality: test.floor}) {
			t.Fatalf("unexpected automatic profile for %s", test.demand)
		}
	}
	if cfg.Intelligence.Mode != Automatic || len(cfg.Intelligence.Order) != 2 ||
		cfg.Intelligence.Order[0] != Groq || cfg.Intelligence.Order[1] != Gemini {
		t.Fatal("unexpected factory provider settings")
	}
}

func TestReinstallPreservesSettings(t *testing.T) {
	cfg := Default()
	delete(cfg.Routes, "#minimal")
	cfg.Routes["#deep"] = routing.Route{Model: "custom", Effort: "high"}
	cfg.Routes["#custom"] = routing.Route{Model: "custom", Effort: "medium"}
	cfg.Intelligence.Mode = "off"
	cfg.Intelligence.DeadlineMS = 1600
	cfg.Intelligence.ContextBytes = 512
	cfg.Intelligence.Order = []string{Gemini, Groq}
	p := cfg.Intelligence.Providers[Groq]
	p.RequestsPerDay = 12
	cfg.Intelligence.Providers[Groq] = p
	cfg.Adaptive.DemandProfiles["custom"] = map[routing.Demand]routing.DemandProfile{routing.Focused: {Route: cfg.Routes["#deep"], MinimumQuality: routing.Low}}
	data, err := cfg.JSON()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := InstallationJSON(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, data) {
		t.Fatal("reinstall changed the saved routing configuration")
	}
}
