package codex

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableResolution(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := findCodex(self, self); err == nil {
		t.Fatal("allowed recursive executable resolution")
	}
	missing := filepath.Join(t.TempDir(), "missing.exe")
	if _, err := findCodex(self, missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected missing-file error: %v", err)
	}
}
