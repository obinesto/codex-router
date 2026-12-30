package config

import (
	"errors"
	"math"
	"regexp"
	"strings"

	"codex-router/internal/routing"
)

type Assessment struct {
	Instructions    string                    `json:"instructions"`
	Choices         map[routing.Demand]string `json:"choices"`
	Procedure       Procedure                 `json:"procedure"`
	FollowUpPattern string                    `json:"followUpPattern"`
}

type Procedure struct {
	Question         string  `json:"question"`
	TrueDescription  string  `json:"trueDescription"`
	FalseDescription string  `json:"falseDescription"`
	Threshold        float64 `json:"threshold"`
	ExcludePattern   string  `json:"excludePattern"`
}

type Generation struct {
	Temperature         float64 `json:"temperature"`
	ReasoningEffort     string  `json:"reasoningEffort"`
	MaxCompletionTokens int     `json:"maxCompletionTokens"`
}

func (c Intelligence) DecisionSettings() Assessment {
	if c.Assessment != nil {
		return *c.Assessment
	}
	return *Default().Intelligence.Assessment
}

func (c Intelligence) GenerationSettings() Generation {
	if c.Generation != nil {
		return *c.Generation
	}
	return *Default().Intelligence.Generation
}

// Labels defines the ordered choices used by both provider APIs.
func (a Assessment) Labels() []routing.Demand {
	return []routing.Demand{routing.Focused, routing.Routine, routing.Difficult, routing.Consequential, routing.Unclear}
}

func (a Assessment) Validate() error {
	labels := a.Labels()
	if strings.TrimSpace(a.Instructions) == "" || len(a.Instructions) > 8192 || len(a.Choices) != len(labels) {
		return errors.New("assessment requires instructions and all demand descriptions")
	}
	for _, demand := range labels {
		description := a.Choices[demand]
		if !demand.Valid() || strings.TrimSpace(description) == "" || len(description) > 2048 {
			return errors.New("invalid demand description")
		}
	}
	p := a.Procedure
	if a.FollowUpPattern == "" || len(a.FollowUpPattern) > 4096 {
		return errors.New("invalid follow-up pattern")
	}
	if _, err := regexp.Compile(a.FollowUpPattern); err != nil {
		return errors.New("invalid follow-up pattern")
	}
	if p.Question == "" || len(p.Question) > 2048 || p.TrueDescription == "" || len(p.TrueDescription) > 2048 || p.FalseDescription == "" || len(p.FalseDescription) > 2048 || math.IsNaN(p.Threshold) || p.Threshold < 0.5 || p.Threshold > 1 || len(p.ExcludePattern) > 2048 {
		return errors.New("invalid procedure question or agreement threshold")
	}
	if _, err := regexp.Compile(p.ExcludePattern); err != nil {
		return errors.New("invalid procedure exclusion pattern")
	}
	return nil
}

func (g Generation) Validate() error {
	if math.IsNaN(g.Temperature) || g.Temperature < 0 || g.Temperature > 2 || !isToken(g.ReasoningEffort) || g.MaxCompletionTokens < 1 || g.MaxCompletionTokens > 4096 {
		return errors.New("invalid intelligence generation settings")
	}
	return nil
}
