package ledger

import (
	"context"
	"encoding/json"
	"go/ast"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type layoutDump struct {
	Generation    int
	Bases         map[int]int64
	ArchiveBase   int64
	UnpackedSize  int64
	SourcePacked  bool
	LastSource    string
	DeletePending bool
	First         int64
	StateGen      uint64
	StateBases    map[int]int64
}

func layoutOf(t *testing.T, s *store, day string) string {
	t.Helper()
	s.ioMu.Lock()
	d := s.days[day]
	var dump layoutDump
	if d != nil {
		dump.Generation, dump.Bases, dump.ArchiveBase = d.generation, d.bases, d.archiveBase
		dump.UnpackedSize, dump.SourcePacked, dump.LastSource, dump.DeletePending = d.unpackedSize, d.sourcePacked, d.lastSource, d.deletePending
	}
	s.ioMu.Unlock()
	state := owned(t, s).dates[day]
	dump.First, dump.StateGen, dump.StateBases = state.first, state.generation, state.bases
	encoded, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func absolutePositions(t *testing.T, s *store, day string) map[string]int64 {
	t.Helper()
	rows := allCalls(t, s)
	bases := owned(t, s).dates[day].bases
	out := map[string]int64{}
	for _, row := range rows {
		if row.Day != day {
			continue
		}
		offset := row.Offset
		if row.Segment >= 0 {
			offset += bases[row.Segment]
		}
		out[row.Record.CallID] = offset
	}
	return out
}

func (v snapshot) summariesFor(t *testing.T) []ledgerapi.Summary {
	t.Helper()
	rows, err := v.summaries(ledgerapi.Window{})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestStopCancelsMaintenanceWaitingForAnInstallReply(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	g.hold()
	s.ObserveRecord(t.Context(), recordAt("queued", time.Now()))
	g.awaitReached(t)
	s.start(t.Context())
	waitFor(t, "the maintenance goroutine to queue a rebuild", func() bool {
		appended, applied := s.sequences()
		return appended-applied > 2
	})
	s.markClosed()
	s.stopMaintenance()
	g.open()
	s.seal()
	s.drain()
	if !s.indexerExited() {
		t.Fatal("the index goroutine outlived the drain")
	}
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after the drain items=%d weight=%d", items, weight)
	}
}

func TestStopWakesWritersBlockedOnAdmission(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.pipe.budgetBytes = 2 * minEntryWeight
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	for i := range 2 {
		s.ObserveRecord(t.Context(), recordAt("row-"+strconv.Itoa(i), at))
	}
	g.awaitReached(t)
	blocked := make(chan struct{})
	go func() {
		s.ObserveRecord(t.Context(), recordAt("blocked", at))
		close(blocked)
	}()
	waitFor(t, "the writer to block on admission", func() bool {
		_, waiters := s.waiterCounts()
		return waiters == 1
	})
	s.markClosed()
	s.stopMaintenance()
	s.seal()
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the blocked writer did not return at the seal")
	}
	g.open()
	s.drain()
	if !s.indexerExited() {
		t.Fatal("the index goroutine outlived the drain")
	}
	s.mu.Lock()
	failures := s.writeFailures
	s.mu.Unlock()
	if failures != 1 {
		t.Fatalf("the rejected write did not count a failure: %d", failures)
	}
}

func TestBarrierReturnsTheTerminalSnapshotAfterTheDrain(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	s.ObserveRecord(t.Context(), recordAt("queued", at))
	g.awaitReached(t)
	pending := beginQuery(s, ledgerapi.Request{Kind: "calls"})
	waitFor(t, "the query to reach the barrier", func() bool {
		waiters, _ := s.waiterCounts()
		return waiters == 1
	})
	s.markClosed()
	s.stopMaintenance()
	s.seal()
	g.open()
	s.drain()
	if out := awaitQuery(t, pending); out.Total != 1 {
		t.Fatalf("blocked query after the drain %d", out.Total)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 1 {
		t.Fatalf("query after the drain %d", got.Total)
	}
	if _, err := s.view(t.Context()); err == nil {
		t.Fatal("the internal barrier used the terminal snapshot")
	}
}

func TestTerminalSnapshotFollowsLogicalRetention(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 100000)
	scanned(t, s)
	at := time.Now().Truncate(time.Hour)
	compressed := at.AddDate(0, 0, -2)
	removed := at.AddDate(0, 0, -3)
	for i := range 3 {
		s.ObserveRecord(t.Context(), recordAt("kept-"+strconv.Itoa(i), compressed))
		s.ObserveRecord(t.Context(), recordAt("gone-"+strconv.Itoa(i), removed))
	}
	s.flush()
	s.markClosed()
	if err := s.compressDay(t.Context(), compressed.Local().Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	if err := s.deleteDay(t.Context(), removed.Local().Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	s.stopMaintenance()
	s.seal()
	s.drain()
	terminal := s.terminalSnapshot()
	if terminal == nil {
		t.Fatal("no terminal snapshot")
	}
	rows, err := terminal.summaries(ledgerapi.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("terminal rows %d", len(rows))
	}
	for _, row := range rows {
		if _, err := s.readFull(row); err != nil {
			t.Fatalf("retained record %s is not readable: %v", row.Record.CallID, err)
		}
	}
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, rebuilt) != visibleIdentity(t, s) {
		t.Fatal("the terminal snapshot and a rescan of the final directory disagree")
	}
}

type captureHandler struct {
	mu       sync.Mutex
	messages []string
	attrs    [][2]string
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messages = append(h.messages, r.Message)
	r.Attrs(func(a slog.Attr) bool {
		h.attrs = append(h.attrs, [2]string{a.Key, a.Value.String()})
		return true
	})
	return nil
}

func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

func (h *captureHandler) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messages = nil
	h.attrs = nil
}

func (h *captureHandler) values(key string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, pair := range h.attrs {
		if pair[0] == key {
			out = append(out, pair[1])
		}
	}
	return out
}

func (h *captureHandler) warned() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, message := range h.messages {
		if message == "ledger operation failed" {
			return true
		}
	}
	return false
}

