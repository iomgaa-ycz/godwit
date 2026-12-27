package breaker

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestBreakerChangeReports(t *testing.T) {
	tb, err := New(slog.New(slog.DiscardHandler), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	var order atomic.Uint64
	tb.SetOrder(func() uint64 {
		if tb.mu.TryLock() {
			tb.mu.Unlock()
			t.Error("order outside breaker lock")
		}
		return order.Add(1)
	})
	now := time.Now()
	var records []contract.Record
	for i := range DefaultThreshold {
		tk, _, rec := tb.EnterChanges("a", 1, now, "holder")
		if rec != nil {
			t.Fatal("closed entry reported transition")
		}
		rec = tb.WriteChanges(tk, now, Failure, DefaultThreshold)
		if i < DefaultThreshold-1 && rec != nil {
			t.Fatal("early open")
		}
		if rec != nil {
			records = append(records, *rec)
		}
	}
	until := records[0].AccountChange.Until
	if tk, _, rec := tb.EnterChanges("a", 1, now, "blocked"); tk != nil || rec != nil {
		t.Fatal("blocked entry reported")
	}
	probe, _, half := tb.EnterChanges("a", 1, until, "probe")
	if probe == nil || !probe.Probe || half == nil {
		t.Fatal("missing probe")
	}
	records = append(records, *half)
	returned := tb.WriteChanges(probe, until, NoResult, DefaultThreshold)
	if returned == nil || returned.AccountChange.Until != until || returned.AccountChange.Reason != "probe_no_result" {
		t.Fatalf("returned: %+v", returned)
	}
	records = append(records, *returned)
	probe, _, half = tb.EnterChanges("a", 1, until, "next")
	records = append(records, *half)
	closed := tb.WriteChanges(probe, until, Success, DefaultThreshold)
	records = append(records, *closed)
	tk, _, _ := tb.EnterChanges("a", 1, until, "ordinary")
	if rec := tb.WriteChanges(tk, until, Success, DefaultThreshold); rec != nil {
		t.Fatal("already closed success reported")
	}
	want := []contract.Transition{contract.TransitionBreakerOpened, contract.TransitionBreakerHalfOpen, contract.TransitionBreakerProbeReturned, contract.TransitionBreakerHalfOpen, contract.TransitionBreakerClosed}
	for i, r := range records {
		if r.AccountChange.Transition != want[i] || r.AccountChange.Order != uint64(i+1) || r.AccountChange.Generation != 1 || r.AccountID != "a" || r.At.IsZero() {
			t.Fatalf("change %d: %+v", i, r)
		}
	}
	if !closed.AccountChange.Until.IsZero() || closed.AccountChange.Reason != "probe_succeeded" {
		t.Fatalf("close %+v", closed)
	}
}

func TestBreakerChangeConcurrentOrders(t *testing.T) {
	tb, err := New(slog.New(slog.DiscardHandler), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	var order atomic.Uint64
	tb.SetOrder(func() uint64 { return order.Add(1) })
	var mu sync.Mutex
	var orders []uint64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			now := time.Now()
			tk, _, _ := tb.EnterChanges("a", 1, now, "holder")
			if tk != nil {
				if rec := tb.WriteChanges(tk, now, Failure, 1); rec != nil {
					mu.Lock()
					orders = append(orders, rec.AccountChange.Order)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if len(orders) != 1 || orders[0] != 1 {
		t.Fatalf("concurrent opening records: %v", orders)
	}
}
