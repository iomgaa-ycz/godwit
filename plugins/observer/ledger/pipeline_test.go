package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type gateControl struct {
	mu      sync.Mutex
	armed   bool
	release chan struct{}
	reached chan struct{}
}

func newGate(t *testing.T, s *store) *gateControl {
	t.Helper()
	g := &gateControl{}
	t.Cleanup(g.open)
	s.pipe.gate = func() {
		g.mu.Lock()
		if !g.armed || g.release == nil {
			g.armed = false
			g.mu.Unlock()
			return
		}
		g.armed = false
		ch, reached := g.release, g.reached
		g.mu.Unlock()
		close(reached)
		<-ch
	}
	return g
}

func (g *gateControl) hold() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = true
	g.release = make(chan struct{})
	g.reached = make(chan struct{})
}

func (g *gateControl) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = false
	if g.release != nil {
		close(g.release)
		g.release = nil
	}
}

func (g *gateControl) awaitReached(t *testing.T) {
	t.Helper()
	g.mu.Lock()
	reached := g.reached
	g.mu.Unlock()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("index goroutine did not reach the gate")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		case <-ticker.C:
		}
	}
}

func allCalls(t *testing.T, s *store) []ledgerapi.Summary {
	t.Helper()
	var rows []ledgerapi.Summary
	for offset := 0; ; {
		page, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls", Limit: 500, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, page.Calls...)
		offset += len(page.Calls)
		if len(page.Calls) == 0 || offset >= page.Total {
			return rows
		}
	}
}

type indexDump struct {
	Calls  []ledgerapi.Summary
	Events []contract.Record
	Status ledgerapi.Status
	Dates  map[string]dayState
}

func dumpIndex(t *testing.T, s *store) string {
	t.Helper()
	events, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "events"})
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "status"})
	if err != nil {
		t.Fatal(err)
	}
	status.Status.WriteFailures, status.Status.MaintenanceFailures = 0, 0
	encoded, err := json.Marshal(indexDump{Calls: allCalls(t, s), Events: events.Events, Status: status.Status, Dates: cloneDates(owned(t, s).dates)})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func owned(t *testing.T, s *store) *indexState {
	t.Helper()
	s.flush()
	return s.pipe.idx
}

func digestOf(t *testing.T, v any) string {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func visibleIdentity(t *testing.T, s *store) string {
	t.Helper()
	rows := allCalls(t, s)
	calls := make([]string, 0, len(rows))
	for _, row := range rows {
		row.Day, row.Offset, row.Segment, row.DayGeneration = "", 0, 0, 0
		calls = append(calls, digestOf(t, row))
	}
	events, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "events"})
	if err != nil {
		t.Fatal(err)
	}
	eventDigests := make([]string, 0, len(events.Events))
	for _, event := range events.Events {
		eventDigests = append(eventDigests, digestOf(t, event))
	}
	callsTotal, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "status"})
	if err != nil {
		t.Fatal(err)
	}
	days := make([]string, 0)
	for day := range owned(t, s).dates {
		days = append(days, day)
	}
	slices.Sort(calls)
	slices.Sort(eventDigests)
	slices.Sort(days)
	encoded, err := json.Marshal(struct {
		Calls    []string
		Events   []string
		Days     []string
		Total    int
		EvTotal  int
		Events2  int
		Skipped  uint64
		Earliest time.Time
	}{calls, eventDigests, days, callsTotal.Total, events.Total, status.Status.Events, status.Status.SkippedLines, status.Status.Earliest})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestReadYourWritesBarrierBlocksUntilApplied(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	s.ObserveRecord(t.Context(), recordAt("first", at))
	g.awaitReached(t)
	if appended, applied := s.sequences(); appended <= applied {
		t.Fatalf("ObserveRecord did not return with the index goroutine stopped: appended=%d applied=%d", appended, applied)
	}
	done := beginQuery(s, ledgerapi.Request{Kind: "calls"})
	var early *queryOutcome
	waitFor(t, "barrier registration or query return", func() bool {
		waiters, _ := s.waiterCounts()
		if waiters == 1 {
			return true
		}
		select {
		case got := <-done:
			early = &got
			return true
		default:
			return false
		}
	})
	if early != nil {
		t.Fatalf("query returned before the barrier was satisfied: %+v", early.result)
	}
	g.open()
	out := awaitQuery(t, done)
	if out.Total != 1 || len(out.Calls) != 1 || out.Calls[0].Record.CallID != "first" {
		t.Fatalf("query after the barrier %+v", out)
	}
}

