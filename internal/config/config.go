// Package config loads and validates the router's user configuration.
package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"codex-router/internal/routing"
)

//go:embed defaults.json
var defaults []byte

const FileName = "codex-router.json"

type ClientPaths struct {
	CodexExecutable       string `json:"codexExecutable,omitempty"`
	VSCodeCodexExecutable string `json:"vscodeCodexExecutable,omitempty"`
}

// decodeObject rejects unknown fields and trailing JSON in configuration and credentials.
func decodeObject(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || decoder.Decode(target) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("invalid router configuration JSON")
	}
	return nil
}

func installedPaths(self string) (ClientPaths, bool, error) {
	var record struct {
		Directory string
		Removing  bool
		ClientPaths
	}
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		return ClientPaths{}, false, nil
	}
	data, err := os.ReadFile(filepath.Join(local, "CodexRouter", "installation.json"))
	if errors.Is(err, os.ErrNotExist) {
		return ClientPaths{}, false, nil
	}
	if err != nil || json.Unmarshal(data, &record) != nil {
		return ClientPaths{}, false, errors.New("cannot read router installation record")
	}
	if !strings.EqualFold(filepath.Clean(record.Directory), filepath.Dir(self)) {
		return ClientPaths{}, false, nil
	}
	if record.Removing {
		return ClientPaths{}, false, errors.New("router uninstall is pending")
	}
	return record.ClientPaths, true, nil
}

type Config struct {
	ClientPaths
	Installed    bool
	Notice       string
	Routes       map[string]routing.Route
	Adaptive     routing.Config
	Intelligence Intelligence
}

// fileConfig defines the editable JSON layout.
type fileConfig struct {
	ClientPaths
	Routes routeSettings `json:"routes"`
}

type routeSettings struct {
	Manual       map[string]routing.Route `json:"manual,omitempty"`
	Auto         routing.Config           `json:"auto"`
	Intelligence Intelligence             `json:"intelligence"`
}

func (c *Config) UnmarshalJSON(data []byte) error {
	var file fileConfig
	if err := decodeObject(data, &file); err != nil {
		return err
	}
	*c = Config{
		ClientPaths:  file.ClientPaths,
		Routes:       file.Routes.Manual,
		Adaptive:     file.Routes.Auto,
		Intelligence: file.Routes.Intelligence,
	}
	return nil
}

func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(fileConfig{ClientPaths: c.ClientPaths,
		Routes: routeSettings{Manual: c.Routes, Auto: c.Adaptive, Intelligence: c.Intelligence}})
}

func (c Config) RoutingEnabled() bool {
	return len(c.Routes) != 0 || c.Adaptive.Enabled || c.Intelligence.Enabled()
}

func readConfig(path string, allowDefaults bool) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && allowDefaults {
		return Default(), nil
	}
	if err != nil {
		return cfg, errors.New("cannot read router configuration")
	}
	// Config.UnmarshalJSON owns the strict decoding of the nested file format.
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, errors.New("invalid router configuration JSON")
	}
	return cfg, nil
}

func Load(self string) (Config, error) {
	path := os.Getenv("CODEX_ROUTER_CONFIG")
	explicit := path != ""
	if !explicit {
		path = filepath.Join(filepath.Dir(self), FileName)
	} else if !filepath.IsAbs(path) {
		return Config{}, errors.New("CODEX_ROUTER_CONFIG must be an absolute path")
	}
	cfg, err := readConfig(path, !explicit)
	if err != nil {
		return cfg, err
	}
	if !explicit {
		paths, installed, err := installedPaths(self)
		if err != nil {
			return cfg, err
		}
		cfg.ClientPaths, cfg.Installed = paths, installed
		var keys Keys
		if installed {
			keys, err = ReadCredentials(CredentialPath())
			if err != nil {
				return cfg, err
			}
		}
		cfg.Intelligence.StoredKeys = true
		if cfg.Intelligence.Enabled() {
			cfg.Notice = keys.Notice()
		}
		if cfg.Intelligence.Providers == nil {
			cfg.Intelligence.Providers = make(map[string]Provider)
		}
		for name, key := range map[string]string{Groq: keys.Groq, Gemini: keys.Gemini} {
			p := cfg.Intelligence.Provider(name)
			p.APIKey = key
			cfg.Intelligence.Providers[name] = p
		}
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (cfg Config) Validate() error {
	if err := cfg.Intelligence.Validate(); err != nil {
		return fmt.Errorf("invalid intelligence configuration: %w", err)
	}
	if err := cfg.Adaptive.Validate(); err != nil {
		return fmt.Errorf("invalid adaptive routing configuration: %w", err)
	}
	for directive, route := range cfg.Routes {
		if len(directive) < 2 || directive[0] != '#' ||
			strings.IndexFunc(directive[1:], func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
			}) >= 0 || !route.Valid() {
			return errors.New("routes require a #lowercase directive, model slug and effort")
		}
	}
	return nil
}

func isToken(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		return r <= ' ' || r >= 127
	}) < 0
}

// Default returns a new copy of the configuration embedded at build time.
func Default() Config {
	var cfg Config
	if err := json.Unmarshal(defaults, &cfg); err != nil {
		panic("invalid embedded router configuration")
	}
	return cfg
}

func (c Config) JSON() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	return append(data, '\n'), err
}
