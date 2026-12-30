package routing

import (
	"cmp"
	"slices"
	"strings"
)

type Session struct {
	Current    Route
	Pin        Route
	Previous   *Classification
	Escalation int
}

type Decision struct {
	Route      Route           `json:"route"`
	Source     string          `json:"source"`
	Reason     string          `json:"reason"`
	Objective  Objective       `json:"objective"`
	Fallback   string          `json:"fallback,omitempty"`
	Transition string          `json:"transition,omitempty"`
	Escalation int             `json:"-"`
	Next       *Classification `json:"-"`
}

type Input struct {
	Catalog        Catalog
	Task           *Classification
	Session        Session
	ServiceTier    string
	NativeSelected bool
	Explicit       Route
}

type candidate struct {
	route    Route
	quality  Level
	resource *float64
}

// Select is pure. Catalog.DiscoveredAt supplies the time for metadata validity checks.
func Select(cfg Config, in Input) Decision {
	objective := cfg.Objective
	if objective == "" {
		objective = Balanced
	}
	d := Decision{Objective: objective, Source: "native"}
	for _, control := range []struct {
		route  Route
		source string
	}{{in.Explicit, "directive"}, {in.Session.Pin, "pin"}} {
		if control.route == (Route{}) {
			continue
		}
		d.Source = control.source
		if !control.route.Valid() || !in.Catalog.Supports(control.route) {
			d.Reason = "incompatible-explicit-route"
			return d
		}
		d.Route, d.Reason = control.route, "explicit-user-control"
		return d
	}
	if !cfg.Enabled || in.Task == nil || in.Task.Validate() != nil {
		d.Reason = "classification-unavailable"
		return d
	}
	if in.NativeSelected && !cfg.OverrideNative {
		d.Reason = "native-user-selection"
		return d
	}
	task := *in.Task
	floor := 70
	if cfg.ConfidenceFloor != nil {
		floor = *cfg.ConfidenceFloor
	}
	if in.Catalog.Provider == "" || task.Confidence < floor {
		d.Reason, d.Fallback = "insufficient-confidence-or-provider-context", "native"
		return d
	}
	if task.Transition == "continue" && in.Session.Previous == nil {
		d.Reason, d.Fallback = "missing-continuation-state", "native"
		return d
	}

	required := qualityFloor(cfg.MinimumQuality, task)
	if task.Transition == "continue" {
		prior := *in.Session.Previous
		required = max(required, qualityFloor(cfg.MinimumQuality, prior))
		task.MinimumContext = max(task.MinimumContext, prior.MinimumContext)
		task.Complexity = max(task.Complexity, prior.Complexity)
		task.Ambiguity = max(task.Ambiguity, prior.Ambiguity)
		task.Scope = max(task.Scope, prior.Scope)
		task.Architecture = max(task.Architecture, prior.Architecture)
		task.Security = max(task.Security, prior.Security)
		task.DataIntegrity = max(task.DataIntegrity, prior.DataIntegrity)
		task.Context = max(task.Context, prior.Context)
		task.Capabilities = append(slices.Clone(task.Capabilities), prior.Capabilities...)
		slices.Sort(task.Capabilities)
		task.Capabilities = slices.Compact(task.Capabilities)
		if len(task.Capabilities) > 32 {
			d.Reason, d.Fallback = "continuation-capability-limit", "native"
			return d
		}
		d.Escalation = min(cfg.EscalationLimit, max(in.Session.Escalation, task.VerifiedReasoningFailures))
	}
	if d.Escalation != 0 {
		unadjusted := required
		required = min(High, required+Level(d.Escalation))
		if required > unadjusted {
			d.Transition = "verified-reasoning-failure"
		}
	}
	if task.Transition == "simpler" && in.Session.Previous != nil &&
		(required < qualityFloor(cfg.MinimumQuality, *in.Session.Previous) || in.Session.Escalation > 0) {
		d.Transition = "simpler-task"
	}
	var eligible []candidate
	for _, model := range in.Catalog.Models {
		if !in.Catalog.available(model) {
			continue
		}
		if allowed, restricted := cfg.AllowedModels[model.Provider]; restricted && !slices.Contains(allowed, model.ID) {
			continue
		}
		info, known := cfg.Metadata[model.Provider][model.ID]
		if !known || !meetsMetadata(model, info, in, task) {
			continue
		}
		for _, effort := range model.Efforts {
			data := info.Efforts[effort]
			if data.Quality < required {
				continue
			}
			item := candidate{route: Route{model.ID, effort}, quality: data.Quality}
			if data.Resource != nil {
				item.resource = data.Resource.Relative
			}
			eligible = append(eligible, item)
		}
	}
	if len(eligible) == 0 {
		d.Reason, d.Fallback = "no-compatible-qualified-route", "native"
		return d
	}
	noResourceEstimate := !slices.ContainsFunc(eligible, func(c candidate) bool { return c.resource != nil })
	if cfg.Fallback == "default" && objective != Quality && noResourceEstimate &&
		(task.Transition != "continue" || in.Session.Current == (Route{})) {
		fallback := cfg.Defaults[in.Catalog.Provider]
		if slices.ContainsFunc(eligible, func(c candidate) bool { return c.route == fallback }) {
			d.Route, d.Source, d.Reason, d.Fallback = fallback, "default", "resource-estimates-unavailable", "configured-default"
			d.Next = &task
			return d
		}
	}
	related := task.Transition == "continue" && in.Session.Current.Valid()
	slices.SortFunc(eligible, func(a, b candidate) int {
		if related {
			if r := cmp.Compare(continuity(a.route, in.Session.Current), continuity(b.route, in.Session.Current)); r != 0 {
				return r
			}
			if a.route.Model == in.Session.Current.Model && b.route.Model == in.Session.Current.Model {
				if r := cmp.Compare(a.quality, b.quality); r != 0 {
					return r
				}
			}
		}
		if r := cmp.Compare(qualityPriority(objective, required, b.quality), qualityPriority(objective, required, a.quality)); r != 0 {
			return r
		}
		if r := compareResource(a.resource, b.resource); r != 0 {
			return r
		}
		if r := cmp.Compare(a.route.Model, b.route.Model); r != 0 {
			return r
		}
		return cmp.Compare(a.route.Effort, b.route.Effort)
	})
	d.Route, d.Source, d.Reason = eligible[0].route, "adaptive", "objective-ranking"
	d.Next = &task
	if related && d.Route == in.Session.Current {
		d.Reason = "retain-current-route"
	} else if related && d.Route.Model == in.Session.Current.Model {
		d.Reason = "adjust-effort-within-model"
	}
	return d
}