func TestWritePathDoesNotWaitForTheIndex(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	g.hold()
	at := time.Now().Truncate(time.Second)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		for i := range 8 {
			s.ObserveRecord(t.Context(), recordAt("row-"+strconv.Itoa(i), at))
		}
	}()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("ObserveRecord waited for the stopped index goroutine")
	}
	g.awaitReached(t)
	items, weight := s.pendingItems()
	if items != 8 || weight != 8*minEntryWeight {
		t.Fatalf("in-flight occupancy items=%d weight=%d", items, weight)
	}
	if !s.ioMu.TryLock() {
		t.Fatal("the stopped index goroutine holds ioMu")
	}
	s.ioMu.Unlock()
	g.open()
	s.flush()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after drain items=%d weight=%d", items, weight)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 8 {
		t.Fatalf("records after drain %d", got.Total)
	}
}

func TestIndexGoroutineIsIndependentOfStoreLocks(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	before, _ := s.sequences()
	s.diskMu.Lock()
	s.ioMu.Lock()
	defer s.diskMu.Unlock()
	defer s.ioMu.Unlock()
	for i := range 3 {
		tok, err := s.reserveEntry(t.Context(), minEntryWeight)
		if err != nil {
			t.Fatal(err)
		}
		loc := ledgerapi.Summary{Day: at.Local().Format(dayLayout), Offset: int64(i)}
		s.submit(tok, deriveEntry(recordAt("probe-"+strconv.Itoa(i), at), loc, dayState{generation: 1}))
		s.releaseToken(tok)
	}
	applied := make(chan uint64, 1)
	go func() {
		s.flush()
		_, done := s.sequences()
		applied <- done
	}()
	select {
	case got := <-applied:
		if got != before+3 {
			t.Fatalf("applied sequence %d, want %d", got, before+3)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the barrier did not complete while the caller held diskMu and ioMu")
	}
}

func TestMergedBarrierTargetIsTheMaximum(t *testing.T) {
	for _, tc := range []struct {
		name    string
		targets []uint64
		want    uint64
	}{
		{"single", []uint64{7}, 7},
		{"ascending", []uint64{1, 4, 9}, 9},
		{"descending", []uint64{9, 4, 1}, 9},
		{"duplicates", []uint64{3, 3, 5, 5}, 5},
		{"with zero", []uint64{0, 2, 0}, 2},
		{"empty", nil, 0},
	} {
		if got := mergedBarrier(tc.targets); got != tc.want {
			t.Fatalf("%s: mergedBarrier(%v)=%d want=%d", tc.name, tc.targets, got, tc.want)
		}
	}
}

func TestMergedBarrierKeepsBothWaitersBehindTheLargerTarget(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	for i := range applyChunk {
		s.ObserveRecord(t.Context(), recordAt("a-"+strconv.Itoa(i), at))
	}
	g.hold()
	for i := range 44 {
		s.ObserveRecord(t.Context(), recordAt("b-"+strconv.Itoa(i), at.Add(time.Second)))
	}
	g.awaitReached(t)
	first := beginQuery(s, ledgerapi.Request{Kind: "calls", Offset: 0})
	second := beginQuery(s, ledgerapi.Request{Kind: "calls", Offset: 1})
	waitFor(t, "two barrier requests", func() bool {
		waiters, _ := s.waiterCounts()
		return waiters == 2
	})
	select {
	case got := <-second:
		t.Fatalf("the larger barrier returned before the gate opened: %+v", got.result)
	default:
	}
	g.open()
	one := awaitQuery(t, first)
	two := awaitQuery(t, second)
	if one.Total != applyChunk+44 || two.Total != applyChunk+44 {
		t.Fatalf("merged barrier results %d and %d", one.Total, two.Total)
	}
	if one.Calls[0].Record.CallID != "a-0" || two.Calls[0].Record.CallID != "a-1" {
		t.Fatalf("paged results %s and %s", one.Calls[0].Record.CallID, two.Calls[0].Record.CallID)
	}
}

func TestSnapshotPrefixMatchesAppliedSequence(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	for round := range 2 {
		for i := range applyChunk {
			s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("r%d-%03d", round, i), at))
		}
	}
	s.flush()
	g.hold()
	for i := range applyChunk {
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("r2-%03d", i), at))
	}
	g.awaitReached(t)
	snap := s.currentSnapshot()
	if snap == nil {
		t.Fatal("no snapshot was published")
	}
	_, applied := s.sequences()
	if len(snap.tail)+blockCounts(snap) != 2*applyChunk {
		t.Fatalf("snapshot rows before the stopped block: %d", len(snap.tail)+blockCounts(snap))
	}
	if snap.applied != applied {
		t.Fatalf("snapshot applied=%d sequence=%d", snap.applied, applied)
	}
	g.open()
	s.flush()
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 3*applyChunk {
		t.Fatalf("rows after drain %d", got.Total)
	}
}

