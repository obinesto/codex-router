package winsetup

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"codex-router/internal/config"
)

func TestInstallAndUninstall(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "download", "router.exe")
	installed := filepath.Join(root, "custom install")
	settingsFile := filepath.Join(root, "Code", "User", "settings.json")
	stateFile := filepath.Join(root, "state", "installation.json")
	originalSettings := []byte("{\n  // Keep this\n  \"editor.tabSize\": 3,\n  \"chatgpt.cliExecutable\": \"original.exe\",\n}\n")
	for path, data := range map[string][]byte{self: []byte("test executable"), settingsFile: originalSettings} {
		if err := putFile(path, data); err != nil {
			t.Fatal(err)
		}
	}
	initialPath := userPath{`C:\existing`, 2, true}
	path := initialPath
	s := setup{self, stateFile, io.Discard,
		func() (userPath, error) { return path, nil },
		func(updated userPath) error { path = updated; return nil }}
	detected := clients{codexCLI: filepath.Join(root, "cli", "codex.exe"),
		vscode: true, vscodeCodex: filepath.Join(root, "extension", "codex.exe"), settings: settingsFile}
	if err := s.install("", "", detected, true); err == nil || !strings.Contains(err.Error(), "run the downloaded executable") {
		t.Fatalf("reinstall without an installation: %v", err)
	}
	if err := s.install(installed, "", detected, false); err != nil {
		t.Fatal(err)
	}
	if err := s.install("", filepath.Join(root, "default"), detected, false); err != nil {
		t.Fatalf("repeat package setup: %v", err)
	}
	if err := s.install("", filepath.Join(root, "default"), detected, true); err != nil {
		t.Fatal(err)
	}
	if path.text != initialPath.text+";"+installed {
		t.Fatalf("PATH after repeated install: %s", path.text)
	}
	settings, _, err := readOptional(settingsFile)
	if err != nil {
		t.Fatal(err)
	}
	current, err := inspectSetting(settings)
	if err != nil || !bytes.Equal(current.value, encode(filepath.Join(installed, executableName))) {
		t.Fatalf("VS Code override not installed: %v", err)
	}
	configPath := filepath.Join(installed, configName)
	data, _, err := readOptional(configPath)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := s.loadState()
	if err != nil || state.CodexExecutable != detected.codexCLI || state.VSCodeCodexExecutable != detected.vscodeCodex {
		t.Fatal("wrong client paths")
	}
	var installedConfig config.Config
	err = json.Unmarshal(data, &installedConfig)
	if err != nil || installedConfig.Intelligence.Mode != config.Automatic || bytes.Contains(data, []byte("ApiKey")) {
		t.Fatal("expected non-secret defaults")
	}
	modified := config.Default()
	modified.Intelligence.Mode = "off"
	edited, err := modified.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := putFile(configPath, edited); err != nil {
		t.Fatal(err)
	}
	settings = bytes.Replace(settings, []byte("tabSize\": 3"), []byte("tabSize\": 4"), 1)
	if err := putFile(settingsFile, settings); err != nil {
		t.Fatal(err)
	}
	path.text += `;C:\added`
	if err := s.uninstall(); err != nil {
		t.Fatal(err)
	}
	restored, _, _ := readOptional(settingsFile)
	expected := bytes.Replace(originalSettings, []byte("tabSize\": 3"), []byte("tabSize\": 4"), 1)
	if !bytes.Equal(restored, expected) || path.text != initialPath.text+`;C:\added` {
		t.Fatalf("uninstall did not preserve independent changes: %s, %s", restored, path.text)
	}
	if _, exists, err := readOptional(configPath); exists || err != nil {
		t.Fatal("uninstall left the preferences file")
	}
	if regularFile(filepath.Join(installed, executableName)) || regularFile(stateFile) {
		t.Fatal("uninstall left the executable or installation record")
	}
	// Setup completes pending removal before registering a new installation.
	pending, err := json.Marshal(installState{Directory: installed, Removing: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := putFile(stateFile, pending); err != nil {
		t.Fatal(err)
	}
	if err := putFile(filepath.Join(installed, executableName), []byte("pending removal executable")); err != nil {
		t.Fatal(err)
	}
	if err := s.install(installed, "", detected, false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(installed, executableName)); err != nil || string(data) != "test executable" {
		t.Fatalf("setup did not complete pending executable removal: %v", err)
	}
	if err := s.uninstall(); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := readOptional(configPath); exists || err != nil {
		t.Fatal("uninstall left the preferences file")
	}
}

func TestPartialInstallationAndRollback(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "download.exe")
	if err := os.WriteFile(self, []byte("test executable"), 0600); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(root, "state.json")
	destination := filepath.Join(root, "bin")
	configPath := filepath.Join(destination, configName)
	existingConfig := []byte("unregistered configuration")
	if err := putFile(configPath, existingConfig); err != nil {
		t.Fatal(err)
	}
	path := userPath{kind: 2}
	fail := true
	var output bytes.Buffer
	s := setup{self, stateFile, &output,
		func() (userPath, error) { return path, nil },
		func(value userPath) error {
			if fail {
				return os.ErrPermission
			}
			path = value
			return nil
		}}
	if err := s.install("", destination, clients{vscode: true}, false); err == nil {
		t.Fatal("installation should report a PATH write failure")
	}
	if regularFile(stateFile) || regularFile(filepath.Join(destination, executableName)) {
		t.Fatal("failed installation left managed files")
	}
	if data, err := os.ReadFile(configPath); err != nil || !bytes.Equal(data, existingConfig) {
		t.Fatal("failed installation did not restore the previous file")
	}
	fail = false
	if err := s.install(destination, filepath.Join(root, "default"), clients{vscode: true}, false); err == nil {
		t.Fatal("fresh installation should protect existing settings in a custom directory")
	}
	if err := s.install("", destination, clients{vscode: true}, false); err != nil {
		t.Fatal(err)
	}
	defaults, err := config.Default().JSON()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(configPath); err != nil || !bytes.Equal(data, defaults) {
		t.Fatal("fresh installation did not replace leftover settings with defaults")
	}
	if !strings.Contains(output.String(), "install the official Codex extension") || !path.exists {
		t.Fatal("VS Code-only installation did not report pending extension setup")
	}
	if err := s.uninstall(); err != nil || path.exists {
		t.Fatalf("uninstall did not restore absent PATH: %v", err)
	}
}

