package watcher

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type holdHandler struct {
	slog.Handler
	message string
	entered chan struct{}
	release chan struct{}
	free    func()
	once    sync.Once
}

func newHoldHandler(message string) *holdHandler {
	h := &holdHandler{
		Handler: slog.DiscardHandler, message: message,
		entered: make(chan struct{}), release: make(chan struct{}),
	}
	h.free = sync.OnceFunc(func() { close(h.release) })
	return h
}

func (h *holdHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *holdHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == h.message {
		h.once.Do(func() {
			close(h.entered)
			<-h.release
		})
	}
	return nil
}

type heldStart struct {
	h        *holdHandler
	g        *hook.Guard
	returned chan *Watcher
}

func startHeld(ctx context.Context, t *testing.T) *heldStart {
	t.Helper()
	dir := t.TempDir()
	accounts := filepath.Join(dir, "accounts")
	if err := os.Mkdir(accounts, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(accounts, "bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHoldHandler("could not read the configuration file")
	t.Cleanup(h.free)
	log := slog.New(h)
	s := &heldStart{h: h, g: hook.NewGuard(log), returned: make(chan *Watcher, 1)}
	go func() {
		w, err := Start(ctx, Params{ConfigPath: filepath.Join(dir, "config.yaml"), DataDir: dir, Events: ledgerapi.DefaultEventConfig(), Guard: s.g, Log: log})
		if err != nil {
			t.Error(err)
		}
		s.returned <- w
	}()
	select {
	case <-h.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the initial scan did not start")
	}
	return s
}

func (s *heldStart) refusals() uint64 {
	return s.g.Counts()[hook.Key{Slot: Slot, Event: EventAccountRefused}]
}

func TestStartReturnsOnlyAfterTheInitialScan(t *testing.T) {
	s := startHeld(t.Context(), t)
	select {
	case <-s.returned:
		t.Fatal("Start returned while the initial scan was held")
	default:
	}
	s.h.free()
	var w *Watcher
	select {
	case w = <-s.returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after the initial scan ended")
	}
	defer func() {
		if err := w.StopWithin(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if got := s.refusals(); got != 1 {
		t.Fatalf("refusals counted when Start returned = %d, want 1: the scan is done before Start returns", got)
	}
}

func TestStartReturnsWhenCancelledDuringTheInitialScan(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := startHeld(ctx, t)
	cancel()
	var w *Watcher
	select {
	case w = <-s.returned:
	case <-time.After(5 * time.Second):
		s.h.free()
		t.Fatal("Start did not return after the cancellation while the initial scan was held")
	}
	if w == nil {
		s.h.free()
		t.Fatal("Start returned no watcher to stop")
	}
	s.h.free()
	if err := w.StopWithin(context.Background()); err != nil {
		t.Errorf("StopWithin = %v, want nil", err)
	}
}
