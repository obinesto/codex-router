package routing

import (
	"errors"
	"slices"
)

type Objective string

const (
	Economy  Objective = "economy"
	Balanced Objective = "balanced"
	Quality  Objective = "quality"
)

type Config struct {
	Enabled         bool                                `json:"enabled"`
	Objective       Objective                           `json:"objective,omitempty"`
	AllowedModels   map[string][]string                 `json:"allowedModels,omitempty"`
	MinimumQuality  Level                               `json:"minimumQuality,omitempty"`
	ConfidenceFloor *int                                `json:"confidenceFloor,omitempty"`
	EscalationLimit int                                 `json:"escalationLimit,omitempty"`
	OverrideNative  bool                                `json:"overrideNative,omitempty"`
	Diagnostics     bool                                `json:"diagnostics,omitempty"`
	Fallback        string                              `json:"fallback,omitempty"`
	Defaults        map[string]Route                    `json:"defaults,omitempty"`
	Classifications map[string]Classification           `json:"classifications,omitempty"`
	Metadata        map[string]map[string]ModelInfo     `json:"metadata,omitempty"`
	DemandProfiles  map[string]map[Demand]DemandProfile `json:"demandProfiles,omitempty"`
}

type DemandProfile struct {
	Route
	MinimumQuality Level `json:"minimumQuality"`
}

func (c Config) Validate() error {
	if c.Objective != "" && c.Objective != Economy && c.Objective != Balanced && c.Objective != Quality {
		return errors.New("unknown routing objective")
	}
	if c.MinimumQuality < 0 || c.MinimumQuality > High || c.EscalationLimit < 0 || c.EscalationLimit > 2 ||
		c.ConfidenceFloor != nil && (*c.ConfidenceFloor < 0 || *c.ConfidenceFloor > 100) {
		return errors.New("routing quality, confidence, or escalation limit is out of range")
	}
	if c.Fallback != "" && c.Fallback != "native" && c.Fallback != "default" {
		return errors.New("fallback must be native or default")
	}
	for name, classification := range c.Classifications {
		if !Token(name) {
			return errors.New("invalid classification name")
		}
		if err := classification.Validate(); err != nil {
			return err
		}
	}
	for provider, models := range c.AllowedModels {
		if !Token(provider) || slices.ContainsFunc(models, func(s string) bool { return !Token(s) }) {
			return errors.New("invalid allowed provider or model")
		}
	}
	for provider, route := range c.Defaults {
		if !Token(provider) || !route.Valid() {
			return errors.New("invalid default provider or route")
		}
	}
	for provider, profiles := range c.DemandProfiles {
		if !Token(provider) {
			return errors.New("invalid demand profile provider")
		}
		for demand, profile := range profiles {
			if !demand.Valid() || demand == Unclear || !profile.Route.Valid() || !profile.MinimumQuality.valid() {
				return errors.New("invalid demand execution profile")
			}
		}
	}
	return validateMetadata(c.Metadata)
}
