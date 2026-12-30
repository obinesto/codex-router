// Package routing evaluates structured tasks against provider-scoped model metadata.
package routing

import (
	"errors"
	"slices"
)

type Level int

const (
	Low Level = iota + 1
	Moderate
	High
)

func (l Level) valid() bool { return l >= Low && l <= High }

type Category string

const (
	Mechanical    Category = "mechanical-edit"
	Implement     Category = "routine-implementation"
	Investigate   Category = "repository-investigation"
	Debug         Category = "complex-debugging"
	Refactor      Category = "cross-module-refactoring"
	Design        Category = "architecture-design"
	Verify        Category = "verification-review"
	Document      Category = "technical-documentation"
	AudienceWrite Category = "audience-sensitive-writing"
)

type Classification struct {
	Category                  Category `json:"category"`
	Complexity                Level    `json:"complexity"`
	Ambiguity                 Level    `json:"ambiguity"`
	Scope                     Level    `json:"scope"`
	Architecture              Level    `json:"architectureImpact"`
	Security                  Level    `json:"securityRisk"`
	DataIntegrity             Level    `json:"dataIntegrityRisk"`
	Context                   Level    `json:"contextDependency"`
	Transition                string   `json:"transition"`
	Capabilities              []string `json:"requiredCapabilities,omitempty"`
	MinimumContext            int      `json:"minimumContext,omitempty"`
	VerifiedReasoningFailures int      `json:"verifiedReasoningFailures,omitempty"`
	Confidence                int      `json:"confidence"`
}

func (c Classification) Validate() error {
	switch c.Category {
	case Mechanical, Implement, Investigate, Debug, Refactor, Design, Verify, Document, AudienceWrite:
	default:
		return errors.New("unknown task category")
	}
	for _, l := range []Level{c.Complexity, c.Ambiguity, c.Scope, c.Architecture, c.Security, c.DataIntegrity, c.Context} {
		if !l.valid() {
			return errors.New("classification dimensions must be integers from 1 to 3")
		}
	}
	if c.Transition != "new" && c.Transition != "continue" && c.Transition != "simpler" {
		return errors.New("classification transition must be new, continue, or simpler")
	}
	if c.Confidence < 1 || c.Confidence > 100 || c.MinimumContext < 0 || c.VerifiedReasoningFailures < 0 || c.VerifiedReasoningFailures > 100 {
		return errors.New("classification confidence, context, or failure count is out of range")
	}
	if len(c.Capabilities) > 32 || slices.ContainsFunc(c.Capabilities, func(s string) bool { return !Token(s) }) {
		return errors.New("invalid required capabilities")
	}
	return nil
}
