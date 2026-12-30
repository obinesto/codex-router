// Package tui provides the router's configuration screen and status display.
// Native Codex owns its interactive session and App Server protocol.
package tui

import (
	"errors"
	"path/filepath"
	"strings"

	"codex-router/internal/config"
	"codex-router/internal/intelligence"
)

type view int

const (
	home view = iota
	edit
	remove
	status
	help
)

const (
	groq = iota
	gemini
	mode
	priority
	providers
	done
)

const (
	up rune = -1 - iota
	down
	first
	last
	pageUp
	pageDown
)

type menu struct {
	self      string
	settings  config.Preferences
	keys      config.Keys
	selected  int
	view      view
	message   string
	secret    [config.MaxKeyLength]byte
	length    int
	invalid   bool
	details   []string
	reading   chan []string
	saving    chan error
	commit    func()
	scroll    int
	page      int
	lineCount int
}

func loadMenu(self string) (*menu, error) {
	cfg, err := config.Load(self)
	if err != nil {
		return nil, err
	}
	if !cfg.Installed {
		return nil, errors.New("Run the downloaded executable to install Codex Router first.")
	}
	c := cfg.Intelligence
	return &menu{self: self, settings: cfg.Preferences(),
		keys: config.Keys{Groq: c.Provider(config.Groq).APIKey, Gemini: c.Provider(config.Gemini).APIKey}}, nil
}

func (m *menu) clearInput() {
	clear(m.secret[:m.length])
	m.length = 0
	m.invalid = false
}

func (m *menu) provider() string {
	if m.selected == groq {
		return "Groq"
	}
	return "Gemini"
}

func (m *menu) hasKey() bool {
	return m.selected == groq && m.keys.Groq != "" || m.selected == gemini && m.keys.Gemini != ""
}

// The active view owns input so menu shortcuts stay local to the menu.
func (m *menu) handle(key rune) bool {
	if m.saving != nil {
		// A write already in progress must finish before the app exits.
		if key == 3 || key == 27 || (m.view == home && (key == 'q' || key == 'Q')) {
			m.finishSave(<-m.saving)
			return true
		}
		return false
	}
	if key == 3 || key == 27 {
		if m.view == home {
			return true
		}
		m.clearInput()
		m.message = ""
		if m.view == edit || m.view == remove {
			m.message = "Cancelled."
		}
		m.view = home
		return false
	}
	switch m.view {
	case edit:
		m.editKey(key)
	case remove:
		if key == 'y' || key == 'Y' {
			m.saveKey("")
		} else {
			m.message = "Cancelled."
			m.view = home
		}
	case status, help:
		switch key {
		case up, 'k':
			m.scroll--
		case down, 'j':
			m.scroll++
		case first:
			m.scroll = 0
		case last:
			m.scroll = m.lineCount
		case pageUp:
			m.scroll -= m.page
		case pageDown:
			m.scroll += m.page
		case '\r', 'q', 'Q', '?':
			m.view = home
		case 'r', 'R':
			if m.view == status {
				m.refreshStatus()
			}
		}
	case home:
		m.message = ""
		switch key {
		case 'q', 'Q':
			return true
		case up, 'k':
			m.selected = (m.selected + done) % (done + 1)
		case down, 'j', '\t':
			m.selected = (m.selected + 1) % (done + 1)
		case first:
			m.selected = groq
		case last:
			m.selected = done
		case '?':
			m.view = help
			m.scroll = 0
		case 'd', 'D':
			if m.selected <= gemini && m.hasKey() {
				m.view = remove
			} else if m.selected <= gemini {
				m.message = "No saved key to remove."
			}
		case '\r':
			switch m.selected {
			case groq, gemini:
				m.view = edit
			case mode, priority:
				m.changePreference()
			case providers:
				m.view = status
				m.refreshStatus()
			case done:
				return true
			}
		}
	}
	return false
}

func (m *menu) editKey(key rune) {
	switch {
	case m.invalid:
		// Reject the entire entry, including the tail of a long paste.
		if key == '\b' || key == 127 {
			m.clearInput()
			m.message = ""
		}
	case key == '\r':
		if m.length == 0 {
			m.message = "Enter a key or press Esc."
			return
		}
		m.saveKey(string(m.secret[:m.length]))
	case key == '\b' || key == 127:
		if m.length > 0 {
			m.length--
			m.secret[m.length] = 0
		}
		m.message = ""
	case key < 0: // Navigation keys cannot modify the credential.
	case key < 33 || key > 126 || m.length == len(m.secret):
		m.clearInput()
		m.invalid = true
		m.message = "Invalid key. Backspace to retry."
	default:
		m.secret[m.length] = byte(key)
		m.length++
	}
}

func (m *menu) refreshStatus() {
	m.scroll = 0
	m.details = []string{"Reading local status..."}
	if m.reading != nil {
		return
	}
	m.reading = make(chan []string, 1)
	go func(self string, result chan []string) {
		cfg, err := config.Load(self)
		if err != nil {
			result <- []string{"Cannot read status. Press R to retry."}
			return
		}
		var out strings.Builder
		writeStatusBody(&out, intelligence.New(cfg.Intelligence).Snapshot())
		result <- strings.Split(strings.TrimSpace(out.String()), "\n")
	}(m.self, m.reading)
}

func (m *menu) changePreference() {
	next := config.Preferences{Mode: m.settings.Mode, Order: append([]string(nil), m.settings.Order...)}
	if m.selected == mode {
		switch next.Mode {
		case config.Automatic:
			next.Mode = "off"
		case "off":
			next.Mode = config.Automatic
		}
	} else {
		next.Order[0], next.Order[1] = next.Order[1], next.Order[0]
	}
	path := filepath.Join(filepath.Dir(m.self), config.FileName)
	m.save(func() error { return next.Save(path) }, func() { m.settings = next })
}

func (m *menu) saveKey(key string) {
	next := m.keys
	if m.selected == groq {
		next.Groq = key
	} else {
		next.Gemini = key
	}
	m.save(next.Save, func() { m.keys = next })
}

// Only the event loop changes the menu. The worker owns a snapshot of the
// pending values, and a second write cannot start until the first finishes.
func (m *menu) save(write func() error, commit func()) {
	m.commit = commit
	m.saving = make(chan error, 1)
	go func(result chan error) {
		result <- write()
	}(m.saving)
}

func (m *menu) finishSave(err error) {
	m.saving = nil
	commit := m.commit
	m.commit = nil
	if err != nil {
		m.message = "Save failed. Check access."
		if m.view == remove {
			m.view = home
		}
		return
	}
	commit()
	m.clearInput()
	m.view = home
	m.message = "Saved. Restart Codex sessions."
}
