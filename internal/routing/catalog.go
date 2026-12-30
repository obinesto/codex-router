package routing

import (
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

type Source string

const (
	Unknown    Source = "unknown"
	Discovered Source = "discovered"
	Configured Source = "configured"
	Estimated  Source = "estimated"
)

// Supplementary metadata never grants availability or adds advertised efforts.
type ModelInfo struct {
	Source       Source                `json:"source"`
	AsOf         *time.Time            `json:"asOf,omitempty"`
	ValidUntil   *time.Time            `json:"validUntil,omitempty"`
	Capabilities []string              `json:"capabilities,omitempty"`
	ContextLimit int                   `json:"contextLimit,omitempty"`
	ServiceTiers []string              `json:"serviceTiers,omitempty"`
	Billing      string                `json:"billingConstraint,omitempty"`
	Efforts      map[string]EffortInfo `json:"efforts,omitempty"`
}

type EffortInfo struct {
	Quality  Level     `json:"quality"`
	Resource *Resource `json:"resource,omitempty"`
}

type Resource struct {
	Source   Source   `json:"source"`
	Relative *float64 `json:"relative,omitempty"`
	Pricing  *Pricing `json:"pricing,omitempty"`
}

type Pricing struct {
	Currency    string   `json:"currency"`
	Input       *float64 `json:"inputPerMillion,omitempty"`
	CachedInput *float64 `json:"cachedInputPerMillion,omitempty"`
	Output      *float64 `json:"outputPerMillion,omitempty"`
}

type Model struct {
	ID              string
	Provider        string
	Available       bool
	Entitlement     string // Native advertisement alone leaves entitlement unknown.
	Efforts         []string
	InputModalities []string
	ServiceTiers    []string
	Source          Source
}

type Catalog struct {
	Provider     string
	DiscoveredAt time.Time
	Models       []Model
}

func (c Catalog) available(m Model) bool {
	return m.Provider == c.Provider && m.Available && m.Entitlement != "denied"
}

func (c Catalog) supports(m Model, route Route) bool {
	return c.available(m) && m.ID == route.Model && slices.Contains(m.Efforts, route.Effort)
}

func (c Catalog) Supports(route Route) bool {
	return slices.ContainsFunc(c.Models, func(m Model) bool {
		return c.supports(m, route)
	})
}

func validateMetadata(metadata map[string]map[string]ModelInfo) error {
	for provider, models := range metadata {
		for model, info := range models {
			if !Token(provider) || !Token(model) || info.Source != Configured && info.Source != Estimated ||
				info.ContextLimit < 0 || info.AsOf != nil && info.ValidUntil != nil && info.ValidUntil.Before(*info.AsOf) ||
				info.Billing != "" && info.Billing != "allowed" && info.Billing != "restricted" ||
				slices.ContainsFunc(info.Capabilities, func(s string) bool { return !Token(s) }) ||
				slices.ContainsFunc(info.ServiceTiers, func(s string) bool { return !Token(s) }) {
				return errors.New("invalid supplementary model metadata")
			}
			for effort, value := range info.Efforts {
				if !Token(effort) || !value.Quality.valid() || !validResource(value.Resource) {
					return errors.New("invalid supplementary effort metadata")
				}
			}
		}
	}
	return nil
}

func validResource(r *Resource) bool {
	if r == nil {
		return true
	}
	nonnegative := func(v *float64) bool { return v == nil || !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 }
	if r.Source != Configured && r.Source != Estimated || !nonnegative(r.Relative) {
		return false
	}
	p := r.Pricing
	return p == nil || Token(p.Currency) && nonnegative(p.Input) && nonnegative(p.CachedInput) && nonnegative(p.Output)
}

type Route struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

func (r Route) Valid() bool { return Token(r.Model) && Token(r.Effort) }

func Token(s string) bool {
	return s != "" && len(s) <= 256 && strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r >= 127 }) == -1
}
