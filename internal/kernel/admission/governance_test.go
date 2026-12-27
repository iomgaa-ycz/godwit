package admission

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func startConfigured(ctx context.Context, tbl *Table, id string, onFullWait bool) <-chan result {
	ch := make(chan result, 1)
	go func() {
		p, err := tbl.AdmitConfigured(ctx, id, onFullWait)
		ch <- result{permit: p, err: err, when: time.Now()}
	}()
	synctest.Wait()
	return ch
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestConfiguredLaneReadsTheTableAtTheGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		if p, err := tbl.AdmitConfigured(t.Context(), "p", false); p != nil || err != nil {
			t.Fatalf("an unconfigured project got %v, %v", p, err)
		}
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 1, QueueLimit: 2, QueueWait: 10 * time.Second}})
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if p, err := tbl.AdmitConfigured(gone, "p", false); p != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("a call whose context had ended got %v, %v", p, err)
		}
		counts(t, tbl, "p", 0, 0)
		holder := granted(t, startConfigured(t.Context(), tbl, "p", false), "the holder")
		early := startConfigured(t.Context(), tbl, "p", false)
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 1, QueueLimit: 1, QueueWait: 2 * time.Second}})
		counts(t, tbl, "p", 1, 1)
		rej, _ := rejected(t, startConfigured(t.Context(), tbl, "p", false), "a call over the lowered queue limit")
		if rej.Reason != ReasonQueueFull || rej.RetryAfter != time.Second {
			t.Fatalf("got %+v", rej)
		}
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 1, QueueLimit: 3, QueueWait: 2 * time.Second}})
		late := startConfigured(t.Context(), tbl, "p", false)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if rej, _ := rejected(t, late, "the call queued under the shorter wait"); rej.Reason != ReasonQueueWait {
			t.Fatalf("got %+v", rej)
		}
		waiting(t, early, "the call queued under the longer wait")
		time.Sleep(8 * time.Second)
		synctest.Wait()
		if rej, _ := rejected(t, early, "the call queued under the longer wait"); rej.Reason != ReasonQueueWait {
			t.Fatalf("got %+v", rej)
		}
		short := startConfigured(t.Context(), tbl, "p", false)
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 1, QueueLimit: 3, QueueWait: 5 * time.Second}})
		long := startConfigured(t.Context(), tbl, "p", false)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if rej, _ := rejected(t, short, "the call queued before queue_wait was raised"); rej.Reason != ReasonQueueWait {
			t.Fatalf("got %+v", rej)
		}
		waiting(t, long, "the call queued after queue_wait was raised")
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if rej, _ := rejected(t, long, "the call queued after queue_wait was raised"); rej.Reason != ReasonQueueWait {
			t.Fatalf("got %+v", rej)
		}
		holder.Release()
		holder.Release()
		counts(t, tbl, "p", 0, 0)
	})
}

func TestConfigureRaisesLowersAndRemoves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 1}})
		holder := granted(t, startConfigured(t.Context(), tbl, "p", false), "the holder")
		a, b, c := startConfigured(t.Context(), tbl, "p", false), startConfigured(t.Context(), tbl, "p", false), startConfigured(t.Context(), tbl, "p", false)
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 2}})
		synctest.Wait()
		pa := granted(t, a, "the first in line after the raise")
		waiting(t, b, "the second in line")
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 1}})
		counts(t, tbl, "p", 2, 2)
		holder.Release()
		synctest.Wait()
		waiting(t, b, "the second in line while over the lowered limit")
		if got := tbl.Full(); !slices.Equal(got, []string{"p"}) {
			t.Fatalf("Full %q", got)
		}
		tbl.Configure(nil)
		synctest.Wait()
		pb, pc := granted(t, b, "the second after the removal"), granted(t, c, "the third after the removal")
		counts(t, tbl, "p", 3, 0)
		if got := tbl.Full(); got != nil {
			t.Fatalf("Full %q after the removal", got)
		}
		tbl.Configure(map[string]Limits{"p": {MaxConcurrency: 2}})
		if got := tbl.Full(); !slices.Equal(got, []string{"p"}) {
			t.Fatalf("Full %q after adding it back", got)
		}
		pa.Release()
		pb.Release()
		pc.Release()
		counts(t, tbl, "p", 0, 0)
		tbl.mu.Lock()
		_, kept := tbl.lanes["p"]
		tbl.mu.Unlock()
		if kept {
			t.Fatal("the lane outlived its last permit")
		}
	})
}

func TestFullNamesTheProjectsAtTheirLimitInByteOrder(t *testing.T) {
	tbl := New()
	tbl.Configure(map[string]Limits{"a": {MaxConcurrency: 1}, "project/a": {MaxConcurrency: 1}, "b": {MaxConcurrency: 2}, "B": {MaxConcurrency: 1}})
	if got := tbl.Full(); got != nil {
		t.Fatalf("Full %q with nothing in flight", got)
	}
	var held []*Permit
	for _, id := range []string{"project/a", "b", "a", "B"} {
		p, err := tbl.AdmitConfigured(t.Context(), id, false)
		if err != nil || p == nil {
			t.Fatal(err)
		}
		held = append(held, p)
	}
	if got := tbl.Full(); !slices.Equal(got, []string{"B", "a", "project/a"}) {
		t.Fatalf("Full %q", got)
	}
	for _, p := range held {
		p.Release()
	}
}

func TestGovernanceUnderConcurrentUse(t *testing.T) {
	tbl := New()
	names := []string{"a", "b", "c", "project/a"}
	configs := []map[string]Limits{
		{"a": {MaxConcurrency: 1}, "b": {MaxConcurrency: 2, QueueLimit: 3}, "project/a": {MaxConcurrency: 1}},
		{"a": {MaxConcurrency: 3}, "c": {MaxConcurrency: 1, QueueWait: time.Millisecond}},
		nil,
	}
	tbl.Configure(configs[0])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var bad sync.Map
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; ; n++ {
				select {
				case <-stop:
					return
				default:
				}
				p, err := tbl.AdmitConfigured(ctx, names[(i+n)%len(names)], n%3 == 0)
				if err != nil {
					continue
				}
				p.Release()
			}
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			tbl.Configure(configs[n%len(configs)])
		}
	}()
	var samples atomic.Int64
	go func() {
		defer wg.Done()
		accounts := New()
		lim := Limits{MaxConcurrency: 1}
		for n := 0; n == 0 || !closed(stop); n++ {
			first, err := accounts.Admit(ctx, "acct", lim)
			if err != nil {
				return
			}
			began, second := make(chan struct{}), make(chan *Permit, 1)
			go func() {
				p, _ := accounts.Admit(ctx, "acct", lim, &Timing{Notify: func(n Notice) {
					if !n.Begin {
						return
					}
					got := tbl.Full()
					if !slices.IsSorted(got) || slices.ContainsFunc(got, func(n string) bool { return !slices.Contains(names, n) }) {
						bad.Store(fmt.Sprint(got), true)
					}
					samples.Add(1)
					close(began)
				}})
				second <- p
			}()
			select {
			case <-began:
			case <-ctx.Done():
			}
			first.Release()
			(<-second).Release()
		}
	}()
	time.Sleep(200 * time.Millisecond)
	tbl.Configure(nil)
	close(stop)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("deadlock: the workers did not stop")
	}
	bad.Range(func(k, _ any) bool { t.Errorf("Full returned %v", k); return true })
	if samples.Load() == 0 {
		t.Fatal("no account wait took the full list")
	}
	for _, id := range names {
		counts(t, tbl, id, 0, 0)
	}
}
