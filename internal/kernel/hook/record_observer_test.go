package hook_test

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type onlyRecords func(context.Context, contract.Record)

func (f onlyRecords) ObserveRecord(ctx context.Context, rec contract.Record) { f(ctx, rec) }

func TestRecordObserverIgnoresEventPressure(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	got := make(chan contract.Record, 1024)
	q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(_ context.Context, r contract.Record) { got <- r }))
	for range 100000 {
		q.Event(nil, nil, contract.Event{Class: contract.EventContent})
	}
	call := &contract.CallRecord{Model: "m"}
	for range 1024 {
		q.Record(contract.Record{Call: call})
	}
	if q.PendingRecords() != 1024 || count(g, hook.EventDropped) != 0 {
		t.Fatalf("pending=%d counts=%v", q.PendingRecords(), g.Counts())
	}
	q.Start()
	q.Stop()
	if len(got) != 1024 || q.PendingRecords() != 0 {
		t.Fatalf("handled %d, pending %d", len(got), q.PendingRecords())
	}
	if (<-got).Call != call {
		t.Fatal("call detail copied at enqueue")
	}
}

func TestRecordLossCounters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := slog.New(slog.DiscardHandler)
		g := hook.NewGuard(log)
		gate := make(chan struct{})
		entered := make(chan struct{}, 2)
		q := hook.NewRecordObserveQueue(g, log, "obs", onlyRecords(func(context.Context, contract.Record) { entered <- struct{}{}; <-gate }))
		q.Record(contract.Record{})
		q.Start()
		<-entered
		for range 1024 {
			q.Record(contract.Record{})
		}
		q.Record(contract.Record{})
		if count(g, hook.EventRecordDropped) != 1 || count(g, hook.EventDropped) != 1 {
			t.Fatalf("drop counts %v", g.Counts())
		}
		time.Sleep(5 * time.Second)
		<-entered
		time.Sleep(5 * time.Second)
		synctest.Wait()
		q.Record(contract.Record{})
		if count(g, hook.EventRecordDropped) != 2 || count(g, hook.EventDropped) != 2 {
			t.Fatalf("stuck drop counts %v", g.Counts())
		}
		q.Stop()
		if q.PendingRecords() != 0 || count(g, hook.EventRecordStopDropped) != 1023 || count(g, hook.EventStopDropped) != 1023 {
			t.Fatalf("stop counts %v pending %d", g.Counts(), q.PendingRecords())
		}
		q.Record(contract.Record{})
		if count(g, hook.EventRecordStopDropped) != 1024 {
			t.Fatal("late record missing")
		}
		close(gate)
	})
}

func TestSkippedStopCountsQueuedRecordsOnly(t *testing.T) {
	o := &fakeObserver{}
	q, g, logs := newQueue(o)
	q.Record(contract.Record{})
	q.Record(contract.Record{})
	q.Event(nil, nil, ev("event"))
	q.ReportSkippedStop()
	if count(g, hook.EventRecordStopDropped) != 2 || count(g, hook.EventStopDropped) != 0 || q.PendingRecords() != 2 {
		t.Fatalf("counts %v", g.Counts())
	}
	if logs.String() == "" {
		t.Fatal("missing warning")
	}
	q.Start()
	q.Stop()
	if q.PendingRecords() != 0 || count(g, hook.EventRecordStopDropped) != 2 {
		t.Fatal("skip accounting changed normal delivery")
	}
}

func TestSkippedStopAndNormalStopDoNotCountRecordsTwice(t *testing.T) {
	q, g, _ := newQueue(&fakeObserver{})
	q.Record(contract.Record{})
	q.Record(contract.Record{})
	q.ReportSkippedStop()
	q.ReportSkippedStop()
	if count(g, hook.EventRecordStopDropped) != 2 {
		t.Fatalf("repeated report %v", g.Counts())
	}
	q.Record(contract.Record{})
	q.Stop()
	if count(g, hook.EventRecordStopDropped) != 3 || count(g, hook.EventStopDropped) != 3 {
		t.Fatalf("stop accounting %v", g.Counts())
	}
	q.Record(contract.Record{})
	if count(g, hook.EventRecordStopDropped) != 4 {
		t.Fatal("post-stop record not counted")
	}
}
