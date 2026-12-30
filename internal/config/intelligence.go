package config

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Groq      = "groq"
	Gemini    = "gemini"
	Automatic = "automatic"
)

// Intelligence configures optional hosted demand assessment.
type Intelligence struct {
	StoredKeys   bool                `json:"-"`
	Mode         string              `json:"mode,omitempty"`
	Order        []string            `json:"order,omitempty"`
	Providers    map[string]Provider `json:"providers,omitempty"`
	DeadlineMS   int                 `json:"deadlineMs,omitempty"`
	ContextBytes int                 `json:"contextBytes,omitempty"`
	Assessment   *Assessment         `json:"assessment,omitempty"`
	Generation   *Generation         `json:"generation,omitempty"`
	Diagnostics  bool                `json:"diagnostics,omitempty"`
}

type Provider struct {
	APIKey            string `json:"-"`
	Enabled           bool   `json:"enabled"`
	Model             string `json:"model,omitempty"`
	KeyEnv            string `json:"keyEnv,omitempty"`
	RequestsPerMinute int    `json:"requestsPerMinute,omitempty"`
	RequestsPerDay    int    `json:"requestsPerDay,omitempty"`
	TokensPerMinute   int    `json:"tokensPerMinute,omitempty"`
	TokensPerDay      int    `json:"tokensPerDay,omitempty"`
	CooldownSeconds   int    `json:"cooldownSeconds,omitempty"`
}

func (c Intelligence) Enabled() bool { return c.Mode == Automatic }

// NativeEnv removes intelligence credentials from the native process environment.
func (c Intelligence) NativeEnv(env []string) []string {
	groqEnv, geminiEnv := c.Provider(Groq).KeyEnv, c.Provider(Gemini).KeyEnv
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, groqEnv) || strings.EqualFold(name, geminiEnv)
	})
}

func (c Intelligence) ProviderOrder() []string {
	if c.Order == nil {
		return Default().Intelligence.Order
	}
	return c.Order
}

func (c Intelligence) Deadline() time.Duration {
	if c.DeadlineMS == 0 {
		return time.Duration(Default().Intelligence.DeadlineMS) * time.Millisecond
	}
	return time.Duration(c.DeadlineMS) * time.Millisecond
}

func (c Intelligence) ContextLimit() int {
	if c.ContextBytes == 0 {
		return Default().Intelligence.ContextBytes
	}
	return c.ContextBytes
}

func (c Intelligence) Provider(name string) Provider {
	p := c.Providers[name]
	if p.KeyEnv != "" && p.Model != "" && p.CooldownSeconds != 0 {
		return p
	}
	base := Default().Intelligence.Providers[name]
	if p.KeyEnv == "" {
		p.KeyEnv = base.KeyEnv
	}
	if p.Model == "" {
		p.Model = base.Model
	}
	if p.CooldownSeconds == 0 {
		p.CooldownSeconds = base.CooldownSeconds
	}
	return p
}

var keyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,95}$`)

func (c Intelligence) Validate() error {
	if c.Mode != "" && c.Mode != "off" && !c.Enabled() {
		return errors.New("expected off or automatic")
	}
	if c.DeadlineMS < 0 || c.DeadlineMS > 8000 || c.ContextBytes < 0 || c.ContextBytes > 4096 {
		return errors.New("invalid deadline or context bound")
	}
	order := c.ProviderOrder()
	if len(order) > 2 || len(order) == 0 || len(order) == 2 && order[0] == order[1] {
		return errors.New("invalid provider order")
	}
	for _, name := range order {
		if name != Groq && name != Gemini {
			return errors.New("unknown provider")
		}
	}
	for name := range c.Providers {
		p := c.Provider(name)
		if name != Groq && name != Gemini || !isToken(p.Model) {
			return errors.New("unsupported provider or model")
		}
		if !keyName.MatchString(p.KeyEnv) || p.RequestsPerMinute < 0 || p.RequestsPerDay < 0 ||
			p.TokensPerMinute < 0 || p.TokensPerDay < 0 || p.CooldownSeconds < 1 || p.CooldownSeconds > 86400 {
			return errors.New("invalid provider settings")
		}
	}
	if err := c.DecisionSettings().Validate(); err != nil {
		return err
	}
	return c.GenerationSettings().Validate()
}