func noisy(seed, n int) string {
	b := make([]byte, n)
	x := uint32(seed)*2654435761 + 1 //nolint:gosec
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return string(b)
}

func TestRebuildUsesTheAcceptedConfigurationWhenTheConsumerLags(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("first", at))
	s.ObserveRecord(t.Context(), recordAt("second", at.Add(time.Second)))
	s.flush()
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total == 2 {
		t.Fatalf("the small limit kept every row: %d", got.Total)
	}
	g := newGate(t, s)
	g.hold()
	s.activate(t.Context(), config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000}, 2)
	g.awaitReached(t)
	rebuilt := make(chan error, 1)
	go func() { rebuilt <- s.scan(t.Context()) }()
	waitFor(t, "the rebuild to queue its install", func() bool {
		appended, applied := s.sequences()
		return appended-applied >= 3
	})
	g.open()
	if err := <-rebuilt; err != nil {
		t.Fatal(err)
	}
	s.flush()
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 2 {
		t.Fatalf("the rebuild used the stale limit: %d rows", got.Total)
	}
}

func TestReplayEmitsMaintenanceWarnings(t *testing.T) {
	handler := &captureHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(previous) })
	dir := t.TempDir()
	s := newStore(t, dir, 100000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	for i := range 512 {
		r := recordAt("row-"+strconv.Itoa(i), at)
		r.Call.Model = noisy(i, 4096)
		s.ObserveRecord(t.Context(), r)
	}
	s.flush()
	s.activate(t.Context(), config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 100000, IndexMaxMiB: 1}, 2)
	s.flush()
	handler.reset()
	if err := s.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.flush()
	if !handler.warned() {
		t.Fatal("the replay dropped its maintenance warning")
	}
}

