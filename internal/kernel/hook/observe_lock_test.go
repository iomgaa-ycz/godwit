package hook_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type stuckHandler struct {
	entered chan struct{}
	gate    chan struct{}
}

func (h *stuckHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *stuckHandler) Handle(context.Context, slog.Record) error {
	select {
	case h.entered <- struct{}{}:
	default:
	}
	<-h.gate
	return nil
}

func (h *stuckHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *stuckHandler) WithGroup(string) slog.Handler { return h }

func TestADropLogStuckInTheOutputDoesNotHoldTheQueue(t *testing.T) {
	h := &stuckHandler{entered: make(chan struct{}, 1), gate: make(chan struct{})}
	defer close(h.gate)
	g := hook.NewGuard(slog.New(slog.DiscardHandler))
	q := hook.NewRecordObserveQueue(g, slog.New(h), "obs", onlyRecords(func(context.Context, contract.Record) {}))
	call := &contract.CallRecord{Model: "m"}
	for range 1024 {
		q.Record(contract.Record{Call: call})
	}
	go q.Record(contract.Record{Call: call})
	select {
	case <-h.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the first drop did not log")
	}
	done := make(chan struct{})
	go func() {
		q.Record(contract.Record{Call: call})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a record waited behind a drop log that is stuck in the output")
	}
	if n := g.Counts()[hook.Key{Slot: hook.SlotObserver, PluginID: "obs", Event: hook.EventRecordDropped}]; n != 2 {
		t.Fatalf("%d records counted as dropped, want 2", n)
	}
}
