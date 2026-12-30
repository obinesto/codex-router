package main

import (
	"fmt"
	"os"

	"codex-router/internal/codex"
	"codex-router/internal/config"
	"codex-router/internal/intelligence"
	"codex-router/internal/tui"
	"codex-router/internal/winsetup"
)

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "codex-router:", err)
	}
	os.Exit(code)
}

func run(args []string) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 1, err
	}
	if len(args) == 0 && os.Getenv("CODEX_ROUTER_CONFIG") == "" {
		install, err := winsetup.ShouldInstall(self)
		if err != nil {
			return 1, err
		}
		if install {
			return winsetup.Install(self, os.Stdout, os.Stderr), nil
		}
	}
	if len(args) > 0 {
		switch args[0] {
		case "--help", "-h":
			if len(args) != 1 {
				return 1, fmt.Errorf("Use codex-router --help.")
			}
			fmt.Print(help)
			return 0, nil
		case "--install":
			return 1, fmt.Errorf("Run the downloaded executable without arguments for setup.")
		case "--reinstall", "--uninstall":
			if len(args) != 1 {
				return 1, fmt.Errorf("Use codex-router %s without arguments.", args[0])
			}
			return 0, winsetup.Run(self, args, os.Stdout)
		case "--config":
			// A value belongs to native Codex's --config option.
			if len(args) == 1 {
				return 0, tui.Run(self)
			}
		case "--status":
			if len(args) > 2 || len(args) == 2 && args[1] != "--json" {
				return 1, fmt.Errorf("Use codex-router --status [--json].")
			}
			cfg, err := config.Load(self)
			if err != nil {
				return 1, err
			}
			manager := intelligence.New(cfg.Intelligence)
			if len(args) == 2 {
				return 0, manager.Status(os.Stdout)
			}
			tui.ShowStatus(os.Stdout, manager.Snapshot())
			return 0, nil
		}
	}
	return codex.Run(self, args)
}

const help = `Codex Router

  codex-router                  Start the native Codex terminal
  codex-router resume <id>      Resume a conversation
  codex-router --config         Manage keys, routing mode and provider priority
  codex-router --status         Show provider availability and fallback
  codex-router --status --json  Print status as JSON
  codex-router --reinstall      Refresh paths and preserve routing settings
  codex-router --uninstall      Remove the router and its saved keys
  codex-router --help           Show this menu

Run the downloaded executable for setup. Other Codex arguments pass through.
`
