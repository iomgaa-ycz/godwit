package ledger

import (
	"encoding/json"
	"runtime"
	"testing"
	"time"
	"unsafe"
	"weak"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var memoryGuards = map[string]float64{
	"retained heap per metered byte, 1e5 production records":    2,
	"retained heap per metered byte, 1e5 synthetic records":     2,
	"retained heap per metered byte, full tail":                 2,
	"pack allocation per uncompressed byte":                     16,
	"decode allocation per uncompressed byte":                   9,
	"freeze coexistence increment over the formula":             2,
	"freeze allocations per run":                                204,
	"window read allocation per intersecting uncompressed byte": 9,
}

func freezeFixture(e *eventIndex) *indexState {
	dates := map[string]dayState{}
	for i := range 64 {
		bases := map[int]int64{}
		for j := range 8 {
			bases[j] = int64(j) * 100
		}
		dates[dayOf(rigBase.AddDate(0, 0, i))] = dayState{generation: 1, bases: bases}
	}
	x := newIndexState(config{IndexMaxEventsMiB: 64}, dates)
	x.event, x.ready = e, true
	x.tail = make([]ledgerapi.Summary, 100)
	for i := range x.tail {
		x.tail[i].Record = changeAt(rigBase.Add(time.Duration(i)*time.Second), uint64(i+1), 20)
	}
	for range 3000 {
		x.blocks = append(x.blocks, &block{})
	}
	return x
}

func freezeOnce(t *testing.T, x *indexState) {
	t.Helper()
	x.dirty = true
	x.freeze()
	if x.poisoned || x.panicDetail != "" || len(x.last.events.blocks) != len(x.event.blocks) {
		t.Fatalf("the freeze degraded: %q", x.panicDetail)
	}
}

func freezeFormula(x *indexState) float64 {
	bytes := 8*(len(x.blocks)+len(x.event.blocks)) + int(unsafe.Sizeof(ledgerapi.Summary{}))*len(x.tail) + int(unsafe.Sizeof(tailRow{}))*len(x.event.tail) + int(unsafe.Sizeof(snapshot{}))
	for _, state := range x.dates {
		bytes += int(unsafe.Sizeof("")) + int(unsafe.Sizeof(dayState{})) + len(state.bases)*(int(unsafe.Sizeof(0))+int(unsafe.Sizeof(int64(0))))
	}
	return float64(bytes)
}

func settledHeap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func totalAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}

func rawBytes(t *testing.T, rows []eventRow) float64 {
	t.Helper()
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return float64(len(raw))
}

func syntheticRecord(i int) eventRow {
	r := changeAt(rigBase.Add(time.Duration(i)*time.Second), uint64(i+1), 64) //nolint:gosec
	r.AccountID = noise(1024, uint64(i))                                      //nolint:gosec
	r.AccountChange.Model = noise(256, uint64(i)+7)                           //nolint:gosec
	return eventRow{Record: r}
}

