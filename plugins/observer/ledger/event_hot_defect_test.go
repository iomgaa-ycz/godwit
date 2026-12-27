package ledger

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var errInjected = errors.New("injected event block failure")

type faults struct {
	left   atomic.Int64
	origin atomic.Int64
	seen   atomic.Int64
}

func (f *faults) encode(e *eventIndex, rows []tailRow) (*eventBlock, error) {
	if int64(e.origin) == f.origin.Load() {
		f.seen.Add(1)
		if f.left.Add(-1) >= 0 {
			return nil, errInjected
		}
	}
	return packEvents(e, rows)
}

func (f *faults) config() func(*config) {
	return func(c *config) { c.eventEncode = f.encode }
}

func writeDayFile(t *testing.T, dir string, at time.Time, n int, pad int) {
	t.Helper()
	path := filepath.Join(dir, dayOf(at)+".jsonl")
	for i := range n {
		appendRecord(t, path, changeAt(at.Add(time.Duration(i)*time.Second), uint64(i+1), pad))
	}
}

func readyWithFaults(t *testing.T, f *faults) (*store, *fabric) {
	t.Helper()
	s := readyStore(t, f.config())
	fb := newFabric(t, s)
	fb.x.event.limit = 800 << 10
	fb.rows(time.Now().AddDate(0, 0, -1).Truncate(time.Hour), 3*eventBlockSize+eventBlockSize-1, time.Second, retained1, 1000)
	fb.publish()
	if !fb.x.event.trimmed || fb.x.event.trimmedCount == 0 || len(fb.x.event.tail) != eventBlockSize-1 {
		t.Fatalf("the evidence fixture is vacuous: %d tail rows", len(fb.x.event.tail))
	}
	return s, fb
}

func TestEventHotInternalDefectPoisonsAndRebuilds(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	triggers := map[string]struct {
		arm   func(f *faults, fb *fabric)
		fire  func(t *testing.T, s *store, fb *fabric)
		empty bool
	}{
		"online encode failure": {
			arm: func(f *faults, _ *fabric) { f.origin.Store(originActive); f.left.Store(1) },
			fire: func(t *testing.T, s *store, _ *fabric) {
				s.ObserveRecord(t.Context(), changeAt(now, 1, 10))
				s.flush()
			},
		},
		"itemHot sealing encode failure": {
			arm: func(f *faults, _ *fabric) { f.origin.Store(originActive); f.left.Store(1) },
			fire: func(t *testing.T, s *store, fb *fabric) {
				fb.x.event.limit = 4 << 20
				fb.x.event.tail = nil
				fb.x.event.tailBytes = 0
				fb.rows(now, 2, time.Second, retained1, 700000)
				fb.publish()
				c := s.cfg
				c.IndexMaxEventsMiB = 1
				s.activate(t.Context(), c, 2)
				s.flush()
			},
		},
		"freeze boundary decode failure": {
			arm: func(_ *faults, fb *fabric) {
				fb.x.event.decode = func(*eventBlock) ([]eventRow, error) { return nil, errInjected }
				fb.x.event.limit = 64 << 20
			},
			fire: func(_ *testing.T, _ *store, fb *fabric) {
				fb.rows(now, 2*eventBlockSize, time.Second, retained1, 10)
				var span sourceSpan
				for _, v := range fb.x.event.blocks[len(fb.x.event.blocks)-1].spans {
					span = v
				}
				fb.x.dates[dayOf(now)] = dayState{generation: retained1, first: (span.firstOffset + span.lastOffset) / 2, bases: map[int]int64{0: 0}}
				fb.publish()
			},
			empty: true,
		},
		"sequence exhaustion": {
			arm: func(_ *faults, fb *fabric) { fb.x.event.next = math.MaxUint64 - 1 },
			fire: func(t *testing.T, s *store, _ *fabric) {
				s.ObserveRecord(t.Context(), changeAt(now, 1, 10))
				s.ObserveRecord(t.Context(), changeAt(now.Add(time.Second), 2, 10))
				s.flush()
			},
		},
	}
	for name, c := range triggers {
		t.Run(name, func(t *testing.T) {
			f := &faults{}
			s, fb := readyWithFaults(t, f)
			e := fb.x.event
			floor, count := e.floor, e.trimmedCount
			before := statusOf(t, s).MaintenanceFailures
			c.arm(f, fb)
			c.fire(t, s, fb)
			status := statusOf(t, s)
			if status.Ready || status.MaintenanceFailures != before+1 {
				t.Fatalf("ready %v, failures %d to %d", status.Ready, before, status.MaintenanceFailures)
			}
			if !e.hasFloor || !e.trimmed || e.trimmedCount != count || compareKey(nil, e.floor, floor) != 0 || status.WriteFailures != 0 {
				t.Fatal("the defect changed the trim evidence or failed a write")
			}
			if _, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"}); !errors.Is(err, ledgerapi.ErrNotReady) {
				t.Fatalf("a calls query returned %v", err)
			}
			if empty := status.Events == 0 && !status.EventsTrimmed; empty != c.empty {
				t.Fatalf("snapshot shape: empty %v, status %+v", empty, status)
			}
			if err := s.scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			s.flush()
			if e.hasFloor || e.trimmed || e.trimmedCount != 0 || !statusOf(t, s).Ready {
				t.Fatal("the rebuild kept the evidence or left the index unready")
			}
		})
	}
}

