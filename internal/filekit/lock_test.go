package filekit

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func refs(lockPath string) int {
	locksMu.Lock()
	defer locksMu.Unlock()
	if h := locks[lockPath]; h != nil {
		return h.refs
	}
	return 0
}

func lockPathFor(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(resolved, "state.json.lock")
}

func mustLock(t *testing.T, path string) func() error {
	t.Helper()
	release, err := Lock(path)
	if err != nil {
		t.Fatalf("Lock(%s): %v", path, err)
	}
	return release
}

func mustRelease(t *testing.T, release func() error) {
	t.Helper()
	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}
}

func TestLockSharedByCanonicalPath(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	lockPath := lockPathFor(t, dir)

	first := mustLock(t, filepath.Join(dir, "state.json"))
	if got := refs(lockPath); got != 1 {
		t.Fatalf("after one Lock, refs = %d, want 1", got)
	}
	second := mustLock(t, filepath.Join(link, "state.json"))
	if got := refs(lockPath); got != 2 {
		t.Fatalf("after a Lock through a link, refs = %d, want 2", got)
	}
	locksMu.Lock()
	same := locks[lockPath].f
	locksMu.Unlock()
	if same == nil {
		t.Fatal("no open file in the table")
	}

	mustRelease(t, first)
	if got := refs(lockPath); got != 1 {
		t.Errorf("after one release, refs = %d, want 1", got)
	}
	mustRelease(t, second)
	if got := refs(lockPath); got != 0 {
		t.Errorf("after both releases, refs = %d, want 0", got)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Errorf("the lock file is gone after release: %v", err)
	}

	if _, err := same.Stat(); err == nil {
		t.Error("the lock file is still open after the last release")
	}

	mustRelease(t, mustLock(t, filepath.Join(dir, "state.json")))
}

func TestLockReleaseIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	lockPath := lockPathFor(t, dir)
	path := filepath.Join(dir, "state.json")
	first, second := mustLock(t, path), mustLock(t, path)
	mustRelease(t, first)
	mustRelease(t, first)
	mustRelease(t, first)
	if got := refs(lockPath); got != 1 {
		t.Fatalf("refs = %d after one holder released three times, want 1", got)
	}
	mustRelease(t, second)
	if got := refs(lockPath); got != 0 {
		t.Fatalf("refs = %d after both released, want 0", got)
	}
}

func TestLockHeldElsewhere(t *testing.T) {
	dir := t.TempDir()
	lockPath := lockPathFor(t, dir)
	other, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Errorf("close: %v", err)
		}
	}()
	if got, err := tryLockFile(other); err != nil || !got {
		t.Fatalf("the test could not take the lock itself: %v, %v", got, err)
	}

	_, err = Lock(filepath.Join(dir, "state.json"))
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("Lock error %v, want ErrLocked", err)
	}
	if !strings.Contains(err.Error(), lockPath) {
		t.Errorf("error %q does not name the lock file %s", err, lockPath)
	}
	if got := refs(lockPath); got != 0 {
		t.Errorf("refs = %d after a refused Lock, want 0", got)
	}

	if err := unlockFile(other); err != nil {
		t.Fatal(err)
	}
	mustRelease(t, mustLock(t, filepath.Join(dir, "state.json")))
}

func TestLockDirectoryMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	_, err := Lock(filepath.Join(dir, "state.json"))
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("Lock error %v, want one that names %s", err, dir)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Lock made the directory: %v", err)
	}
}

func TestLockFileCannotBeOpened(t *testing.T) {
	dir := t.TempDir()
	readOnlyDir(t, dir)
	lockPath := lockPathFor(t, dir)
	_, err := Lock(filepath.Join(dir, "state.json"))
	if err == nil || errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("Lock error %v, want an error other than ErrLocked that names %s", err, lockPath)
	}
	if got := refs(lockPath); got != 0 {
		t.Errorf("refs = %d after a failed Lock, want 0", got)
	}
	if got := names(t, dir); !slices.Equal(got, nil) {
		t.Errorf("directory holds %v, want nothing", got)
	}
}

func TestLockConcurrent(t *testing.T) {
	dir := t.TempDir()
	lockPath := lockPathFor(t, dir)
	path := filepath.Join(dir, "state.json")
	hold := mustLock(t, path)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				release, err := Lock(path)
				if err != nil {
					t.Errorf("Lock: %v", err)
					return
				}
				if err := release(); err != nil {
					t.Errorf("release: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if got := refs(lockPath); got != 1 {
		t.Fatalf("refs = %d with one holder out, want 1", got)
	}
	mustRelease(t, hold)
	if got := refs(lockPath); got != 0 {
		t.Fatalf("refs = %d at the end, want 0", got)
	}
}
