package ledger

import (
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func poolSlots(n int) func() (func(), bool) {
	gate := make(chan struct{}, n)
	return func() (func(), bool) {
		select {
		case gate <- struct{}{}:
			return func() { <-gate }, true
		default:
			return nil, false
		}
	}
}

func TestPoolParallelDerivationMatchesSequential(t *testing.T) {
	w := poolBenchWorld(t, 40_000, benchDists[1], 3*time.Second)
	budgets := []struct {
		name string
		edit func(*ledgerapi.EventBudget)
	}{
		{"", func(*ledgerapi.EventBudget) {}},
		{"fragments", func(b *ledgerapi.EventBudget) { b.Fragments = 300 }},
		{"associations", func(b *ledgerapi.EventBudget) { b.Associations = 10 }},
		{"fragments", func(b *ledgerapi.EventBudget) { b.Fragments, b.Associations = 49, 10 }},
		{"hits", func(b *ledgerapi.EventBudget) { b.Hits = 1000 }},
		{"groups", func(b *ledgerapi.EventBudget) { b.Groups = 5 }},
		{"summaries", func(b *ledgerapi.EventBudget) { b.Summaries = 20_000 }},
		{"detail_items", func(b *ledgerapi.EventBudget) { b.DetailItems = 30_000 }},
	}
	for _, c := range budgets {
		qctx := w.poolQctx()
		c.edit(&qctx.EventConfig.Budget)
		seq, serr := eventMembership(t.Context(), &w.snap, qctx, nil)
		par, perr := eventMembership(t.Context(), &w.snap, qctx, poolSlots(7))
		if fmt.Sprint(serr) != fmt.Sprint(perr) || (c.name != "" && !strings.HasSuffix(fmt.Sprint(serr), ": "+c.name)) {
			t.Fatalf("budget %q: sequential %v, parallel %v", c.name, serr, perr)
		}
		if serr != nil {
			continue
		}
		if len(seq.events) != len(par.events) || len(seq.calls()) == 0 {
			t.Fatalf("%d events against %d, %d members", len(seq.events), len(par.events), len(seq.calls()))
		}
		for i, e := range seq.events {
			p := par.events[i]
			if !reflect.DeepEqual(e.PoolEvent, p.PoolEvent) || !reflect.DeepEqual(e.groups, p.groups) || !reflect.DeepEqual(e.finished, p.finished) || !reflect.DeepEqual(e.running, p.running) {
				t.Fatalf("event %d differs: %+v against %+v", i, e.PoolEvent, p.PoolEvent)
			}
		}
		same := reflect.DeepEqual(seq.calls(), par.calls()) && reflect.DeepEqual(seq.endedRefs(), par.endedRefs()) && reflect.DeepEqual(seq.undetermined, par.undetermined)
		if !same || seq.partial != par.partial || !reflect.DeepEqual(seq.badSpans, par.badSpans) || seq.emptyPolicy != par.emptyPolicy || seq.startMissing != par.startMissing {
			t.Fatal("memberships differ")
		}
	}
}

func TestPoolSealedEventBlockDecodedOnce(t *testing.T) {
	f := poolNewFix(t)
	for i := range 3 * eventBlockSize {
		f.poolCool(time.Duration(i)*time.Second, "a1", "quota", time.Duration(i)*time.Second+poolMin)
	}
	snap, qctx := f.poolSnap(), f.poolQctx()
	derive := func() uint64 {
		if _, err := eventMembership(t.Context(), snap, qctx, nil); err != nil {
			t.Fatal(err)
		}
		return snap.events.meter.decodedBlocks.Load()
	}
	if first := derive(); len(snap.events.blocks) == 0 || first != uint64(len(snap.events.blocks)) || derive() != first {
		t.Fatalf("%d sealed blocks, decoded %d then %d", len(snap.events.blocks), first, snap.events.meter.decodedBlocks.Load())
	}
}

func TestPoolEachPanicsInTheCallerAfterEveryWorkerLeft(t *testing.T) {
	slots := poolSlots(3)
	func() {
		defer func() {
			if p := recover(); p != "broken" {
				t.Errorf("recovered %v", p)
			}
		}()
		poolEach(slots, 4*poolJobsPerWorker, func() struct{} { return struct{}{} }, func(struct{}, int) bool { panic("broken") })
	}()
	for range 3 {
		if _, ok := slots(); !ok {
			t.Fatal("a worker still holds its slot after the panic reached the caller")
		}
	}
}

func TestPoolDerivationCost(t *testing.T) {
	const total = 40_000
	w := poolBenchWorld(t, total, benchDists[1], 3*time.Second)
	qctx := w.poolQctx()
	for _, workers := range []int{1, 4} {
		var spare func() (func(), bool)
		if workers > 1 {
			spare = poolSlots(workers - 1)
		}
		began := time.Now()
		perCall := testing.AllocsPerRun(3, func() {
			if _, err := eventMembership(t.Context(), &w.snap, qctx, spare); err != nil {
				t.Fatal(err)
			}
		}) / total
		if took := time.Since(began); perCall > 1.5 || took > 20*time.Second {
			t.Errorf("%d workers: %.3f allocations per call, %v for four derivations", workers, perCall, took)
		}
	}
}

func TestPoolEachOpensOneWorkerPerSpareSlot(t *testing.T) {
	for _, c := range []struct{ n, slots, workers, stop int }{
		{16, 3, 1, -1}, {17, 3, 2, -1}, {64, 3, 4, -1}, {64, 1, 2, -1}, {200, 0, 1, -1}, {64, -1, 1, -1}, {200, 0, 1, 5},
	} {
		var spare func() (func(), bool)
		if c.slots >= 0 {
			spare = poolSlots(c.slots)
		}
		var workers atomic.Int32
		done := make([]atomic.Int32, c.n)
		poolEach(spare, c.n, func() struct{} { workers.Add(1); return struct{}{} }, func(_ struct{}, i int) bool {
			done[i].Add(1)
			return i != c.stop
		})
		if int(workers.Load()) != c.workers {
			t.Errorf("%+v: %d workers", c, workers.Load())
		}
		for i := range done {
			want := int32(0)
			if c.stop < 0 || i <= c.stop {
				want = 1
			}
			if done[i].Load() != want {
				t.Fatalf("%+v: job %d ran %d times", c, i, done[i].Load())
			}
		}
		for range max(c.slots, 0) {
			if _, ok := spare(); !ok {
				t.Fatalf("%+v: a slot stays taken", c)
			}
		}
	}
}
