package ledger

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestReleaseRevokesALateActivateSlotWithoutWaitingForIt(t *testing.T) {
	t.Parallel()
	rt := newRuntime(t)
	pr, err := rt.Prepare([]pluginrt.Entry{entry(t, t.TempDir(), 1)})
	if err != nil {
		t.Fatal(err)
	}
	value, _ := pr.Set().Service(ledgerapi.ServiceName)
	old := value.(*store)
	t.Cleanup(old.stop)
	old.mu.Lock()
	locked := true
	defer func() {
		if locked {
			old.mu.Unlock()
		}
	}()
	if err := pr.Commit(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the late activate to hold its command slot", func() bool {
		_, _, _, commands := old.occupancy()
		return commands == 1
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := rt.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, _, commands := old.occupancy(); commands != 0 {
		t.Fatalf("release left %d command slots occupied", commands)
	}
	if old.terminalSnapshot() == nil || !old.indexerExited() {
		t.Fatal("the drain of a store whose index goroutine never started published no terminal snapshot")
	}
	views := make(chan snapshot, 1)
	go func() { views <- old.readView() }()
	select {
	case snap := <-views:
		if snap.applied != 0 || snap.status.Ready {
			t.Fatalf("terminal view while mu is held %+v", snap.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readView waited for mu")
	}
	old.mu.Unlock()
	locked = false
	waitFor(t, "the late activate to return", func() bool { return len(rt.Statuses()[0].Retiring) == 0 })
	if appended, _ := old.sequences(); appended != 0 || !old.indexerExited() {
		t.Fatalf("the late hot reload entered a sealed queue: appended=%d", appended)
	}
	if _, _, _, commands := old.occupancy(); commands != 0 {
		t.Fatalf("the late activate left %d command slots occupied", commands)
	}
}

func TestUnchangedRefreezeKeepsTheVersionAndAVersionChangeClearsTheCache(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("one", at))
	s.flush()
	first := s.currentSnapshot().version
	s.flush()
	s.flush()
	if again := s.currentSnapshot().version; again != first {
		t.Fatalf("an unchanged refreeze advanced the version from %d to %d", first, again)
	}
	cached := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cache)
	}
	query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	if got := cached(); got != 1 {
		t.Fatalf("cache entries after one query: %d", got)
	}
	s.ObserveRecord(t.Context(), recordAt("two", at.Add(time.Second)))
	s.flush()
	if got := cached(); got != 0 {
		t.Fatalf("cache kept %d entries across a version change", got)
	}
}

func queryUnlessNotReady(s *store, kind string) error {
	_, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: kind, Limit: 500})
	if err != nil && err.Error() == "ledger: index is not ready" {
		return nil
	}
	return err
}

func TestWritesQueriesMaintenanceAndScansRunTogether(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := config{Dir: dir, RetentionDays: 2, IndexMaxCalls: 100000, MaxLineMiB: 2}
	s, _, err := acquire(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	scanned(t, s)
	g := newGate(t, s)
	base := time.Now().Truncate(time.Hour)
	var background, writers sync.WaitGroup
	var finished atomic.Bool
	background.Go(func() {
		for i := 0; !finished.Load(); i++ {
			if i%2 == 0 {
				g.hold()
			} else {
				g.open()
			}
			time.Sleep(time.Millisecond)
		}
		g.open()
	})
	background.Go(func() {
		for !finished.Load() {
			if err := s.scan(t.Context()); err != nil {
				t.Errorf("scan: %v", err)
				return
			}
			s.maintain(t.Context(), time.Now())
		}
	})
	for range 3 {
		background.Go(func() {
			for i := 0; !finished.Load(); i++ {
				kind := []string{"calls", "status", "events"}[i%3]
				if err := queryUnlessNotReady(s, kind); err != nil {
					t.Errorf("query %s: %v", kind, err)
					return
				}
			}
		})
	}
	for w := range 8 {
		writers.Go(func() {
			for i := range 300 {
				s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("w%d-%03d", w, i), base.AddDate(0, 0, -(i%3)).Add(time.Duration(i)*time.Millisecond)))
			}
		})
	}
	writers.Wait()
	finished.Store(true)
	background.Wait()
	s.flush()
	if appended, applied := s.sequences(); appended != applied {
		t.Fatalf("applied %d of %d", applied, appended)
	}
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after quiescence items=%d weight=%d", items, weight)
	}
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if !status.Ready || status.WriteFailures != 0 || status.MaintenanceFailures != 0 {
		t.Fatalf("status after the run %+v", status)
	}
	rebuilt, err := openStore(cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, s) != visibleIdentity(t, rebuilt) {
		t.Fatal("the online index and a rescan of the final directory disagree")
	}
}
