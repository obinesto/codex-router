package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Drain terminal output independently of keyboard input and console shutdown.
type screen struct {
	mu     sync.Mutex
	output bytes.Buffer
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.output.Write(p)
}

func (s *screen) waitFor(t *testing.T, text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		found := bytes.Contains(s.output.Bytes(), []byte(text))
		s.mu.Unlock()
		if found {
			return
		}
	}
	t.Fatalf("terminal did not display %q", text)
}

func startMenu(t *testing.T, router string, console windows.Handle) windows.Handle {
	t.Helper()
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		t.Fatal(err)
	}
	defer attributes.Delete()
	// Pass the opaque handle directly. The typed Update method expects a Go pointer.
	update := windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")
	ok, _, err := update.Call(uintptr(unsafe.Pointer(attributes.List())), 0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, uintptr(console), unsafe.Sizeof(console), 0, 0)
	if ok == 0 {
		t.Fatal(err)
	}
	startup := windows.StartupInfoEx{
		StartupInfo:             windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{}))},
		ProcThreadAttributeList: attributes.List(),
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{router, "--config"}))
	if err != nil {
		t.Fatal(err)
	}
	var process windows.ProcessInformation
	if err := windows.CreateProcess(nil, command, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT,
		nil, nil, &startup.StartupInfo, &process); err != nil {
		t.Fatal(err)
	}
	windows.CloseHandle(process.Thread)
	return process.Process
}

func TestConfigCommandInPseudoConsole(t *testing.T) {
	router := buildRouter(t)
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("CODEX_ROUTER_CONFIG", "")
	t.Setenv("NO_COLOR", "1")
	state := filepath.Join(local, "CodexRouter")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(map[string]string{"Directory": filepath.Dir(router)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "installation.json"), record, 0600); err != nil {
		t.Fatal(err)
	}

	input, keyboard, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer keyboard.Close()
	display, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer display.Close()
	defer output.Close()
	var console windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: 24, Y: 5}, windows.Handle(input.Fd()), windows.Handle(output.Fd()), 0, &console); err != nil {
		t.Fatal(err)
	}
	defer windows.ClosePseudoConsole(console)
	input.Close()
	output.Close()
	var view screen
	go io.Copy(&view, display)

	process := startMenu(t, router, console)
	defer windows.CloseHandle(process)
	defer func() {
		if state, _ := windows.WaitForSingleObject(process, 0); state == uint32(windows.WAIT_TIMEOUT) {
			windows.TerminateProcess(process, 1)
			windows.WaitForSingleObject(process, 5000)
		}
	}()
	view.waitFor(t, "Resize to 36x10")
	if err := windows.ResizePseudoConsole(console, windows.Coord{X: 80, Y: 24}); err != nil {
		t.Fatal(err)
	}
	view.waitFor(t, "Groq API key")
	if _, err := keyboard.WriteString("?"); err != nil {
		t.Fatal(err)
	}
	view.waitFor(t, "Up / Down")
	if _, err := keyboard.WriteString("qq"); err != nil {
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(process, 10000); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("menu did not exit: %v, %v", state, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process, &code); err != nil || code != 0 {
		t.Fatalf("menu exit: %d, %v", code, err)
	}
}
