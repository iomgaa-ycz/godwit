package admission

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type notices struct {
	mu    sync.Mutex
	table *Table
	got   []Notice
	free  []bool
}

func (n *notices) note(v Notice) {
	n.table.mu.Lock()
	n.table.mu.Unlock() //nolint:staticcheck
	n.mu.Lock()
	n.got = append(n.got, v)
	n.free = append(n.free, true)
	n.mu.Unlock()
}

func TestNoticesCoverQueueAndRPMAndRunOutsideTheTableLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tb := New()
		lim := Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 2 * time.Minute}
		first, err := tb.Admit(t.Context(), "a", lim)
		if err != nil {
			t.Fatal(err)
		}
		n := &notices{table: tb}
		timing := Timing{Notify: n.note}
		done := make(chan error, 1)
		go func() {
			p, err := tb.Admit(t.Context(), "a", lim, &timing)
			if err == nil {
				p.Release()
			}
			done <- err
		}()
		synctest.Wait()
		n.mu.Lock()
		if len(n.got) != 1 || n.got[0].Stage != StageQueue || !n.got[0].Begin || n.got[0].Start.IsZero() {
			t.Fatalf("while queued: %+v", n.got)
		}
		n.mu.Unlock()
		time.Sleep(2 * time.Second)
		first.Release()
		synctest.Wait()
		time.Sleep(time.Minute)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		want := []struct {
			stage Stage
			begin bool
		}{{StageQueue, true}, {StageQueue, false}, {StageRPM, true}, {StageRPM, false}}
		if len(n.got) != len(want) {
			t.Fatalf("notices %+v", n.got)
		}
		for i, w := range want {
			if n.got[i].Stage != w.stage || n.got[i].Begin != w.begin || !n.free[i] {
				t.Errorf("notice %d: %+v (table lock free %v), want %v begin=%v with the lock free", i, n.got[i], n.free[i], w.stage, w.begin)
			}
		}
		if n.got[1].Wait != timing.QueueWait || n.got[3].Wait != timing.RPMWait || n.got[1].Wait != 2*time.Second || n.got[3].Wait <= 0 {
			t.Errorf("waits %v and %v against timing %v and %v", n.got[1].Wait, n.got[3].Wait, timing.QueueWait, timing.RPMWait)
		}
		if !n.got[2].Start.Equal(timing.RPMStart) || !n.got[0].Start.Equal(timing.QueueStart) {
			t.Errorf("starts %v %v, timing %v %v", n.got[0].Start, n.got[2].Start, timing.QueueStart, timing.RPMStart)
		}
	})
}

func TestNoticesEndWhenTheWaitIsCancelledOrTimesOut(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tb := New()
				lim := Limits{MaxConcurrency: 1, QueueWait: 5 * time.Second}
				held, err := tb.Admit(t.Context(), "a", lim)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				n := &notices{table: tb}
				timing := Timing{Notify: n.note}
				done := make(chan error, 1)
				go func() {
					_, err := tb.Admit(ctx, "a", lim, &timing)
					done <- err
				}()
				synctest.Wait()
				if mode == "cancel" {
					cancel()
				}
				if err := <-done; err == nil {
					t.Fatal("admitted")
				}
				n.mu.Lock()
				defer n.mu.Unlock()
				if len(n.got) != 2 || !n.got[0].Begin || n.got[1].Begin || n.got[1].Stage != StageQueue || !n.free[0] || !n.free[1] || n.got[1].Wait != timing.QueueWait {
					t.Fatalf("notices %+v free %v timing %+v", n.got, n.free, timing)
				}
			})
		})
	}
}

func TestNoNoticeWithoutAWait(t *testing.T) {
	tb := New()
	n := &notices{table: tb}
	timing := Timing{Notify: n.note}
	p, err := tb.Admit(t.Context(), "a", Limits{MaxConcurrency: 1, MaxRPM: 5}, &timing)
	if err != nil {
		t.Fatal(err)
	}
	p.Release()
	if len(n.got) != 0 {
		t.Fatalf("notices %+v for an admission that did not wait", n.got)
	}
}
