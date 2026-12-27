package ledger

import (
	"encoding/json"
	"math/bits"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var rigBase = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func eventRowsOf(t *testing.T, e *eventIndex) []eventRow {
	t.Helper()
	var rows []eventRow
	for _, b := range e.blocks {
		got, err := b.rows()
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, got...)
	}
	return append(rows, tailRowsOf(t, e.tail)...)
}

func tailRowOf(t testing.TB, r eventRow) tailRow {
	t.Helper()
	raw, err := json.Marshal(&r)
	if err != nil {
		t.Fatal(err)
	}
	return tailRow{key: r.key(), day: r.Day, generation: r.Generation, segment: r.Segment, offset: r.Offset, raw: raw}
}

func tailRowsOf(t testing.TB, tail []tailRow) []eventRow {
	t.Helper()
	rows := make([]eventRow, 0, len(tail))
	for i := range tail {
		r, err := tail[i].decode()
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	return rows
}

func noise(n int, seed uint64) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	rng := rand.New(rand.NewPCG(seed, 7)) //nolint:gosec
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[rng.IntN(len(alphabet))]
	}
	return string(out)
}

func changeAt(at time.Time, order uint64, pad int) contract.Record {
	return contract.Record{Kind: contract.RecordAccountChange, At: at, AccountID: "acct", ProcessStart: rigBase, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Order: order, Reason: noise(pad, order+1)}}
}

func processAt(at, start time.Time, phase contract.ProcessPhase) contract.Record {
	return contract.Record{Kind: contract.RecordProcess, At: at, ProcessStart: start, Process: &contract.ProcessRecord{Phase: phase, Version: "test"}}
}

func dayOf(at time.Time) string {
	return at.Local().Format(dayLayout)
}

type rig struct {
	t     *testing.T
	e     *eventIndex
	fails int
	off   int64
	seq   uint64
}

func newRig(t *testing.T, mib int64, mutate ...func(*config)) *rig {
	t.Helper()
	g := &rig{t: t}
	c := config{IndexMaxEventsMiB: mib}
	for _, m := range mutate {
		m(&c)
	}
	g.e = newEventIndex(c, func(bool) { g.fails++ })
	return g
}

func (g *rig) add(r contract.Record) {
	g.off += 10
	g.e.add(&indexedEvent{Record: r, day: dayOf(r.At), generation: 1, offset: g.off})
}

func (g *rig) fill(n int, from time.Time, pad int) {
	for range n {
		g.seq++
		g.add(changeAt(from.Add(time.Duration(g.seq)*time.Second), g.seq, pad)) //nolint:gosec
	}
}

func (g *rig) snap() snapshot {
	g.t.Helper()
	days := map[string]dayState{}
	for _, r := range eventRowsOf(g.t, g.e) {
		days[r.Day] = dayState{generation: 1, bases: map[int]int64{0: 0}}
	}
	v := snapshot{days: days}
	events, err := g.e.view(v.retained)
	if err != nil {
		g.t.Fatal(err)
	}
	v.events = events
	return v
}

type opDelta struct{ block, rec, cmp, sealed uint64 }

func (g *rig) measure(f func()) opDelta {
	m := g.e.meter
	b, r, s, c := m.blockOps.Load(), m.recOps.Load(), m.sealedRecOps.Load(), m.cmpOps.Load()
	f()
	return opDelta{m.blockOps.Load() - b, m.recOps.Load() - r, m.cmpOps.Load() - c, m.sealedRecOps.Load() - s}
}

func keyFor(at time.Time, order uint64, origin uint8, n uint64) eventKey {
	r := eventRow{Record: changeAt(at, order, 0), Origin: origin, Seq: n}
	return r.key()
}

