package routing

import "slices"

// Demand describes the reasoning a task requires.
type Demand string

const (
	Focused       Demand = "focused"
	Routine       Demand = "routine"
	Difficult     Demand = "difficult"
	Consequential Demand = "consequential"
	Unclear       Demand = "unclear"
)

func (d Demand) Valid() bool {
	switch d {
	case Focused, Routine, Difficult, Consequential, Unclear:
		return true
	}
	return false
}

// SelectDemand validates a configured demand profile against user controls
// and the active provider's model catalog.
func SelectDemand(cfg Config, in Input, demand Demand) Decision {
	d := Select(cfg, in)
	if d.Source != "native" || in.Task != nil {
		return d
	}
	d.Reason, d.Fallback = "demand-unavailable", "native"
	if in.NativeSelected && !cfg.OverrideNative {
		d.Reason = "native-user-selection"
		return d
	}
	if demand == Unclear {
		d.Reason = "unclear"
		return d
	}
	profile, ok := cfg.DemandProfiles[in.Catalog.Provider][demand]
	if !ok {
		return d
	}
	target, floor := profile.Route, profile.MinimumQuality
	d.Reason = "no-compatible-qualified-route"
	if !target.Valid() || !floor.valid() {
		return d
	}
	if cfg.MinimumQuality > floor {
		return d
	}
	if allowed, limited := cfg.AllowedModels[in.Catalog.Provider]; limited && !slices.Contains(allowed, target.Model) {
		return d
	}
	info, configured := cfg.Metadata[in.Catalog.Provider][target.Model]
	if configured {
		if effort, ok := info.Efforts[target.Effort]; !ok || effort.Quality < max(floor, cfg.MinimumQuality) {
			return d
		}
	}
	for _, model := range in.Catalog.Models {
		if !in.Catalog.supports(model, target) {
			continue
		}
		if model.InputModalities != nil && !slices.Contains(model.InputModalities, "text") {
			continue
		}
		if in.ServiceTier != "" && in.ServiceTier != "default" && !slices.Contains(model.ServiceTiers, in.ServiceTier) {
			continue
		}
		if !meetsMetadata(model, info, in, Classification{}) {
			continue
		}
		d.Source, d.Reason, d.Fallback, d.Route = "intelligence", string(demand), "", target
		return d
	}
	return d
}