func blockCounts(v *snapshot) int {
	total := 0
	for _, b := range v.blocks {
		total += b.count
	}
	return total
}

func TestHotReloadAppliesInAcceptedOrder(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("one", at))
	s.ObserveRecord(t.Context(), recordAt("two", at.Add(time.Second)))
	g.hold()
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1}, 2)
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1000}, 3)
	g.awaitReached(t)
	g.open()
	s.flush()
	out := query(t, s, ledgerapi.Request{Kind: "calls"})
	if out.Total != 0 || out.Status.CallsTrimmedCount != 2 || !out.Status.CallsTrimmed {
		t.Fatalf("hot reload order %+v", out.Status)
	}
	if got := owned(t, s).indexMaxCalls; got != 1000 {
		t.Fatalf("the applied limit after the two hot reloads is %d, want the last accepted one (1000)", got)
	}
}

func TestLifecycleStartsIndexerOnFirstAppendOnly(t *testing.T) {
	dir := t.TempDir()
	s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if !s.indexerExited() {
		t.Fatal("acquire started the index goroutine")
	}
	release(s)
	if !s.indexerExited() {
		t.Fatal("abandoned store kept the index goroutine")
	}
	next := newStore(t, dir, 1000)
	if !next.indexerExited() {
		t.Fatal("acquire started the index goroutine")
	}
	scanned(t, next)
	if next.indexerExited() {
		t.Fatal("the install command did not start the index goroutine")
	}
	next.ObserveRecord(t.Context(), recordAt("late", time.Now()))
	next.flush()
	if got := query(t, next, ledgerapi.Request{Kind: "calls"}); got.Total != 1 {
		t.Fatalf("records after start %d", got.Total)
	}
}

func TestDrainAppliesEveryQueuedItemBeforeRelease(t *testing.T) {
	dir := t.TempDir()
	cfg := config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000}
	s, _, err := acquire(cfg)
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	for i := range 16 {
		s.ObserveRecord(t.Context(), recordAt("queued-"+strconv.Itoa(i), at))
	}
	g.awaitReached(t)
	appended, _ := s.sequences()
	released := make(chan struct{})
	go func() { release(s); close(released) }()
	waitFor(t, "the store to be sealed", func() bool { return s.sealed() })
	if s.terminalSnapshot() != nil || s.indexerExited() {
		t.Fatal("the drain completed while the index goroutine was stopped")
	}
	select {
	case <-released:
		t.Fatal("release finished while the index goroutine was stopped")
	default:
	}
	g.open()
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("release did not finish after the gate opened")
	}
	terminal := s.terminalSnapshot()
	if terminal == nil {
		t.Fatal("no terminal snapshot")
	}
	if terminal.applied != appended || len(terminal.tail) != 16 {
		t.Fatalf("terminal applied=%d want=%d rows=%d", terminal.applied, appended, len(terminal.tail))
	}
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after drain items=%d weight=%d", items, weight)
	}
	if !s.indexerExited() {
		t.Fatal("index goroutine outlived the drain")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 16 {
		t.Fatalf("terminal query %d", got.Total)
	}
}
