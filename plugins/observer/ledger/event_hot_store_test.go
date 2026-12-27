package ledger

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const retained1 = 1

type fabric struct {
	t   *testing.T
	s   *store
	x   *indexState
	off int64
	ord uint64
}

func newFabric(t *testing.T, s *store) *fabric {
	t.Helper()
	return &fabric{t: t, s: s, x: owned(t, s)}
}

func (f *fabric) rows(from time.Time, n int, step time.Duration, generation uint64, pad int) {
	for range n {
		f.ord++
		f.off += 10
		at := from.Add(time.Duration(f.ord) * step) //nolint:gosec
		day := dayOf(at)
		if cur, ok := f.x.dates[day]; !ok || cur.generation != generation {
			f.x.dates[day] = dayState{generation: generation, bases: map[int]int64{0: 0}}
		}
		f.x.event.add(&indexedEvent{Record: changeAt(at, f.ord, pad), day: day, generation: generation, offset: f.off})
	}
}

func (f *fabric) publish() {
	f.x.dirty = true
	f.s.flush()
}

func (f *fabric) command(it *item) {
	f.t.Helper()
	appendCommand(f.t, f.s, it)
	f.s.flush()
}

func readyStore(t *testing.T, mutate ...func(*config)) *store {
	t.Helper()
	c := config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 100000, MaxLineMiB: 2}
	for _, m := range mutate {
		m(&c)
	}
	s, _, err := acquire(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	scanned(t, s)
	return s
}

func statusOf(t *testing.T, s *store) ledgerapi.Status {
	t.Helper()
	return query(t, s, ledgerapi.Request{Kind: "status"}).Status
}

func TestEventHotRetentionDeletion(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	old, now := time.Now().AddDate(0, 0, -3).Truncate(time.Hour), time.Now().Truncate(time.Hour)
	f.rows(old, 2*eventBlockSize+10, time.Second, retained1, 20)
	f.rows(now, eventBlockSize+5, time.Second, retained1, 20)
	f.publish()
	x := f.x
	if len(x.event.blocks) != 3 || len(x.event.tail) != 15 {
		t.Fatalf("fixture has %d blocks and %d tail rows", len(x.event.blocks), len(x.event.tail))
	}
	mixed := x.event.blocks[2]
	if len(mixed.spans) != 2 {
		t.Fatalf("the third block spans %d days", len(mixed.spans))
	}
	x.event.floor, x.event.hasFloor, x.event.trimmed, x.event.trimmedCount = keyFor(old, 0, 0, 0), true, true, 77
	decoded := x.event.meter.decodedBlocks.Load()
	f.command(&item{kind: itemDay, day: dayOf(old), drop: true})
	if len(x.event.blocks) != 1 || x.event.blocks[0] != mixed || len(x.event.tail) != 15 {
		t.Fatalf("after the deletion %d blocks and %d tail rows", len(x.event.blocks), len(x.event.tail))
	}
	if !x.event.hasFloor || !x.event.trimmed || x.event.trimmedCount != 77 || x.event.meter.decodedBlocks.Load() != decoded {
		t.Fatal("deleting a day changed the trim evidence or decoded a block")
	}
	status := statusOf(t, s)
	if status.Events != mixed.count+15 {
		t.Fatalf("Events %d, block metadata and tail say %d", status.Events, mixed.count+15)
	}
	got := query(t, s, ledgerapi.Request{Kind: "events"})
	if got.Total != eventBlockSize+5 || got.Total >= status.Events {
		t.Fatalf("%d visible events against %d stored", got.Total, status.Events)
	}
}

