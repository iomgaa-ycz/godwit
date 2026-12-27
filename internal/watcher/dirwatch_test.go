package watcher

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

const acted = fsnotify.Write | fsnotify.Create | fsnotify.Rename

func collect(t *testing.T, w *fsnotify.Watcher, wait, quiet time.Duration) []fsnotify.Event {
	t.Helper()
	var evs []fsnotify.Event
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case e := <-w.Events:
			evs = append(evs, e)
			timer.Reset(quiet)
		case err := <-w.Errors:
			t.Fatalf("watcher error: %v", err)
		case <-timer.C:
			return evs
		}
	}
}

func atomicSave(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestWatchingTheFileMissesAnAtomicSave(t *testing.T) {
	tests := []struct {
		name     string
		watchDir bool
	}{
		{"watching the file", false},
		{"watching its directory", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, []byte("v0"), 0o600); err != nil {
				t.Fatal(err)
			}
			w, err := fsnotify.NewWatcher()
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := w.Close(); err != nil {
					t.Error(err)
				}
			}()
			target := path
			if tc.watchDir {
				target = dir
			}
			if err := w.Add(target); err != nil {
				t.Fatal(err)
			}

			for i, content := range []string{"v1", "v2"} {
				atomicSave(t, path, content)
				wait := 300 * time.Millisecond
				if tc.watchDir {
					wait = 5 * time.Second
				}
				evs := collect(t, w, wait, 150*time.Millisecond)
				var forFile, actedOn int
				for _, e := range evs {
					t.Logf("save %d: %-7s %s", i+1, e.Op, filepath.Base(e.Name))
					if e.Name == path {
						forFile++
						if e.Op&acted != 0 {
							actedOn++
						}
					}
				}
				switch {
				case tc.watchDir && actedOn == 0:
					t.Errorf("save %d: watching the directory gave no write, create or rename event for the file", i+1)
				case tc.watchDir:
				case runtime.GOOS != "linux":
					t.Logf("save %d: %d events for the file; not asserted on %s, whose backend does not drop the watch with the inode", i+1, forFile, runtime.GOOS)
				case actedOn != 0:
					t.Errorf("save %d: watching the file gave %d write, create or rename events, want none", i+1, actedOn)
				case i == 1 && forFile != 0:
					t.Errorf("save 2: watching the file gave %d events for it, want none (the watch went with the old inode)", forFile)
				}
			}
		})
	}
}
