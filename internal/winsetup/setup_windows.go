package winsetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"codex-router/internal/config"
)

const (
	executableName = "codex-router.exe"
	configName     = config.FileName
)

type installState struct {
	Directory             string
	CreatedDirectory      bool
	Removing              bool
	StagedRemoval         bool
	PathAdded             bool
	PathOriginallyPresent bool
	config.ClientPaths
	Settings *settingsChange
}

type settingsChange struct {
	File                       string
	Previous                   []byte
	CreatedFile                bool
	InstalledDigest            [32]byte
	InsertOffset, InsertLength int
}

type setup struct {
	self, stateFile string
	output          io.Writer
	readPath        func() (userPath, error)
	writePath       func(userPath) error
}

// Run handles setup commands before the router loads its normal configuration.
func Run(self string, args []string, output io.Writer) error {
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		return errors.New("Windows LOCALAPPDATA is unavailable")
	}
	dir := filepath.Join(local, "CodexRouter")
	stateFile := filepath.Join(dir, "installation.json")
	manager := setup{self, stateFile, output, readUserPath, writeUserPath}
	var action string
	if len(args) > 0 {
		action = args[0]
	}
	if len(args) > 1 || action != "" && action != "--reinstall" && action != "--uninstall" {
		return errors.New("Invalid setup command.")
	}
	var detected clients
	if action != "--uninstall" {
		detected = discoverClients(self)
		if detected.codexCLI == "" && !detected.vscode {
			return errors.New("install Codex CLI or Visual Studio Code before setting up Codex Router")
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lockName, _ := syscall.UTF16PtrFromString(filepath.Join(dir, "setup.lock"))
	lock, err := syscall.CreateFile(lockName, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return fmt.Errorf("could not lock router setup: %w", err)
	}
	defer func() {
		syscall.CloseHandle(lock)
		if _, err := os.Stat(stateFile); errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(filepath.Join(dir, "setup.lock"))
			_ = os.Remove(dir)
		}
	}()

	if action == "--uninstall" {
		return manager.uninstall()
	}
	return manager.install("", filepath.Join(local, "Programs", "Codex Router"), detected, action == "--reinstall")
}

func (s setup) loadState() (installState, bool, error) {
	var state installState
	data, err := os.ReadFile(s.stateFile)
	if errors.Is(err, os.ErrNotExist) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
	}
	if json.Unmarshal(data, &state) != nil || !filepath.IsAbs(state.Directory) {
		return state, false, errors.New("router installation record is invalid")
	}
	return state, true, nil
}
