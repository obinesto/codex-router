package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"codex-router/internal/routing"
)

func TestInstalledDefaults(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows DPAPI")
	}

	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("CODEX_ROUTER_CONFIG", "")
	t.Setenv("GROQ_API_KEY", "ignored")
	self := filepath.Join(dir, "codex-router.exe")
	stateDir := filepath.Join(dir, "CodexRouter")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	record, _ := json.Marshal(map[string]string{"Directory": dir, "codexExecutable": "cli", "vscodeCodexExecutable": "extension"})
	if err := os.WriteFile(filepath.Join(stateDir, "installation.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	data, err := Default().JSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ groq, gemini, notice string }{
		{"", "", "native Codex"},
		{"test-groq", "", "Using Groq"},
		{"", "test-gemini", "Using Gemini"},
		{"test-groq", "test-gemini", ""},
	} {
		keys := Keys{Groq: tc.groq, Gemini: tc.gemini}
		if err := keys.Save(); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(self)
		if err != nil || !cfg.Adaptive.Enabled || cfg.Intelligence.Mode != Automatic || !cfg.Intelligence.StoredKeys ||
			cfg.Intelligence.Provider(Groq).APIKey != tc.groq || cfg.Intelligence.Provider(Gemini).APIKey != tc.gemini ||
			cfg.CodexExecutable != "cli" || cfg.VSCodeCodexExecutable != "extension" || !cfg.Routes["#economy"].Valid() ||
			!strings.Contains(cfg.Notice, tc.notice) || tc.notice == "" && cfg.Notice != "" {
			t.Fatal("installed defaults or credentials mismatch")
		}
		encoded, _ := json.Marshal(cfg)
		if strings.Contains(string(encoded), "test-groq") || strings.Contains(string(encoded), "test-gemini") {
			t.Fatal("serialized credential")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"routes":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(self); err != nil || len(cfg.Routes) != 0 {
		t.Fatal("installed runtime configuration was not read")
	}
}

func TestPolicyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex-router.json")
	t.Setenv("CODEX_ROUTER_CONFIG", path)
	if err := os.WriteFile(path, []byte(`{"routes":{"manual":{"#quality":{"model":"wide","effort":"high"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(""); err != nil || cfg.Adaptive.Enabled || !cfg.Routes["#quality"].Valid() {
		t.Fatalf("unexpected manual routing configuration: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"routes":{"auto":{"enabled":true,"objective":"unknown"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(""); err == nil {
		t.Fatal("invalid adaptive configuration accepted")
	}
	cfg := Default()
	cfg.Routes["#quality"] = routing.Route{Model: strings.Repeat("x", 257), Effort: "high"}
	if _, err := cfg.JSON(); err == nil {
		t.Fatal("configuration accepted a route outside the policy token bounds")
	}
}

func TestRuntimeConfiguration(t *testing.T) {
	t.Setenv("CODEX_ROUTER_CONFIG", "")
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Intelligence.Assessment.Instructions = "Assess this synthetic task using the configured choices."
	c.Intelligence.Providers[Groq] = Provider{Enabled: true, Model: "configured-model"}
	c.Adaptive.DemandProfiles["openai"][routing.Focused] = routing.DemandProfile{Route: routing.Route{Model: "configured-codex", Effort: "medium"}, MinimumQuality: routing.Moderate}
	c.Routes["#custom"] = routing.Route{Model: "custom-manual", Effort: "low"}
	data, err := c.JSON()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := (Preferences{Mode: "off", Order: []string{Gemini, Groq}}).Save(path); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(data, &file); err != nil || len(file) != 1 || file["routes"] == nil {
		t.Fatal("saved configuration must group routing data under routes")
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal(file["routes"], &sections); err != nil || len(sections) != 3 ||
		sections["manual"] == nil || sections["auto"] == nil || sections["intelligence"] == nil {
		t.Fatal("expected only manual, auto and intelligence routing sections")
	}
	got, err := Load(filepath.Join(dir, "codex-router.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Intelligence.Mode != "off" || got.Intelligence.Order[0] != Gemini ||
		got.Intelligence.Assessment.Instructions != c.Intelligence.Assessment.Instructions ||
		got.Intelligence.Provider(Groq).Model != "configured-model" ||
		got.Adaptive.DemandProfiles["openai"][routing.Focused].Model != "configured-codex" ||
		got.Routes["#custom"] != c.Routes["#custom"] {
		t.Fatal("menu save changed routing configuration")
	}
	if err := (Preferences{Mode: "off", Order: []string{Groq, Groq}}).Save(path); err == nil {
		t.Fatal("invalid provider order saved")
	}
	if got, err := Load(filepath.Join(dir, "codex-router.exe")); err != nil || got.Intelligence.Mode != "off" {
		t.Fatal("failed save changed file")
	}
}

func TestFactoryConfigRoundTrip(t *testing.T) {
	data, err := Default().JSON()
	if err != nil {
		t.Fatal(err)
	}
	var original, saved any
	if err := json.Unmarshal(defaults, &original); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, original) {
		t.Fatal("build defaults differ from runtime schema")
	}
}