func TestEventHotPoisonedIndexStopsEventIntake(t *testing.T) {
	for _, name := range []string{"event defect", "application panic"} {
		t.Run(name, func(t *testing.T) {
			f := &faults{}
			f.origin.Store(originActive)
			s := readyStore(t, f.config())
			fb := newFabric(t, s)
			now := time.Now().Truncate(time.Hour)
			fb.rows(now, eventBlockSize-1, time.Second, retained1, 10)
			fb.publish()
			if name == "event defect" {
				f.left.Store(1)
				s.ObserveRecord(t.Context(), changeAt(now.Add(time.Hour), 1, 10))
			} else {
				appendPoisoned(t, s)
			}
			s.flush()
			e := fb.x.event
			status := statusOf(t, s)
			if status.Ready || status.Events == 0 {
				t.Fatalf("status after the poison: ready %v events %d", status.Ready, status.Events)
			}
			tail, bytes, events, failures := len(e.tail), e.bytes(), status.Events, status.MaintenanceFailures
			for i := range 3*eventBlockSize + 5 {
				s.ObserveRecord(t.Context(), changeAt(now.Add(time.Duration(i+10)*time.Hour), uint64(i+10), 10))
			}
			s.flush()
			if len(e.tail) != tail || e.bytes() != bytes || statusOf(t, s).Events != events || statusOf(t, s).MaintenanceFailures != failures {
				t.Fatalf("event intake continued: %d tail rows, %d bytes", len(e.tail), e.bytes())
			}
			if appended, applied := s.sequences(); appended != applied {
				t.Fatalf("calls and commands stalled: %d of %d", applied, appended)
			}
			if err := s.scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			s.flush()
			if got := query(t, s, ledgerapi.Request{Kind: "events"}); got.Total != 3*eventBlockSize+5+boolInt(name == "event defect") {
				t.Fatalf("the rebuild recovered %d events", got.Total)
			}
		})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestEventHotSeqExhaustionIsADefect(t *testing.T) {
	g := newRig(t, 64)
	g.e.next = math.MaxUint64 - 1
	g.add(changeAt(rigBase, 1, 1))
	if g.e.defect || g.e.tail[0].key.seq.n != math.MaxUint64-1 {
		t.Fatal("the last sequence number was refused")
	}
	g.add(changeAt(rigBase, 2, 1))
	g.add(changeAt(rigBase, 3, 1))
	if !g.e.defect || len(g.e.tail) != 1 || g.e.trimmedCount != 0 || g.e.trimmed {
		t.Fatalf("exhaustion: defect %v, %d rows, count %d", g.e.defect, len(g.e.tail), g.e.trimmedCount)
	}
}

func TestEventHotHistoryDefectFailsReplayAndRetries(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"private encode failure", "private sequence exhaustion"} {
		t.Run(name, func(t *testing.T) {
			f := &faults{}
			f.origin.Store(originHistory)
			f.left.Store(2)
			dir := t.TempDir()
			writeDayFile(t, dir, time.Now().Truncate(time.Hour), eventBlockSize+10, 10)
			c := config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2}
			if name == "private encode failure" {
				c.eventEncode = f.encode
			} else {
				var calls atomic.Int64
				c.eventEncode = func(e *eventIndex, rows []tailRow) (*eventBlock, error) {
					if e.origin == originHistory && calls.Add(1) <= 2 {
						e.next = math.MaxUint64 - 1
					}
					return packEvents(e, rows)
				}
			}
			s, _, err := acquire(c)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { release(s) })
			before := s.maintenanceFailures
			if err := s.scanWithRetry(t.Context()); err != nil {
				t.Fatal(err)
			}
			s.flush()
			if got := s.maintenanceFailures - before; got != 2 || !statusOf(t, s).Ready || query(t, s, ledgerapi.Request{Kind: "events"}).Total != eventBlockSize+10 {
				t.Fatalf("%d failures counted, ready %v", got, statusOf(t, s).Ready)
			}
		})
	}
}

