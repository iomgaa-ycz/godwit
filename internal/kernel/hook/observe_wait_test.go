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

func TestRecordsWaitForRoomWhileTheObserverKeepsUp(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	var got atomic.Int64
	q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(context.Context, contract.Record) { got.Add(1) }))
	for range 1024 {
		q.Record(contract.Record{})
	}
	const workers, each = 20, 100
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range each {
				q.Record(contract.Record{})
			}
		})
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for q.PendingRecords() <= 1024 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if q.PendingRecords() <= 1024 {
		q.Start()
		wg.Wait()
		q.Stop()
		t.Fatalf("no record waited for room in a full queue; %d dropped", count(g, hook.EventRecordDropped))
	}
	q.Start()
	wg.Wait()
	q.Stop()
	if n := count(g, hook.EventRecordDropped); n != 0 {
		t.Fatalf("%d records dropped while the observer kept taking them", n)
	}
	if n := got.Load(); n != 1024+workers*each {
		t.Fatalf("the observer got %d records, want %d", n, 1024+workers*each)
	}
}

func TestARecordStopsWaitingWhenTheObserverTakesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := slog.New(slog.DiscardHandler)
		g := hook.NewGuard(log)
		gate := make(chan struct{})
		entered := make(chan struct{}, 2)
		q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(context.Context, contract.Record) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-gate
		}))
		stop := sync.OnceFunc(func() {
			close(gate)
			q.Stop()
		})
		defer stop()
		q.Start()
		q.Record(contract.Record{})
		<-entered
		for range 1024 {
			q.Record(contract.Record{})
		}
		waited := func() time.Duration {
			start := time.Now()
			done := make(chan struct{})
			go func() {
				q.Record(contract.Record{})
				close(done)
			}()
			select {
			case <-done:
				return time.Since(start)
			case <-time.After(3 * time.Second):
				stop()
				<-done
				t.Fatal("a record still waited after 3s although the observer took nothing")
				return 0
			}
		}
		if d := waited(); d != time.Second {
			t.Fatalf("the first record past a full queue waited %v, want 1s", d)
		}
		if n := count(g, hook.EventRecordDropped); n != 1 {
			t.Fatalf("%d records counted as dropped, want 1", n)
		}
		if d := waited(); d != 0 {
			t.Fatalf("a record waited %v after the observer was found stalled, want 0", d)
		}
		time.Sleep(4 * time.Second)
		<-entered
		synctest.Wait()
		q.Record(contract.Record{})
		if d := waited(); d != time.Second {
			t.Fatalf("after the observer took a record again, a record waited %v, want 1s", d)
		}
		if n := count(g, hook.EventRecordDropped); n != 3 {
			t.Fatalf("%d records counted as dropped, want 3", n)
		}
	})
}

func TestStopReleasesRecordsWaitingForRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := slog.New(slog.DiscardHandler)
		g := hook.NewGuard(log)
		q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(context.Context, contract.Record) {}))
		for range 1024 {
			q.Record(contract.Record{})
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() { q.Record(contract.Record{}) })
		}
		synctest.Wait()
		if n := q.PendingRecords(); n != 1027 {
			t.Fatalf("%d records pending, want 1027 with three waiting", n)
		}
		q.Stop()
		if n := q.PendingRecords(); n != 0 {
			t.Fatalf("%d records still pending after Stop", n)
		}
		if n := count(g, hook.EventRecordStopDropped); n != 1027 {
			t.Fatalf("%d records counted as dropped at stop, want 1027", n)
		}
		if n := count(g, hook.EventRecordDropped); n != 0 {
			t.Fatalf("%d records counted as dropped while running, want 0", n)
		}
		wg.Wait()
	})
}
