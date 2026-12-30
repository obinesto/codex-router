// Package atomicfile replaces files using a temporary file in the same directory.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
)

// Write applies optional access restrictions before writing any data.
func Write(path string, data []byte, prepare func(string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".codex-router-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if prepare != nil {
		err = prepare(f.Name())
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
