package winsetup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"codex-router/internal/config"
)

func (s setup) install(requested, fallback string, detected clients, requireInstalled bool) error {
	state, installed, err := s.loadState()
	if err != nil {
		return err
	}
	if state.Removing {
		if requireInstalled {
			return errors.New("uninstall is pending; run the downloaded executable to finish cleanup and install again")
		}
		if err := s.removeInstallationFiles(state); err != nil {
			return fmt.Errorf("finish pending uninstall: %w", err)
		}
		installed = false
	}
	if requireInstalled && !installed {
		return errors.New("no Codex Router installation is registered; run the downloaded executable to set it up")
	}
	if installed {
		if requested != "" && !samePath(requested, state.Directory) {
			return errors.New("uninstall Codex Router before changing its installation directory")
		}
		requested = state.Directory
	}
	if requested == "" {
		requested = fallback
	}
	if !filepath.IsAbs(requested) || strings.ContainsAny(requested, ";%\"\r\n") {
		return errors.New("installation directory must be an absolute path suitable for Windows PATH")
	}
	dir := filepath.Clean(requested)
	if !installed {
		state = installState{Directory: dir}
	}
	executable, configFile := filepath.Join(dir, executableName), filepath.Join(dir, configName)
	// Fresh setup owns only the configuration file in the default directory.
	for _, path := range []string{dir, executable, configFile} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if path == dir {
				state.CreatedDirectory = true
			}
			continue
		}
		if err != nil {
			return err
		}
		attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
		if attrs&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("installation cannot use a linked path at %s", path)
		}
		if path == dir && info.IsDir() {
			continue
		}
		if !info.Mode().IsRegular() || (!installed && (path != configFile || !samePath(dir, fallback))) {
			return fmt.Errorf("installation would overwrite an existing file at %s", path)
		}
	}
	configData, err := config.InstallationJSON(configFile, installed)
	if err != nil {
		return err
	}
	state.CodexExecutable = detected.codexCLI
	if state.CodexExecutable == "" {
		state.CodexExecutable = detected.vscodeCodex
	}
	state.VSCodeCodexExecutable = detected.vscodeCodex

	pathBefore, err := s.readPath()
	if err != nil {
		return err
	}
	pathAfter := pathBefore
	if !slices.ContainsFunc(strings.Split(pathBefore.text, ";"), func(entry string) bool { return samePath(entry, dir) }) {
		if !state.PathAdded {
			state.PathOriginallyPresent = pathBefore.exists
		}
		state.PathAdded = true
		if pathAfter.text != "" {
			pathAfter.text += ";"
		}
		pathAfter.text += dir
		pathAfter.exists = true
	}

	var settingsBefore, settingsAfter []byte
	var settingsExist bool
	if detected.vscodeCodex != "" && detected.settings != "" {
		settingsBefore, settingsExist, err = readOptional(detected.settings)
		if err != nil {
			return err
		}
		base := settingsBefore
		if !settingsExist {
			base = []byte("{}\n")
		}
		current, err := inspectSetting(base)
		if err != nil {
			return err
		}
		target := encode(executable)
		var currentPath string
		_ = json.Unmarshal(current.value, &currentPath)
		if !samePath(currentPath, executable) {
			settingsAfter = current.replace(base, target)
			change := settingsChange{File: detected.settings, Previous: current.value, CreatedFile: !settingsExist,
				InstalledDigest: sha256.Sum256(settingsAfter)}
			if current.value == nil {
				change.InsertOffset, change.InsertLength = current.insert, len(settingsAfter)-len(base)
			}
			state.Settings = &change
		}
	}

	binary, err := os.ReadFile(s.self)
	if err != nil {
		return err
	}
	existing, _, err := readOptional(executable)
	if err != nil {
		return err
	}

	record, err := json.Marshal(state)
	if err != nil {
		return err
	}
	// Write the ownership record first so uninstall can recover from interruption.
	var changes []undo
	apply := func(path string, data []byte) error {
		revert, err := changeFile(path, data)
		if err == nil {
			changes = append(changes, revert)
		}
		return err
	}
	restore := func(cause error) error {
		var rollbackErr error
		// Keep the state record if undoing other changes fails.
		for i := len(changes) - 1; i > 0; i-- {
			rollbackErr = errors.Join(rollbackErr, changes[i]())
		}
		if rollbackErr == nil && len(changes) != 0 {
			rollbackErr = changes[0]()
		}
		return errors.Join(cause, rollbackErr)
	}
	if err := apply(s.stateFile, record); err != nil {
		return err
	}
	if !bytes.Equal(existing, binary) {
		if err := apply(executable, binary); err != nil {
			return restore(fmt.Errorf("could not install executable; close VS Code and routed terminal sessions before updating: %w", err))
		}
	}
	if err := apply(configFile, configData); err != nil {
		return restore(err)
	}
	if settingsAfter != nil {
		current, exists, err := readOptional(detected.settings)
		if err != nil || exists != settingsExist || !bytes.Equal(current, settingsBefore) {
			return restore(errors.New("VS Code settings changed during installation; retry setup"))
		}
		if err := apply(detected.settings, settingsAfter); err != nil {
			return restore(err)
		}
	}
	if pathAfter != pathBefore {
		current, err := s.readPath()
		if err != nil || current != pathBefore {
			return restore(errors.New("Windows user PATH changed during installation; retry setup"))
		}
		if err := s.writePath(pathAfter); err != nil {
			return restore(err)
		}
	}
	fmt.Fprintf(s.output, "Installed Codex Router in %s\n", dir)
	if detected.codexCLI != "" {
		fmt.Fprintf(s.output, "Codex CLI: linked to %s. Run codex-router to start a routed terminal session.\n", detected.codexCLI)
	} else {
		fmt.Fprintln(s.output, "Codex CLI: a standalone installation was not found.")
	}
	switch {
	case detected.vscodeCodex != "" && detected.settings != "":
		fmt.Fprintln(s.output, "VS Code: Codex extension configured. Reload its window.")
	case detected.vscode:
		fmt.Fprintln(s.output, "VS Code: install the official Codex extension, then run codex-router --reinstall.")
	default:
		fmt.Fprintln(s.output, "VS Code: installation was not found.")
	}
	fmt.Fprintln(s.output, "Setup complete. Open a new terminal and run codex-router --config to add provider keys.")
	return nil
}