func TestEventHotReplayReturnsErrorOnDefect(t *testing.T) {
	f := &faults{}
	f.origin.Store(originHistory)
	f.left.Store(1)
	dir := t.TempDir()
	writeDayFile(t, dir, time.Now().Truncate(time.Hour), eventBlockSize+10, 10)
	s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2, eventEncode: f.encode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	appended, _ := s.sequences()
	history, _, err := s.replay(t.Context(), s.initial)
	if err == nil || history != nil {
		t.Fatalf("replay returned %v and %v", history, err)
	}
	if after, applied := s.sequences(); after != appended || applied != 0 {
		t.Fatal("an install was enqueued after a defective replay")
	}
}

func TestEventHotInstallRejectsDefectiveHistory(t *testing.T) {
	s := readyStore(t)
	fb := newFabric(t, s)
	fb.rows(time.Now().Truncate(time.Hour), eventBlockSize+3, time.Second, retained1, 20)
	fb.publish()
	before := snapshotDigest(t, s.readView())
	e := fb.x.event
	floor, count := e.floor, e.trimmedCount
	h := newIndexState(s.cfg, map[string]dayState{})
	h.event.add(&indexedEvent{Record: changeAt(time.Now(), 1, 5), day: dayOf(time.Now()), generation: retained1})
	h.event.defect = true
	if err := s.install(t.Context(), h); err == nil || errors.Is(err, errEventDefectCounted) {
		t.Fatalf("install returned %v", err)
	}
	s.flush()
	if snapshotDigest(t, s.readView()) != before || e.trimmedCount != count || compareKey(nil, e.floor, floor) != 0 || !statusOf(t, s).Ready {
		t.Fatal("a defective history changed the active index")
	}
}

func TestEventHotInstallDefectCountsOnceThroughScanWithRetry(t *testing.T) {
	build := func(t *testing.T) (*store, *faults) {
		f := &faults{}
		f.origin.Store(originActive)
		f.left.Store(1)
		dir := t.TempDir()
		writeDayFile(t, dir, time.Now().Truncate(time.Hour), 300, 10)
		s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2, eventEncode: f.encode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { release(s) })
		for i := range 300 {
			s.ObserveRecord(t.Context(), changeAt(time.Now().Add(time.Duration(i+1000)*time.Second), uint64(i+1000), 10))
		}
		return s, f
	}
	t.Run("receipt", func(t *testing.T) {
		s, _ := build(t)
		if err := s.scan(t.Context()); !errors.Is(err, errEventDefectCounted) {
			t.Fatalf("the install receipt was %v", err)
		}
	})
	t.Run("counted once", func(t *testing.T) {
		s, f := build(t)
		before := s.maintenanceFailures
		if err := s.scanWithRetry(t.Context()); err != nil {
			t.Fatal(err)
		}
		s.flush()
		if got := s.maintenanceFailures - before; got != 1 || s.scanAttempts != 2 || f.seen.Load() < 1 || !statusOf(t, s).Ready {
			t.Fatalf("%d failures, %d attempts", got, s.scanAttempts)
		}
		if used, _ := s.pendingItems(); used != 0 {
			t.Fatalf("%d tokens were not returned", used)
		}
		if got := query(t, s, ledgerapi.Request{Kind: "events"}); got.Total != 600 {
			t.Fatalf("%d events after the retry", got.Total)
		}
	})
	t.Run("plain scan errors still count", func(t *testing.T) {
		dir := t.TempDir()
		at := time.Now().Truncate(time.Hour)
		writeDayFile(t, dir, at, 5, 10)
		s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { release(s) })
		if err := os.Remove(filepath.Join(dir, dayOf(at)+".jsonl")); err != nil {
			t.Fatal(err)
		}
		before := s.maintenanceFailures
		if err := s.scanWithRetry(t.Context()); err != nil || s.maintenanceFailures-before != 1 {
			t.Fatalf("the plain error counted %d failures (%v)", s.maintenanceFailures-before, err)
		}
	})
}

