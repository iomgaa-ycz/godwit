package ledger

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func appendPoisoned(t *testing.T, s *store) {
	t.Helper()
	tok, err := s.reserveEntry(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.releaseToken(tok)
	if !s.submit(tok, &item{kind: itemEntry, day: "1970-01-01", state: dayState{}}) {
		t.Fatal("poisoned entry was rejected")
	}
}

func appendCommand(t *testing.T, s *store, it *item) {
	t.Helper()
	tok, err := s.reserveCommand(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.releaseToken(tok)
	if !s.submit(tok, it) {
		t.Fatal("command submission was rejected")
	}
}

func emptyHistory(s *store) *indexState {
	return newIndexState(s.cfg, map[string]dayState{})
}

func installWithin(t *testing.T, s *store, history *indexState) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.install(t.Context(), history) }()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("the install command did not complete within 30s")
		return nil
	}
}

func countRows(t *testing.T, s *store) int {
	t.Helper()
	x := owned(t, s)
	total := len(x.tail) + x.event.count()
	for _, b := range x.blocks {
		total += b.count
	}
	return total
}

func TestBudgetBackpressureKeepsOccupancyBounded(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.pipe.budgetBytes = 16 * minEntryWeight
	s.pipe.commandSlots = 4
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	for i := range 16 {
		s.ObserveRecord(t.Context(), recordAt("row-"+strconv.Itoa(i), at))
	}
	g.awaitReached(t)
	ctx, cancel := context.WithCancel(t.Context())
	blocked := make(chan struct{})
	go func() {
		s.ObserveRecord(ctx, recordAt("blocked", at))
		close(blocked)
	}()
	waitFor(t, "the writer to block on admission", func() bool {
		_, waiters := s.waiterCounts()
		return waiters == 1
	})
	items, weight := s.pendingItems()
	if items != 16 || weight != 16*minEntryWeight {
		t.Fatalf("in-flight occupancy items=%d weight=%d", items, weight)
	}
	if !s.ioMu.TryLock() {
		t.Fatal("the admission wait holds ioMu")
	}
	s.ioMu.Unlock()
	cancel()
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled writer did not return")
	}
	items, weight = s.pendingItems()
	if items != 16 || weight != 16*minEntryWeight {
		t.Fatalf("occupancy after the cancelled write items=%d weight=%d", items, weight)
	}
	s.mu.Lock()
	failures := s.writeFailures
	s.mu.Unlock()
	if failures != 1 {
		t.Fatalf("cancelled write did not count a failure: %d", failures)
	}
	g.open()
	s.flush()
	entryHigh, commandHigh, used, commands := s.occupancy()
	if entryHigh > s.pipe.budgetBytes || commandHigh > s.pipe.commandSlots || used != 0 || commands != 0 {
		t.Fatalf("high water entry=%d command=%d used=%d commands=%d", entryHigh, commandHigh, used, commands)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 16 {
		t.Fatalf("zero drop violated: %d", got.Total)
	}
}

func TestLargeEntryFitsTheDefaultBudget(t *testing.T) {
	s := newStoreWith(t, t.TempDir(), 1000, 8)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	r, _ := sizedRecord(t, 8<<20, at)
	s.ObserveRecord(t.Context(), r)
	s.flush()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after a maximal line items=%d weight=%d", items, weight)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 1 || got.Status.WriteFailures != 0 {
		t.Fatalf("maximal line %+v", got.Status)
	}
}

func TestPoisonedItemIsolatesAndKeepsLaterItems(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	s.ObserveRecord(t.Context(), recordAt("warmup", at))
	g.awaitReached(t)
	s.ObserveRecord(t.Context(), recordAt("good-one", at))
	appendPoisoned(t, s)
	s.ObserveRecord(t.Context(), recordAt("good-two", at.Add(time.Second)))
	g.open()
	s.flush()
	appended, applied := s.sequences()
	if appended != applied {
		t.Fatalf("applied %d of %d items", applied, appended)
	}
	if rows := countRows(t, s); rows != 3 {
		t.Fatalf("rows around the poisoned one: %d", rows)
	}
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if status.Ready || status.MaintenanceFailures != 1 {
		t.Fatalf("poisoned index status %+v", status)
	}
	if _, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"}); err == nil {
		t.Fatal("poisoned index answered a query")
	}
}

