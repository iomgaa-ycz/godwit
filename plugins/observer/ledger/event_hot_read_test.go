package ledger

import (
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func (g *rig) snapWith(first map[string]int64) snapshot {
	g.t.Helper()
	days := map[string]dayState{}
	for _, r := range eventRowsOf(g.t, g.e) {
		days[r.Day] = dayState{generation: 1, first: first[r.Day], bases: map[int]int64{0: 0}}
	}
	v := snapshot{days: days}
	events, err := g.e.view(v.retained)
	if err != nil {
		g.t.Fatal(err)
	}
	v.events = events
	return v
}

func oracleFirst(t *testing.T, g *rig, v snapshot) (eventKey, bool) {
	t.Helper()
	var best eventKey
	found := false
	for _, r := range eventRowsOf(t, g.e) {
		if k := r.key(); v.eventVisible(r) && (!found || compareKey(nil, k, best) < 0) {
			best, found = k, true
		}
	}
	return best, found
}

func (g *rig) frzDecoded() uint64 {
	return g.e.meter.frzDecodedBlocks.Load()
}

func TestEventHotHotFromAndEarliest(t *testing.T) {
	layouts := map[string]func(g *rig) (map[string]int64, uint64){
		"floor inside a block": func(g *rig) (map[string]int64, uint64) {
			g.fill(3*eventBlockSize, rigBase, 20)
			g.e.floor, g.e.hasFloor = g.e.blocks[1].first, true
			g.e.floor.seq.n += 5
			return nil, 1
		},
		"mixed block with deleted sources": func(g *rig) (map[string]int64, uint64) {
			g.fillSpread(2*eventBlockSize, rigBase, 3*time.Hour)
			var cut int64
			for _, r := range eventRowsOf(t, g.e)[eventBlockSize : eventBlockSize+10] {
				cut = max(cut, r.Offset)
			}
			first := map[string]int64{}
			for _, r := range eventRowsOf(t, g.e)[:eventBlockSize+10] {
				first[r.Day] = cut + 1
			}
			return first, 1
		},
		"empty hot layer": func(_ *rig) (map[string]int64, uint64) { return nil, 0 },
		"low blocks below the floor": func(g *rig) (map[string]int64, uint64) {
			g.fill(2*eventBlockSize, rigBase, 20)
			g.fill(eventBlockSize, rigBase.Add(48*time.Hour), 20)
			g.e.floor, g.e.hasFloor = g.e.blocks[1].last, true
			return nil, 0
		},
	}
	for name, build := range layouts {
		t.Run(name, func(t *testing.T) {
			g := newRig(t, 64)
			first, boundary := build(g)
			before := g.frzDecoded()
			v := g.snapWith(first)
			want, found := oracleFirst(t, g, v)
			if v.events.hasFirst != found || (found && compareKey(nil, v.events.first, want) != 0) {
				t.Fatalf("hotFrom %+v (%v), oracle %+v (%v)", v.events.first, v.events.hasFirst, want, found)
			}
			if got := g.frzDecoded() - before; got != boundary {
				t.Fatalf("%d blocks decoded, %d boundary blocks", got, boundary)
			}
			if got := v.events.earliest(); found && !got.Equal(want.at) {
				t.Fatalf("earliest %v, want %v", got, want.at)
			}
		})
	}
	t.Run("installed history wholly under the floor", func(t *testing.T) {
		history, active := newRig(t, 64), newRig(t, 64)
		history.fill(4, rigBase, 20)
		history.e.seal()
		active.e.origin = originActive
		active.seq = 10
		active.fill(4, rigBase, 20)
		active.e.floor, active.e.hasFloor = keyFor(rigBase.Add(10*time.Second), 10, 1, 0), true
		active.e.install(history.e)
		if len(active.e.blocks) != 1 || len(active.e.tail) != 4 {
			t.Fatalf("%d blocks and %d tail rows after installing", len(active.e.blocks), len(active.e.tail))
		}
		before := active.frzDecoded()
		v := active.snap()
		if !v.events.earliest().Equal(rigBase.Add(11*time.Second)) || active.frzDecoded() != before {
			t.Fatalf("earliest %v, %d decodes", v.events.earliest(), active.frzDecoded()-before)
		}
	})
}

func TestEventHotFreezeDecodesOnlyBoundaryBlocks(t *testing.T) {
	g := newRig(t, 64)
	for i := range 4 {
		for j := range eventBlockSize {
			g.add(changeAt(rigBase.Add(time.Duration(i)*72*time.Hour+time.Duration(j)*time.Second), uint64(i*eventBlockSize+j+1), 20))
		}
	}
	rows := eventRowsOf(t, g.e)
	g.e.floor, g.e.hasFloor = rows[eventBlockSize+10].key(), true
	partial := rows[3*eventBlockSize+5]
	before := g.frzDecoded()
	v := g.snapWith(map[string]int64{partial.Day: partial.Offset})
	if got := g.frzDecoded() - before; got != 2 {
		t.Fatalf("%d blocks decoded, the layout has the floor block and the partially retained block", got)
	}
	if !v.events.hasFirst {
		t.Fatal("no first record")
	}
}

func TestEventHotFreezeOverlappingBoundaryShape(t *testing.T) {
	t.Parallel()
	shapes := []int{64, 0}
	if raceBuild {
		shapes = []int{64, 128}
	}
	for _, blocks := range shapes {
		g := newRig(t, 64)
		g.fill(eventBlockSize, rigBase, 20)
		template := g.e.blocks[0]
		if blocks == 0 {
			blocks = int(g.e.limit / template.self())
		}
		g.e.blocks = nil
		mid := rigBase.Add(256 * time.Second)
		g.e.floor, g.e.hasFloor = keyFor(mid, 0, 0, 0), true
		for i := range blocks {
			b := *template
			b.first, b.last = keyFor(mid.Add(-time.Hour-time.Duration(i)*time.Second), 0, 0, 0), keyFor(mid.Add(time.Hour+time.Duration(i)*time.Second), 0, 0, 0)
			g.e.insertBlock(&b)
		}
		decoded := g.frzDecoded()
		start := time.Now()
		g.snap()
		t.Logf("S=%d bytes=%d B=%d spans=%d floor=%v decoded blocks=%d rows=%d freeze=%v", eventBlockSize, g.e.bytes(), blocks, len(template.spans), mid, g.frzDecoded()-decoded, g.e.meter.frzDecodedRows.Load(), time.Since(start))
		if int(g.frzDecoded()-decoded) != blocks { //nolint:gosec
			t.Fatalf("decoded %d of %d overlapping blocks", g.frzDecoded()-decoded, blocks)
		}
	}
}

func TestEventHotFreezeSharesSealedBlocks(t *testing.T) {
	measure := func(blocks int) (uint64, uint64, uint64) {
		s := readyStore(t)
		f := newFabric(t, s)
		f.rows(time.Now().Truncate(time.Hour), blocks*eventBlockSize+20, time.Second, retained1, 10)
		m := f.x.event.meter
		ptr, tail, sealed := m.frzBlockPtrCopies.Load(), m.frzTailRecCopies.Load(), m.sealedRecOps.Load()
		f.publish()
		snap := s.currentSnapshot()
		if len(snap.events.blocks) != blocks {
			t.Fatalf("%d blocks published", len(snap.events.blocks))
		}
		for i, b := range snap.events.blocks {
			if b != f.x.event.blocks[i] {
				t.Fatalf("published block %d is not the live block", i)
			}
		}
		return m.frzBlockPtrCopies.Load() - ptr, m.frzTailRecCopies.Load() - tail, m.sealedRecOps.Load() - sealed
	}
	smallPtr, smallTail, smallSealed := measure(3)
	bigPtr, bigTail, bigSealed := measure(30)
	if smallSealed != 0 || bigSealed != 0 || smallTail != bigTail || smallPtr == 0 || bigPtr != 10*smallPtr {
		t.Fatalf("pointer copies %d to %d, tail copies %d to %d, sealed copies %d and %d", smallPtr, bigPtr, smallTail, bigTail, smallSealed, bigSealed)
	}
}

func TestEventHotWindowReadsOnlyIntersectingBlocks(t *testing.T) {
	t.Parallel()
	read := func(blocks int) (uint64, uint64) {
		g := newRig(t, 64)
		g.fill(blocks*eventBlockSize+7, rigBase, 20)
		v := g.snap()
		window := ledgerapi.Window{From: rigBase.Add(eventBlockSize*time.Second - 3*time.Second), Until: rigBase.Add(eventBlockSize*time.Second + 3*time.Second)}
		got, err := v.readEvents(window, "")
		if err != nil || len(got) != 6 {
			t.Fatalf("%d rows, %v", len(got), err)
		}
		return g.e.meter.decodedBlocks.Load(), g.e.meter.decodedRows.Load()
	}
	smallBlocks, smallRows := read(4)
	bigBlocks, bigRows := read(40)
	if smallBlocks != bigBlocks || smallRows != bigRows || smallBlocks != 2 {
		t.Fatalf("decoded %d blocks and %d rows against %d blocks and %d rows", smallBlocks, smallRows, bigBlocks, bigRows)
	}
}

func TestEventHotNonEventQueriesDecodeNoEventBlock(t *testing.T) {
	layouts := map[string]func(f *fabric, now time.Time){
		"floor inside a block": func(f *fabric, now time.Time) {
			f.rows(now, 3*eventBlockSize, time.Second, retained1, 20)
			f.x.event.floor, f.x.event.hasFloor = f.x.event.blocks[1].first, true
		},
		"mixed block after a retention pass": func(f *fabric, now time.Time) {
			f.rows(now.AddDate(0, 0, -3), 10, time.Second, retained1, 20)
			f.rows(now, 2*eventBlockSize, time.Second, retained1, 20)
		},
		"cold start": func(f *fabric, now time.Time) {
			f.rows(now, 2*eventBlockSize+9, time.Second, retained1, 20)
		},
	}
	for name, build := range layouts {
		t.Run(name, func(t *testing.T) {
			s := readyStore(t)
			s.ObserveRecord(t.Context(), recordAt("call-1", time.Now()))
			f := newFabric(t, s)
			build(f, time.Now().Truncate(time.Hour))
			f.publish()
			f.command(&item{kind: itemDay, day: dayOf(time.Now().AddDate(0, 0, -3)), drop: true})
			m := f.x.event.meter
			read, frozen := m.decodedBlocks.Load(), m.frzDecodedBlocks.Load()
			for _, q := range []ledgerapi.Request{{Kind: "status"}, {Kind: "calls"}, {Kind: "stats"}, {Kind: "call", CallID: "call-1"}} {
				query(t, s, q)
			}
			if m.decodedBlocks.Load() != read || m.frzDecodedBlocks.Load() != frozen {
				t.Fatalf("a non-event query decoded event blocks: %d and %d", m.decodedBlocks.Load()-read, m.frzDecodedBlocks.Load()-frozen)
			}
		})
	}
}

func TestEventHotCorruptBlockIsIsolated(t *testing.T) {
	s := readyStore(t)
	s.ObserveRecord(t.Context(), recordAt("call-1", time.Now()))
	f := newFabric(t, s)
	base := time.Now().Truncate(time.Hour)
	f.rows(base, 3*eventBlockSize, time.Second, retained1, 20)
	f.publish()
	window := func(block int) ledgerapi.Window {
		from := base.Add(time.Duration(block*eventBlockSize+10) * time.Second)
		return ledgerapi.Window{From: from, Until: from.Add(5 * time.Second)}
	}
	before := map[string]string{}
	for _, kind := range []string{"status", "calls", "stats"} {
		before[kind] = digestOf(t, query(t, s, ledgerapi.Request{Kind: kind}).Calls)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "events", Window: window(1)}); got.Total != 5 {
		t.Fatalf("%d events before the damage", got.Total)
	}
	failures := statusOf(t, s).MaintenanceFailures
	f.x.event.blocks[1].data = []byte("not a compressed block")
	damaged := window(1)
	damaged.Until = damaged.Until.Add(time.Second)
	if got, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "events", Window: damaged}); err == nil || got.Total != 0 || len(got.Events) != 0 {
		t.Fatalf("the damaged block produced %d events and error %v", got.Total, err)
	}
	if got := statusOf(t, s).MaintenanceFailures; got != failures+1 {
		t.Fatalf("failures %d, want %d", got, failures+1)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "events", Window: window(0)}); got.Total != 5 {
		t.Fatalf("a block outside the damage returned %d events", got.Total)
	}
	for _, kind := range []string{"status", "calls", "stats"} {
		if got := digestOf(t, query(t, s, ledgerapi.Request{Kind: kind}).Calls); got != before[kind] {
			t.Fatalf("%s changed after the damage", kind)
		}
	}
	if query(t, s, ledgerapi.Request{Kind: "call", CallID: "call-1"}).Record == nil || !statusOf(t, s).Ready {
		t.Fatal("a call query or the status was affected by the damaged event block")
	}
}