func TestEventHotHotReloadSealsOversizedTail(t *testing.T) {
	for _, c := range []struct {
		name     string
		payload  func() string
		oldPad   int
		old      int
		dropped  int
		keepsOld bool
		blocks   int
		failures uint64
		seal     opDelta
		trim     opDelta
	}{
		{"compressible tail", func() string { return repeatByte('x', 780000) }, 0, 0, 0, false, 1, 0, opDelta{1, 4, 0, 0}, opDelta{}},
		{"compressible tail with an old block", func() string { return repeatByte('x', 780000) }, 20, 1, 0, true, 2, 0, opDelta{2, 4, 1, 0}, opDelta{}},
		{"incompressible tail", func() string { return noise(780000, 3) }, 0, 0, 1, false, 0, 1, opDelta{1, 4, 0, 0}, opDelta{1, 0, 0, 0}},
		{"tail whose block pushes an old block out", func() string { return noise(300000, 5) + repeatByte('x', 480000) }, 2000, 1, 1, false, 1, 0, opDelta{2, 4, 1, 0}, opDelta{1, 0, 0, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fixture := func(t *testing.T) (*store, *eventIndex) {
				s := readyStore(t, func(cfg *config) { cfg.IndexMaxEventsMiB = 4 })
				fb := newFabric(t, s)
				if c.oldPad > 0 {
					fb.rows(time.Now().AddDate(0, 0, -1).Truncate(time.Hour), eventBlockSize, time.Second, retained1, c.oldPad)
				}
				now := time.Now().Truncate(time.Hour)
				for i := range 2 {
					r := changeAt(now.Add(time.Duration(i)*time.Second), uint64(1000+i), 0)
					r.AccountChange.Reason = c.payload()
					fb.x.event.add(&indexedEvent{Record: r, day: dayOf(now), generation: retained1, offset: int64(100000 + i)})
				}
				fb.x.dates[dayOf(now)] = dayState{generation: retained1, bases: map[int]int64{0: 0}}
				fb.publish()
				e := fb.x.event
				if len(e.tail) != 2 || e.tailBytes <= 1<<20 || e.tailBytes > 4<<20 || len(e.blocks) != c.old || (c.old > 0 && e.blocks[0].count != eventBlockSize) {
					t.Fatalf("fixture tail %d rows %d bytes, %d old blocks", len(e.tail), e.tailBytes, len(e.blocks))
				}
				return s, e
			}
			s, e := fixture(t)
			m := e.meter
			before, old := s.maintenanceFailures, len(e.blocks)
			var oldBlock *eventBlock
			if old > 0 {
				oldBlock = e.blocks[0]
			}
			first := opDelta{m.blockOps.Load(), m.recOps.Load(), m.cmpOps.Load(), m.sealedRecOps.Load()}
			decoded := m.decodedBlocks.Load()
			cfg := s.cfg
			cfg.IndexMaxEventsMiB = 1
			s.activate(t.Context(), cfg, 2)
			s.flush()
			got := opDelta{m.blockOps.Load() - first.block, m.recOps.Load() - first.rec, m.cmpOps.Load() - first.cmp, m.sealedRecOps.Load() - first.sealed}
			d := old + 1 - len(e.blocks)
			if got.rec == 0 || m.decodedBlocks.Load() != decoded || len(e.blocks) != c.blocks || len(e.tail) != 0 || e.trimmed != (d > 0) || d != c.dropped {
				t.Fatalf("recOps %d, %d blocks (%d before), %d tail rows, trimmed %v, %d dropped", got.rec, len(e.blocks), old, len(e.tail), e.trimmed, d)
			}
			kept := oldBlock != nil && len(e.blocks) > 0 && e.blocks[0] == oldBlock
			if kept != c.keepsOld || (oldBlock != nil && !kept && (!e.hasFloor || e.floor != oldBlock.last || e.trimmedCount < uint64(oldBlock.count))) { //nolint:gosec
				t.Fatalf("old block kept %v, want %v; floor %v (%v), trimmed %d", kept, c.keepsOld, e.floor, e.hasFloor, e.trimmedCount)
			}
			ob, db := uint64(old), uint64(d) //nolint:gosec
			boundSample{c.name + " real", old, d, 0, got, opDelta{boundBlocks*(ob+1) + boundBlocks*(ob+2+db), boundRecords * eventBlockSize, boundCompare*(ceilLog2(old+2)+eventBlockSize) + boundCompare*(1+db), 0}}.check(t)
			if e.bytes() > e.limit || e.limit != 1<<20 || s.maintenanceFailures-before != c.failures || !statusOf(t, s).Ready {
				t.Fatalf("bytes %d, failures %d", e.bytes(), s.maintenanceFailures-before)
			}
			_, control := fixture(t)
			control.limit = eventLimit(1)
			seal := (&rig{t: t, e: control}).measure(func() {
				if control.sealOversized() && control.tailBytes > control.limit {
					control.seal()
				}
			})
			trim := (&rig{t: t, e: control}).measure(control.trim)
			boundSample{c.name + " seal", old, 0, 0, seal, opDelta{boundBlocks * (ob + 1), boundRecords * eventBlockSize, boundCompare * (ceilLog2(old+2) + eventBlockSize), 0}}.check(t)
			boundSample{c.name + " trim", old, d, 0, trim, opDelta{boundBlocks * (ob + 2 + db), 0, boundCompare * (1 + db), 0}}.check(t)
			if sum := (opDelta{seal.block + trim.block, seal.rec + trim.rec, seal.cmp + trim.cmp, 0}); sum != got || seal != c.seal || trim != c.trim {
				t.Fatalf("seal %+v and trim %+v, want %+v and %+v, against the real total %+v", seal, trim, c.seal, c.trim, got)
			}
		})
	}
	t.Run("encode failure", func(t *testing.T) {
		f := &faults{}
		f.origin.Store(originActive)
		s := readyStore(t, f.config(), func(cfg *config) { cfg.IndexMaxEventsMiB = 4 })
		fb := newFabric(t, s)
		now := time.Now().Truncate(time.Hour)
		for i := range 2 {
			r := changeAt(now.Add(time.Duration(i)*time.Second), uint64(1000+i), 0)
			r.AccountChange.Reason = noise(780000, 4)
			fb.x.event.add(&indexedEvent{Record: r, day: dayOf(now), generation: retained1, offset: int64(100000 + i)})
		}
		fb.x.dates[dayOf(now)] = dayState{generation: retained1, bases: map[int]int64{0: 0}}
		fb.publish()
		f.left.Store(1)
		before, seq := s.maintenanceFailures, fb.x.event.next
		cfg := s.cfg
		cfg.IndexMaxEventsMiB = 1
		s.activate(t.Context(), cfg, 2)
		s.flush()
		appended, applied := s.sequences()
		if s.maintenanceFailures-before != 1 || statusOf(t, s).Ready || appended != applied || fb.x.event.hasFloor || fb.x.event.next != seq {
			t.Fatalf("failures %d, applied %d of %d", s.maintenanceFailures-before, applied, appended)
		}
		if err := s.scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !statusOf(t, s).Ready {
			t.Fatal("the rebuild did not recover")
		}
	})
}

