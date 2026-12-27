//go:build !windows

package ledger

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func publishArchive(source, target string) (bool, error) {
	dir := filepath.Dir(target)
	if err := syncDirectory(dir); err != nil {
		return false, err
	}
	if err := os.Rename(source, target); err != nil {
		return false, fmt.Errorf("ledger: publish compressed day: %w", err)
	}
	return true, syncDirectory(dir)
}

func syncDirectory(path string) error {
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		return fmt.Errorf("ledger: open directory for sync: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("ledger: sync directory: %w", err)
	}
	return nil
}
