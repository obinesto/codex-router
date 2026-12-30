package routing

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func fixture() (Config, Input) {
	cheap, medium, costly := 1.0, 2.0, 5.0
	c := Config{Enabled: true, Objective: Economy, EscalationLimit: 1,
		Metadata: map[string]map[string]ModelInfo{"local": {
			"small": {Source: Configured, ContextLimit: 1000, Efforts: map[string]EffortInfo{
				"quick":    {Low, &Resource{Source: Estimated, Relative: &cheap}},
				"thorough": {Moderate, &Resource{Source: Estimated, Relative: &medium}},
			}},
			"wide": {Source: Configured, Capabilities: []string{"review"}, ContextLimit: 10000, Efforts: map[string]EffortInfo{
				"deep": {High, &Resource{Source: Configured, Relative: &costly}},
			}},
			"stale": {Source: Configured, ValidUntil: timePointer(time.Unix(5, 0)), Efforts: map[string]EffortInfo{"quick": {Quality: High}}},
		}},
	}
	in := Input{Catalog: Catalog{Provider: "local", DiscoveredAt: time.Unix(10, 0), Models: []Model{
		{ID: "wide", Provider: "local", Available: true, Efforts: []string{"deep"}, InputModalities: []string{"image", "text"}},
		{ID: "small", Provider: "local", Available: true, Efforts: []string{"quick", "thorough"}, InputModalities: []string{"text"}},
		{ID: "wide", Provider: "other", Available: true, Efforts: []string{"quick"}},
		{ID: "stale", Provider: "local", Available: true, Efforts: []string{"quick"}},
		{ID: "unknown", Provider: "local", Available: true, Efforts: []string{"quick"}},
	}}, Task: &Classification{Category: Implement, Complexity: Low, Ambiguity: Low, Scope: Low, Architecture: Low,
		Security: Low, DataIntegrity: Low, Context: Low, Confidence: 90, Transition: "new"}}
	return c, in
}

func timePointer(t time.Time) *time.Time { return &t }

func TestPolicyObjectivesAndConstraints(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Config, *Input)
		want   Route
	}{
		{"routine economy", func(*Config, *Input) {}, Route{"small", "quick"}},
		{"routine balanced", func(c *Config, _ *Input) { c.Objective = Balanced }, Route{"small", "quick"}},
		{"quality", func(c *Config, _ *Input) { c.Objective = Quality }, Route{"wide", "deep"}},
		{"ambiguous", func(_ *Config, i *Input) { i.Task.Ambiguity = High }, Route{"small", "thorough"}},
		{"complex", func(_ *Config, i *Input) { i.Task.Complexity = High }, Route{"wide", "deep"}},
		{"mechanically simple high risk", func(_ *Config, i *Input) { i.Task.Security = High; i.Task.Category = Mechanical }, Route{"wide", "deep"}},
		{"different capability", func(_ *Config, i *Input) { i.Task.Capabilities = []string{"review"} }, Route{"wide", "deep"}},
		{"native modality", func(_ *Config, i *Input) { i.Task.Capabilities = []string{"input:image"} }, Route{"wide", "deep"}},
		{"native implicit default tier", func(_ *Config, i *Input) {
			i.ServiceTier = "default"
			i.Catalog.Models[1].ServiceTiers = []string{"priority"}
		}, Route{"small", "quick"}},
		{"native incompatible explicit tier", func(_ *Config, i *Input) {
			i.ServiceTier = "custom"
			i.Catalog.Models[1].ServiceTiers = []string{"priority"}
		}, Route{"wide", "deep"}},
		{"larger context", func(_ *Config, i *Input) { i.Task.MinimumContext = 2000 }, Route{"wide", "deep"}},
		{"unknown capability", func(_ *Config, i *Input) { i.Task.Capabilities = []string{"unknown"} }, Route{}},
		{"disabled", func(c *Config, _ *Input) { c.Enabled = false }, Route{}},
		{"low confidence", func(_ *Config, i *Input) { i.Task.Confidence = 20 }, Route{}},
		{"native authority", func(_ *Config, i *Input) { i.NativeSelected = true }, Route{}},
		{"explicit opt-in", func(c *Config, i *Input) { i.NativeSelected, c.OverrideNative = true, true }, Route{"small", "quick"}},
		{"wrong provider", func(_ *Config, i *Input) { i.Catalog.Provider = "other" }, Route{}},
		{"allowed model", func(c *Config, _ *Input) { c.AllowedModels = map[string][]string{"local": {"wide"}} }, Route{"wide", "deep"}},
		{"unavailable and metadata", func(_ *Config, i *Input) { i.Catalog.Models[0].Available = false; i.Task.Complexity = High }, Route{}},
		{"entitlement", func(_ *Config, i *Input) { i.Catalog.Models[0].Entitlement = "denied"; i.Task.Complexity = High }, Route{}},
		{"billing restriction", func(c *Config, i *Input) {
			m := c.Metadata["local"]["wide"]
			m.Billing = "restricted"
			c.Metadata["local"]["wide"] = m
			i.Task.Complexity = High
		}, Route{}},
		{"incompatible configured effort", func(_ *Config, i *Input) { i.Catalog.Models[0].Efforts = []string{"quick"}; i.Task.Complexity = High }, Route{}},
		{"pin beats native", func(_ *Config, i *Input) { i.NativeSelected = true; i.Session.Pin = Route{"wide", "deep"} }, Route{"wide", "deep"}},
		{"manual beats pin", func(_ *Config, i *Input) { i.Explicit = Route{"small", "quick"}; i.Session.Pin = Route{"wide", "deep"} }, Route{"small", "quick"}},
		{"invalid explicit route", func(_ *Config, i *Input) {
			i.Explicit = Route{"wide", "quick"}
			i.Session.Pin = Route{"small", "quick"}
		}, Route{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, in := fixture()
			tc.change(&cfg, &in)
			d := Select(cfg, in)
			if d.Route != tc.want {
				t.Fatalf("got %+v, want %+v", d, tc.want)
			}
			first, _ := json.Marshal(d)
			slices.Reverse(in.Catalog.Models)
			second, _ := json.Marshal(Select(cfg, in))
			if string(first) != string(second) {
				t.Fatalf("catalog order affected the decision: %s / %s", first, second)
			}
		})
	}
}