func TestEventHotKeyOrder(t *testing.T) {
	start := rigBase
	stopRow := eventRow{Record: processAt(rigBase, start, contract.ProcessStopped)}
	startRow := eventRow{Record: processAt(rigBase, start, contract.ProcessStarted)}
	changeRow := eventRow{Record: changeAt(rigBase, 0, 0)}
	oldStop := eventRow{Record: processAt(rigBase, start.Add(-time.Hour), contract.ProcessStopped)}
	cases := []struct {
		name string
		a, b eventKey
		want int
	}{
		{"at dominates", keyFor(rigBase, 9, 1, 9), keyFor(rigBase.Add(time.Nanosecond), 0, 0, 0), -1},
		{"process before change at the same instant", startRow.key(), changeRow.key(), -1},
		{"start before stop", startRow.key(), stopRow.key(), -1},
		{"order within rank", keyFor(rigBase, 1, 1, 5), keyFor(rigBase, 2, 0, 0), -1},
		{"seq decides the rest", keyFor(rigBase, 1, 1, 5), keyFor(rigBase, 1, 1, 6), -1},
		{"origin before n", keyFor(rigBase, 1, 0, 99), keyFor(rigBase, 1, 1, 0), -1},
		{"equal keys", keyFor(rigBase, 1, 1, 5), keyFor(rigBase, 1, 1, 5), 0},
		{"older process start first", oldStop.key(), startRow.key(), -1},
	}
	for _, c := range cases {
		if got := compareKey(nil, c.a, c.b); got != c.want {
			t.Errorf("%s: compare %d, want %d", c.name, got, c.want)
		}
		if got := compareKey(nil, c.b, c.a); got != -c.want {
			t.Errorf("%s reversed: compare %d, want %d", c.name, got, -c.want)
		}
	}
}

func TestEventHotSeqDomainsNeverCollide(t *testing.T) {
	history, active := newRig(t, 64), newRig(t, 64)
	active.e.origin = originActive
	history.e.next = 1000
	twin := changeAt(rigBase, 1, 3)
	for _, g := range []*rig{history, active} {
		g.add(twin)
		g.add(twin)
	}
	hk := eventRowsOf(t, history.e)
	ak := eventRowsOf(t, active.e)
	if len(hk) != 2 || len(ak) != 2 {
		t.Fatalf("duplicate real records were merged: %d and %d", len(hk), len(ak))
	}
	for _, h := range hk {
		for _, a := range ak {
			if compareKey(nil, h.key(), a.key()) >= 0 {
				t.Fatalf("history key %+v is not below active key %+v", h.key(), a.key())
			}
		}
	}
	active.e.install(history.e)
	merged := eventRowsOf(t, active.e)
	seen := map[eventSeq]bool{}
	for _, r := range merged {
		if seen[eventSeq{r.Origin, r.Seq}] {
			t.Fatalf("duplicate sequence %d/%d after installing", r.Origin, r.Seq)
		}
		seen[eventSeq{r.Origin, r.Seq}] = true
	}
	if len(merged) != 4 || !slices.IsSortedFunc(merged, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) }) {
		t.Fatalf("merged tail has %d rows or is unsorted", len(merged))
	}
	active.e.reset()
	active.add(twin)
	if got := active.e.tail[0].key.seq.n; got != 0 || active.e.tail[0].key.seq.origin != originActive {
		t.Fatalf("after reset the active sequence restarted at %d/%d", active.e.tail[0].key.seq.origin, got)
	}
}

func TestEventHotBlockLayout(t *testing.T) {
	g := newRig(t, 64)
	g.fill(3*eventBlockSize+17, rigBase, 40)
	if len(g.e.blocks) != 3 || len(g.e.tail) != 17 {
		t.Fatalf("%d blocks and %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	if !slices.IsSortedFunc(g.e.tail, func(a, b tailRow) int { return compareKey(nil, a.key, b.key) }) {
		t.Fatal("tail is not ordered by key")
	}
	for i, b := range g.e.blocks {
		rows, err := b.rows()
		if err != nil {
			t.Fatal(err)
		}
		if b.count != eventBlockSize || len(rows) != b.count {
			t.Fatalf("block %d holds %d rows with count %d", i, len(rows), b.count)
		}
		if compareKey(nil, b.first, rows[0].key()) != 0 || compareKey(nil, b.last, rows[len(rows)-1].key()) != 0 {
			t.Fatalf("block %d first/last do not match its rows", i)
		}
		if !slices.IsSortedFunc(rows, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) }) {
			t.Fatalf("block %d is not ordered by key", i)
		}
		offsets := map[dayVersion][2]int64{}
		for _, r := range rows {
			v := dayVersion{r.Day, r.Generation, r.Segment}
			span, ok := b.spans[v]
			if !ok || r.Offset < span.firstOffset || r.Offset > span.lastOffset {
				t.Fatalf("block %d row at offset %d is outside its source span %+v", i, r.Offset, span)
			}
			cur, seen := offsets[v]
			offsets[v] = [2]int64{r.Offset, r.Offset}
			if seen {
				offsets[v] = [2]int64{min(cur[0], r.Offset), max(cur[1], r.Offset)}
			}
		}
		for v, span := range b.spans {
			if got := offsets[v]; got[0] != span.firstOffset || got[1] != span.lastOffset {
				t.Fatalf("block %d span %+v is not attained by its rows %v", i, span, got)
			}
		}
	}
	v := g.snap()
	window := func(from, to int) ledgerapi.Window {
		return ledgerapi.Window{From: rigBase.Add(time.Duration(from) * time.Second), Until: rigBase.Add(time.Duration(to) * time.Second)}
	}
	for _, c := range []struct {
		name     string
		w        ledgerapi.Window
		decoded  uint64
		wantRows int
	}{
		{"inside one block", window(10, 20), 1, 10},
		{"across two blocks", window(eventBlockSize-5, eventBlockSize+5), 2, 10},
		{"disjoint", window(100000, 100010), 0, 0},
	} {
		before := g.e.meter.decodedBlocks.Load()
		got, err := v.readEvents(c.w, "")
		if err != nil || len(got) != c.wantRows || g.e.meter.decodedBlocks.Load()-before != c.decoded {
			t.Errorf("%s: %d rows (%v), %d blocks decoded", c.name, len(got), err, g.e.meter.decodedBlocks.Load()-before)
		}
	}
}

