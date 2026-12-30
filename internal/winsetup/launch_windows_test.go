package winsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableLocation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	installed := filepath.Join(root, "Programs", "Codex Router", executableName)
	download := filepath.Join(root, "download", executableName)
	if setup, err := ShouldInstall(download); err != nil || !setup {
		t.Fatal("downloaded copy should install")
	}
	state := filepath.Join(root, "CodexRouter", "installation.json")
	record, err := json.Marshal(installState{Directory: filepath.Dir(installed)})
	if err != nil {
		t.Fatal(err)
	}
	if err := putFile(state, record); err != nil {
		t.Fatal(err)
	}
	if setup, err := ShouldInstall(installed); err != nil || setup {
		t.Fatal("installed copy should launch Codex")
	}
	if setup, err := ShouldInstall(download); err != nil || !setup {
		t.Fatal("downloaded copy should update")
	}
	if err := os.WriteFile(state, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ShouldInstall(download); err == nil {
		t.Fatal("invalid registration accepted")
	}
}
