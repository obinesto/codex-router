package winsetup

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type clients struct {
	codexCLI    string
	vscode      bool
	vscodeCodex string
	settings    string
}

func discoverClients(self string) clients {
	local, roaming := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")
	home, _ := os.UserHomeDir()
	result := clients{}
	codeRoots := []string{filepath.Join(local, "Programs", "Microsoft VS Code")}
	for _, name := range []string{"ProgramW6432", "ProgramFiles", "ProgramFiles(x86)"} {
		if root := os.Getenv(name); root != "" {
			codeRoots = append(codeRoots, filepath.Join(root, "Microsoft VS Code"))
		}
	}
	if path, err := exec.LookPath("code"); err == nil && filepath.IsAbs(path) {
		codeRoots = append(codeRoots, filepath.Dir(path), filepath.Dir(filepath.Dir(path)))
	}
	for _, root := range codeRoots {
		if regularFile(filepath.Join(root, "Code.exe")) {
			result.vscode = true
			if roaming != "" {
				result.settings = filepath.Join(roaming, "Code", "User", "settings.json")
			}
			break
		}
	}

	var npmRoots []string
	if roaming != "" {
		npmRoots = append(npmRoots, filepath.Join(roaming, "npm"))
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) && regularFile(filepath.Join(dir, "codex.cmd")) {
			npmRoots = append(npmRoots, dir)
		}
	}
	arch, triple, folder := "x64", "x86_64-pc-windows-msvc", "windows-x86_64"
	if runtime.GOARCH == "arm64" || strings.EqualFold(os.Getenv("PROCESSOR_ARCHITEW6432"), "ARM64") {
		arch, triple, folder = "arm64", "aarch64-pc-windows-msvc", "windows-aarch64"
	}
	for _, root := range npmRoots {
		packageRoot := filepath.Join(root, "node_modules", "@openai", "codex")
		for _, vendor := range []string{
			filepath.Join(packageRoot, "node_modules", "@openai", "codex-win32-"+arch, "vendor"),
			filepath.Join(packageRoot, "vendor"),
		} {
			if candidate := filepath.Join(vendor, triple, "bin", "codex.exe"); nativeCodex(candidate, self) {
				result.codexCLI = candidate
				break
			}
		}
		if result.codexCLI != "" {
			break
		}
	}
	if result.codexCLI == "" {
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if strings.Contains(strings.ToLower(dir), "openai.chatgpt-") {
				continue
			}
			if candidate := filepath.Join(dir, "codex.exe"); nativeCodex(candidate, self) {
				result.codexCLI = candidate
				break
			}
		}
	}
	if result.vscode && home != "" {
		result.vscodeCodex = bundledCodex(filepath.Join(home, ".vscode", "extensions"), folder, self)
	}
	return result
}

func bundledCodex(root, folder, self string) string {
	entries, _ := os.ReadDir(root)
	var obsolete map[string]bool
	if data, err := os.ReadFile(filepath.Join(root, ".obsolete")); err == nil {
		_ = json.Unmarshal(data, &obsolete)
	}
	var newest, binary string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "openai.chatgpt-") || obsolete[entry.Name()] {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		data, err := os.ReadFile(filepath.Join(dir, "package.json"))
		var pkg struct{ Publisher, Name, Version string }
		if err != nil || json.Unmarshal(data, &pkg) != nil || pkg.Publisher != "openai" || pkg.Name != "chatgpt" {
			continue
		}
		candidate := filepath.Join(dir, "bin", folder, "codex.exe")
		if nativeCodex(candidate, self) && (binary == "" || laterVersion(pkg.Version, newest)) {
			newest, binary = pkg.Version, candidate
		}
	}
	return binary
}

func laterVersion(a, b string) bool {
	first, second := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(first) && i < len(second); i++ {
		left, _ := strconv.Atoi(first[i])
		right, _ := strconv.Atoi(second[i])
		if left != right {
			return left > right
		}
	}
	return len(first) > len(second)
}

func nativeCodex(path, self string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	own, ownErr := os.Stat(self)
	return err == nil && info.Mode().IsRegular() && (ownErr != nil || !os.SameFile(info, own))
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
