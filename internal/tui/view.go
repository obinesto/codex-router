package tui

import (
	"fmt"
	"io"
	"strings"

	"codex-router/internal/config"
	"codex-router/internal/intelligence"
)

const minColumns, minRows = 36, 10
const disclosure = "Hosted checks send task text and recent context. Charges may apply."

var helpLines = []string{
	"Up / Down   Select a row",
	"Home / End  First or last row",
	"Enter       Open or change",
	"D then Y    Remove a saved key",
	"Esc         Back or exit",
	"Ctrl+C      Cancel or exit",
	"",
	"Automatic applies eligible routes.",
	"Off disables hosted requests.",
	"",
	"Changes save immediately. Restart Codex sessions to apply them.",
}

// All layout text uses printable ASCII. Sanitize cached status before
// measuring it so control sequences and wide glyphs cannot move the cursor.
func wrap(lines []string, width int) []string {
	var result []string
	for _, line := range lines {
		line = strings.Map(func(r rune) rune {
			if r < 32 || r > 126 {
				return '?'
			}
			return r
		}, line)
		for len(line) > width {
			cut := strings.LastIndexByte(line[:width+1], ' ')
			if cut <= 0 {
				cut = width
			}
			result = append(result, line[:cut])
			line = strings.TrimSpace(line[cut:])
		}
		result = append(result, line)
	}
	return result
}

func (m *menu) routing() string {
	if m.settings.Mode == "off" {
		return "Native Codex  /  Hosted routing off"
	}
	var names []string
	for _, provider := range m.settings.Order {
		if provider == config.Groq && m.keys.Groq != "" || provider == config.Gemini && m.keys.Gemini != "" {
			names = append(names, displayName(provider))
		}
	}
	if len(names) == 0 {
		return "Native Codex  /  Add a provider key"
	}
	return strings.Join(names, " > ") + " > Native fallback"
}

func (m *menu) options() []string {
	return []string{
		"Groq API key      " + saved(m.keys.Groq),
		"Gemini API key    " + saved(m.keys.Gemini),
		"Routing mode      " + m.settings.Mode,
		"Preferred         " + displayName(m.settings.Order[0]),
		"Provider status",
		"Done",
	}
}

func (m *menu) hint() string {
	switch m.selected {
	case groq, gemini:
		if m.hasKey() {
			return "Enter Replace   D Remove"
		}
		return "Enter Add key"
	case mode:
		return "Enter Cycle mode"
	case priority:
		return "Enter Swap providers"
	case providers:
		return "Enter View local status"
	default:
		return "Enter Exit"
	}
}

func (m *menu) lines(width, rows int) []string {
	if m.saving != nil {
		return []string{"Codex Router  /  Configuration", "", "Saving changes..."}
	}
	switch m.view {
	case edit:
		mask := strings.Repeat("*", min(m.length, width-5))
		if m.length > len(mask) {
			mask += "..."
		}
		lines := []string{"Codex Router  /  " + m.provider() + " API key", ""}
		lines = append(lines, wrap([]string{"Paste or type the new key. Values are encrypted.", disclosure}, width)...)
		footer := "Enter Save   Esc Cancel   Backspace"
		if m.invalid {
			footer = "Backspace Retry   Esc Cancel"
		}
		return append(lines, "", "> "+mask, m.message, footer)
	case remove:
		return []string{"Codex Router  /  Remove key", "",
			"Remove the saved " + m.provider() + " key?",
			"Y Remove   Esc Cancel"}
	case status, help:
		heading := "Codex Router  /  Provider status"
		content := m.details
		footer := "Up/Down Scroll  R Refresh  Esc Back"
		if m.view == help {
			heading = "Codex Router  /  Help"
			footer = "Up/Down Scroll   Esc Back"
			content = helpLines
		}
		lines := wrap(content, width)
		m.lineCount = len(lines)
		m.page = rows - 4
		m.scroll = min(max(0, m.scroll), max(0, len(lines)-m.page))
		end := min(len(lines), m.scroll+m.page)
		result := append([]string{heading, ""}, lines[m.scroll:end]...)
		if end < len(lines) {
			result = append(result, "More below")
		} else {
			result = append(result, "")
		}
		return append(result, footer)
	}
	lines := []string{"Codex Router  /  Configuration"}
	if rows >= 14 {
		lines = append(lines, "", m.routing(), "")
	} else if rows >= 11 {
		lines = append(lines, m.routing())
	}
	for i, option := range m.options() {
		prefix := "  "
		if i == m.selected {
			prefix = "> "
		}
		lines = append(lines, prefix+option)
	}
	if rows >= 14 {
		lines = append(lines, "")
	}
	if m.message != "" {
		lines = append(lines, m.message)
	} else {
		lines = append(lines, m.hint())
	}
	lines = append(lines, "Up/Down Select   ? Help   Esc Exit")
	notice := wrap([]string{disclosure}, width)
	if len(lines)+1+len(notice) <= rows {
		lines = append(lines, "")
		lines = append(lines, notice...)
	}
	return lines
}

func (m *menu) render(columns, rows int, color bool) string {
	if columns < minColumns || rows < minRows {
		if columns < 2 || rows < 1 {
			return ""
		}
		const notice = "Resize to 36x10. Esc exits."
		return notice[:min(columns-1, len(notice))]
	}
	margin := 0
	if columns >= 42 {
		margin = 2
	}
	width := min(78, columns-1-margin)
	lines := m.lines(width, rows)
	var out strings.Builder
	for i, line := range lines {
		if i > 0 {
			out.WriteString("\r\n")
		}
		out.WriteString(strings.Repeat(" ", margin))
		if color && i == 0 {
			out.WriteString("\x1b[1;36m")
			out.WriteString(line)
			out.WriteString("\x1b[0m")
		} else if color && strings.HasPrefix(line, "> ") && m.view == home {
			fmt.Fprintf(&out, "\x1b[7m%-*s\x1b[0m", min(width, 32), line)
		} else {
			out.WriteString(line)
		}
	}
	return out.String()
}

func displayName(name string) string {
	if name == config.Groq {
		return "Groq"
	}
	return "Gemini"
}

func saved(key string) string {
	if key == "" {
		return "Missing"
	}
	return "Saved"
}

func ShowStatus(out io.Writer, s intelligence.Snapshot) {
	fmt.Fprintln(out, "  Codex Router   /   Status")
	fmt.Fprintln(out)
	writeStatusBody(out, s)
}

func writeStatusBody(out io.Writer, s intelligence.Snapshot) {
	fmt.Fprintln(out, "  Routing mode    "+s.Mode)
	if s.Notice != "" {
		fmt.Fprintln(out, "  "+s.Notice)
	}
	for _, p := range s.Providers {
		fmt.Fprintf(out, "\n  %-15s %s\n", displayName(p.Name), p.Availability)
		if p.Action != "" {
			fmt.Fprintln(out, "  "+p.Action)
		}
		if p.CooldownUntil != nil {
			fmt.Fprintln(out, "  Retry after "+p.CooldownUntil.Local().Format("02 Jan 2006 15:04:05 MST"))
		}
	}
	if s.Active != "" {
		fmt.Fprintln(out, "\n  Last provider    "+displayName(s.Active))
	}
	if s.Failover != "" {
		fmt.Fprintln(out, "  Last decision    "+s.Failover)
	}
	if s.Fallback && s.Updated != nil {
		fmt.Fprintln(out, "  Native settings retained.")
	}
}
