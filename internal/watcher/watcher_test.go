package watcher

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestFailLogsAndCounts(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	g := hook.NewGuard(log)
	w := &Watcher{log: log, g: g}

	w.fail(EventConfigRefused, "refused", errors.New("boom"), "file", "x.yaml")
	w.fail(EventConfigRefused, "refused", errors.New("boom"), "file", "x.yaml")
	w.fail(EventWatchError, "watch error", errors.New("bang"))

	want := map[hook.Key]uint64{
		{Slot: "watcher", Event: "config_refused"}: 2,
		{Slot: "watcher", Event: "watch_error"}:    1,
	}
	got := g.Counts()
	if len(got) != len(want) {
		t.Errorf("counts %v, want %v", got, want)
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("count of %v is %d, want %d", k, got[k], n)
		}
	}
	for _, s := range []string{`"level":"ERROR"`, `"msg":"refused"`, `"file":"x.yaml"`, `"err":"boom"`, `"err":"bang"`} {
		if !strings.Contains(buf.String(), s) {
			t.Errorf("the log lacks %s:\n%s", s, buf.String())
		}
	}
}

func TestShouldDebounceRemove(t *testing.T) {
	w := &Watcher{lastRemoved: map[string]time.Time{}}
	t0 := time.Unix(1000, 0)
	steps := []struct {
		id   string
		at   time.Duration
		want bool
	}{
		{"a", 0, false},
		{"a", 900 * time.Millisecond, true},
		{"b", 900 * time.Millisecond, false},
		{"a", 1100 * time.Millisecond, false},
		{"a", 2100 * time.Millisecond, false},
	}
	for _, s := range steps {
		if got := w.shouldDebounceRemove(s.id, t0.Add(s.at)); got != s.want {
			t.Errorf("shouldDebounceRemove(%q, +%v) = %v, want %v", s.id, s.at, got, s.want)
		}
	}
}

func TestOverflowRunsTheCatchUp(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "accounts"), 0o750); err != nil {
		t.Fatal(err)
	}
	g := hook.NewGuard(slog.New(slog.DiscardHandler))
	w, err := Start(t.Context(), Params{ConfigPath: filepath.Join(dir, "config.yaml"), DataDir: dir, Events: ledgerapi.DefaultEventConfig(), Guard: g, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.StopWithin(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	w.fsw.Errors <- fsnotify.ErrEventOverflow
	for i := 0; g.Counts()[hook.Key{Slot: Slot, Event: EventReadFailed}] != 2; i++ {
		if i == 300 {
			t.Fatalf("not 2 failed reads in 3 seconds: %v", g.Counts())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStopWithinWithAnEndedWaitAndNoReload(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "accounts"), 0o750); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	w, err := Start(t.Context(), Params{ConfigPath: filepath.Join(dir, "config.yaml"), DataDir: dir, Events: ledgerapi.DefaultEventConfig(), Guard: hook.NewGuard(log), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for range 2 {
		if err := w.StopWithin(ended); err != nil {
			t.Errorf("StopWithin = %v, want nil: no Reload is running", err)
		}
	}
}
