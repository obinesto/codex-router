package winsetup

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"codex-router/internal/config"
	"golang.org/x/sys/windows"
)

const removalName = "codex-router.removing"

func (s setup) uninstall() error {
	state, installed, err := s.loadState()
	if err != nil {
		return err
	}
	if !installed {
		return errors.New("no Codex Router installation is registered")
	}
	if state.Removing {
		return s.finishUninstall(state)
	}
	executable := filepath.Join(state.Directory, executableName)
	if c := state.Settings; c != nil {
		data, exists, err := readOptional(c.File)
		if err != nil {
			return err
		}
		if exists {
			current, err := inspectSetting(data)
			if err != nil {
				return err
			}
			var currentPath string
			_ = json.Unmarshal(current.value, &currentPath)
			if samePath(currentPath, executable) {
				result := current.replace(data, c.Previous)
				if sha256.Sum256(data) == c.InstalledDigest {
					if c.CreatedFile {
						result = nil
					} else if c.InsertLength > 0 && c.InsertOffset >= 0 && c.InsertOffset <= len(data) && c.InsertLength <= len(data)-c.InsertOffset {
						result = concat(data[:c.InsertOffset], data[c.InsertOffset+c.InsertLength:])
					}
				}
				if _, err := changeFile(c.File, result); err != nil {
					return err
				}
				fmt.Fprintln(s.output, "Restored the prior VS Code Codex setting. Reload its window.")
			}
		}
	}
	if state.PathAdded {
		path, err := s.readPath()
		if err != nil {
			return err
		}
		parts := strings.Split(path.text, ";")
		for i := len(parts) - 1; i >= 0; i-- {
			if samePath(parts[i], state.Directory) {
				path.text = strings.Join(slices.Delete(parts, i, i+1), ";")
				path.exists = path.text != "" || state.PathOriginallyPresent
				if err := s.writePath(path); err != nil {
					return err
				}
				break
			}
		}
	}
	if err := removeIfPresent(filepath.Join(state.Directory, configName)); err != nil {
		return err
	}
	if err := removeIfPresent(filepath.Join(filepath.Dir(s.stateFile), config.CredentialFile)); err != nil {
		return err
	}
	if err := s.removeProviderCache(); err != nil {
		return err
	}
	state.Removing = true
	if err := s.saveRemovalState(state); err != nil {
		return err
	}
	return s.finishUninstall(state)
}

func (s setup) saveRemovalState(state installState) error {
	record, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return putFile(s.stateFile, record)
}

func (s setup) removeProviderCache() error {
	local := filepath.Dir(filepath.Dir(s.stateFile))
	if !samePath(s.stateFile, filepath.Join(local, "CodexRouter", "installation.json")) {
		return nil
	}
	dir := filepath.Join(local, "codex-router", "intelligence")
	for _, name := range []string{"quota.json", "quota.lock"} {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("invalid router cache file")
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	_ = os.Remove(dir)
	_ = os.Remove(filepath.Dir(dir))
	return nil
}

func (s setup) finishUninstall(state installState) error {
	executable := filepath.Join(state.Directory, executableName)
	installedFile, err := os.Lstat(executable)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if installedFile != nil && !installedFile.Mode().IsRegular() {
		return fmt.Errorf("expected an installed executable file at %s", executable)
	}
	runningFile, err := os.Stat(s.self)
	if err != nil {
		return err
	}
	if installedFile == nil || !os.SameFile(installedFile, runningFile) {
		if err := s.removeInstallationFiles(state); err != nil {
			return err
		}
	} else {
		// Remove the command name while Windows holds the running image open.
		staged := filepath.Join(state.Directory, removalName)
		from, err := windows.UTF16PtrFromString(executable)
		if err != nil {
			return err
		}
		to, err := windows.UTF16PtrFromString(staged)
		if err != nil {
			return err
		}
		// MoveFile refuses to replace a pre-existing destination.
		if err := windows.MoveFile(from, to); err != nil {
			return fmt.Errorf("cannot remove the router command: %w", err)
		}
		state.StagedRemoval = true
		if err := s.saveRemovalState(state); err != nil {
			return errors.Join(err, windows.MoveFile(to, from))
		}
		if err := finishAfterExit(staged, s.stateFile, state); err != nil {
			return err
		}
	}
	fmt.Fprintln(s.output, "Codex Router removed. Reload VS Code to use native Codex.")
	return nil
}

func (s setup) removeInstallationFiles(state installState) error {
	executable := filepath.Join(state.Directory, executableName)
	if state.StagedRemoval {
		executable = filepath.Join(state.Directory, removalName)
	}
	info, err := os.Lstat(executable)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("expected an installed executable file at %s", executable)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := removeIfPresent(executable); err != nil {
		return fmt.Errorf("close VS Code and routed terminal sessions, then run the downloaded executable again: %w", err)
	}
	if err := removeIfPresent(s.stateFile); err != nil {
		return err
	}
	if state.CreatedDirectory {
		_ = os.Remove(state.Directory)
	}
	return nil
}
