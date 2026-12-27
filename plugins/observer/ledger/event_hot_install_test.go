package ledger

import (
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func sideRig(t *testing.T, mib int64, origin uint8) *rig {
	t.Helper()
	g := newRig(t, mib)
	g.e.origin = origin
	return g
}

func sortedUnion(t *testing.T, sides ...*eventIndex) []eventRow {
	t.Helper()
	var all []eventRow
	for _, e := range sides {
		all = append(all, eventRowsOf(t, e)...)
	}
	slices.SortFunc(all, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
	return all
}

func sameKeys(t *testing.T, got, want []eventRow) {
	t.Helper()
	got = slices.Clone(got)
	slices.SortFunc(got, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
	if len(got) != len(want) {
		t.Fatalf("%d rows, want %d", len(got), len(want))
	}
	for i := range got {
		if compareKey(nil, got[i].key(), want[i].key()) != 0 {
			t.Fatalf("row %d is %+v, want %+v", i, got[i].key(), want[i].key())
		}
	}
}

func hasBlock(e *eventIndex, b *eventBlock) bool {
	return slices.Contains(e.blocks, b)
}

func TestEventHotInstallMerge(t *testing.T) {
	t.Parallel()
	later := rigBase.Add(100000 * time.Second)
	t.Run("sealed history, reset-era active events and shared leading dimensions", func(t *testing.T) {
		h, a := sideRig(t, 64, originHistory), sideRig(t, 64, originActive)
		h.fill(eventBlockSize+88, rigBase, 30)
		a.fill(eventBlockSize+40, rigBase, 30)
		moved := slices.Clone(h.e.blocks)
		want := sortedUnion(t, h.e, a.e)
		a.e.install(h.e)
		if a.fails != 0 || a.e.defect {
			t.Fatal("the merge was reported as a defect")
		}
		got := eventRowsOf(t, a.e)
		sameKeys(t, slices.Clone(got), want)
		for _, b := range moved {
			if !hasBlock(a.e, b) {
				t.Fatal("a history block was re-encoded instead of transferred")
			}
		}
		for i := 1; i < len(got); i++ {
			prev, cur := got[i-1], got[i]
			if prev.Record.At.Equal(cur.Record.At) && prev.Record.AccountChange.Order == cur.Record.AccountChange.Order && prev.Origin >= cur.Origin {
				t.Fatalf("rows %d and %d share their leading dimensions but are not history-first", i-1, i)
			}
		}
		if a.e.trimmed || a.e.trimmedCount != 0 || a.e.count() != len(want) {
			t.Fatalf("a lossless merge changed the counts: %d of %d", a.e.count(), len(want))
		}
	})
	t.Run("trimmed history into an untrimmed active side", func(t *testing.T) {
		h, a := sideRig(t, 1, originHistory), sideRig(t, 64, originActive)
		h.fill(3000, rigBase, 400)
		a.fill(100, later, 30)
		if !h.e.trimmed || h.e.trimmedCount == 0 {
			t.Fatal("the history fixture was not trimmed")
		}
		count, floor := h.e.trimmedCount, h.e.floor
		total := h.e.count() + a.e.count()
		a.e.install(h.e)
		if !a.e.trimmed || a.e.trimmedCount != count || compareKey(nil, a.e.floor, floor) != 0 || a.e.count()+int(a.e.trimmedCount) != total+int(count) { //nolint:gosec
			t.Fatalf("trimmed %v count %d, expected %d", a.e.trimmed, a.e.trimmedCount, count)
		}
	})
	t.Run("trimmed active side takes an untrimmed history", func(t *testing.T) {
		h, a := sideRig(t, 64, originHistory), sideRig(t, 1, originActive)
		h.fill(200, rigBase, 30)
		a.fill(3000, later, 400)
		if !a.e.trimmed {
			t.Fatal("the active fixture was not trimmed")
		}
		count, floor := a.e.trimmedCount, a.e.floor
		a.e.install(h.e)
		if !a.e.trimmed || a.e.trimmedCount != count || compareKey(nil, a.e.floor, floor) != 0 {
			t.Fatalf("count %d, expected %d", a.e.trimmedCount, count)
		}
	})
	t.Run("both sides trimmed add counts and take the larger floor", func(t *testing.T) {
		h, a := sideRig(t, 1, originHistory), sideRig(t, 1, originActive)
		h.fill(3000, rigBase, 400)
		a.fill(3000, later, 400)
		hc, ac := h.e.trimmedCount, a.e.trimmedCount
		if hc == 0 || ac == 0 || compareKey(nil, a.e.floor, h.e.floor) <= 0 {
			t.Fatal("the fixture does not trim both sides")
		}
		floor := a.e.floor
		a.e.install(h.e)
		if a.e.trimmedCount < hc+ac || compareKey(nil, a.e.floor, floor) < 0 {
			t.Fatalf("count %d from %d and %d", a.e.trimmedCount, hc, ac)
		}
	})
	t.Run("the larger floor wins on whichever side holds it", func(t *testing.T) {
		for _, activeLater := range []bool{true, false} {
			hFrom, aFrom := rigBase, later
			if !activeLater {
				hFrom, aFrom = later, rigBase
			}
			h, a := sideRig(t, 1, originHistory), sideRig(t, 1, originActive)
			h.fill(3000, hFrom, 400)
			a.fill(3000, aFrom, 400)
			if !h.e.trimmed || !a.e.trimmed {
				t.Fatal("the fixture does not trim both sides")
			}
			want, other := a.e.floor, h.e.floor
			if !activeLater {
				want, other = h.e.floor, a.e.floor
			}
			total := h.e.trimmedCount + a.e.trimmedCount
			a.e.limit = 64 << 20
			a.e.install(h.e)
			if compareKey(nil, a.e.floor, want) != 0 || compareKey(nil, a.e.floor, other) == 0 || a.e.trimmedCount != total {
				t.Fatalf("active later %v: floor %+v, count %d of %d", activeLater, a.e.floor, a.e.trimmedCount, total)
			}
		}
	})
	t.Run("a hot reload between history and install trims like the stepwise run", func(t *testing.T) {
		build := func() (*eventIndex, *eventIndex) {
			h, a := sideRig(t, 64, originHistory), sideRig(t, 64, originActive)
			h.fill(3000, rigBase, 400)
			a.fill(300, later, 400)
			return h.e, a.e
		}
		h1, direct := build()
		direct.limit = 1 << 20
		direct.install(h1)
		h2, stepwise := build()
		stepwise.install(h2)
		stepwise.hot(1)
		if direct.bytes() > direct.limit || !direct.trimmed {
			t.Fatalf("the install did not trim to the new limit: %d bytes", direct.bytes())
		}
		if direct.trimmedCount != stepwise.trimmedCount || compareKey(nil, direct.floor, stepwise.floor) != 0 || len(direct.blocks) != len(stepwise.blocks) || len(direct.tail) != len(stepwise.tail) {
			t.Fatalf("direct %d/%d, stepwise %d/%d", direct.trimmedCount, len(direct.blocks), stepwise.trimmedCount, len(stepwise.blocks))
		}
	})
	t.Run("sealed history block with two non-empty tails decodes nothing", func(t *testing.T) {
		h, a := sideRig(t, 64, originHistory), sideRig(t, 64, originActive)
		h.fill(eventBlockSize+88, rigBase, 30)
		a.fill(100, rigBase, 30)
		if len(h.e.blocks) != 1 || len(h.e.tail) != 88 || len(a.e.tail) != 100 {
			t.Fatal("fixture shape")
		}
		want := sortedUnion(t, h.e, a.e)
		hm := h.e.meter
		decoded, histSealed := hm.decodedBlocks.Load(), hm.sealedRecOps.Load()
		d := a.measure(func() { a.e.install(h.e) })
		if hm.sealedRecOps.Load() != histSealed || hm.decodedBlocks.Load() != decoded || a.e.meter.decodedBlocks.Load() != 0 || d.sealed != 0 {
			t.Fatalf("a sealed block was read: sealed %d", d.sealed)
		}
		if d.rec < 1 || d.rec > boundInstall*eventBlockSize {
			t.Fatalf("recOps %d outside [1, %d]", d.rec, boundInstall*eventBlockSize)
		}
		sameKeys(t, eventRowsOf(t, a.e), want)
		moved := a.e.blocks[0]
		v := a.snap()
		before := a.e.meter.sealedRecOps.Load()
		if _, err := v.readEvents(ledgerapi.Window{}, ""); err != nil || a.e.meter.sealedRecOps.Load()-before != uint64(moved.count) { //nolint:gosec
			t.Fatalf("a read of the installed block was metered as %d records: %v", a.e.meter.sealedRecOps.Load()-before, err)
		}
	})
	t.Run("a history block wholly below the active floor stays unseen and undecoded", func(t *testing.T) {
		h, a := sideRig(t, 64, originHistory), sideRig(t, 1, originActive)
		h.fill(eventBlockSize, rigBase, 30)
		a.fill(3000, later, 400)
		if !a.e.trimmed || compareKey(nil, h.e.blocks[0].last, a.e.floor) > 0 {
			t.Fatal("the history block is not below the floor")
		}
		old := h.e.blocks[0]
		a.e.install(h.e)
		if !hasBlock(a.e, old) {
			t.Fatal("the block vanished")
		}
		v := a.snap()
		if v.events.hasFirst && compareKey(nil, v.events.first, old.last) <= 0 {
			t.Fatal("the first visible key points into the hidden block")
		}
		relevant := uint64(0)
		for _, b := range v.events.blocks {
			if b == old && v.eventBlockRelevant(b, ledgerapi.Window{}) {
				t.Fatal("the hidden block is relevant to a query")
			}
			if v.eventBlockRelevant(b, ledgerapi.Window{}) {
				relevant++
			}
		}
		decoded := a.e.meter.decodedBlocks.Load()
		got, err := v.readEvents(ledgerapi.Window{}, "")
		if err != nil || len(got) == 0 || got[0].At.Before(later) {
			t.Fatalf("hidden rows were returned: %v", err)
		}
		if delta := a.e.meter.decodedBlocks.Load() - decoded; delta != relevant || relevant == 0 {
			t.Fatalf("the read decoded %d blocks, %d are relevant", delta, relevant)
		}
	})
}

func TestEventHotInstallEqualsReplayWithoutTrim(t *testing.T) {
	dir := func() string {
		d := t.TempDir()
		writeDayFile(t, d, time.Now().Truncate(time.Hour), 2*eventBlockSize+37, 10)
		return d
	}
	open := func(d string) *store {
		s, _, err := acquire(config{Dir: d, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { release(s) })
		return s
	}
	first := open(dir())
	scanned(t, first)
	want := visibleIdentity(t, first)
	recovered := open(dir())
	scanned(t, recovered)
	appendCommand(t, recovered, &item{kind: itemReset})
	recovered.flush()
	if err := recovered.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	recovered.flush()
	if got := visibleIdentity(t, recovered); got != want {
		t.Fatal("the recovery path rebuilt a different index")
	}
	if err := recovered.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	recovered.flush()
	if total := query(t, recovered, ledgerapi.Request{Kind: "events"}).Total; total != 2*eventBlockSize+37 {
		t.Fatalf("a second install without a reset counted %d events", total)
	}
}

func TestEventHotInstallThatTrimsEveryBlockStaysWithinTheBound(t *testing.T) {
	h, a := newRig(t, 8), newRig(t, 1)
	a.e.origin = originActive
	for i := range 6 {
		g := a
		if i%2 == 1 {
			g = h
		}
		for j := range eventBlockSize {
			r := changeAt(rigBase.Add(time.Duration(i)*time.Hour+time.Duration(j)*time.Second), uint64(j+1), 20)
			if i == 5 {
				r.AccountID = noise(3100, uint64(j+1))
			}
			g.add(r)
		}
	}
	h.fill(256, rigBase.Add(-time.Hour), 20)
	a.fill(256, rigBase.Add(-time.Hour), 20)
	if len(h.e.blocks) != 3 || len(a.e.blocks) != 3 || h.e.trimmed || a.e.trimmed || h.e.blocks[2].self() <= a.e.limit {
		t.Fatalf("fixture: %d history blocks, %d active blocks, last history block %d bytes over a limit of %d", len(h.e.blocks), len(a.e.blocks), h.e.blocks[2].self(), a.e.limit)
	}
	for i := range 3 {
		if !h.e.blocks[i].last.at.After(a.e.blocks[i].last.at) || (i > 0 && !a.e.blocks[i].last.at.After(h.e.blocks[i-1].last.at)) {
			t.Fatalf("block %d: the last keys do not interleave", i)
		}
	}
	got := a.measure(func() { a.e.install(h.e) })
	if a.e.trimmedCount != 7*eventBlockSize || len(a.e.blocks) != 0 || a.fails != 1 || got.rec != 2*eventBlockSize {
		t.Fatalf("installed with %d trimmed, %d blocks, %d failures, %d record operations", a.e.trimmedCount, len(a.e.blocks), a.fails, got.rec)
	}
	boundSample{"install trims all seven", 6, 7, 0, got, correctedBound("install", 6, 1)}.check(t)
}

func (g *rig) blockAt(offset time.Duration) {
	for j := range eventBlockSize {
		g.add(changeAt(rigBase.Add(offset+time.Duration(j)*time.Second), uint64(j+1), 20))
	}
}

func (g *rig) bigAt(offset time.Duration) {
	r := changeAt(rigBase.Add(offset), 1, 0)
	r.AccountID = repeatByte('x', 1200<<10)
	g.add(r)
}

func TestEventHotInstallCountsEachBlockReadAndMove(t *testing.T) {
	hours := func(h ...int) []time.Duration {
		var out []time.Duration
		for _, n := range h {
			out = append(out, time.Duration(n)*time.Hour)
		}
		return out
	}
	for _, c := range []struct {
		name     string
		h, a     []time.Duration
		blockOps uint64
		cmpOps   uint64
	}{
		{"interleaved", hours(0, 2), hours(1, 3), 7, 3},
		{"history first", hours(0, 1), hours(2, 3), 6, 2},
		{"active first", hours(2, 3), hours(0, 1), 6, 2},
		{"empty history", nil, hours(0, 1), 2, 0},
		{"empty active", hours(0, 1), nil, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, a := newRig(t, 64), newRig(t, 64)
			a.e.origin = originActive
			for _, o := range c.h {
				h.blockAt(o)
			}
			for _, o := range c.a {
				a.blockAt(o)
			}
			got := a.measure(func() { a.e.install(h.e) })
			if len(a.e.blocks) != len(c.h)+len(c.a) || len(a.e.tail) != 0 || got != (opDelta{c.blockOps, 0, c.cmpOps, 0}) {
				t.Fatalf("%d blocks, %d tail rows, measured %+v; want block %d, rec 0, cmp %d", len(a.e.blocks), len(a.e.tail), got, c.blockOps, c.cmpOps)
			}
		})
	}
}

func TestEventHotInstallPlacesOversizedBlocksAmongBothHistories(t *testing.T) {
	for _, fromHistory := range []bool{true, false} {
		for i, at := range []time.Duration{-10 * time.Minute, 30 * time.Minute, 90 * time.Minute, 150 * time.Minute, 4 * time.Hour} {
			h, a := newRig(t, 8), newRig(t, 8)
			a.e.origin = originActive
			h.blockAt(0)
			h.blockAt(2 * time.Hour)
			a.blockAt(time.Hour)
			a.blockAt(3 * time.Hour)
			if fromHistory {
				h.bigAt(at)
			} else {
				a.bigAt(at)
			}
			a.e.limit = eventLimit(1)
			a.e.install(h.e)
			big, rows := -1, 0
			for n, b := range a.e.blocks {
				rows += b.count
				if b.count == 1 {
					big = n
				}
				if n > 0 && compareKey(nil, a.e.blocks[n-1].last, b.last) > 0 {
					t.Fatalf("history %v, offset %v: block %d is out of key order", fromHistory, at, n)
				}
			}
			if len(a.e.blocks) != 5 || big != i || rows != 4*eventBlockSize+1 || a.e.trimmed || a.fails != 0 {
				t.Fatalf("history %v, offset %v: %d blocks, oversized block at %d (want %d), %d rows", fromHistory, at, len(a.e.blocks), big, i, rows)
			}
		}
	}
}

func TestEventHotSealingSeveralOversizedRecordsCountsEachBlockOperation(t *testing.T) {
	g := newRig(t, 8)
	g.blockAt(0)
	g.bigAt(time.Hour)
	g.bigAt(2 * time.Hour)
	if len(g.e.blocks) != 1 || len(g.e.tail) != 2 {
		t.Fatalf("fixture: %d blocks, %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	got := g.measure(func() { g.e.hot(1) })
	if len(g.e.blocks) != 3 || len(g.e.tail) != 0 || got != (opDelta{6, 4, 1, 0}) {
		t.Fatalf("%d blocks, %d tail rows, measured %+v; want block 6, rec 4, cmp 1", len(g.e.blocks), len(g.e.tail), got)
	}
}

func TestEventHotPruneCountsOnlyTheSpansAndMovesItPerforms(t *testing.T) {
	g := newRig(t, 64)
	day := 24 * time.Hour
	for i := range 2 {
		for j := range eventBlockSize {
			g.add(changeAt(rigBase.Add(time.Duration(i)*30*day+time.Duration(j%3)*day+time.Duration(j)*time.Second), uint64(j+1), 20))
		}
	}
	cut, gone := dayOf(rigBase.Add(30*day)), g.off+10
	for j := range 3 {
		g.add(changeAt(rigBase.Add(40*day+time.Duration(j)*time.Second), uint64(j+1), 20))
	}
	if len(g.e.blocks) != 2 || len(g.e.tail) != 3 || len(g.e.blocks[0].spans) != 3 || len(g.e.blocks[1].spans) != 3 {
		t.Fatalf("fixture: %d blocks, %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	got := g.measure(func() {
		g.e.prune(func(d string, _ uint64, _ int, offset int64) bool { return d >= cut && offset != gone })
	})
	if len(g.e.blocks) != 1 || len(g.e.tail) != 2 || got != (opDelta{7, 5, 0, 0}) {
		t.Fatalf("%d blocks, %d tail rows, measured %+v; want block 7, rec 5", len(g.e.blocks), len(g.e.tail), got)
	}
}

func TestEventHotAddCountsTheFloorReadAndTheRowsItMoves(t *testing.T) {
	g := newRig(t, 64)
	for i := range 5 {
		g.add(changeAt(rigBase.Add(time.Duration(i)*time.Minute), uint64(i+1), 20))
	}
	late := g.measure(func() { g.add(changeAt(rigBase.Add(90*time.Second), 9, 20)) })
	last := g.measure(func() { g.add(changeAt(rigBase.Add(time.Hour), 10, 20)) })
	if len(g.e.tail) != 7 || late.rec != 4 || last.rec != 1 || last.cmp != 1 || late.block != 0 || last.block != 0 {
		t.Fatalf("%d tail rows; a late insert measured %+v and an append %+v", len(g.e.tail), late, last)
	}
	g.e.floor, g.e.hasFloor = g.e.tail[1].key, true
	below := g.measure(func() { g.add(changeAt(rigBase, 11, 20)) })
	above := g.measure(func() { g.add(changeAt(rigBase.Add(2*time.Hour), 12, 20)) })
	if below != (opDelta{1, 0, 1, 0}) || above.block != 1 || above.cmp != 2 || above.rec != 1 || g.e.trimmedCount != 1 {
		t.Fatalf("below the floor %+v, above it %+v, %d trimmed", below, above, g.e.trimmedCount)
	}
}

func TestEventHotSealedReadMetersTheRecordsDecoded(t *testing.T) {
	g := newRig(t, 64)
	g.blockAt(0)
	b := g.e.blocks[0]
	before := g.e.meter.sealedRecOps.Load()
	if rows, err := b.rows(); err != nil || len(rows) != eventBlockSize || g.e.meter.sealedRecOps.Load()-before != eventBlockSize {
		t.Fatalf("a good block of %d rows was metered as %d (%v)", len(rows), g.e.meter.sealedRecOps.Load()-before, err)
	}
	b.count = 700
	before = g.e.meter.sealedRecOps.Load()
	if _, err := b.rows(); err == nil || g.e.meter.sealedRecOps.Load()-before != eventBlockSize {
		t.Fatalf("a block that decodes to %d rows was metered as %d (%v)", eventBlockSize, g.e.meter.sealedRecOps.Load()-before, err)
	}
}

func TestEventHotInstallCountsTheSearchesForNewBlocks(t *testing.T) {
	for _, c := range []struct {
		name     string
		at       time.Duration
		blockOps uint64
		cmpOps   uint64
	}{
		{"newest", 4 * time.Hour, 11, 5},
		{"oldest", -time.Hour, 13, 7},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, a := newRig(t, 8), newRig(t, 1)
			a.e.origin = originActive
			h.blockAt(0)
			h.blockAt(2 * time.Hour)
			a.blockAt(time.Hour)
			a.blockAt(3 * time.Hour)
			h.bigAt(c.at)
			got := a.measure(func() { a.e.install(h.e) })
			if len(a.e.blocks) != 5 || len(a.e.tail) != 0 || got != (opDelta{c.blockOps, 2, c.cmpOps, 0}) {
				t.Fatalf("%d blocks, %d tail rows, measured %+v; want block %d, rec 2, cmp %d", len(a.e.blocks), len(a.e.tail), got, c.blockOps, c.cmpOps)
			}
		})
	}
}