func TestReinstallDiscoversUpdatedClients(t *testing.T) {
	root := t.TempDir()
	local, roaming, profile := filepath.Join(root, "local"), filepath.Join(root, "roaming"), filepath.Join(root, "user")
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("APPDATA", roaming)
	t.Setenv("USERPROFILE", profile)
	t.Setenv("PATH", filepath.Join(root, "cli-v1"))
	self := filepath.Join(root, "download.exe")
	defaultDir := filepath.Join(local, "Programs", "Codex Router")
	extensionRoot := filepath.Join(profile, ".vscode", "extensions")
	platform := "windows-x86_64"
	if runtime.GOARCH == "arm64" || strings.EqualFold(os.Getenv("PROCESSOR_ARCHITEW6432"), "ARM64") {
		platform = "windows-aarch64"
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := putFile(path, data); err != nil {
			t.Fatal(err)
		}
	}
	write(self, []byte("router"))
	write(filepath.Join(local, "Programs", "Microsoft VS Code", "Code.exe"), []byte("editor"))
	addClients := func(version, cliDirectory string) clients {
		t.Helper()
		t.Setenv("PATH", filepath.Join(root, cliDirectory))
		cli := filepath.Join(root, cliDirectory, "codex.exe")
		extension := filepath.Join(extensionRoot, "openai.chatgpt-"+version)
		binary := filepath.Join(extension, "bin", platform, "codex.exe")
		write(cli, []byte("cli"))
		write(binary, []byte("extension"))
		write(filepath.Join(extension, "package.json"), []byte(`{"publisher":"openai","name":"chatgpt","version":"`+version+`"}`))
		result := discoverClients(self)
		if result.codexCLI != cli || result.vscodeCodex != binary {
			t.Fatalf("unexpected discovered clients: %+v", result)
		}
		return result
	}
	var path userPath
	s := setup{self, filepath.Join(local, "CodexRouter", "installation.json"), io.Discard,
		func() (userPath, error) { return path, nil },
		func(updated userPath) error { path = updated; return nil }}
	if err := s.install("", defaultDir, addClients("1.9.0", "cli-v1"), false); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(defaultDir, configName)
	modified := config.Default()
	modified.Intelligence.Mode = "off"
	modified.Intelligence.Order = []string{config.Gemini, config.Groq}
	edited, err := modified.JSON()
	if err != nil {
		t.Fatal(err)
	}
	write(configPath, edited)
	vault := filepath.Join(filepath.Dir(s.stateFile), config.CredentialFile)
	keys := config.Keys{Groq: "test-groq", Gemini: "test-gemini"}
	if err := keys.Save(); err != nil {
		t.Fatal(err)
	}
	encrypted, err := os.ReadFile(vault)
	if err != nil {
		t.Fatal(err)
	}
	updated := addClients("1.10.0", "cli-v2")
	write(self, []byte("updated router"))
	binaryPath, err := syscall.UTF16PtrFromString(filepath.Join(defaultDir, executableName))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(binaryPath, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	installErr := s.install("", defaultDir, updated, true)
	if err := syscall.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	if installErr == nil || !strings.Contains(installErr.Error(), "close VS Code") {
		t.Fatalf("reinstall with a locked executable: %v", installErr)
	}
	if data, err := os.ReadFile(configPath); err != nil || !bytes.Equal(data, edited) || path.text != defaultDir {
		t.Fatal("locked upgrade changed the config or PATH")
	}
	if err := s.install("", defaultDir, updated, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, edited) {
		t.Fatal("setup changed saved routing preferences")
	}
	raw, err := os.ReadFile(vault)
	if err != nil || !bytes.Equal(raw, encrypted) {
		t.Fatal("reinstall changed the protected credential file")
	}
	if current, err := config.ReadCredentials(vault); err != nil || current != keys {
		t.Fatal("keys lost during reinstall")
	}
	state, _, err := s.loadState()
	if err != nil || state.CodexExecutable != updated.codexCLI || state.VSCodeCodexExecutable != updated.vscodeCodex || path.text != defaultDir {
		t.Fatal("reinstall failed to refresh paths")
	}
	record, err := os.ReadFile(s.stateFile)
	if err != nil || bytes.Contains(record, []byte("test-groq")) || bytes.Contains(record, []byte("test-gemini")) {
		t.Fatal("credentials in installation state")
	}
	cache := filepath.Join(local, "codex-router", "intelligence")
	write(filepath.Join(cache, "quota.json"), []byte("{}"))
	write(filepath.Join(cache, "quota.lock"), []byte{})
	write(filepath.Join(defaultDir, "unrelated.txt"), []byte("keep"))
	if err := s.uninstall(); err != nil {
		t.Fatal(err)
	}
	if regularFile(vault) || regularFile(configPath) || regularFile(filepath.Join(cache, "quota.json")) || regularFile(filepath.Join(cache, "quota.lock")) || !regularFile(filepath.Join(defaultDir, "unrelated.txt")) {
		t.Fatal("unexpected cleanup")
	}
}

func TestUninstallRunningExecutable(t *testing.T) {
	const stateVariable = "CODEX_ROUTER_TEST_UNINSTALL_STATE"
	if stateFile := os.Getenv(stateVariable); stateFile != "" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		s := setup{self: self, stateFile: stateFile, output: io.Discard}
		if err := s.uninstall(); err != nil {
			t.Fatal(err)
		}
		return
	}

	root := t.TempDir()
	dir := filepath.Join(root, "test installation")
	stateFile := filepath.Join(root, "state.json")
	executable := filepath.Join(dir, executableName)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := putFile(executable, data); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(installState{Directory: dir, CreatedDirectory: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := putFile(stateFile, record); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestUninstallRunningExecutable$")
	child.Env = append(os.Environ(), stateVariable+"="+stateFile)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("uninstaller: %s: %v", output, err)
	}
	if _, err := os.Lstat(executable); !os.IsNotExist(err) {
		t.Fatal("the router command was still available after uninstall")
	}
	// Allow for PowerShell startup, its 30-second process wait and the
	// bounded retries for the setup lock and staged executable.
	deadline := time.Now().Add(45 * time.Second)
	for {
		var remaining []string
		for _, path := range []string{filepath.Join(dir, removalName), dir, stateFile} {
			if _, err := os.Lstat(path); err == nil {
				remaining = append(remaining, filepath.Base(path))
			} else if !os.IsNotExist(err) {
				t.Fatalf("inspect %s after uninstall: %v", filepath.Base(path), err)
			}
		}
		if len(remaining) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("uninstall cleanup timed out after 45s, still present: %s", strings.Join(remaining, ", "))
		}
		time.Sleep(100 * time.Millisecond)
	}
}
