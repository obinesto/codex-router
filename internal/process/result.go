// Package process handles platform-specific child signals and exit statuses.
package process

import (
	"errors"
	"os/exec"
)

func Result(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return processExitCode(exit), nil
	}
	return 1, err
}
