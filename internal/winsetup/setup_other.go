//go:build !windows

package winsetup

import (
	"errors"
	"io"
)

func Run(_ string, _ []string, _ io.Writer) error {
	return errors.New("the installer is available on Windows")
}

func ShouldInstall(_ string) (bool, error)           { return false, nil }
func Install(_ string, _ io.Writer, _ io.Writer) int { return 1 }
