package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// EditFileAtomic edits path through a temporary file in the same directory and
// atomically replaces the original. It mirrors kvmd/tools.py:atomic_file_edit:
// existing contents, permissions and ownership are preserved when possible.
func EditFileAtomic(path string, edit func(tmpPath string) error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if info, statErr := os.Stat(path); statErr == nil {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if _, err := tmp.Write(data); err != nil {
			return err
		}
		if err := tmp.Chmod(info.Mode()); err != nil {
			return err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := edit(tmpPath); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("can't replace %q: %w", path, err)
	}
	cleanup = false
	return nil
}
