package ledger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestFailureCountersVisibleThroughCachedQueries(t *testing.T) {
	for _, operation := range []string{"oversized", "open", "maintenance"} {
		t.Run(operation, func(t *testing.T) {
			s := newStoreWith(t, t.TempDir(), 1000, 1)
			scanned(t, s)
			now := time.Now().Truncate(time.Second)
			at := now.AddDate(0, 0, -1)
			s.ObserveRecord(t.Context(), recordAt("accepted", at))
			var fail func()
			switch operation {
			case "oversized":
				r, _ := sizedRecord(t, (1<<20)+1, now)
				fail = func() { s.ObserveRecord(t.Context(), r) }
			case "open":
				path := filepath.Join(s.dir, now.Local().Format(dayLayout)+".jsonl")
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				fail = func() { s.ObserveRecord(t.Context(), recordAt("rejected", now)) }
			case "maintenance":
				path := filepath.Join(s.dir, at.Local().Format(dayLayout)+".jsonl.gz")
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				fail = func() { s.maintain(t.Context(), now) }
			}
			requests := []ledgerapi.Request{{Kind: "calls"}, {Kind: "stats"}, {Kind: "call", CallID: "accepted"}, {Kind: "events"}}
			check := func(writes, maintenance uint64, total int) {
				t.Helper()
				for _, q := range append(requests, ledgerapi.Request{Kind: "status"}) {
					got := query(t, s, q)
					if got.Status.WriteFailures != writes || got.Status.MaintenanceFailures != maintenance {
						t.Errorf("%s failures=(%d,%d) want=(%d,%d)", q.Kind, got.Status.WriteFailures, got.Status.MaintenanceFailures, writes, maintenance)
					}
					if (q.Kind == "calls" || q.Kind == "stats") && got.Total != total {
						t.Errorf("%s total=%d want=%d", q.Kind, got.Total, total)
					}
					if q.Kind == "call" && (got.Record == nil || got.Record.CallID != "accepted") {
						t.Error("accepted detail lost after failure")
					}
				}
			}
			check(0, 0, 1)
			var writes, maintenance uint64
			for range 2 {
				fail()
				if operation == "maintenance" {
					maintenance++
				} else {
					writes++
				}
				check(writes, maintenance, 1)
			}
			s.ObserveRecord(t.Context(), recordAt("after-failure", at))
			check(writes, maintenance, 2)
		})
	}
}

func waitQueryFlights(t *testing.T, s *store, want int) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.Lock()
		got := len(s.flights)
		s.mu.Unlock()
		if got == want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("in-flight queries=%d want=%d", got, want)
		case <-ticker.C:
		}
	}
}

func TestFailureCountersSeparateFlightsAndPreventStaleRefill(t *testing.T) {
	for _, maintenance := range []bool{false, true} {
		name := "write"
		if maintenance {
			name = "maintenance"
		}
		t.Run(name, func(t *testing.T) {
			s := newStoreWith(t, t.TempDir(), 1000, 1)
			scanned(t, s)
			at := time.Now().Truncate(time.Second)
			s.ObserveRecord(t.Context(), recordAt("accepted", at))
			q := ledgerapi.Request{Kind: "call", CallID: "accepted"}
			type outcome struct {
				result ledgerapi.Result
				err    error
			}
			begin := func() <-chan outcome {
				done := make(chan outcome, 1)
				go func() {
					result, err := s.Query(context.Background(), ledgerapi.QueryContext{}, q)
					done <- outcome{result, err}
				}()
				return done
			}
			s.diskMu.Lock()
			locked := true
			defer func() {
				if locked {
					s.diskMu.Unlock()
				}
			}()
			old := begin()
			waitQueryFlights(t, s, 1)
			if maintenance {
				s.failure(true)
			} else {
				r, _ := sizedRecord(t, (1<<20)+1, at)
				s.ObserveRecord(t.Context(), r)
			}
			fresh := begin()
			waitQueryFlights(t, s, 1)
			s.diskMu.Unlock()
			locked = false
			for i, done := range []<-chan outcome{old, fresh} {
				select {
				case got := <-done:
					if got.err != nil {
						t.Fatal(got.err)
					}
					if got.result.Record == nil || got.result.Record.CallID != "accepted" || got.result.Status.WriteFailures+got.result.Status.MaintenanceFailures != 1 {
						t.Fatalf("query %d result=%+v", i, got.result)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("query did not finish")
				}
			}
			got := query(t, s, q).Status
			if (!maintenance && (got.WriteFailures != 1 || got.MaintenanceFailures != 0)) || (maintenance && (got.WriteFailures != 0 || got.MaintenanceFailures != 1)) {
				t.Fatalf("stale flight refilled cache: %+v", got)
			}
		})
	}
}
