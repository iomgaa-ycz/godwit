package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestReloadedRunsAfterEverySuccessfulReloadOnly(t *testing.T) {
	w := eventsWatcher(t, "a")
	calls, accounts := 0, 0
	w.reloaded = func() {
		if !w.reloading.Load() {
			t.Error("the callback ran outside the reload")
		}
		calls, accounts = calls+1, len(w.engine.AdminAccounts(time.Now()))
	}
	path := func(id string) string { return filepath.Join(w.accountsDir, id+".json") }
	for _, step := range []struct {
		name            string
		change          func()
		calls, accounts int
	}{
		{"nothing changed", func() {}, 0, 0},
		{"account added", func() { putManagementFile(t, path("b"), evAccount) }, 1, 2},
		{"account file invalid", func() { putManagementFile(t, path("c"), "{") }, 1, 2},
		{"account removed", func() {
			if err := os.Remove(path("b")); err != nil {
				t.Fatal(err)
			}
		}, 2, 1},
		{"configuration changed", func() { putManagementFile(t, w.configPath, evBody(w, "shutdown_wait: 20m\n", "", evAdapter)) }, 3, 1},
		{"configuration refused", func() { putManagementFile(t, w.configPath, evBody(w, "", "", evAdapter, "  - id: no-such-plugin\n")) }, 3, 1},
	} {
		step.change()
		evScan(t, w)
		if calls != step.calls || accounts != step.accounts {
			t.Fatalf("%s: %d calls with %d accounts, want %d with %d", step.name, calls, accounts, step.calls, step.accounts)
		}
	}
	w.stopped.Store(true)
	if ran, err := w.reload(engine.RemoveAccount("a")); ran || err != nil || calls != 3 {
		t.Fatalf("a stopped watcher reloaded: %t %v, %d calls", ran, err, calls)
	}
}

func TestStartReportsReloads(t *testing.T) {
	base := eventsWatcher(t, "a")
	cfg, err := config.Load(base.configPath)
	if err != nil {
		t.Fatal(err)
	}
	reloads := make(chan struct{}, 8)
	w, err := Start(t.Context(), Params{
		ConfigPath: base.configPath, ConfigHash: cfg.SourceHash, Listen: cfg.Listen, DataDir: base.dataDir, AccountHashes: base.accountHashes,
		Events: cfg.Events, Engine: base.engine, Guard: base.g, Log: base.log, Reloaded: func() { reloads <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.StopWithin(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	putManagementFile(t, filepath.Join(base.accountsDir, "b.json"), evAccount)
	select {
	case <-reloads:
	case <-time.After(20 * time.Second):
		t.Fatal("the reload was not reported")
	}
}
