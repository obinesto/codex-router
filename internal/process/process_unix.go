//go:build unix

package process

import (
	"os"
	"os/exec"
	"syscall"
)

func PassThrough(cmd *exec.Cmd) (int, error) {
	return 1, syscall.Exec(cmd.Path, cmd.Args, os.Environ())
}

func ForwardSignal(child *os.Process, sig os.Signal) {
	_ = child.Signal(sig)
}

func processExitCode(err *exec.ExitError) int {
	if status, ok := err.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return err.ExitCode()
}
