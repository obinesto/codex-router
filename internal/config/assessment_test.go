package config

import (
	"testing"

	"codex-router/internal/routing"
)

func TestAssessmentValidation(t *testing.T) {
	for _, change := range []func(*Config){
		func(c *Config) { c.Intelligence.Assessment.Instructions = "" },
		func(c *Config) { delete(c.Intelligence.Assessment.Choices, routing.Focused) },
		func(c *Config) { c.Intelligence.Assessment.Procedure.ExcludePattern = "[" },
		func(c *Config) { c.Intelligence.Assessment.Procedure.Threshold = 2 },
		func(c *Config) { c.Intelligence.Generation.MaxCompletionTokens = 0 },
	} {
		c := Default()
		change(&c)
		if _, err := c.JSON(); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
