package tui

import (
	"errors"
	"io"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	enterScreen = "\x1b[?1049h\x1b[?25l"
	leaveScreen = "\x1b[0m\x1b[?25h\x1b[?1049l"
)

// INPUT_RECORD has a two-byte event type, padding and a 16-byte union.
// Only KEY_EVENT_RECORD fields are used. Resize events wake the loop.
type inputRecord struct {
	kind                           uint16
	_                              uint16
	pressed                        uint32
	repeat, virtualKey, scan, char uint16
	modifiers                      uint32
}

var readInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

func (r inputRecord) key() rune {
	switch r.virtualKey {
	case windows.VK_UP:
		return up
	case windows.VK_DOWN:
		return down
	case windows.VK_HOME:
		return first
	case windows.VK_END:
		return last
	case windows.VK_PRIOR:
		return pageUp
	case windows.VK_NEXT:
		return pageDown
	case windows.VK_RETURN:
		return '\r'
	case windows.VK_ESCAPE:
		return 27
	case windows.VK_BACK:
		return '\b'
	case windows.VK_TAB:
		if r.modifiers&windows.SHIFT_PRESSED != 0 {
			return up
		}
		return '\t'
	}
	return rune(r.char)
}

func Run(self string) (err error) {
	m, err := loadMenu(self)
	if err != nil {
		return err
	}
	defer m.clearInput()
	defer func() {
		if m.saving != nil {
			m.finishSave(<-m.saving)
		}
	}()
	// CONIN$ and CONOUT$ also work when a pseudoconsole redirects stdio.
	unavailable := errors.New("Open an interactive Windows terminal to configure Codex Router.")
	reader, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return unavailable
	}
	defer reader.Close()
	writer, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return unavailable
	}
	defer writer.Close()
	in, out := windows.Handle(reader.Fd()), windows.Handle(writer.Fd())
	var input, output uint32
	if windows.GetConsoleMode(in, &input) != nil || windows.GetConsoleMode(out, &output) != nil {
		return unavailable
	}
	raw := input &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_QUICK_EDIT_MODE | windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_MOUSE_INPUT)
	if err := windows.SetConsoleMode(in, raw|windows.ENABLE_EXTENDED_FLAGS|windows.ENABLE_WINDOW_INPUT); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.SetConsoleMode(in, input)) }()
	if err := windows.SetConsoleMode(out, output|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.SetConsoleMode(out, output)) }()
	defer func() { _, e := io.WriteString(writer, leaveScreen); err = errors.Join(err, e) }()
	if _, err := io.WriteString(writer, enterScreen); err != nil {
		return err
	}
	_, noColor := os.LookupEnv("NO_COLOR")
	return m.serve(in, out, writer, !noColor)
}

func (m *menu) serve(in, out windows.Handle, writer io.Writer, color bool) error {
	var records [64]inputRecord
	defer clear(records[:])
	var previous string
	var previousWidth, previousHeight int
	for {
		select {
		case err := <-m.saving:
			m.finishSave(err)
		case details := <-m.reading:
			m.reading = nil
			if m.view == status {
				m.details = details
			}
		default:
		}
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(out, &info); err != nil {
			return err
		}
		width := int(info.Window.Right) - int(info.Window.Left) + 1
		height := int(info.Window.Bottom) - int(info.Window.Top) + 1
		frame := m.render(width, height, color)
		if frame != previous || width != previousWidth || height != previousHeight {
			// Erase the tail of each line, including a shortened mask.
			display := strings.ReplaceAll(frame, "\r\n", "\x1b[K\r\n")
			if _, err := io.WriteString(writer, "\x1b[H"+display+"\x1b[J"); err != nil {
				return err
			}
			previous = frame
			previousWidth, previousHeight = width, height
		}
		// A bounded wait also handles hosts that omit resize events and lets
		// the local status read finish without blocking keyboard input.
		ready, err := windows.WaitForSingleObject(in, 100)
		if err != nil {
			return err
		}
		if ready != windows.WAIT_OBJECT_0 {
			continue
		}
		var count uint32
		ok, _, err := readInput.Call(uintptr(in), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&count)))
		if ok == 0 {
			return err
		}
		if count == 0 {
			return io.EOF
		}
		for _, event := range records[:count] {
			if event.kind != windows.KEY_EVENT || event.pressed == 0 {
				continue
			}
			key := event.key()
			if key == 0 {
				continue
			}
			if width < minColumns || height < minRows {
				if key == 27 || key == 3 || key == 'q' && m.view == home {
					return nil
				}
				continue
			}
			repeats := int(event.repeat)
			if key == '\r' || key == 27 || key == 3 {
				repeats = 1
			}
			for range repeats {
				if m.handle(key) {
					return nil
				}
			}
		}
		clear(records[:count])
	}
}
