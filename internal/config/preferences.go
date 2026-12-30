package config

import "codex-router/internal/atomicfile"

// Preferences are the settings managed by the terminal menu.
type Preferences struct {
	Mode  string
	Order []string
}

func (c Config) Preferences() Preferences {
	return Preferences{Mode: c.Intelligence.Mode, Order: c.Intelligence.ProviderOrder()}
}

// Save updates menu settings while retaining the rest of the routing configuration.
func (p Preferences) Save(path string) error {
	c, err := readConfig(path, true)
	if err != nil {
		return err
	}
	c.Intelligence.Mode = p.Mode
	c.Intelligence.Order = p.Order
	data, err := c.JSON()
	if err != nil {
		return err
	}
	return atomicfile.Write(path, data, nil)
}
