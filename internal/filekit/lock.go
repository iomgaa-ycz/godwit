package filekit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var ErrLocked = errors.New("held by another process")

type held struct {
	f    *os.File
	refs int
}

var (
	locksMu sync.Mutex

	locks = map[string]*held{}
)

func Lock(path string) (release func() error, err error) {
	lockPath, err := lockPathOf(path)
	if err != nil {
		return nil, err
	}
	locksMu.Lock()
	defer locksMu.Unlock()
	h := locks[lockPath]
	if h == nil {
		f, err := acquire(lockPath)
		if err != nil {
			return nil, err
		}
		h = &held{f: f}
		locks[lockPath] = h
	}
	h.refs++
	var once sync.Once
	return func() error {
		var err error
		once.Do(func() { err = unref(lockPath, h) })
		return err
	}, nil
}

func lockPathOf(path string) (string, error) {
	dir, err := CanonicalDir(filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("lock file for %s: %w", path, err)
	}
	return filepath.Join(dir, filepath.Base(path)+".lock"), nil
}

func acquire(lockPath string) (*os.File, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", lockPath, err)
	}
	got, err := tryLockFile(f)
	switch {
	case err != nil:
		err = fmt.Errorf("lock %s: %w", lockPath, err)
	case !got:
		err = fmt.Errorf("lock %s: %w", lockPath, ErrLocked)
	default:
		return f, nil
	}
	if cerr := f.Close(); cerr != nil {
		err = errors.Join(err, fmt.Errorf("close lock file %s: %w", lockPath, cerr))
	}
	return nil, err
}

func unref(lockPath string, h *held) error {
	locksMu.Lock()
	defer locksMu.Unlock()
	h.refs--
	if h.refs > 0 {
		return nil
	}
	delete(locks, lockPath)
	var err error
	if uerr := unlockFile(h.f); uerr != nil {
		err = fmt.Errorf("unlock %s: %w", lockPath, uerr)
	}
	if cerr := h.f.Close(); cerr != nil {
		err = errors.Join(err, fmt.Errorf("close lock file %s: %w", lockPath, cerr))
	}
	return err
}
