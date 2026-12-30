//go:build !windows

package codex

import (
	"os/exec"

	"codex-router/internal/appserver"
	"codex-router/internal/process"
)

func canLaunchRemote(_ []string) bool { return false }

func launchRemote(cmd *exec.Cmd, _ appserver.Options) (int, error) {
	return process.PassThrough(cmd)
}