func TestEventHotResultsAreCopies(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	f.rows(time.Now().Truncate(time.Hour), 2*eventBlockSize+4, time.Second, retained1, 20)
	f.publish()
	got := query(t, s, ledgerapi.Request{Kind: "events"})
	for i := range got.Events {
		got.Events[i].AccountChange.Reason = "overwritten"
		got.Events[i].AccountID = "overwritten"
	}
	again := query(t, s, ledgerapi.Request{Kind: "events"})
	if again.Total != got.Total || slices.ContainsFunc(again.Events, func(r contract.Record) bool {
		return r.AccountID == "overwritten" || r.AccountChange.Reason == "overwritten"
	}) {
		t.Fatal("a returned event aliased the index")
	}
}

func TestEventHotSnapshotImmutable(t *testing.T) {
	t.Parallel()
	type env struct {
		f        *fabric
		s        *store
		old, now time.Time
	}
	steps := map[string]func(env){
		"more writes": func(v env) { v.f.rows(v.now.Add(time.Hour), 600, time.Second, retained1, 900); v.f.publish() },
		"hot reload":  func(v env) { v.f.x.event.hot(1); v.f.publish() },
		"mid-tail insert": func(v env) {
			at := v.now.Add(time.Duration(v.f.ord-10)*time.Second + 500*time.Millisecond) //nolint:gosec
			v.f.x.event.add(&indexedEvent{Record: changeAt(at, 9999, 900), day: dayOf(v.now), generation: retained1, offset: v.f.off + 5})
			v.f.publish()
		},
		"tail prune": func(v env) {
			v.f.command(&item{kind: itemDay, day: dayOf(v.now), state: dayState{generation: retained1, first: v.f.off - 100, bases: map[int]int64{0: 0}}})
		},
		"retention":    func(v env) { v.f.command(&item{kind: itemDay, day: dayOf(v.old), drop: true}) },
		"trim by hand": func(v env) { v.f.x.event.limit = 1 << 10; v.f.x.event.trim(); v.f.publish() },
		"install": func(v env) {
			h := newIndexState(v.s.cfg, map[string]dayState{})
			h.event.add(&indexedEvent{Record: changeAt(v.now, 1, 5), day: dayOf(v.now), generation: retained1})
			v.f.command(&item{kind: itemInstall, history: h, dates: cloneDates(v.f.x.dates)})
		},
	}
	for name, step := range steps {
		t.Run(name, func(t *testing.T) {
			s := readyStore(t)
			f := newFabric(t, s)
			old, now := time.Now().AddDate(0, 0, -3).Truncate(time.Hour), time.Now().Truncate(time.Hour)
			f.rows(old, eventBlockSize, time.Second, retained1, 900)
			f.rows(now, 3*eventBlockSize+25, time.Second, retained1, 900)
			f.publish()
			held := s.readView()
			before := snapshotDigest(t, held)
			if len(held.events.blocks) != 4 || len(held.events.tail) != 25 || held.events.hasFloor {
				t.Fatalf("fixture has %d blocks and %d tail rows", len(held.events.blocks), len(held.events.tail))
			}
			live, bytes, tail := len(f.x.event.blocks), f.x.event.bytes(), len(f.x.event.tail)
			step(env{f, s, old, now})
			if e := f.x.event; len(e.blocks) == live && e.bytes() == bytes && len(e.tail) == tail {
				t.Fatalf("%s left the live index untouched", name)
			}
			if snapshotDigest(t, held) != before {
				t.Fatalf("%s changed a published snapshot", name)
			}
			if s.readView().version <= held.version {
				t.Fatal("the version did not advance")
			}
		})
	}
}