func TestEventHotPartialDayDeletion(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	at := time.Now().Truncate(time.Hour)
	f.rows(at, 20, time.Second, retained1, 20)
	f.publish()
	day := dayOf(at)
	state := f.x.dates[day]
	next := dayState{generation: state.generation, first: 105, bases: state.bases}
	f.command(&item{kind: itemDay, day: day, state: next})
	if got := query(t, s, ledgerapi.Request{Kind: "events"}); got.Total != 10 || got.Events[0].AccountChange.Order != 11 {
		t.Fatalf("%d events visible after the prefix was deleted", got.Total)
	}
	if f.x.event.trimmed || f.x.event.trimmedCount != 0 || f.x.event.hasFloor || len(f.x.event.tail) != 10 {
		t.Fatalf("prefix deletion touched the trim evidence or kept %d tail rows", len(f.x.event.tail))
	}
	f.command(&item{kind: itemDay, day: day, state: dayState{generation: state.generation + 1, bases: state.bases}})
	f.off = 1000
	f.rows(at.Add(time.Hour), 3, time.Second, state.generation+1, 20)
	f.publish()
	if got := query(t, s, ledgerapi.Request{Kind: "events"}); got.Total != 3 {
		t.Fatalf("%d events visible across a generation change", got.Total)
	}
}

func TestEventHotStatusFields(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	f.x.event.limit = 800 << 10
	ancient, old, now := time.Now().AddDate(0, 0, -5).Truncate(time.Hour), time.Now().AddDate(0, 0, -3).Truncate(time.Hour), time.Now().Truncate(time.Hour)
	f.rows(ancient, 2*eventBlockSize, time.Second, retained1, 1000)
	f.rows(old, 10, time.Second, retained1, 1000)
	f.rows(now, eventBlockSize-10+20, time.Second, retained1, 1000)
	f.publish()
	status := statusOf(t, s)
	e := f.x.event
	if !status.EventsTrimmed || status.EventsTrimmedCount != e.trimmedCount || status.EventsTrimmedCount == 0 || !status.EventFloor.Equal(e.floor.at) || status.EventIndexBytes != e.bytes() || status.EventIndexBytes > e.limit {
		t.Fatalf("status %+v against trimmed %d floor %v bytes %d", status, e.trimmedCount, e.floor.at, e.bytes())
	}
	f.command(&item{kind: itemDay, day: dayOf(old), drop: true})
	status = statusOf(t, s)
	visible := query(t, s, ledgerapi.Request{Kind: "events"}).Total
	if len(e.blocks) != 1 || status.Events != e.blockCount+len(e.tail) || status.Events <= visible || status.Events-visible != 10 {
		t.Fatalf("Events %d, metadata and tail %d, visible %d", status.Events, e.blockCount+len(e.tail), visible)
	}
	fresh := statusOf(t, readyStore(t))
	if fresh.EventsTrimmed || fresh.EventsTrimmedCount != 0 || !fresh.EventFloor.IsZero() || fresh.EventIndexBytes != 0 {
		t.Fatalf("fresh status %+v", fresh)
	}
}

func TestEventHotEventFloorIsDiagnosticOnly(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	at := time.Now().Truncate(time.Hour)
	f.x.dates[dayOf(at)] = dayState{generation: retained1, bases: map[int]int64{0: 0}}
	floor := keyFor(at, 5, 0, 7)
	f.x.event.floor, f.x.event.hasFloor, f.x.event.trimmed = floor, true, true
	for _, c := range []struct {
		order uint64
		seq   uint64
	}{{5, 3}, {5, 9}} {
		f.x.event.tail = append(f.x.event.tail, tailRowOf(t, eventRow{Record: changeAt(at, c.order, 5), Day: dayOf(at), Generation: retained1, Origin: 0, Seq: c.seq}))
	}
	f.publish()
	status := statusOf(t, s)
	got := query(t, s, ledgerapi.Request{Kind: "events"})
	if !status.EventFloor.Equal(at) || got.Total != 1 || got.Events[0].AccountChange.Order != 5 {
		t.Fatalf("floor %v, %d visible events", status.EventFloor, got.Total)
	}
}

