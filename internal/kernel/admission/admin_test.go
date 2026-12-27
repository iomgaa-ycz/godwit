package admission

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestManagementSnapshotTracksUnlimitedInflightAndQueuedConsistently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		table := New()
		unlimited, err := table.Admit(t.Context(), "unlimited", Limits{})
		if err != nil {
			t.Fatal(err)
		}
		if table.Snapshot()["unlimited"].InFlight != 1 {
			t.Fatal("unlimited attempt invisible")
		}
		unlimited.Release()
		unlimited.Release()
		if table.Snapshot()["unlimited"].InFlight != 0 {
			t.Fatal("release not idempotent")
		}
		first, err := table.Admit(t.Context(), "limited", Limits{MaxConcurrency: 1})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			p, err := table.Admit(t.Context(), "limited", Limits{MaxConcurrency: 1, QueueWait: time.Minute})
			if err != nil {
				t.Error(err)
			} else {
				p.Release()
			}
			close(done)
		}()
		synctest.Wait()
		if got := table.Snapshot()["limited"]; got != (Status{InFlight: 1, Queued: 1}) {
			t.Fatal(got)
		}
		first.Release()
		<-done
		if got := table.Snapshot()["limited"]; got != (Status{}) {
			t.Fatal(got)
		}
	})
}