func repeatByte(b byte, n int) string {
	return strings.Repeat(string(b), n)
}

func TestEventHotTrimAffectsDerivation(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	other := now.AddDate(0, 0, -2)
	s := readyStore(t)
	fb := newFabric(t, s)
	fb.rows(other, 3, time.Second, retained1, 10)
	fb.rows(now, 3, time.Second, retained1, 10)
	fb.publish()
	derives := func() bool { return s.readView().eventTrimAffectsDerivation() }
	if derives() {
		t.Fatal("true with a zero floor")
	}
	fb.x.event.floor, fb.x.event.hasFloor, fb.x.event.trimmed, fb.x.event.trimmedCount = keyFor(other.Add(time.Second), 0, 0, 0), true, true, 9
	fb.publish()
	if !derives() {
		t.Fatal("false while the floor's day is retained")
	}
	fb.command(&item{kind: itemDay, day: dayOf(other), state: dayState{generation: retained1, first: 25, bases: map[int]int64{0: 0}}})
	if !derives() {
		t.Fatal("false after a partial deletion kept the day")
	}
	fb.command(&item{kind: itemDay, day: dayOf(other), drop: true})
	if derives() || !fb.x.event.trimmed || fb.x.event.trimmedCount != 9 || !statusOf(t, s).EventsTrimmed {
		t.Fatal("deleting the floor's day left the criterion true or cleared the evidence")
	}
	hist := newRig(t, 64)
	hist.e.floor, hist.e.hasFloor, hist.e.trimmed = keyFor(now, 0, 0, 0), true, true
	hist.e.trimmedCount = 4
	fb.x.event.floor, fb.x.event.hasFloor, fb.x.event.trimmed = eventKey{}, false, false
	fb.x.event.install(hist.e)
	fb.publish()
	if !derives() || fb.x.event.trimmedCount != 13 {
		t.Fatal("installing a trimmed history did not make the criterion true")
	}
	fb.x.event.hot(64)
	fb.publish()
	if !derives() || !fb.x.event.trimmed {
		t.Fatal("raising the limit cleared the evidence")
	}
	fb.command(&item{kind: itemReset})
	if derives() {
		t.Fatal("true after a reset")
	}
}
