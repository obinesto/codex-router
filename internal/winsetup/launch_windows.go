package winsetup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ShouldInstall distinguishes a downloaded copy from the registered executable.
func ShouldInstall(self string) (bool, error) {
	local := os.Getenv("LOCALAPPDATA")
	s := setup{stateFile: filepath.Join(local, "CodexRouter", "installation.json")}
	state, installed, err := s.loadState()
	if err != nil {
		return false, err
	}
	return !installed || !samePath(self, filepath.Join(state.Directory, executableName)), nil
}

// Install displays the setup result before closing a console opened by Explorer.
func Install(self string, output, diagnostics io.Writer) int {
	code := 0
	if err := Run(self, nil, output); err != nil {
		fmt.Fprintln(diagnostics, "codex-router:", err)
		code = 1
	}
	var processes [2]uint32
	count, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList").Call(
		uintptr(unsafe.Pointer(&processes[0])), uintptr(len(processes)))
	if count == 1 && processes[0] == uint32(os.Getpid()) {
		input, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
		if err == nil {
			defer input.Close()
			fmt.Fprintln(output, "Press Enter to close.")
			var chars [2]uint16
			var read uint32
			_ = windows.ReadConsole(windows.Handle(input.Fd()), &chars[0], uint32(len(chars)), &read, nil)
		}
	}
	return code
}