func TestFreezePanicKeepsTheVersionMonotone(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.ObserveRecord(t.Context(), recordAt("kept", time.Now()))
	s.flush()
	before := s.currentSnapshot().version
	if before == 0 {
		t.Fatal("no version was published")
	}
	x := owned(t, s)
	x.blocks = append(x.blocks, nil)
	x.dirty = true
	snap := x.freeze()
	if snap.version < before {
		t.Fatalf("the degraded snapshot regressed the version from %d to %d", before, snap.version)
	}
	if snap.status.Ready {
		t.Fatal("the degraded snapshot reported a ready index")
	}
	if again := x.freeze(); again.version != snap.version {
		t.Fatalf("freezing an unchanged degraded state advanced the version from %d to %d", snap.version, again.version)
	}
}

func TestFreezePanicInsidePublishDegradesTheIndexAndRecovers(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	x := owned(t, s)
	x.blocks = append(x.blocks, nil)
	x.dirty = true
	s.flush()
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready || status.MaintenanceFailures != 1 {
		t.Fatalf("status after the freeze panic %+v", status)
	}
	if _, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"}); err == nil {
		t.Fatal("a calls query succeeded on a degraded index")
	}
	degraded := s.currentSnapshot()
	if len(degraded.blocks)+len(degraded.tail)+len(degraded.events.blocks)+len(degraded.events.tail)+len(degraded.days) != 0 {
		t.Fatalf("the degraded snapshot kept index content %+v", degraded)
	}
	s.flush()
	if again := s.currentSnapshot(); again.version != degraded.version {
		t.Fatalf("an unchanged degraded refreeze advanced the version from %d to %d", degraded.version, again.version)
	}
	s.ObserveRecord(t.Context(), recordAt("later", at.Add(time.Second)))
	s.flush()
	if appended, applied := s.sequences(); appended != applied {
		t.Fatalf("the items after the freeze panic were not applied: %d of %d", applied, appended)
	}
	if err := s.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.flush()
	if got := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500}); got.Total != 2 {
		t.Fatalf("rows after the rebuild %d", got.Total)
	}
	x = owned(t, s)
	x.blocks = append(x.blocks, nil)
	x.dirty = true
	s.stop()
	appended, _ := s.sequences()
	if term := s.terminalSnapshot(); term == nil || term.status.Ready || term.applied != appended {
		t.Fatalf("terminal snapshot after the freeze panic %+v", term)
	}
}

func TestInstallBehindABacklogNeitherDuplicatesNorLosesEntries(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 100000)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	day := at.Local().Format(dayLayout)
	g.hold()
	for i := range 64 {
		s.ObserveRecord(t.Context(), recordAt("row-"+strconv.Itoa(i), at))
	}
	g.awaitReached(t)
	s.start(t.Context())
	waitFor(t, "the install to queue behind the backlog", func() bool {
		appended, applied := s.sequences()
		return appended-applied == 65
	})
	g.open()
	ready(t, s)
	rows := allCalls(t, s)
	if len(rows) != 64 {
		t.Fatalf("rows after the install %d", len(rows))
	}
	seen := map[string]int{}
	for _, row := range rows {
		seen[row.Record.CallID]++
	}
	for i := range 64 {
		id := "row-" + strconv.Itoa(i)
		if seen[id] != 1 {
			t.Fatalf("record %s appears %d times", id, seen[id])
		}
	}
	positions := absolutePositions(t, s, day)
	if len(positions) != 64 {
		t.Fatalf("absolute positions %d", len(positions))
	}
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, rebuilt) != visibleIdentity(t, s) {
		t.Fatal("the installed index and a rescan of the same directory disagree")
	}
	if got := absolutePositions(t, rebuilt, day); len(got) != len(positions) {
		t.Fatalf("rescanned positions %d against %d", len(got), len(positions))
	} else {
		for id, offset := range positions {
			if got[id] != offset {
				t.Fatalf("record %s moved from %d to %d after the rescan", id, offset, got[id])
			}
		}
	}
}

