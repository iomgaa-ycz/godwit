//go:build !windows

package store

import (
	"errors"
	"fmt"
	"os"
)

func syncDir(path string) error {
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		return fmt.Errorf("open admin state directory for sync: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("sync admin state directory: %w", err)
	}
	return nil
}
