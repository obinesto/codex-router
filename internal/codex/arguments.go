package codex

import (
	"regexp"
	"slices"
	"strings"
)

// Recognize just launch shapes verified to use the App Server JSONL transport.
// Unknown options are passed to Codex untouched, including its own validation.
func isStdioServer(args []string) bool {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "app-server":
			return stdioOptions(args)
		case arg == "--strict-config", strings.HasPrefix(arg, "--config="),
			strings.HasPrefix(arg, "--enable="), strings.HasPrefix(arg, "--disable="),
			strings.HasPrefix(arg, "-c") && len(arg) > 2 && arg[2] != '-':
		case arg == "-c", arg == "--config", arg == "--enable", arg == "--disable":
			if len(args) == 0 {
				return false
			}
			args = args[1:]
		default:
			return false
		}
	}
	return false
}

func stdioOptions(args []string) bool {
	listener := false
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "--listen":
			if len(args) == 0 || args[0] != "stdio://" || listener {
				return false
			}
			args = args[1:]
			listener = true
		case "--listen=stdio://", "--stdio":
			if listener {
				return false
			}
			listener = true
		case "--analytics-default-enabled", "--strict-config":
		case "-c", "--config", "--enable", "--disable", "--code-mode-host", "--cloud-skills-snapshot", "--startup-client-info":
			if len(args) == 0 {
				return false
			}
			args = args[1:]
		default:
			return false
		}
	}
	return true
}

var threadUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// Keep unsupported launch modes and unfamiliar flags on the native path.
func interactiveArgs(args []string) bool {
	return interactivePositionals(args, false)
}

func interactivePositionals(args []string, resume bool) bool {
	var positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		key, _, inline := strings.Cut(arg, "=")
		switch key {
		case "-m", "--model", "-C", "--cd", "-a", "--ask-for-approval", "-s", "--sandbox":
			if !inline {
				i++
				if i == len(args) || strings.HasPrefix(args[i], "-") {
					return false
				}
			}
		case "--no-alt-screen":
			if inline {
				return false
			}
		case "resume":
			if !resume && len(positionals) == 0 && !inline {
				return interactivePositionals(args[i+1:], true)
			}
			positionals = append(positionals, arg)
		case "--":
			positionals = append(positionals, args[i+1:]...)
			i = len(args)
		default:
			if strings.HasPrefix(arg, "-") || !resume && len(positionals) == 0 &&
				slices.Contains(strings.Fields("agents exec e review login logout mcp plugin app-server remote-control app completion update doctor sandbox debug queue archive delete migrate-rollouts migrate-nfs-db unarchive fork exec-server features help"), arg) {
				return false
			}
			positionals = append(positionals, arg)
		}
	}
	if resume {
		return len(positionals) >= 1 && len(positionals) <= 2 && threadUUID.MatchString(positionals[0])
	}
	return len(positionals) <= 1
}