func TestPolicyContinuations(t *testing.T) {
	cfg, in := fixture()
	prior := *in.Task
	in.Task.Transition = "continue"
	if d := Select(cfg, in); d.Fallback != "native" || d.Route.Valid() {
		t.Fatalf("missing continuation state: %+v", d)
	}
	in.Session = Session{Current: Route{"small", "quick"}, Previous: &prior}
	if d := Select(cfg, in); d.Reason != "retain-current-route" {
		t.Fatalf("no stickiness: %+v", d)
	}
	in.Task.VerifiedReasoningFailures = 20
	d := Select(cfg, in)
	if d.Route != (Route{"small", "thorough"}) || d.Escalation != 1 || d.Transition != "verified-reasoning-failure" {
		t.Fatalf("escalation did not stay within the model and limit: %+v", d)
	}
	in.Session.Current, in.Session.Escalation, in.Session.Previous = d.Route, d.Escalation, d.Next
	in.Task.Transition = "simpler"
	if d := Select(cfg, in); d.Route != (Route{"small", "quick"}) || d.Escalation != 0 || d.Transition != "simpler-task" {
		t.Fatalf("de-escalation failed: %+v", d)
	}
	in.Session.Previous = &Classification{Capabilities: []string{"review"}}
	in.Task.Transition, in.Task.VerifiedReasoningFailures = "continue", 0
	if d := Select(cfg, in); d.Route != (Route{"wide", "deep"}) || !slices.Contains(d.Next.Capabilities, "review") {
		t.Fatalf("continuation dropped required capabilities: %+v", d)
	}
}

func TestClassificationValidationAndTieBreak(t *testing.T) {
	cfg, in := fixture()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	invalid := *in.Task
	invalid.Category, invalid.Confidence = "misc", 101
	if invalid.Validate() == nil {
		t.Fatal("invalid classification accepted")
	}
	m := in.Catalog.Models[1]
	m.ID = "aaa"
	in.Catalog.Models = append(in.Catalog.Models, m)
	cfg.Metadata["local"][m.ID] = cfg.Metadata["local"]["small"]
	if d := Select(cfg, in); d.Route != (Route{"aaa", "quick"}) {
		t.Fatalf("expected lexical tie-break, got %+v", d)
	}
}
