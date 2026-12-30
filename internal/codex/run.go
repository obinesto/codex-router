// Package codex selects and launches the native Codex client and App Server.
package codex

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"time"

	"codex-router/internal/appserver"
	"codex-router/internal/config"
	"codex-router/internal/process"
)

func Run(self string, args []string) (int, error) {
	cfg, err := config.Load(self)
	if err != nil {
		return 1, err
	}
	stdio := isStdioServer(args)
	vscode := stdio && slices.Contains(args, "--analytics-default-enabled")
	configured := cfg.CodexExecutable
	if vscode && cfg.VSCodeCodexExecutable != "" {
		configured = cfg.VSCodeCodexExecutable
	}
	original, err := findCodex(self, configured)
	if err != nil {
		return 1, err
	}

	cmd := exec.Command(original, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	options := appserver.Options{Routes: cfg.Routes, Adaptive: cfg.Adaptive, VSCode: vscode, ShutdownGrace: 45 * time.Second}
	options.Intelligence = cfg.Intelligence
	if cfg.Intelligence.Enabled() {
		cmd.Env = cfg.Intelligence.NativeEnv(os.Environ())
	}
	remote := cfg.RoutingEnabled() && canLaunchRemote(args)
	if cfg.Notice != "" && (remote || stdio) {
		fmt.Fprintln(os.Stderr, "codex-router:", cfg.Notice)
	}
	if remote {
		return launchRemote(cmd, options)
	}
	if !cfg.RoutingEnabled() || !stdio {
		return process.PassThrough(cmd)
	}
	return appserver.Relay(cmd, options)
}
