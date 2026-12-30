package winsetup

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"unicode/utf16"
)

func finishAfterExit(executable, stateFile string, state installState) error {
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if !filepath.IsAbs(powershell) {
		return errors.New("Windows PowerShell is unavailable for executable removal")
	}
	// Use a fixed script and pass paths as data, including paths containing
	// spaces or characters meaningful to a command interpreter.
	script := `
$ErrorActionPreference = 'Stop'
Wait-Process -Id ([int]$env:CODEX_ROUTER_REMOVE_PID) -Timeout 30 -ErrorAction SilentlyContinue
$lockPath = [IO.Path]::Combine([IO.Path]::GetDirectoryName($env:CODEX_ROUTER_REMOVE_STATE), 'setup.lock')
for ($attempt = 0; $attempt -lt 10; $attempt++) {
    try {
        $lock = [IO.File]::Open($lockPath, 'OpenOrCreate', 'Write', 'None')
        break
    } catch [IO.IOException] {
        if ($attempt -eq 9) { throw }
        Start-Sleep -Milliseconds 250
    }
}
try {
    if (-not [IO.File]::Exists($env:CODEX_ROUTER_REMOVE_STATE)) { return }
    $state = ConvertFrom-Json -InputObject ([IO.File]::ReadAllText($env:CODEX_ROUTER_REMOVE_STATE))
    if (-not $state.Removing -or -not $state.StagedRemoval -or [IO.Path]::Combine($state.Directory, 'codex-router.removing') -ne $env:CODEX_ROUTER_REMOVE_EXE) {
        return
    }
    for ($attempt = 0; $attempt -lt 10; $attempt++) {
        try {
            [IO.File]::Delete($env:CODEX_ROUTER_REMOVE_EXE)
            break
        } catch [IO.IOException] {
            if ($attempt -eq 9) { throw }
            Start-Sleep -Milliseconds 250
        }
    }
    [IO.File]::Delete($env:CODEX_ROUTER_REMOVE_STATE)
    if ($env:CODEX_ROUTER_REMOVE_DIR) {
        try { [IO.Directory]::Delete($env:CODEX_ROUTER_REMOVE_DIR) } catch [IO.IOException] {}
    }
} finally {
    $lock.Dispose()
    if (-not [IO.File]::Exists($env:CODEX_ROUTER_REMOVE_STATE)) {
        [IO.File]::Delete($lockPath)
        try { [IO.Directory]::Delete([IO.Path]::GetDirectoryName($lockPath)) } catch [IO.IOException] {}
    }
}
`
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		encoded = append(encoded, byte(unit), byte(unit>>8))
	}
	command := exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	removeDir := ""
	if state.CreatedDirectory {
		removeDir = state.Directory
	}
	command.Env = append(os.Environ(), "CODEX_ROUTER_REMOVE_PID="+strconv.Itoa(os.Getpid()),
		"CODEX_ROUTER_REMOVE_EXE="+executable, "CODEX_ROUTER_REMOVE_STATE="+stateFile,
		"CODEX_ROUTER_REMOVE_DIR="+removeDir)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