func TestEventHotConfig(t *testing.T) {
	dir := t.TempDir()
	build := func(extra string) (config, error) {
		d, _ := json.Marshal(dir)
		return parse(json.RawMessage(`{"dir":` + string(d) + extra + `}`))
	}
	for _, extra := range []string{`,"index_max_events_mib":9007199254740992`, `,"index_max_events_mib":8796093022208`, `,"index_max_events_mib":0`, `,"index_max_events_mib":-1`, `,"index_max_events_mib":1.5`, `,"index_max_events_mib":"8"`, `,"index_max_events_mib":true`, `,"index_max_events_mib":null`, `,"index_max_events_mib_x":1`} {
		if _, err := build(extra); err == nil {
			t.Errorf("accepted %s", extra)
		}
	}
	if c, err := build(`,"index_max_events_mib":8796093022207`); err != nil || c.IndexMaxEventsMiB != 1<<43-1 {
		t.Fatalf("the largest accepted value: %+v, %v", c, err)
	}
	if limit := eventLimit(1<<43 - 1); limit <= 0 || limit>>20 != 1<<43-1 {
		t.Fatalf("shifting the largest value overflows: %d", limit)
	}
	if c, err := build(``); err != nil || c.IndexMaxEventsMiB != 64 {
		t.Fatalf("default %+v, %v", c, err)
	}
	if got := newEventIndex(config{}, func(bool) {}); got.limit != 64<<20 {
		t.Fatalf("zero config limit %d", got.limit)
	}
	s := readyStore(t, func(c *config) { c.IndexMaxEventsMiB = 8 })
	f := newFabric(t, s)
	now := time.Now().Truncate(time.Hour)
	f.rows(now, 3*eventBlockSize, time.Second, retained1, 1500)
	f.publish()
	if f.x.event.trimmed || len(f.x.event.blocks) != 3 {
		t.Fatalf("fixture %d blocks trimmed %v", len(f.x.event.blocks), f.x.event.trimmed)
	}
	for version, mib := range []int64{2, 1} {
		c := s.cfg
		c.IndexMaxEventsMiB = mib
		s.activate(t.Context(), c, uint64(version)+2)
	}
	s.flush()
	if !f.x.event.trimmed || f.x.event.bytes() > 1<<20 || f.x.event.limit != 1<<20 {
		t.Fatalf("after reloading to 1 MiB: bytes %d limit %d trimmed %v", f.x.event.bytes(), f.x.event.limit, f.x.event.trimmed)
	}
	f.x.event.hot(64)
	if !f.x.event.trimmed {
		t.Fatal("raising the limit cleared the trim evidence")
	}
}

func TestEventHotResetClearsEverything(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	f.x.event.limit = 800 << 10
	f.rows(time.Now().Truncate(time.Hour), 3*eventBlockSize+5, time.Second, retained1, 1000)
	f.publish()
	e := f.x.event
	if !e.hasFloor || !e.trimmed || e.trimmedCount == 0 || len(e.blocks) == 0 || len(e.tail) == 0 || e.next == 0 {
		t.Fatalf("fixture is vacuous: %+v", e.trimmedCount)
	}
	f.command(&item{kind: itemReset})
	if e.hasFloor || e.trimmed || e.trimmedCount != 0 || len(e.blocks) != 0 || len(e.tail) != 0 || e.bytes() != 0 || e.count() != 0 || e.next != 0 || e.origin != originActive {
		t.Fatalf("reset left state behind: %+v", e.trimmedCount)
	}
	status := statusOf(t, s)
	if status.EventsTrimmed || status.EventsTrimmedCount != 0 || !status.EventFloor.IsZero() || status.EventIndexBytes != 0 || status.Events != 0 {
		t.Fatalf("status after reset %+v", status)
	}
}

func TestEventHotFreezePanicClearsActiveEventState(t *testing.T) {
	s := readyStore(t)
	f := newFabric(t, s)
	f.x.event.limit = 800 << 10
	f.rows(time.Now().Truncate(time.Hour), 3*eventBlockSize+5, time.Second, retained1, 1000)
	f.publish()
	e := f.x.event
	floor, count := e.floor, e.trimmedCount
	if !e.hasFloor || !e.trimmed || count == 0 {
		t.Fatal("fixture is vacuous")
	}
	e.blocks = append(e.blocks, nil)
	f.publish()
	if len(e.blocks) != 0 || len(e.tail) != 0 || e.bytes() != 0 || e.count() != 0 {
		t.Fatalf("the recovery branch left %d blocks, %d tail rows, %d bytes", len(e.blocks), len(e.tail), e.bytes())
	}
	if !e.hasFloor || !e.trimmed || e.trimmedCount != count || compareKey(nil, e.floor, floor) != 0 {
		t.Fatal("the recovery branch changed the trim evidence")
	}
	degraded := s.currentSnapshot()
	if degraded.status.Ready || len(degraded.events.blocks)+len(degraded.events.tail) != 0 || degraded.status.EventsTrimmed {
		t.Fatalf("degraded snapshot %+v", degraded.status)
	}
	if err := s.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.flush()
	if e.hasFloor || e.trimmed || e.trimmedCount != 0 {
		t.Fatal("the rebuild kept the evidence")
	}
}

