package ledger

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestEventHotSingleBlockAboveLowWaterIsKept(t *testing.T) {
	g := newRig(t, 64)
	g.fill(2*eventBlockSize, rigBase, 1200)
	if len(g.e.blocks) != 2 || len(g.e.tail) != 0 {
		t.Fatalf("fixture: %d blocks %d tail", len(g.e.blocks), len(g.e.tail))
	}
	g.e.limit = max(g.e.blocks[0].self(), g.e.blocks[1].self()) * 12 / 10
	g.e.trim()
	if len(g.e.blocks) != 1 || g.fails != 0 || g.e.bytes() > g.e.limit {
		t.Fatalf("%d blocks, %d failures, %d bytes over %d", len(g.e.blocks), g.fails, g.e.bytes(), g.e.limit)
	}
}

func TestEventHotFloorNeverRegresses(t *testing.T) {
	g := newRig(t, 64)
	g.fill(2*eventBlockSize, rigBase, 1200)
	b0, b1 := g.e.blocks[0], g.e.blocks[1]
	g.e.floor, g.e.hasFloor, g.e.trimmed = b1.last, true, true
	g.e.limit = b0.self() + b1.self()/2
	g.e.trim()
	if len(g.e.blocks) != 1 || compareKey(nil, g.e.floor, b1.last) != 0 {
		t.Fatalf("%d blocks, floor moved back", len(g.e.blocks))
	}
}

