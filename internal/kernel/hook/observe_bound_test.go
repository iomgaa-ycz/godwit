package hook_test

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestARecordWaitsAtMostASecondBehindASlowObserver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := slog.New(slog.DiscardHandler)
		g := hook.NewGuard(log)
		var fast atomic.Bool
		var got atomic.Uint64
		q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(context.Context, contract.Record) {
			if !fast.Load() {
				time.Sleep(200 * time.Millisecond)
			}
			got.Add(1)
		}))
		q.Start()
		for range 1025 {
			q.Record(contract.Record{})
		}
		var mu sync.Mutex
		var slowest time.Duration
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				for range 3 {
					start := time.Now()
					q.Record(contract.Record{})
					mu.Lock()
					slowest = max(slowest, time.Since(start))
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		fast.Store(true)
		q.Stop()
		dropped := count(g, hook.EventRecordDropped)
		if slowest > time.Second || dropped == 0 || got.Load()+dropped != 1025+150 {
			t.Fatalf("slowest wait %v, %d dropped, %d delivered; want at most 1s, some dropped, 1175 delivered or dropped", slowest, dropped, got.Load())
		}
	})
}

func TestARecordReportedAtASkippedStopIsNotCountedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := slog.New(slog.DiscardHandler)
		g := hook.NewGuard(log)
		q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(context.Context, contract.Record) {}))
		for range 1024 {
			q.Record(contract.Record{})
		}
		var wg sync.WaitGroup
		wg.Go(func() { q.Record(contract.Record{}) })
		synctest.Wait()
		q.ReportSkippedStop()
		wg.Wait()
		if stop, dropped := count(g, hook.EventRecordStopDropped), count(g, hook.EventRecordDropped); stop != 1025 || dropped != 0 {
			t.Fatalf("record_stop_dropped %d, record_dropped %d; want 1025 and 0", stop, dropped)
		}
		q.Stop()
	})
}

func TestAnEventDoesNotWaitForRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, g, _ := newQueue(&fakeObserver{})
		for range 1024 {
			q.Event(nil, nil, ev("x"))
		}
		start := time.Now()
		q.Event(nil, nil, ev("x"))
		if d, n := time.Since(start), count(g, hook.EventDropped); d != 0 || n != 1 {
			t.Fatalf("an event past a full queue waited %v, %d dropped; want 0s and 1", d, n)
		}
		q.Stop()
	})
}
