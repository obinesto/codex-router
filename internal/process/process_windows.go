package process

import (
	"os"
	"os/exec"
	"os/signal"
)

func PassThrough(cmd *exec.Cmd) (int, error) {
	// The attached child receives the same console Ctrl+C event.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	return Result(cmd.Run())
}

func ForwardSignal(child *os.Process, sig os.Signal) {
	if sig != os.Interrupt {
		_ = child.Kill()
	}
}

func processExitCode(err *exec.ExitError) int {
	return err.ExitCode()
}