func meetsMetadata(model Model, info ModelInfo, in Input, task Classification) bool {
	at := in.Catalog.DiscoveredAt
	if info.AsOf != nil && at.Before(*info.AsOf) || info.ValidUntil != nil && !at.Before(*info.ValidUntil) ||
		info.Billing == "restricted" || len(info.ServiceTiers) != 0 && !slices.Contains(info.ServiceTiers, in.ServiceTier) ||
		in.ServiceTier != "" && in.ServiceTier != "default" && len(model.ServiceTiers) != 0 && !slices.Contains(model.ServiceTiers, in.ServiceTier) ||
		info.ContextLimit < task.MinimumContext {
		return false
	}
	for _, capability := range task.Capabilities {
		if modality, isInput := strings.CutPrefix(capability, "input:"); isInput && model.InputModalities != nil {
			if !slices.Contains(model.InputModalities, modality) {
				return false
			}
			continue
		}
		if !slices.Contains(info.Capabilities, capability) {
			return false
		}
	}
	return true
}

func qualityFloor(minimum Level, task Classification) Level {
	required := max(Low, minimum, task.Complexity, task.Architecture, task.Security, task.DataIntegrity)
	if task.Ambiguity == High || task.Scope == High || task.Context == High {
		required = max(required, Moderate)
	}
	return required
}

func continuity(route, current Route) int {
	if route == current {
		return 0
	}
	if route.Model == current.Model {
		return 1
	}
	return 2
}

func qualityPriority(objective Objective, floor, quality Level) Level {
	switch objective {
	case Quality:
		return quality
	case Balanced:
		if floor >= Moderate {
			return quality
		}
	}
	return 0
}

func compareResource(a, b *float64) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	default:
		return cmp.Compare(*a, *b)
	}
}