func TestInstallRefusesToWhitewashAPoisonedGeneration(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	appendCommand(t, s, &item{kind: itemReset})
	appendPoisoned(t, s)
	s.flush()
	if err := installWithin(t, s, emptyHistory(s)); err == nil {
		t.Fatal("install reported success inside a poisoned generation")
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready {
		t.Fatal("install set the index ready while poisoned")
	}
	if err := s.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.flush()
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; !status.Ready {
		t.Fatal("a second rebuild did not recover the index")
	}
}

func TestInstallPanicCompletesItsReply(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	history := emptyHistory(s)
	history.calls = 1 << 30
	history.blocks = []*block{nil}
	if err := installWithin(t, s, history); err == nil {
		t.Fatal("a panicking install reported success")
	}
	s.flush()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after a panicking install items=%d weight=%d", items, weight)
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready {
		t.Fatal("a panicking install left the index ready")
	}
}

func TestCycleRebuildsAnUnreadyIndexAndSkipsAReadyOne(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	for i := range 5 {
		s.ObserveRecord(t.Context(), recordAt("row-"+strconv.Itoa(i), at))
	}
	s.flush()
	readyBefore, _ := s.sequences()
	s.cycle(t.Context(), time.Now())
	readyAfter, _ := s.sequences()
	if readyAfter != readyBefore {
		t.Fatalf("a ready cycle rebuilt the index: %d then %d", readyBefore, readyAfter)
	}
	expired := at.AddDate(0, 0, -400)
	s.ObserveRecord(t.Context(), recordAt("old", expired))
	appendPoisoned(t, s)
	s.flush()
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready {
		t.Fatal("the poisoned index stayed ready")
	}
	s.cycle(t.Context(), time.Now())
	if _, err := os.Stat(filepath.Join(s.cfg.Dir, expired.Local().Format(dayLayout)+".jsonl")); !os.IsNotExist(err) {
		t.Fatal("the expired day was not deleted in the recovering cycle")
	}
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if !status.Ready || status.MaintenanceFailures != 1 {
		t.Fatalf("cycle did not recover the index: %+v", status)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 5 {
		t.Fatalf("rebuilt index rows %d", got.Total)
	}
}

func TestSealedStoreRejectsEveryAppend(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.markClosed()
	s.stopMaintenance()
	s.seal()
	s.drain()
	if !s.indexerExited() {
		t.Fatal("drain did not finish the index goroutine")
	}
	before := query(t, s, ledgerapi.Request{Kind: "status"}).Status.WriteFailures
	s.ObserveRecord(t.Context(), recordAt("rejected", at))
	if after := query(t, s, ledgerapi.Request{Kind: "status"}).Status.WriteFailures; after != before+1 {
		t.Fatalf("sealed write did not count a failure: %d then %d", before, after)
	}
	if err := installWithin(t, s, emptyHistory(s)); err == nil {
		t.Fatal("sealed install reported success")
	}
	if _, err := s.stageDay(t.Context(), at.Local().Format(dayLayout)); err == nil {
		t.Fatal("sealed staging reported success")
	}
	if err := s.deleteDay(t.Context(), at.Local().Format(dayLayout)); err == nil {
		t.Fatal("sealed deletion reported success")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 0 {
		t.Fatalf("sealed store accepted a record: %d", got.Total)
	}
}

func TestSealRevokesProducerReservations(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	g := newGate(t, s)
	g.hold()
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("queued", at))
	g.awaitReached(t)
	commandToken, err := s.reserveCommand(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	entryToken, err := s.reserveEntry(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.pendingItems()
	if before != 3 {
		t.Fatalf("occupied items before sealing: %d", before)
	}
	s.seal()
	items, weight := s.pendingItems()
	if items != 1 || weight != minEntryWeight {
		t.Fatalf("occupancy after sealing items=%d weight=%d", items, weight)
	}
	if s.submit(commandToken, &item{kind: itemReset}) || s.submit(entryToken, &item{kind: itemEntry}) {
		t.Fatal("sealed pipeline accepted an append")
	}
	s.releaseToken(commandToken)
	s.releaseToken(entryToken)
	if items, weight := s.pendingItems(); items != 1 || weight != minEntryWeight {
		t.Fatalf("occupancy after releasing revoked tokens items=%d weight=%d", items, weight)
	}
	for i := range 8 {
		s.ObserveRecord(t.Context(), recordAt("sealed-"+strconv.Itoa(i), at))
		s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 5}, uint64(10+i))
		if items, weight := s.pendingItems(); items != 1 || weight != minEntryWeight {
			t.Fatalf("iteration %d changed the sealed occupancy items=%d weight=%d", i, items, weight)
		}
	}
	g.open()
	s.drain()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after drain items=%d weight=%d", items, weight)
	}
}
