package routing

import "testing"

func TestDemandEligibility(t *testing.T) {
	model := Model{ID: "gpt-6-luna", Provider: "openai", Available: true, Efforts: []string{"low"}, InputModalities: []string{"text"}}
	in := Input{Catalog: Catalog{Provider: "openai", Models: []Model{model}}}
	profiles := map[string]map[Demand]DemandProfile{"openai": {Focused: {Route: Route{Model: model.ID, Effort: "low"}, MinimumQuality: Low}}}
	cfgDefault := Config{DemandProfiles: profiles}
	if d := SelectDemand(cfgDefault, in, Focused); d.Route != (Route{Model: model.ID, Effort: "low"}) || d.Next != nil {
		t.Fatal(d)
	}
	for _, demand := range []Demand{Routine, Difficult, Consequential, Unclear, "unrecognized"} {
		if d := SelectDemand(cfgDefault, in, demand); d.Route.Valid() || d.Fallback != "native" {
			t.Fatal(d)
		}
	}
	for _, cfg := range []Config{
		{MinimumQuality: Moderate},
		{AllowedModels: map[string][]string{"openai": {}}},
		{Metadata: map[string]map[string]ModelInfo{"openai": {model.ID: {Billing: "restricted", Efforts: map[string]EffortInfo{"low": {Quality: Low}}}}}},
	} {
		cfg.DemandProfiles = profiles
		if d := SelectDemand(cfg, in, Focused); d.Route.Valid() {
			t.Fatal(d)
		}
	}
	in.NativeSelected = true
	if d := SelectDemand(Config{}, in, Focused); d.Route.Valid() {
		t.Fatal(d)
	}
	if d := SelectDemand(Config{OverrideNative: true, DemandProfiles: profiles}, in, Focused); !d.Route.Valid() {
		t.Fatal(d)
	}
	in.NativeSelected = false
	in.ServiceTier = "fast"
	if d := SelectDemand(Config{}, in, Focused); d.Route.Valid() {
		t.Fatal(d)
	}
	in.ServiceTier = ""
	in.Catalog.Provider = "custom"
	in.Catalog.Models[0].Provider = "custom"
	if d := SelectDemand(Config{}, in, Focused); d.Route.Valid() {
		t.Fatal(d)
	}
}

func TestConfiguredDemandProfile(t *testing.T) {
	cfg := Config{DemandProfiles: map[string]map[Demand]DemandProfile{
		"openai": {Focused: {Route: Route{Model: "configured-model", Effort: "configured-effort"}, MinimumQuality: Moderate}},
	}}
	in := Input{Catalog: Catalog{Provider: "openai", Models: []Model{{ID: "configured-model", Provider: "openai", Available: true, Efforts: []string{"configured-effort"}}}}}
	if got := SelectDemand(cfg, in, Focused); got.Route.Model != "configured-model" || got.Route.Effort != "configured-effort" {
		t.Fatal(got)
	}
	in.Catalog.Models[0].Efforts = []string{"other"}
	if got := SelectDemand(cfg, in, Focused); got.Route.Valid() {
		t.Fatal("unavailable configured effort selected")
	}
	cfg.DemandProfiles["openai"][Focused] = DemandProfile{}
	if err := cfg.Validate(); err == nil {
		t.Fatal("invalid demand profile accepted")
	}
}

func TestUnsupportedDemandProfiles(t *testing.T) {
	for _, label := range []Demand{"mechanical", "moderate", Unclear} {
		cfg := Config{DemandProfiles: map[string]map[Demand]DemandProfile{
			"openai": {label: {Route: Route{Model: "model", Effort: "medium"}, MinimumQuality: Low}},
		}}
		if err := cfg.Validate(); err == nil {
			t.Fatalf("unexpected execution profile for %s", label)
		}
	}
}
