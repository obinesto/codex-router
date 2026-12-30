//go:build !windows

package tui

import "errors"

func Run(_ string) error {
	return errors.New("The configuration menu requires Windows.")
}