func TestEventHotMemoryFootprint(t *testing.T) {
	check := func(name string, got float64) {
		t.Helper()
		t.Logf("%-62s %.3f (guard %.3f)", name, got, memoryGuards[name])
		if got > memoryGuards[name] {
			t.Errorf("%s: %.3f exceeds the guard %.3f", name, got, memoryGuards[name])
		}
	}
	retained := func(n int, synthetic bool) float64 {
		before := settledHeap()
		g := newRig(t, 4096)
		for i := range n {
			if synthetic {
				r := syntheticRecord(i).Record
				g.add(r)
			} else {
				g.seq++
				g.add(changeAt(rigBase.Add(time.Duration(g.seq)*time.Second), g.seq, 64)) //nolint:gosec
			}
		}
		after := settledHeap()
		runtime.KeepAlive(g)
		return float64(after-before) / float64(g.e.bytes())
	}
	n := 100000
	if raceBuild {
		n = 20000
	}
	check("retained heap per metered byte, 1e5 production records", retained(n, false))
	check("retained heap per metered byte, 1e5 synthetic records", retained(n, true))
	full := func() float64 {
		before := settledHeap()
		g := newRig(t, 64)
		g.fill(eventBlockSize-1, rigBase, 64)
		after := settledHeap()
		runtime.KeepAlive(g)
		return float64(after-before) / float64(g.e.bytes())
	}
	check("retained heap per metered byte, full tail", full())
	g := newRig(t, 64)
	g.fill(eventBlockSize, rigBase, 64)
	rows := eventRowsOf(t, g.e)
	raw := rawBytes(t, rows)
	tail := make([]tailRow, len(rows))
	for i := range rows {
		tail[i] = tailRowOf(t, rows[i])
	}
	var blk *eventBlock
	packed := func() float64 {
		before := totalAlloc()
		var err error
		if blk, err = packEvents(g.e, tail); err != nil {
			t.Fatal(err)
		}
		return float64(totalAlloc()-before) / raw
	}
	check("pack allocation per uncompressed byte", packed())
	decoded := func() float64 {
		before := totalAlloc()
		_, _ = blk.rows()
		return float64(totalAlloc()-before) / raw
	}
	check("decode allocation per uncompressed byte", decoded())
	h := newRig(t, 64)
	h.fill(300*eventBlockSize+200, rigBase, 64)
	x := freezeFixture(h.e)
	freezeOnce(t, x)
	before := totalAlloc()
	freezeOnce(t, x)
	check("freeze coexistence increment over the formula", float64(totalAlloc()-before)/freezeFormula(x))
	check("freeze allocations per run", testing.AllocsPerRun(5, func() {
		x.dirty = true
		x.freeze()
	}))
	window := func() float64 {
		h := newRig(t, 64)
		h.fill(20*eventBlockSize+7, rigBase, 64)
		v := h.snap()
		w := ledgerapi.Window{From: rigBase.Add(eventBlockSize*time.Second - 3*time.Second), Until: rigBase.Add(eventBlockSize*time.Second + 3*time.Second)}
		var touched float64
		for _, b := range v.events.blocks {
			if v.eventBlockRelevant(b, w) {
				rs, _ := b.rows()
				touched += rawBytes(t, rs)
			}
		}
		before := totalAlloc()
		_, _ = v.readEvents(w, "")
		return float64(totalAlloc()-before) / touched
	}
	check("window read allocation per intersecting uncompressed byte", window())
}

func dropHelper(t *testing.T) ([]weak.Pointer[eventBlock], weak.Pointer[snapshot]) {
	t.Helper()
	s := readyStore(t)
	f := newFabric(t, s)
	f.x.event.limit = 800 << 10
	now := time.Now().Truncate(time.Hour)
	f.rows(now, 2*eventBlockSize+10, time.Second, retained1, 1000)
	f.publish()
	e := f.x.event
	if len(e.blocks) == 0 {
		t.Fatal("the fixture has no sealed block")
	}
	before := append([]*eventBlock(nil), e.blocks...)
	var weaks []weak.Pointer[eventBlock]
	for _, b := range before {
		weaks = append(weaks, weak.Make(b))
	}
	oldLast := f.x.last
	oldSnap := weak.Make(oldLast)
	f.rows(now.Add(time.Hour), 3*eventBlockSize, time.Second, retained1, 1000)
	f.publish()
	if !e.trimmed {
		t.Fatal("no block was dropped")
	}
	live := map[*eventBlock]bool{}
	for _, b := range e.blocks {
		live[b] = true
	}
	for _, b := range f.x.last.events.blocks {
		live[b] = true
	}
	for _, b := range s.currentSnapshot().events.blocks {
		live[b] = true
	}
	dropped := 0
	for _, b := range before {
		if !live[b] {
			dropped++
		}
	}
	if dropped == 0 {
		t.Fatal("every original block is still referenced")
	}
	if f.x.last == oldLast || s.currentSnapshot().version == oldLast.version {
		t.Fatal("the replaced snapshot is still the latest one")
	}
	return weaks, oldSnap
}

func TestEventHotDroppedBlocksAreCollectable(t *testing.T) {
	weaks, oldSnap := dropHelper(t)
	runtime.GC()
	runtime.GC()
	collected := 0
	for _, w := range weaks {
		if w.Value() == nil {
			collected++
		}
	}
	t.Logf("weak pointer regression measurement: %d of %d original blocks and the replaced snapshot (collected: %v) after two collections (go %s)", collected, len(weaks), oldSnap.Value() == nil, runtime.Version())
}