func TestEventHotMeters(t *testing.T) {
	t.Parallel()
	g := newRig(t, 1)
	independent := func() int64 {
		total := int64(0)
		for _, b := range g.e.blocks {
			total += int64(len(b.data)) + eventMetaBase + eventMetaPerSpan*int64(len(b.spans))
		}
		for _, r := range g.e.tail {
			total += r.size()
		}
		return total
	}
	check := func(step string) {
		t.Helper()
		if g.e.bytes() != independent() {
			t.Fatalf("%s: meter %d, independent %d", step, g.e.bytes(), independent())
		}
	}
	g.fill(eventBlockSize+30, rigBase, 400)
	check("write and seal")
	retainNone := func(string, uint64, int, int64) bool { return false }
	other := newRig(t, 64)
	other.fill(eventBlockSize+10, rigBase.Add(-24*time.Hour), 400)
	g.e.install(other.e)
	check("install")
	g.e.hot(4)
	check("hot reload")
	g.fill(40*eventBlockSize, rigBase.Add(time.Hour), 600)
	check("trimmed by writes")
	g.e.prune(retainNone)
	check("retention deletion")
	if g.e.bytes() != 0 {
		t.Fatalf("nothing is retained but %d bytes remain", g.e.bytes())
	}
	g.e.reset()
	check("reset")
}

type shape struct {
	g        *rig
	block    *eventBlock
	selfSize int64
	tailSize int64
	limit    int64
}