func TestEventHotFreezeDefectKeepsTrimEvidence(t *testing.T) {
	s := readyStore(t, func(c *config) {
		c.eventDecode = func(*eventBlock) ([]eventRow, error) { return nil, errors.New("injected decode failure") }
	})
	f := newFabric(t, s)
	f.x.event.limit = 800 << 10
	now := time.Now().Truncate(time.Hour)
	f.rows(now, 3*eventBlockSize, time.Second, retained1, 1000)
	f.publish()
	e := f.x.event
	floor, count := e.floor, e.trimmedCount
	if !e.trimmed || count == 0 {
		t.Fatal("fixture is vacuous")
	}
	var span sourceSpan
	for _, v := range e.blocks[0].spans {
		span = v
	}
	f.x.dates[dayOf(now)] = dayState{generation: retained1, first: (span.firstOffset + span.lastOffset) / 2, bases: map[int]int64{0: 0}}
	failures := f.x.failures
	f.publish()
	if f.x.poisoned != true || len(e.blocks) != 0 || e.bytes() != 0 || !e.hasFloor || e.trimmedCount != count || compareKey(nil, e.floor, floor) != 0 {
		t.Fatal("a failing boundary decode did not degrade the freeze while keeping the evidence")
	}
	if s.currentSnapshot().status.Ready || f.x.failures+s.maintenanceFailures < failures+1 {
		t.Fatal("the degraded snapshot was ready or no failure was counted")
	}
	f.command(&item{kind: itemReset})
	if e.hasFloor || e.trimmed || e.trimmedCount != 0 {
		t.Fatal("reset kept the evidence")
	}
}

func TestEventHotOnlineEqualsReplayWithoutTrim(t *testing.T) {
	s := readyStore(t)
	now := time.Now().Truncate(time.Hour)
	for i := range 3*eventBlockSize + 11 {
		r := changeAt(now.Add(time.Duration(i)*time.Second), uint64(i+1), 10)
		r.AccountID = "a" + string(rune('a'+i%3))
		s.ObserveRecord(t.Context(), r)
	}
	s.flush()
	online := visibleIdentity(t, s)
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if replayed := visibleIdentity(t, rebuilt); replayed != online {
		t.Fatal("the replayed index differs from the online index")
	}
}

func TestEventHotWriteDoesNotWaitForTheIndex(t *testing.T) {
	s := readyStore(t)
	g := newGate(t, s)
	g.hold()
	now := time.Now().Truncate(time.Hour)
	s.ObserveRecord(t.Context(), changeAt(now, 1, 10))
	g.awaitReached(t)
	done := make(chan struct{})
	go func() {
		for i := range 20 {
			s.ObserveRecord(t.Context(), changeAt(now.Add(time.Duration(i+2)*time.Second), uint64(i+2), 10))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("event writes waited for the stalled index")
	}
	g.open()
	s.flush()
	if got := query(t, s, ledgerapi.Request{Kind: "events"}); got.Total != 21 {
		t.Fatalf("the index caught up to %d of 21 events", got.Total)
	}
}

func TestEventHotConfigKeySet(t *testing.T) {
	var keys []string
	keys = append(keys, jsonFields(config{})...)
	slices.Sort(keys)
	want := []string{"dir", "index_max_calls", "index_max_events_mib", "index_max_mib", "max_line_mib", "retention_days", "retention_mib"}
	if !slices.Equal(keys, want) {
		t.Fatalf("config keys %v", keys)
	}
	for _, key := range keys {
		for _, banned := range []string{"budget", "records", "pinned"} {
			if strings.Contains(key, banned) {
				t.Fatalf("key %s", key)
			}
		}
	}
}

func jsonFields(v any) []string {
	data, _ := json.Marshal(v)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(data, &m)
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
