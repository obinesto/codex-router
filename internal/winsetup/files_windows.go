package winsetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"codex-router/internal/atomicfile"
)

type undo func() error

func changeFile(path string, data []byte) (undo, error) {
	before, existed, err := readOptional(path)
	if err != nil {
		return nil, err
	}
	if err := putFile(path, data); err != nil {
		return nil, err
	}
	return func() error {
		current, exists, err := readOptional(path)
		if err != nil {
			return err
		}
		if exists != (data != nil) || !bytes.Equal(current, data) {
			return fmt.Errorf("kept a file that changed during rollback: %s", path)
		}
		if !existed {
			return putFile(path, nil)
		}
		return putFile(path, before)
	}, nil
}

func putFile(path string, data []byte) error {
	if data == nil {
		return removeIfPresent(path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return atomicfile.Write(path, data, nil)
}

func readOptional(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

func removeIfPresent(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func encode(value string) json.RawMessage {
	data, _ := json.Marshal(value)
	return data
}