func TestEventHotPartialDayBlockReadsOnlySurvivors(t *testing.T) {
	g := newRig(t, 64)
	g.fill(2*eventBlockSize, rigBase, 100)
	day := dayOf(rigBase)
	snap := snapshot{days: map[string]dayState{day: {generation: 1, first: 2000}}}
	v, err := g.e.view(snap.retained)
	if err != nil {
		t.Fatal(err)
	}
	snap.events = v
	rows, err := snap.readEvents(ledgerapi.Window{}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, r := range eventRowsOf(t, g.e) {
		if r.Day == day && r.Offset >= 2000 {
			want++
		}
	}
	if want == 0 || len(rows) != want {
		t.Fatalf("%d records read, %d survive", len(rows), want)
	}
}

func TestEventHotWindowFromAtABlockEndKeepsTheRecord(t *testing.T) {
	g := newRig(t, 64)
	g.fill(2*eventBlockSize+3, rigBase, 20)
	v := g.snap()
	for _, b := range v.events.blocks {
		rows, err := v.readEvents(ledgerapi.Window{From: b.last.at, Until: b.last.at.Add(time.Nanosecond)}, "")
		if err != nil || len(rows) != 1 || !rows[0].At.Equal(b.last.at) {
			t.Fatalf("%d records at the end of a block: %v", len(rows), err)
		}
	}
}

func TestEventHotReadsAreOrderedAcrossOverlappingBlocks(t *testing.T) {
	h, a := sideRig(t, 64, originHistory), sideRig(t, 64, originActive)
	h.fill(eventBlockSize+10, rigBase, 20)
	a.fill(eventBlockSize+10, rigBase, 20)
	a.e.install(h.e)
	got, err := a.snap().readEvents(ledgerapi.Window{}, "")
	if err != nil || len(got) != 2*(eventBlockSize+10) {
		t.Fatalf("%d records: %v", len(got), err)
	}
	if !slices.IsSortedFunc(got, func(x, y contract.Record) int { return x.At.Compare(y.At) }) {
		t.Fatal("the result is not ordered by time")
	}
}

func TestEventHotInstallKeepsBlockOrderAndTailBelowBlockSize(t *testing.T) {
	t.Run("nested ranges", func(t *testing.T) {
		h, a := sideRig(t, 64, originHistory), sideRig(t, 64, originActive)
		h.fill(eventBlockSize, rigBase, 10)
		for i := range eventBlockSize {
			a.add(changeAt(rigBase.Add(100*time.Second), uint64(i), 10))
		}
		a.e.install(h.e)
		if len(a.e.blocks) != 2 || compareKey(nil, a.e.blocks[0].last, a.e.blocks[1].last) > 0 {
			t.Fatal("blocks are not ordered by their last key")
		}
	})
	t.Run("tails summing to one block", func(t *testing.T) {
		h, a := sideRig(t, 64, originHistory), sideRig(t, 64, originActive)
		h.fill(300, rigBase, 10)
		a.fill(eventBlockSize-300, rigBase.Add(time.Hour), 10)
		a.e.install(h.e)
		if len(a.e.tail) >= eventBlockSize || a.e.blockCount != eventBlockSize {
			t.Fatalf("tail %d rows, %d rows in blocks", len(a.e.tail), a.e.blockCount)
		}
	})
}

func TestEventHotHugeCompressibleRecordKeepsOlderBlocks(t *testing.T) {
	g := newRig(t, 1)
	g.fill(eventBlockSize, rigBase, 1200)
	if len(g.e.blocks) != 1 || g.e.trimmed {
		t.Fatalf("fixture: %d blocks, trimmed %v", len(g.e.blocks), g.e.trimmed)
	}
	r := changeAt(rigBase.Add(time.Hour), 9999, 0)
	r.AccountChange.Reason = repeatByte('x', 1200<<10)
	g.add(r)
	if g.e.trimmed || g.e.count() != eventBlockSize+1 || g.e.bytes() > g.e.limit {
		t.Fatalf("trimmed %v, %d rows, %d bytes", g.e.trimmed, g.e.count(), g.e.bytes())
	}
}

func TestEventHotTailOverTheLimitSealsBeforeTrimmingOlderBlocks(t *testing.T) {
	g := newRig(t, 1)
	g.fill(eventBlockSize, rigBase, 20)
	for i := range 3 {
		r := changeAt(rigBase.Add(time.Hour+time.Duration(i)*time.Minute), uint64(9000+i), 0)
		r.AccountChange.Reason = repeatByte('x', 350<<10)
		g.add(r)
	}
	if g.e.trimmed || len(g.e.blocks) != 2 || len(g.e.tail) != 0 || g.e.count() != eventBlockSize+3 {
		t.Fatalf("trimmed %v, %d blocks, %d tail rows, %d rows", g.e.trimmed, len(g.e.blocks), len(g.e.tail), g.e.count())
	}
}

func TestEventHotTailRecordsBelowTheFloorStayOutOfTheFirstVisibleKey(t *testing.T) {
	g := newRig(t, 64)
	g.fill(5, rigBase.Add(time.Hour), 10)
	g.e.floor, g.e.hasFloor = keyFor(rigBase.Add(time.Hour+3*time.Second), 0, 0, 0), true
	g.e.tail = append(g.e.tail, tailRowOf(t, eventRow{Record: changeAt(rigBase, 1, 0), Day: dayOf(rigBase), Generation: 1}))
	slices.SortFunc(g.e.tail, func(a, b tailRow) int { return compareKey(nil, a.key, b.key) })
	v := g.snap()
	if !v.events.hasFirst || compareKey(nil, v.events.first, g.e.floor) <= 0 {
		t.Fatalf("the first visible key %+v does not clear the floor", v.events.first)
	}
}

func TestEventHotDerivationDayUsesTheLocalCalendar(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("test", 5*3600)
	t.Cleanup(func() { time.Local = saved })
	at := time.Date(2026, 3, 2, 1, 30, 0, 0, time.Local)
	if at.UTC().Format(dayLayout) == at.Format(dayLayout) {
		t.Fatal("the fixed zone does not move the day")
	}
	v := snapshot{days: map[string]dayState{at.Format(dayLayout): {generation: 1}}, events: eventView{floor: keyFor(at, 0, 0, 0), hasFloor: true}}
	if !v.eventTrimAffectsDerivation() {
		t.Fatal("the floor's local day was not matched")
	}
}

func TestEventHotOversizedLateRecordSealsAloneAndKeepsTheNewerTail(t *testing.T) {
	for _, c := range []struct {
		name    string
		payload string
		dropped bool
	}{{"incompressible", noise(1500<<10, 5), true}, {"compressible", repeatByte('x', 1500<<10), false}} {
		t.Run("rig "+c.name, func(t *testing.T) {
			g := newRig(t, 1)
			g.add(changeAt(rigBase.Add(time.Hour), 2, 20))
			late := changeAt(rigBase, 1, 0)
			late.AccountID = c.payload
			g.add(late)
			rows := eventRowsOf(t, g.e)
			if c.dropped {
				if len(rows) != 1 || !rows[0].Record.At.Equal(rigBase.Add(time.Hour)) || g.e.trimmedCount != 1 || g.fails != 1 || !g.e.floor.at.Equal(rigBase) {
					t.Fatalf("%d rows, trimmed %d, failures %d, floor %v", len(rows), g.e.trimmedCount, g.fails, g.e.floor.at)
				}
			} else if len(rows) != 2 || g.e.trimmed || g.fails != 0 || len(g.e.blocks) != 1 || len(g.e.tail) != 1 {
				t.Fatalf("%d rows, %d blocks, %d tail rows, trimmed %v, failures %d", len(rows), len(g.e.blocks), len(g.e.tail), g.e.trimmed, g.fails)
			}
		})
		t.Run("observe "+c.name, func(t *testing.T) {
			s := readyStore(t, func(c *config) { c.IndexMaxEventsMiB = 1 })
			now := time.Now().Truncate(time.Hour)
			s.ObserveRecord(t.Context(), changeAt(now, 2, 20))
			late := changeAt(now.Add(-time.Hour), 1, 0)
			late.AccountID = c.payload
			s.ObserveRecord(t.Context(), late)
			s.flush()
			got := query(t, s, ledgerapi.Request{Kind: "events"})
			if got.Status.WriteFailures != 0 || len(got.Events) == 0 || !got.Events[len(got.Events)-1].At.Equal(now) || (c.dropped && (got.Total != 1 || got.Status.EventsTrimmedCount != 1)) || (!c.dropped && got.Total != 2) {
				t.Fatalf("%d events, trimmed %d, write failures %d", got.Total, got.Status.EventsTrimmedCount, got.Status.WriteFailures)
			}
		})
	}
}

func tailBytesOf(e *eventIndex) int64 {
	var n int64
	for i := range e.tail {
		n += e.tail[i].size()
	}
	return n
}

func (g *rig) watch() *[]int {
	var batches []int
	encode := g.e.encode
	g.e.encode = func(e *eventIndex, rows []tailRow) (*eventBlock, error) {
		batches = append(batches, len(rows))
		var sum int64
		over := 0
		for i := range rows {
			sum += rows[i].size()
			if rows[i].size() > e.limit {
				over++
			}
		}
		switch {
		case len(rows) == 1 && over == 1:
		case len(rows) == 1:
			g.t.Errorf("batch %d: a single record of %d bytes is not over the limit %d", len(batches), sum, e.limit)
		case over != 0:
			g.t.Errorf("batch %d: %d of %d rows are over the limit %d and share a block", len(batches), over, len(rows), e.limit)
		case len(rows) > eventBlockSize:
			g.t.Errorf("batch %d: %d rows exceed the block size", len(batches), len(rows))
		case len(rows) < eventBlockSize && sum <= e.limit:
			g.t.Errorf("batch %d: %d rows total %d bytes, not over the limit %d", len(batches), len(rows), sum, e.limit)
		}
		return encode(e, rows)
	}
	return &batches
}

func (g *rig) expect(label string, blocks, tail, over int) {
	g.t.Helper()
	n := 0
	for i := range g.e.tail {
		if g.e.tail[i].size() > eventLimit(1) {
			n++
		}
	}
	if len(g.e.blocks) != blocks || len(g.e.tail) != tail || n != over {
		g.t.Fatalf("%s fixture: %d blocks, %d tail rows, %d of them over the limit; want %d, %d, %d", label, len(g.e.blocks), len(g.e.tail), n, blocks, tail, over)
	}
}

func placed(t *testing.T, class string, b int, batches *[]int, singles int, rest ...int) {
	t.Helper()
	want := append(slices.Repeat([]int{1}, singles), rest...)
	if !slices.Equal(*batches, want) {
		t.Fatalf("%s B=%d: encoded batches %v, want %v", class, b, *batches, want)
	}
}

func TestEventHotOversizedSingleRecordIsSealedAloneOnEveryCommand(t *testing.T) {
	small := changeAt(rigBase.Add(time.Hour), 2, 20)
	bigAt := func(at time.Time, order uint64, payload string) contract.Record {
		r := changeAt(at, order, 0)
		r.AccountID = payload
		return r
	}
	for _, mode := range []string{"hot", "install"} {
		for _, c := range []struct {
			name     string
			payloads []string
			dropped  int
		}{
			{"incompressible", []string{noise(1500<<10, 5)}, 1},
			{"two incompressible", []string{noise(1500<<10, 5), noise(1500<<10, 6)}, 2},
			{"compressible", []string{repeatByte('x', 1500<<10)}, 0},
		} {
			t.Run(mode+" "+c.name, func(t *testing.T) {
				g := newRig(t, 4)
				g.e.origin = originActive
				g.add(small)
				h := newRig(t, 4)
				target := g
				if mode == "install" {
					target = h
				}
				for i, p := range c.payloads {
					target.add(bigAt(rigBase.Add(time.Duration(i+1)*time.Minute), uint64(i+1), p))
				}
				if mode == "hot" {
					g.e.hot(1)
				} else {
					g.e.hot(1)
					g.e.install(h.e)
				}
				rows := eventRowsOf(t, g.e)
				fails := g.fails
				want := len(c.payloads) + 1 - c.dropped
				if len(rows) != want || !rows[len(rows)-1].Record.At.Equal(small.At) || int(g.e.trimmedCount) != c.dropped || //nolint:gosec
					fails != c.dropped || len(g.e.tail) != 1 || g.e.tailBytes != tailBytesOf(g.e) || g.e.bytes() > g.e.limit {
					t.Fatalf("%d rows, trimmed %d, failures %d, %d tail rows, tail bytes %d vs %d", len(rows), g.e.trimmedCount, fails, len(g.e.tail), g.e.tailBytes, tailBytesOf(g.e))
				}
				if c.dropped > 0 && !g.e.floor.at.Equal(rigBase.Add(time.Duration(c.dropped)*time.Minute)) {
					t.Fatalf("the floor %v is not the newest dropped record", g.e.floor.at)
				}
				if c.dropped == 0 && (g.e.trimmed || len(g.e.blocks) != 1) {
					t.Fatalf("a compressible single record was trimmed: %d blocks", len(g.e.blocks))
				}
			})
		}
	}
}

func TestEventHotOversizedSingleRecordWorkIsBounded(t *testing.T) {
	t.Parallel()
	var samples []boundSample
	big := repeatByte('x', 1500<<10)
	late := func(at time.Time, order uint64) contract.Record {
		r := changeAt(at, order, 0)
		r.AccountID = big
		return r
	}
	for _, b := range []int{0, 3, 10, 15} {
		g := newRig(t, 1)
		if b <= 10 {
			g.fill(b*eventBlockSize, rigBase.Add(48*time.Hour), 20)
			g.add(changeAt(rigBase.Add(time.Hour), 2, 20))
			g.expect("entry", b, 1, 0)
			batches := g.watch()
			m := g.measure(func() { g.add(late(rigBase, 1)) })
			if len(g.e.blocks) != b+1 || len(g.e.tail) != 1 || g.e.trimmed {
				t.Fatalf("B=%d: %d blocks, %d tail rows, trimmed %v", b, len(g.e.blocks), len(g.e.tail), g.e.trimmed)
			}
			placed(t, "entry", b, batches, 1)
			samples = append(samples, boundSample{"entry sealing an oversized one", b, 0, 0, m, opDelta{boundBlocks * uint64(b+1), boundRecords * eventBlockSize, boundCompare * (ceilLog2(b+2) + eventBlockSize), 0}}) //nolint:gosec
		}
		for _, k := range []int{1, 2, 3, 4} {
			g = newRig(t, 16)
			g.fill(b*eventBlockSize, rigBase.Add(48*time.Hour), 20)
			g.add(changeAt(rigBase.Add(time.Hour), 2, 20))
			for i := range k {
				g.add(late(rigBase.Add(time.Duration(i+1)*time.Minute), uint64(i+1)))
			}
			g.expect("hot", b, k+1, k)
			batches := g.watch()
			m := g.measure(func() { g.e.hot(1) })
			if len(g.e.blocks) != b+k || len(g.e.tail) != 1 || g.e.trimmed || m.rec != uint64(2*k+1) || m.block < uint64(b+k) { //nolint:gosec
				t.Fatalf("B=%d k=%d: hot reload left %d blocks, %d tail rows, %d recOps, %d blockOps", b, k, len(g.e.blocks), len(g.e.tail), m.rec, m.block)
			}
			placed(t, "hot reload", b, batches, k)
			samples = append(samples, boundSample{"hot reload sealing oversized ones", b, 0, 0, m, correctedBound("hot", b, k)})
			hist, act := newRig(t, 16), newRig(t, 16)
			hist.fill(b*eventBlockSize, rigBase.Add(24*time.Hour), 20)
			for i := range k {
				hist.add(late(rigBase.Add(time.Duration(i+1)*time.Minute), uint64(i+1)))
			}
			act.e.origin = originActive
			act.fill(b*eventBlockSize, rigBase.Add(72*time.Hour), 20)
			act.add(changeAt(rigBase.Add(time.Hour), 2, 20))
			act.e.hot(1)
			hist.expect("install history", b, k, k)
			act.expect("install active", b, 1, 0)
			batches = act.watch()
			m = act.measure(func() { act.e.install(hist.e) })
			if len(act.e.blocks) != 2*b+k || len(act.e.tail) != 1 || act.e.trimmed || act.e.meter.decodedBlocks.Load() != 0 {
				t.Fatalf("B=%d k=%d: install left %d blocks, %d tail rows", b, k, len(act.e.blocks), len(act.e.tail))
			}
			placed(t, "install", 2*b, batches, k)
			samples = append(samples, boundSample{"install with oversized ones", 2 * b, 0, 0, m, correctedBound("install", 2*b, k)})
		}
	}
	hist, act := newRig(t, 1), newRig(t, 1)
	hist.fill(eventBlockSize-1, rigBase, 1000)
	act.e.origin = originActive
	act.fill(eventBlockSize-2, rigBase.Add(100*time.Hour), 1000)
	m := act.measure(func() { act.e.install(hist.e) })
	if act.e.bytes() > act.e.limit || m.rec == 0 {
		t.Fatalf("install left %d bytes over the limit %d", act.e.bytes(), act.e.limit)
	}
	samples = append(samples, boundSample{"install with a tail over the limit", 0, 0, 0, m, opDelta{boundInstall, boundInstall * eventBlockSize, boundInstall * eventBlockSize, 0}})
	for _, s := range samples {
		s.check(t)
	}
}

func TestEventHotOversizedSingleRecordEncodeFailureIsADefect(t *testing.T) {
	failing := func(*eventIndex, []tailRow) (*eventBlock, error) { return nil, errInjected }
	late := changeAt(rigBase, 1, 0)
	late.AccountID = noise(1500<<10, 5)
	later := changeAt(rigBase.Add(time.Minute), 3, 0)
	later.AccountID = noise(1500<<10, 6)
	t.Run("entry", func(t *testing.T) {
		g := newRig(t, 1)
		g.e.encode = failing
		g.add(late)
		if !g.e.defect || len(g.e.blocks) != 0 || g.e.trimmed {
			t.Fatalf("defect %v, %d blocks, trimmed %v", g.e.defect, len(g.e.blocks), g.e.trimmed)
		}
	})
	t.Run("hot reload", func(t *testing.T) {
		g := newRig(t, 4)
		g.add(changeAt(rigBase.Add(time.Hour), 2, 20))
		g.add(late)
		g.add(later)
		g.e.encode = failing
		g.e.hot(1)
		if !g.e.defect || len(g.e.blocks) != 0 || g.e.trimmed || g.e.tailBytes != tailBytesOf(g.e) {
			t.Fatalf("defect %v, %d blocks, trimmed %v, tail bytes %d vs %d", g.e.defect, len(g.e.blocks), g.e.trimmed, g.e.tailBytes, tailBytesOf(g.e))
		}
	})
	t.Run("install", func(t *testing.T) {
		hist, act := newRig(t, 4), newRig(t, 4)
		hist.add(late)
		hist.add(later)
		act.e.origin = originActive
		act.add(changeAt(rigBase.Add(time.Hour), 2, 20))
		act.e.hot(1)
		act.e.encode = failing
		act.e.install(hist.e)
		if !act.e.defect || len(act.e.blocks) != 0 || act.e.trimmed || act.e.tailBytes != tailBytesOf(act.e) {
			t.Fatalf("defect %v, %d blocks, trimmed %v, tail bytes %d vs %d", act.e.defect, len(act.e.blocks), act.e.trimmed, act.e.tailBytes, tailBytesOf(act.e))
		}
	})
}

func TestEventHotOnlyRecordsAboveTheLimitAreSealedAlone(t *testing.T) {
	small := changeAt(rigBase.Add(time.Hour), 2, 20)
	run := func(mode string, n int) *eventIndex {
		late := changeAt(rigBase, 1, 0)
		late.AccountID = repeatByte('x', n)
		g := newRig(t, 1)
		switch mode {
		case "entry":
			g.add(small)
			g.add(late)
		case "hot":
			g = newRig(t, 4)
			g.add(small)
			g.add(late)
			g.e.hot(1)
		default:
			hist := newRig(t, 4)
			hist.add(late)
			g = newRig(t, 4)
			g.e.origin = originActive
			g.add(small)
			g.e.hot(1)
			g.e.install(hist.e)
		}
		return g.e
	}
	const probe = 1000
	exact := probe + int(newRig(t, 1).e.limit-run("entry", probe).tail[0].size())
	for _, mode := range []string{"entry", "hot", "install"} {
		for _, c := range []struct{ extra, blocks, tail int }{{0, 1, 0}, {1, 1, 1}} {
			e := run(mode, exact+c.extra)
			if len(e.blocks) != c.blocks || len(e.tail) != c.tail || e.trimmed || e.count() != 2 {
				t.Fatalf("%s: a record %d bytes over the limit: %d blocks, %d tail rows, trimmed %v", mode, c.extra, len(e.blocks), len(e.tail), e.trimmed)
			}
		}
	}
}

func (g *rig) addRows(n int, from time.Time, payload string) {
	for range n {
		g.seq++
		r := changeAt(from.Add(time.Duration(g.seq)*time.Second), g.seq, 0) //nolint:gosec
		if payload != "" {
			r.AccountID = payload
		}
		g.add(r)
	}
}

func TestEventHotMergedTailSealingWorkIsBounded(t *testing.T) {
	var samples []boundSample
	check := func(g *rig, blocks, tail int, class string, b int, m opDelta, block, rec uint64, bound opDelta) {
		t.Helper()
		if m.block != block || m.rec != rec || len(g.e.blocks) != blocks || len(g.e.tail) != tail || g.e.trimmed || g.e.tailBytes != tailBytesOf(g.e) || g.e.meter.decodedBlocks.Load() != 0 {
			t.Fatalf("%s: %d blockOps (want %d), %d recOps (want %d), %d blocks, %d tail rows, trimmed %v", class, m.block, block, m.rec, rec, len(g.e.blocks), len(g.e.tail), g.e.trimmed)
		}
		for i := 1; i < len(g.e.blocks); i++ {
			if compareKey(nil, g.e.blocks[i-1].last, g.e.blocks[i].last) >= 0 {
				t.Fatalf("%s: block %d is not after block %d", class, i, i-1)
			}
		}
		samples = append(samples, boundSample{class, b, 0, 0, m, bound})
	}
	heavy := repeatByte('x', 3000)
	hist, act := newRig(t, 1), newRig(t, 1)
	act.e.origin = originActive
	for i, g := range []*rig{hist, act} {
		g.addRows(261, rigBase.Add(time.Duration(i)*500*time.Millisecond), "")
		g.addRows(250, rigBase.Add(time.Hour+time.Duration(i)*500*time.Millisecond), heavy)
		if len(g.e.tail) != eventBlockSize-1 || len(g.e.blocks) != 0 {
			t.Fatalf("side %d holds %d tail rows and %d blocks", i, len(g.e.tail), len(g.e.blocks))
		}
	}
	m := act.measure(func() { act.e.install(hist.e) })
	check(act, 2, 0, "install sealing by count and by bytes", 0, m, 4, 4*(eventBlockSize-1), opDelta{boundInstall + boundInstall, boundInstall * eventBlockSize, boundInstall * eventBlockSize, 0})
	for _, b := range []int{0, 3} {
		hist, act = newRig(t, 4), newRig(t, 1)
		act.e.origin = originActive
		hist.addRows(eventBlockSize-2, rigBase, "")
		hist.addRows(1, rigBase.Add(96*time.Hour), repeatByte('x', 1500<<10))
		act.fill(b*eventBlockSize, rigBase.Add(24*time.Hour), 20)
		act.addRows(eventBlockSize-1, rigBase.Add(48*time.Hour), "")
		m = act.measure(func() { act.e.install(hist.e) })
		check(act, b+2, eventBlockSize-3, "install with an oversized one and a full tail", b, m, uint64([]int{7, 14}[b/3]), 4*(eventBlockSize-1), opDelta{boundInstall*uint64(b+1) + boundInstall, boundInstall * eventBlockSize, boundInstall * (uint64(b) + eventBlockSize), 0}) //nolint:gosec
	}
	for _, b := range []int{0, 3, 10} {
		g := newRig(t, 16)
		g.fill(b*eventBlockSize, rigBase.Add(48*time.Hour), 20)
		g.addRows(2, rigBase, repeatByte('x', 1500<<10))
		g.addRows(3, rigBase.Add(time.Hour), repeatByte('y', 400<<10))
		m = g.measure(func() { g.e.hot(1) })
		check(g, b+3, 0, "hot reload sealing oversized ones and the rest", b, m, map[int]uint64{0: 6, 3: 17, 10: 37}[b], 10, opDelta{boundBlocks*uint64(b+1) + boundBlocks*uint64(b+2) + boundBlocks*2, boundRecords * eventBlockSize, boundCompare * (ceilLog2(b+2) + eventBlockSize + 1), 0}) //nolint:gosec
	}
	for _, s := range samples {
		s.check(t)
	}
}

func failOnCall(n int) func(*eventIndex, []tailRow) (*eventBlock, error) {
	calls := 0
	return func(e *eventIndex, rows []tailRow) (*eventBlock, error) {
		calls++
		if calls == n {
			return nil, errInjected
		}
		return packEvents(e, rows)
	}
}

func TestEventHotEncodeFailureOnAnyBlockLeavesNoPartialBatch(t *testing.T) {
	huge, mid, heavy := repeatByte('x', 1500<<10), repeatByte('y', 400<<10), repeatByte('z', 3000)
	for _, c := range []struct {
		mode string
		want []int
	}{{"hot", []int{3, 3, 5}}, {"install", []int{3, 3, 3}}, {"install rest", []int{0, 0}}} {
		for n := 1; n <= len(c.want); n++ {
			t.Run(fmt.Sprintf("%s call %d", c.mode, n), func(t *testing.T) {
				g := newRig(t, 16)
				g.e.origin = originActive
				if c.mode != "install rest" {
					g.fill(3*eventBlockSize, rigBase.Add(48*time.Hour), 20)
				}
				switch c.mode {
				case "hot":
					g.addRows(2, rigBase, huge)
					g.addRows(3, rigBase.Add(time.Hour), mid)
					g.e.encode = failOnCall(n)
					g.e.hot(1)
				default:
					g.e.hot(1)
					h := newRig(t, 4)
					if c.mode == "install" {
						h.addRows(2, rigBase, huge)
						h.addRows(eventBlockSize-3, rigBase.Add(time.Hour), "")
						g.addRows(eventBlockSize-1, rigBase.Add(72*time.Hour), "")
					} else {
						h.addRows(261, rigBase, "")
						h.addRows(250, rigBase.Add(time.Hour), heavy)
						g.addRows(261, rigBase.Add(500*time.Millisecond), "")
						g.addRows(250, rigBase.Add(time.Hour+500*time.Millisecond), heavy)
					}
					h.e.trimmed, h.e.trimmedCount = true, 7
					g.e.encode = failOnCall(n)
					g.e.install(h.e)
				}
				var data, meta int64
				var count int
				for _, b := range g.e.blocks {
					data, meta, count = data+int64(len(b.data)), meta+b.meta(), count+b.count
				}
				if !g.e.defect || len(g.e.blocks) != c.want[n-1] || data != g.e.dataBytes || meta != g.e.metaBytes || count != g.e.blockCount || g.e.tailBytes != tailBytesOf(g.e) || g.e.trimmed || g.e.trimmedCount != 0 {
					t.Fatalf("defect %v, %d blocks (want %d), data %d vs %d, meta %d vs %d, count %d vs %d, tail bytes %d vs %d, trimmed %v/%d", g.e.defect, len(g.e.blocks), c.want[n-1], data, g.e.dataBytes, meta, g.e.metaBytes, count, g.e.blockCount, g.e.tailBytes, tailBytesOf(g.e), g.e.trimmed, g.e.trimmedCount)
				}
			})
		}
	}
}

func TestEventHotTailExactlyAtTheLimitIsNotSealed(t *testing.T) {
	limit := newRig(t, 1).e.limit
	sized := func(order uint64, size int64) contract.Record {
		r := changeAt(rigBase.Add(time.Duration(order)*time.Second), order, 0) //nolint:gosec
		r.AccountID = ""
		probe := newRig(t, 1)
		probe.add(r)
		r.AccountID = repeatByte('x', int(size-probe.e.tail[0].size()))
		return r
	}
	for _, mode := range []string{"entry", "hot", "install"} {
		for _, extra := range []int64{0, 1} {
			t.Run(fmt.Sprintf("%s plus %d", mode, extra), func(t *testing.T) {
				first, second := sized(1, limit/2), sized(2, limit-limit/2+extra)
				var e *eventIndex
				switch mode {
				case "entry":
					g := newRig(t, 1)
					g.add(first)
					g.add(second)
					e = g.e
				case "hot":
					g := newRig(t, 4)
					g.add(first)
					g.add(second)
					g.e.hot(1)
					e = g.e
				default:
					h, g := newRig(t, 4), newRig(t, 1)
					g.e.origin = originActive
					h.add(first)
					g.add(second)
					g.e.install(h.e)
					e = g.e
				}
				if len(e.blocks) != int(extra) || len(e.tail) != 2-2*int(extra) || e.tailBytes != tailBytesOf(e) || e.trimmed {
					t.Fatalf("%d bytes over the limit: %d blocks, %d tail rows, tail bytes %d", extra, len(e.blocks), len(e.tail), e.tailBytes)
				}
			})
		}
	}
}

func TestEventHotNewerOversizedRecordLeavesTheOlderTailInvisible(t *testing.T) {
	probe := newRig(t, 1)
	probe.add(changeAt(rigBase, 1, 0))
	overhead := probe.e.tail[0].size()
	g := newRig(t, 1)
	for i := range 9 {
		r := changeAt(rigBase.Add(time.Duration(i)*time.Second), uint64(i+1), 100<<10)
		g.add(r)
	}
	pad := int(g.e.limit-g.e.tailBytes-overhead) - 200
	g.add(changeAt(rigBase.Add(9*time.Second), 10, pad))
	tail := g.e.tailBytes
	if len(g.e.tail) != 10 || tail > g.e.limit || tail < g.e.limit-1000 {
		t.Fatalf("%d tail rows, %d bytes of %d", len(g.e.tail), tail, g.e.limit)
	}
	newer := changeAt(rigBase.Add(time.Hour), 11, 0)
	newer.AccountID = repeatByte('x', 1500<<10)
	g.add(newer)
	e := g.e
	if len(e.blocks) != 0 || len(e.tail) != 10 || !e.trimmed || e.trimmedCount != 1 || g.fails != 0 || !e.floor.at.Equal(newer.At) || e.bytes() != tail || e.tailBytes != tail {
		t.Fatalf("%d blocks, %d tail rows, trimmed %v/%d, failures %d, floor %v, bytes %d", len(e.blocks), len(e.tail), e.trimmed, e.trimmedCount, g.fails, e.floor.at, e.bytes())
	}
	for _, r := range e.tail {
		if compareKey(nil, r.key, e.floor) > 0 {
			t.Fatalf("tail row %v is above the floor", r.key.at)
		}
	}
}

func correctedBound(mode string, b, k int) opDelta {
	lg, extra := ceilLog2(b+2), uint64(k-1) //nolint:gosec
	if mode == "hot" {
		return opDelta{boundBlocks*uint64(b+1) + boundBlocks*uint64(b+2) + boundBlocks*extra*(lg+2), boundRecords * eventBlockSize, boundCompare*(lg+eventBlockSize+1) + boundCompare*extra*lg, 0} //nolint:gosec
	}
	return opDelta{boundInstall*uint64(b+1) + boundInstall*extra*(lg+2), boundInstall * eventBlockSize, boundInstall*(uint64(b)+eventBlockSize) + boundInstall*extra*lg, 0} //nolint:gosec
}

func TestEventHotManyOversizedBlocksStayWithinTheCorrectedBound(t *testing.T) {
	t.Parallel()
	var samples []boundSample
	for _, c := range []struct {
		b, big int
		mid    bool
	}{{0, 1, false}, {0, 4, false}, {3, 3, false}, {10, 4, false}, {1500, 4, false}, {2, 7, true}, {2, 11, false}, {10, 20, false}, {30, 40, false}, {1500, 50, false}, {1500, 49, true}} {
		for _, mode := range []string{"hot", "install"} {
			act := newRig(t, 400)
			act.e.origin = originActive
			for i := range c.b {
				k := keyFor(rigBase.Add(time.Duration(10+20*i)*time.Hour), 0, 0, 0)
				blk := &eventBlock{data: make([]byte, 100), count: eventBlockSize, first: k, last: k, meter: act.e.meter}
				act.e.blocks = append(act.e.blocks, blk)
				act.e.account(blk)
			}
			src, rest, inBlocks := act, []int(nil), c.b
			if mode == "install" {
				src, inBlocks = newRig(t, 400), 0
			}
			for j := range c.big {
				r := changeAt(rigBase.Add(time.Duration(20*(j*max(c.b, 1)/c.big)+5)*time.Hour), uint64(j+1), 0)
				r.AccountID = repeatByte('x', 1100<<10)
				src.add(r)
			}
			tail := c.big
			if c.mid {
				src.addRows(3, rigBase.Add(time.Hour), repeatByte('y', 400<<10))
				rest, tail = []int{3}, tail+3
			}
			k := c.big + len(rest)
			src.expect(mode+" source", inBlocks, tail, c.big)
			if mode == "install" {
				act.expect(mode+" active", c.b, 0, 0)
			}
			batches := act.watch()
			var m opDelta
			if mode == "hot" {
				m = act.measure(func() { act.e.hot(1) })
			} else {
				act.e.hot(1)
				m = act.measure(func() { act.e.install(src.e) })
			}
			placed(t, mode, c.b, batches, c.big, rest...)
			if len(act.e.blocks) != c.b+k || len(act.e.tail) != 0 || act.e.trimmed || act.e.defect {
				t.Fatalf("%s B=%d k=%d: %d blocks, %d tail rows, trimmed %v", mode, c.b, k, len(act.e.blocks), len(act.e.tail), act.e.trimmed)
			}
			var data int64
			var count int
			for i, b := range act.e.blocks {
				data += int64(len(b.data))
				count += b.count
				if i > 0 && compareKey(nil, act.e.blocks[i-1].last, b.last) >= 0 {
					t.Fatalf("%s B=%d k=%d: block %d is not after block %d", mode, c.b, k, i, i-1)
				}
			}
			if data != act.e.dataBytes || count != act.e.blockCount {
				t.Fatalf("%s B=%d k=%d: data %d vs %d, count %d vs %d", mode, c.b, k, data, act.e.dataBytes, count, act.e.blockCount)
			}
			samples = append(samples, boundSample{mode + " sealing many oversized ones", c.b, 0, 0, m, correctedBound(mode, c.b, k)})
		}
	}
	for _, s := range samples {
		s.check(t)
	}
}