func buildShape(t *testing.T, pad int) *shape {
	t.Helper()
	g := newRig(t, 64)
	g.fill(eventBlockSize, rigBase, pad)
	if len(g.e.blocks) != 1 || len(g.e.tail) != 0 {
		t.Fatalf("fixture produced %d blocks and %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	b := g.e.blocks[0]
	return &shape{g: g, block: b, selfSize: b.self(), limit: b.self() + b.self()/4}
}

func (s *shape) growTail(target int64, from time.Time) {
	for s.g.e.tailBytes < target {
		s.g.fill(1, from, 3000)
	}
	s.tailSize = s.g.e.tailBytes
}

func (s *shape) assertDropped(t *testing.T, name string) {
	t.Helper()
	e := s.g.e
	if e.bytes() > e.limit || len(e.blocks) != 0 {
		t.Fatalf("%s: terminal bytes %d with limit %d and %d blocks", name, e.bytes(), e.limit, len(e.blocks))
	}
	if !e.hasFloor || compareKey(nil, e.floor, s.block.last) != 0 || e.trimmedCount != uint64(s.block.count) || !e.trimmed { //nolint:gosec
		t.Fatalf("%s: floor %+v count %d trimmed %v", name, e.floor, e.trimmedCount, e.trimmed)
	}
	if s.g.fails != 0 {
		t.Fatalf("%s: %d failures for a legal block", name, s.g.fails)
	}
}

func TestEventHotTrimTotalMeterTerminal(t *testing.T) {
	probe := buildShape(t, 1200)
	if probe.selfSize+probe.limit/2 <= probe.limit {
		t.Fatal("the fixture cannot exceed the limit with a half-limit tail")
	}
	build := func(prepare func(*shape)) *shape {
		s := buildShape(t, 1200)
		prepare(s)
		return s
	}
	t.Run("entries", func(t *testing.T) {
		s := build(func(s *shape) { s.g.e.limit = s.limit })
		s.g.seq += 1000000
		before := s.g.e.trimmedCount
		s.growTail(s.limit/2, rigBase.Add(48*time.Hour))
		if before != 0 {
			t.Fatal("fixture trimmed early")
		}
		s.tailSize = s.g.e.tailBytes
		s.assertDropped(t, "entries")
	})
	t.Run("hot reload", func(t *testing.T) {
		s := build(func(_ *shape) {})
		s.growTail(s.limit/2, rigBase.Add(48*time.Hour))
		s.g.e.limit = s.limit
		s.g.e.trim()
		s.assertDropped(t, "hot reload")
	})
	t.Run("install", func(t *testing.T) {
		s := build(func(_ *shape) {})
		active := newRig(t, 64)
		active.e.origin = originActive
		active.e.limit = s.limit
		active.seq = s.g.seq
		active.fill(1, rigBase.Add(48*time.Hour), 3000)
		for active.e.tailBytes < s.limit/2 {
			active.fill(1, rigBase.Add(48*time.Hour), 3000)
		}
		active.e.install(s.g.e)
		s.g = active
		s.assertDropped(t, "install")
	})
	t.Run("oldest block goes first", func(t *testing.T) {
		g := newRig(t, 64)
		g.fill(2*eventBlockSize, rigBase, 1200)
		g.e.limit = g.e.blocks[0].self() + g.e.blocks[1].self()/2
		first, second := g.e.blocks[0], g.e.blocks[1]
		g.e.trim()
		if len(g.e.blocks) != 1 || g.e.blocks[0] != second || compareKey(nil, g.e.floor, first.last) != 0 || g.fails != 0 {
			t.Fatalf("%d blocks left, floor %+v, %d failures", len(g.e.blocks), g.e.floor, g.fails)
		}
	})
	t.Run("metadata alone pushes the total over", func(t *testing.T) {
		s := buildShape(t, 1200)
		s.growTail(2000, rigBase.Add(48*time.Hour))
		data, meta, tail := int64(len(s.block.data)), s.block.meta(), s.g.e.tailBytes
		s.g.e.limit = data + tail + meta/2
		if data+tail > s.g.e.limit || s.g.e.limit >= data+meta+tail || data+meta > s.g.e.limit {
			t.Fatalf("fixture does not isolate the metadata: data %d meta %d tail %d limit %d", data, meta, tail, s.g.e.limit)
		}
		s.g.e.trim()
		s.assertDropped(t, "metadata")
		if s.g.e.bytes() != tail {
			t.Fatalf("terminal total %d, tail %d", s.g.e.bytes(), tail)
		}
	})
	t.Run("above the low water but under the limit nothing is trimmed", func(t *testing.T) {
		s := buildShape(t, 1200)
		s.g.e.limit = s.selfSize + s.selfSize/10
		s.g.e.trim()
		if len(s.g.e.blocks) != 1 || s.g.e.hasFloor || s.g.e.trimmed || s.g.e.trimmedCount != 0 {
			t.Fatal("a total between the low water and the limit was trimmed")
		}
	})
}

func TestEventHotTrimTerminalStates(t *testing.T) {
	t.Run("unfilled tail over the limit is sealed", func(t *testing.T) {
		g := newRig(t, 1)
		for len(g.e.blocks) == 0 {
			g.fill(1, rigBase, 3000)
		}
		if len(g.e.blocks) != 1 || len(g.e.tail) != 0 || g.e.bytes() > g.e.limit || g.fails != 0 || g.e.trimmed {
			t.Fatalf("%d blocks, %d tail, bytes %d, %d failures", len(g.e.blocks), len(g.e.tail), g.e.bytes(), g.fails)
		}
	})
	t.Run("tail between the low water and the limit is left alone", func(t *testing.T) {
		g := newRig(t, 1)
		for g.e.tailBytes < 900<<10 {
			g.fill(1, rigBase, 3000)
		}
		if len(g.e.blocks) != 0 || g.e.trimmed || g.e.bytes() <= g.e.lowWater() {
			t.Fatalf("%d blocks, bytes %d", len(g.e.blocks), g.e.bytes())
		}
	})
	huge := func(payload string) contract.Record {
		r := changeAt(rigBase, 1, 0)
		r.AccountChange.Reason = payload
		return r
	}
	t.Run("one compressible record over the limit is kept", func(t *testing.T) {
		g := newRig(t, 1)
		g.add(huge(strings.Repeat("x", 3<<20)))
		if len(g.e.blocks) != 1 || g.e.blocks[0].self() > g.e.limit || g.fails != 0 || g.e.trimmed || g.e.count() != 1 {
			t.Fatalf("%d blocks, self %d, %d failures", len(g.e.blocks), g.e.bytes(), g.fails)
		}
	})
	t.Run("one incompressible record over the limit is dropped with one failure", func(t *testing.T) {
		g := newRig(t, 1)
		g.add(huge(noise(2<<20, 5)))
		if len(g.e.blocks) != 0 || len(g.e.tail) != 0 || g.fails != 1 || !g.e.trimmed || g.e.trimmedCount != 1 || g.e.bytes() != 0 {
			t.Fatalf("%d blocks, %d tail, %d failures, count %d", len(g.e.blocks), len(g.e.tail), g.fails, g.e.trimmedCount)
		}
		g.fill(3, rigBase.Add(time.Hour), 10)
		if g.fails != 1 {
			t.Fatalf("a later write reported the dropped block again: %d failures", g.fails)
		}
	})
}

func TestEventHotTrimDropsOldestByLastKey(t *testing.T) {
	g := newRig(t, 64)
	later := rigBase.Add(time.Hour)
	g.fill(eventBlockSize, later, 1200)
	late := g.e.blocks[0]
	g.seq = 0
	g.fill(eventBlockSize, rigBase, 1200)
	if len(g.e.blocks) != 2 || g.e.blocks[1] != late {
		t.Fatal("the later-packed block with the smaller last key is not at the head of the list")
	}
	older := g.e.blocks[0]
	g.e.limit = older.self() + late.self()/2
	g.e.trim()
	if len(g.e.blocks) != 1 || g.e.blocks[0] != late || compareKey(nil, g.e.floor, older.last) != 0 {
		t.Fatal("the block with the smallest last key was not the one dropped")
	}
}

func TestEventHotVisibilityPredicate(t *testing.T) {
	g := newRig(t, 64)
	at := rigBase
	floor := keyFor(at, 5, 0, 7)
	g.e.floor, g.e.hasFloor = floor, true
	row := func(order uint64, n uint64, day string) eventRow {
		r := eventRow{Record: changeAt(at, order, 0), Origin: 0, Seq: n, Day: day, Generation: 1}
		return r
	}
	v := snapshot{days: map[string]dayState{"kept": {generation: 1}}, events: eventView{floor: floor, hasFloor: true}}
	for _, c := range []struct {
		name string
		r    eventRow
		want bool
	}{
		{"equal to the floor", row(5, 7, "kept"), false},
		{"just above the floor by seq", row(5, 8, "kept"), true},
		{"just below the floor by seq", row(5, 6, "kept"), false},
		{"same instant lower order", row(4, 99, "kept"), false},
		{"same instant higher order", row(6, 0, "kept"), true},
		{"above the floor in a deleted day", row(6, 0, "gone"), false},
	} {
		if got := v.eventVisible(c.r); got != c.want {
			t.Errorf("%s: visible %v, want %v", c.name, got, c.want)
		}
	}
	floorBefore := g.e.floor
	older := keyFor(at, 1, 0, 1)
	if compareKey(nil, older, floorBefore) >= 0 {
		t.Fatal("fixture error")
	}
	g.e.add(&indexedEvent{Record: changeAt(at, 1, 0), day: "kept", generation: 1})
	if compareKey(nil, g.e.floor, floorBefore) != 0 {
		t.Fatal("a late record moved the floor")
	}
}

func TestEventHotTrimCounting(t *testing.T) {
	g := newRig(t, 64)
	g.fill(eventBlockSize, rigBase, 1200)
	g.fill(eventBlockSize, rigBase.Add(time.Hour), 1200)
	g.fill(eventBlockSize, rigBase.Add(2*time.Hour), 1200)
	g.e.prune(func(_ string, _ uint64, _ int, offset int64) bool { return offset > 2560 })
	count := g.e.trimmedCount
	if len(g.e.blocks) != 3 || count != 0 || g.e.hasFloor || g.e.trimmed {
		t.Fatal("a retention pass changed the trim evidence")
	}
	first := g.e.blocks[0]
	g.e.limit = g.e.bytes() - first.self()/4
	decoded := g.e.meter.decodedBlocks.Load() + g.e.meter.frzDecodedBlocks.Load()
	g.e.trim()
	if first.count != eventBlockSize || g.e.trimmedCount != uint64(first.count) || g.e.meter.decodedBlocks.Load()+g.e.meter.frzDecodedBlocks.Load() != decoded {
		t.Fatalf("count %d for a dropped block of %d rows", g.e.trimmedCount, first.count)
	}
	for range 3 {
		g.add(changeAt(rigBase, 1, 0))
	}
	if g.e.trimmedCount != uint64(first.count)+3 { //nolint:gosec
		t.Fatalf("late records added %d", g.e.trimmedCount-uint64(first.count)) //nolint:gosec
	}
	floor, total := g.e.floor, g.e.trimmedCount
	g.e.prune(func(string, uint64, int, int64) bool { return false })
	if len(g.e.blocks) != 0 || g.e.trimmedCount != total || compareKey(nil, g.e.floor, floor) != 0 || !g.e.trimmed {
		t.Fatal("retention deletion after a trim changed the evidence")
	}
}

func TestEventHotLateRecordRejectedAtEntry(t *testing.T) {
	g := newRig(t, 64)
	g.fill(eventBlockSize, rigBase.Add(time.Hour), 1200)
	g.e.limit = g.e.blocks[0].self() / 2
	g.e.trim()
	if !g.e.hasFloor {
		t.Fatal("the fixture did not advance the floor")
	}
	rows, count := g.e.count(), g.e.trimmedCount
	g.add(changeAt(rigBase, 1, 0))
	if g.e.count() != rows || g.e.trimmedCount != count+1 || len(g.e.tail) != 0 {
		t.Fatalf("rows %d to %d, count %d to %d", rows, g.e.count(), count, g.e.trimmedCount)
	}
}

func TestEventHotComparesOnlyThroughCompareKey(t *testing.T) {
	files, err := eventHotSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 3 {
		t.Fatalf("found %d event files", len(files))
	}
	for name, violations := range eventComparatorViolations(t, files) {
		for _, v := range violations {
			t.Errorf("%s: %s", name, v)
		}
	}
}

const (
	boundBlocks  = 2
	boundRecords = 3
	boundCompare = 2
	boundInstall = 4
)

func ceilLog2(n int) uint64 {
	return uint64(bits.Len(uint(n - 1))) //nolint:gosec
}

type boundSample struct {
	class    string
	blocks   int
	dropped  int
	spans    int
	measured opDelta
	bound    opDelta
}

func (s boundSample) check(t *testing.T) {
	t.Helper()
	t.Logf("%-28s B=%-3d d=%-2d measured block=%-5d rec=%-5d cmp=%-5d sealed=%d  bound block=%-5d rec=%-5d cmp=%-5d", s.class, s.blocks, s.dropped, s.measured.block, s.measured.rec, s.measured.cmp, s.measured.sealed, s.bound.block, s.bound.rec, s.bound.cmp)
	if s.measured.block > s.bound.block || s.measured.rec > s.bound.rec || s.measured.cmp > s.bound.cmp || s.measured.sealed != 0 {
		t.Errorf("%s (B=%d d=%d): measured %+v exceeds bound %+v", s.class, s.blocks, s.dropped, s.measured, s.bound)
	}
}

func prepared(t *testing.T, blocks, tail int, from time.Time) *rig {
	t.Helper()
	g := newRig(t, 64)
	g.fill(blocks*eventBlockSize+tail, from, 20)
	if len(g.e.blocks) != blocks || len(g.e.tail) != tail {
		t.Fatalf("fixture has %d blocks and %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	return g
}

func (g *rig) fillSpread(n int, from time.Time, step time.Duration) {
	for range n {
		g.seq++
		g.add(changeAt(from.Add(time.Duration(g.seq)*step), g.seq, 20)) //nolint:gosec
	}
}

func TestEventHotLateAndTailWorkIsBounded(t *testing.T) {
	t.Parallel()
	var samples []boundSample
	logTail := ceilLog2(eventBlockSize+1) + 1
	for _, b := range []int{0, 3, 20} {
		g := prepared(t, b, eventBlockSize/2, rigBase)
		m := g.measure(func() { g.fill(1, rigBase.Add(24*time.Hour), 20) })
		samples = append(samples, boundSample{"entry appended to the tail", b, 0, 0, m, opDelta{boundBlocks, boundRecords * eventBlockSize, boundCompare * logTail, 0}})
		m = g.measure(func() { g.add(changeAt(rigBase.Add(time.Second), 1<<40, 20)) })
		samples = append(samples, boundSample{"entry inserted mid tail", b, 0, 0, m, opDelta{boundBlocks, boundRecords * eventBlockSize, boundCompare * logTail, 0}})
	}
	for _, b := range []int{0, 2, 3, 20} {
		g := prepared(t, b, eventBlockSize-1, rigBase.Add(48*time.Hour))
		g.seq = 0
		m := g.measure(func() { g.fill(1, rigBase, 20) })
		if len(g.e.blocks) != b+1 {
			t.Fatalf("B=%d: the sealing entry left %d blocks", b, len(g.e.blocks))
		}
		samples = append(samples, boundSample{"entry sealing the tail", b, 0, 0, m, opDelta{boundBlocks * uint64(b+1), boundRecords * eventBlockSize, boundCompare * (ceilLog2(b+2) + eventBlockSize), 0}}) //nolint:gosec
	}
	for _, b := range []int{2, 3, 20} {
		g := prepared(t, b, 0, rigBase)
		for i := range eventBlockSize - 1 {
			g.add(changeAt(rigBase.Add(513*time.Second+time.Duration(i)*500*time.Millisecond), uint64(1<<30+i), 20))
		}
		before := slices.Clone(g.e.blocks)
		m := g.measure(func() { g.add(changeAt(rigBase.Add(513*time.Second+700*time.Millisecond), 1<<31, 20)) })
		if len(g.e.blocks) != b+1 || slices.Contains(before, g.e.blocks[1]) {
			t.Fatalf("B=%d: the sealed block did not land at position 1", b)
		}
		samples = append(samples, boundSample{"entry sealing into the middle of the list", b, 0, 0, m, opDelta{boundBlocks * uint64(b+1), boundRecords * eventBlockSize, boundCompare * (ceilLog2(b+2) + eventBlockSize), 0}}) //nolint:gosec
	}
	for _, b := range []int{1, 2, 3} {
		g := prepared(t, b, 0, rigBase.Add(48*time.Hour))
		g.seq = 0
		g.fill(eventBlockSize-1, rigBase, 20)
		before := slices.Clone(g.e.blocks)
		m := g.measure(func() { g.fill(1, rigBase, 20) })
		if len(g.e.blocks) != b+1 || slices.Contains(before, g.e.blocks[0]) {
			t.Fatalf("B=%d: the sealed block did not land at position 0", b)
		}
		samples = append(samples, boundSample{"entry sealing in front of the list", b, 0, 0, m, opDelta{boundBlocks * uint64(b+1), boundRecords * eventBlockSize, boundCompare * (ceilLog2(b+2) + eventBlockSize), 0}}) //nolint:gosec
	}
	for _, b := range []int{0, 3, 20} {
		g := prepared(t, b, 5, rigBase)
		g.e.floor, g.e.hasFloor = keyFor(rigBase.Add(100*time.Hour), 0, 0, 0), true
		m := g.measure(func() { g.add(changeAt(rigBase, 1, 20)) })
		samples = append(samples, boundSample{"late record rejected", b, 0, 0, m, opDelta{boundBlocks, 0, boundCompare, 0}})
	}
	for _, c := range []struct {
		b    int
		frac float64
	}{{3, 0.87}, {20, 0.9}, {20, 0.4}} {
		g := prepared(t, c.b, 0, rigBase)
		g.e.limit = int64(float64(g.e.bytes()) * c.frac)
		m := g.measure(func() { g.e.trim() })
		d := c.b - len(g.e.blocks)
		samples = append(samples, boundSample{"trim of sealed blocks", c.b, d, 0, m, opDelta{boundBlocks * uint64(c.b+1+d), 0, boundCompare * uint64(1+d), 0}}) //nolint:gosec
	}
	for _, b := range []int{3, 20} {
		g := newRig(t, 64)
		g.fillSpread(b*eventBlockSize+eventBlockSize/2, rigBase, 7*time.Hour)
		spans := 0
		for _, blk := range g.e.blocks {
			spans = max(spans, len(blk.spans))
		}
		m := g.measure(func() { g.e.prune(func(string, uint64, int, int64) bool { return true }) })
		samples = append(samples, boundSample{"retention pass", b, 0, spans, m, opDelta{boundBlocks * uint64(b+1) * uint64(1+spans), boundRecords * eventBlockSize, boundCompare, 0}}) //nolint:gosec
	}
	for _, c := range []struct{ h, a int }{{0, 0}, {1, 1}, {3, 20}, {20, 3}} {
		hist, g := prepared(t, c.h, eventBlockSize-2, rigBase), prepared(t, c.a, eventBlockSize-2, rigBase.Add(100*time.Hour))
		g.e.origin = originActive
		m := g.measure(func() { g.e.install(hist.e) })
		if hist.e.meter.decodedBlocks.Load()+g.e.meter.decodedBlocks.Load() != 0 {
			t.Fatal("installing decoded a block")
		}
		samples = append(samples, boundSample{"install", c.h + c.a, 0, 0, m, opDelta{boundInstall * uint64(c.h+c.a+1), boundInstall * eventBlockSize, boundInstall * (uint64(c.h+c.a) + eventBlockSize), 0}}) //nolint:gosec
	}
	for _, s := range samples {
		s.check(t)
	}
}

func TestEventHotEntryWorkDoesNotScaleWithTheLimit(t *testing.T) {
	median := func(mib int64, blocks int) (uint64, uint64) {
		g := newRig(t, mib)
		g.fill(blocks*eventBlockSize+100, rigBase, 20)
		if len(g.e.blocks) != blocks || g.e.trimmed {
			t.Fatalf("the %d MiB fixture holds %d blocks, trimmed %v", mib, len(g.e.blocks), g.e.trimmed)
		}
		var recs, cmps []uint64
		for i := range 60 {
			d := g.measure(func() {
				g.add(changeAt(rigBase.Add(time.Duration(i%7+1)*time.Second+500*time.Millisecond), uint64(1<<40+i), 20)) //nolint:gosec
			})
			recs, cmps = append(recs, d.rec), append(cmps, d.cmp)
		}
		slices.Sort(recs)
		slices.Sort(cmps)
		return recs[len(recs)/2], cmps[len(cmps)/2]
	}
	smallRec, smallCmp := median(1, 3)
	largeRec, largeCmp := median(10, 30)
	if smallRec == 0 || smallCmp == 0 || float64(largeRec) > 1.5*float64(smallRec) || float64(largeCmp) > 1.5*float64(smallCmp) {
		t.Fatalf("recOps %d to %d, cmpOps %d to %d", smallRec, largeRec, smallCmp, largeCmp)
	}
}

func TestEventHotSealCompressesTheTailBytesAsSerialized(t *testing.T) {
	g := newRig(t, 64)
	g.fill(eventBlockSize-1, rigBase, 30)
	marker := eventRow{Record: changeAt(rigBase.Add(time.Minute), 9999, 5), Day: dayOf(rigBase), Generation: 1}
	g.e.tail[3].raw = tailRowOf(t, marker).raw
	g.fill(1, rigBase, 30)
	if len(g.e.blocks) != 1 || len(g.e.tail) != 0 {
		t.Fatalf("%d blocks and %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	rows, err := g.e.blocks[0].rows()
	if err != nil || rows[3].Record.AccountChange.Order != 9999 {
		t.Fatalf("the block was not built from the bytes the tail held: %v", err)
	}
	g.fill(eventBlockSize, rigBase.Add(time.Hour), 30)
	if len(g.e.blocks) != 2 {
		t.Fatalf("%d blocks", len(g.e.blocks))
	}
	again, err := g.e.blocks[1].rows()
	if err != nil || compareKey(nil, again[0].key(), g.e.blocks[1].first) != 0 {
		t.Fatalf("the second block does not start at its own first key: %v", err)
	}
}

func TestEventHotConcurrentSealsKeepTheirOwnBlocks(t *testing.T) {
	var wg sync.WaitGroup
	for w := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g := newRig(t, 64)
			g.fill(3*eventBlockSize, rigBase.Add(time.Duration(w)*time.Hour), 30)
			for i, b := range g.e.blocks {
				rows, err := b.rows()
				if err != nil || len(rows) != eventBlockSize || compareKey(nil, rows[0].key(), b.first) != 0 {
					t.Errorf("worker %d block %d: %v", w, i, err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestEventHotCorruptTailRowFailsTheRead(t *testing.T) {
	g := newRig(t, 64)
	g.fill(3, rigBase, 10)
	v := g.snap()
	v.events.tail[1].raw = []byte("{")
	if _, err := v.readEvents(ledgerapi.Window{}, ""); err == nil {
		t.Fatal("a corrupt tail row was read as an event")
	}
}
