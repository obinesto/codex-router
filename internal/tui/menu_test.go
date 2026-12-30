package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"codex-router/internal/config"
)

func TestMenu(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows DPAPI")
	}
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("CODEX_ROUTER_CONFIG", "")
	state := filepath.Join(root, "CodexRouter")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	record := []byte(`{"Directory":` + strconv.Quote(root) + `}`)
	if err := os.WriteFile(filepath.Join(state, "installation.json"), record, 0600); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(root, "codex-router.exe")
	screen := func(input ...string) string {
		t.Helper()
		var out bytes.Buffer
		m, err := loadMenu(self)
		if err != nil {
			t.Fatal(err)
		}
		defer m.clearInput()
		for i, chunk := range input {
			for _, key := range chunk {
				if m.handle(key) != (i == len(input)-1) {
					t.Fatal("menu navigation failed")
				}
				if m.saving != nil {
					m.finishSave(<-m.saving)
				}
			}
			out.WriteString(m.render(80, 24, false))
		}
		if strings.Contains(out.String(), "private-") {
			t.Fatal("credential appeared in output")
		}
		return out.String()
	}
	next := "\t"
	first := screen("\r", "private-groqX", "\b", "\r", next, "\r", "private-gemini", "\r", "\x1b")
	if !strings.Contains(first, "******") || !strings.Contains(first, "Groq > Gemini") {
		t.Fatal("missing masks or routing status")
	}
	screen("\r", "private-unsaved", "\x1b", "d", "\x1b", next, "d", "Y", next, "\r", next, "\r", "\x1b")
	cfg, err := config.Load(self)
	if err != nil || cfg.Intelligence.Mode != "off" || cfg.Intelligence.Order[0] != config.Gemini ||
		cfg.Intelligence.Provider(config.Groq).APIKey != "private-groq" || cfg.Intelligence.Provider(config.Gemini).APIKey != "" {
		t.Fatal("wrong saved settings")
	}
	for _, file := range []string{config.CredentialPath(), filepath.Join(root, config.FileName)} {
		data, err := os.ReadFile(file)
		if err != nil || bytes.Contains(data, []byte("private-")) {
			t.Fatal("exposed key")
		}
	}
	screen("\r", "private-replacement", "\r", "\x1b")
	keys, err := config.ReadCredentials(config.CredentialPath())
	if err != nil || keys.Groq != "private-replacement" {
		t.Fatal("rotation not saved")
	}
	screen("d", "y", "q")
	if _, err := os.Stat(config.CredentialPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("empty credential store remains")
	}
	screen(next, next, "\r", "\x1b")
	if cfg, err := config.Load(self); err != nil || cfg.Intelligence.Mode != config.Automatic {
		t.Fatal("routing mode did not return to automatic")
	}
}

func TestResponsiveViews(t *testing.T) {
	m := menu{settings: config.Default().Preferences(), keys: config.Keys{Groq: "private-test", Gemini: "private-test"}}
	m.details = []string{"Long provider status with \x1b[2J and non-ASCII characters 日本語", strings.Repeat("a", 160)}
	for _, size := range [][2]int{{36, 10}, {37, 14}, {42, 16}, {60, 18}, {80, 24}, {120, 32}} {
		for _, v := range []view{home, edit, remove, status, help} {
			m.view = v
			m.length = len(m.secret)
			m.message = "Saved. Restart Codex sessions."
			frame := m.render(size[0], size[1], false)
			lines := strings.Split(frame, "\r\n")
			if v == edit && !strings.Contains(strings.Join(strings.Fields(frame), " "), disclosure) {
				t.Fatalf("incomplete data-sharing notice at %v", size)
			}
			if len(lines) > size[1] || strings.Contains(frame, "private-") || strings.Contains(frame, "\x1b") {
				t.Fatalf("unsafe or oversized frame at %v", size)
			}
			for _, line := range lines {
				if len(line) >= size[0] {
					t.Errorf("overflow at %v: %q", size, line)
				}
			}
		}
	}
	m.view = home
	m.selected = priority
	if !strings.Contains(m.render(24, 5, false), "Resize") || !strings.Contains(m.render(60, 16, false), "> Preferred") {
		t.Fatal("lost selection on resize")
	}
}

func TestCredentialFocus(t *testing.T) {
	m := menu{settings: config.Default().Preferences()}
	m.handle('\r')
	for _, key := range "qD?jk" {
		if m.handle(key) {
			t.Fatal("shortcut escaped editor")
		}
	}
	if m.length != 5 || m.view != edit {
		t.Fatal("wrong editor state")
	}
	m.handle(3)
	if m.view != home || m.length != 0 || m.secret != [config.MaxKeyLength]byte{} {
		t.Fatal("cancel did not clear input")
	}
	m.handle('\r')
	for range config.MaxKeyLength + 4 {
		m.handle('a')
	}
	if m.length != 0 || m.view != edit {
		t.Fatal("oversized key escaped editor")
	}
	m.handle('\r')
	if m.saving != nil {
		t.Fatal("saved a partial credential")
	}
	m.handle('\b')
	m.handle('a')
	if m.length != 1 {
		t.Fatal("editor did not recover after invalid input")
	}
}

func TestFailedSaveKeepsEditor(t *testing.T) {
	m := menu{settings: config.Default().Preferences(), keys: config.Keys{Groq: "existing"}}
	m.handle('\r')
	m.handle('x')
	t.Setenv("LOCALAPPDATA", t.TempDir())
	m.handle('\r')
	m.finishSave(<-m.saving)
	if m.view != edit || m.length != 1 || m.keys.Groq != "existing" || !strings.Contains(m.message, "failed") {
		t.Fatal("save failure lost input or changed the saved key")
	}
	m.handle(27)
}