func TestCommandSlotsBlockTheFifthCommand(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.pipe.commandSlots = 4
	g := newGate(t, s)
	g.hold()
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("entry", at))
	g.awaitReached(t)
	for i := range 4 {
		appendCommand(t, s, &item{kind: itemDay, day: "1970-01-01", state: dayState{generation: uint64(i + 1)}})
	}
	items, weight := s.pendingItems()
	if items != 5 || weight != minEntryWeight {
		t.Fatalf("occupancy with four commands and one entry items=%d weight=%d", items, weight)
	}
	blocked := make(chan struct{})
	go func() {
		appendCommand(t, s, &item{kind: itemReset})
		close(blocked)
	}()
	waitFor(t, "the fifth command to block", func() bool {
		_, waiters := s.waiterCounts()
		return waiters == 1
	})
	if !s.ioMu.TryLock() {
		t.Fatal("the command slot wait holds ioMu")
	}
	s.ioMu.Unlock()
	_, commandHigh, _, commands := s.occupancy()
	if commandHigh > 4 || commands != 4 {
		t.Fatalf("command occupancy high=%d used=%d", commandHigh, commands)
	}
	g.open()
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the fifth command did not proceed")
	}
	s.flush()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after the drain items=%d weight=%d", items, weight)
	}
}

func TestCycleKeepsTheRecoveryObligationAfterAFailedRebuild(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	s.flush()
	day := at.Local().Format(dayLayout)
	broken := filepath.Join(dir, day+".jsonl.gz")
	if err := os.WriteFile(broken, []byte("broken gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendPoisoned(t, s)
	s.flush()
	s.cycle(t.Context(), time.Now())
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready {
		t.Fatal("a failed rebuild left the index ready")
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	s.cycle(t.Context(), time.Now())
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; !status.Ready {
		t.Fatal("the next cycle did not retry the rebuild")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 1 {
		t.Fatalf("rows after recovery %d", got.Total)
	}
}

func TestCycleRebuildsAnUnreadyIndexThatWasNeverPoisoned(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	s.flush()
	appendCommand(t, s, &item{kind: itemReset})
	s.flush()
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready {
		t.Fatal("the reset command left the index ready")
	}
	s.cycle(t.Context(), time.Now())
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; !status.Ready {
		t.Fatal("cycle did not rebuild an unready index")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 1 {
		t.Fatalf("rows after recovery %d", got.Total)
	}
}

func TestHotReloadMatchesStepByStepAcceptance(t *testing.T) {
	base := time.Now().Truncate(time.Hour)
	ops := []scriptOp{
		{kind: "write", day: 0, id: "h1"},
		{kind: "write", day: 0, id: "h2"},
		{kind: "hot", max: 1},
		{kind: "write", day: 0, id: "h3"},
		{kind: "hot", max: 1000},
	}
	batch := newScriptStore(t)
	step := newScriptStore(t)
	runScript(t, batch, base, ops, true)
	runScript(t, step, base, ops, false)
	if dumpIndex(t, batch) != dumpIndex(t, step) {
		t.Fatal("batched and stepped hot reload diverged")
	}
}

func TestConcurrentHotReloadsKeepTheNewestConfiguration(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	var wg sync.WaitGroup
	for w := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 1000 {
				s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1000 + w*10 + i%7}, uint64(2+w*1000+i)) //nolint:gosec
			}
		}()
	}
	wg.Wait()
	s.flush()
	s.mu.Lock()
	applied := s.appliedConfig
	s.mu.Unlock()
	if applied != 2001 {
		t.Fatalf("applied configuration version %d", applied)
	}
	maxCalls := owned(t, s).indexMaxCalls
	if maxCalls != 1000+10+999%7 {
		t.Fatalf("applied index max calls %d", maxCalls)
	}
	if s.currentSnapshot() == nil {
		t.Fatal("hot reload never published a snapshot")
	}
}

func TestFreezeTargetIsOnlyComputedByTheMergeFunction(t *testing.T) {
	found := false
	for _, file := range productionFiles(t) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "publishNeeded" {
				continue
			}
			found = true
			uses := 0
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.Ident); ok && sel.Name == "mergedBarrier" {
						uses++
					}
				}
				return true
			})
			if uses != 1 {
				t.Fatalf("publishNeeded calls mergedBarrier %d times", uses)
			}
		}
	}
	if !found {
		t.Fatal("publishNeeded was not found")
	}
}
