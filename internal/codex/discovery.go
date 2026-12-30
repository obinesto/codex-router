package codex

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func findCodex(self, configured string) (string, error) {
	selfInfo, err := os.Stat(self)
	if err != nil {
		return "", err
	}
	if configured != "" {
		if !filepath.IsAbs(configured) || (runtime.GOOS == "windows" &&
			!strings.EqualFold(filepath.Ext(configured), ".exe")) {
			return "", errors.New("codexExecutable must be an absolute path to the native Codex executable")
		}
		info, err := os.Stat(configured)
		if err != nil {
			return "", fmt.Errorf("find original Codex: %w", err)
		}
		if os.SameFile(selfInfo, info) {
			return "", errors.New("codexExecutable resolves to the router itself")
		}
		if !isExecutable(info) {
			return "", errors.New("codexExecutable is not an executable file")
		}
		return configured, nil
	}

	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && isExecutable(info) && !os.SameFile(selfInfo, info) {
			return path, nil
		}
	}
	return "", errors.New("original Codex executable unavailable; reinstall Codex Router to refresh client paths")
}

func isExecutable(info os.FileInfo) bool {
	return info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0)
}
