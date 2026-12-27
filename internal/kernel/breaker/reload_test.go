package breaker

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestGenerationChange(t *testing.T) {
	r := newRig(t)
	old := r.enter("a", t0)
	r.run("a", t0, "FFFFF")
	open := r.st("a", at(1))
	look := r.tb.Snapshot(at(1))
	if open.State != Open || !near(open.Health, 0.32768) {
		t.Fatalf("status %+v, want open with health 0.32768", open)
	}

	if shut, _ := r.tb.Look("a", 2, at(1)); shut {
		t.Fatal("Look of generation 2: shut by the state of generation 1")
	}
	if h := r.tb.Health("a", 2); h != 1 {
		t.Fatalf("health of generation 2 is %v, want a new account's 1", h)
	}
	if h := r.tb.Health("a", 1); !near(h, 0.32768) {
		t.Fatalf("health of generation 1 is %v, want 0.32768", h)
	}
	if after := r.tb.Snapshot(at(1)); !slices.Equal(look, after) {
		t.Fatalf("Look and Health changed the table:\n%+v\n%+v", look, after)
	}

	tk, _ := r.tb.Enter("a", 2, at(1), "g2")
	if tk == nil || tk.Probe || tk.Epoch != 0 {
		t.Fatalf("Enter of generation 2: %+v, want an ordinary attempt at epoch 0", tk)
	}
	fresh := Status{ID: "a", Generation: 2, State: Closed, Health: 1}
	if s := r.st("a", at(1)); s != fresh {
		t.Fatalf("status %+v, want %+v", s, fresh)
	}

	r.write(old, at(2), Failure)
	if s := r.st("a", at(2)); s != fresh || r.n(EventWriteAccountChanged) != 1 {
		t.Fatalf("status %+v and %d drops, want %+v and 1", s, r.n(EventWriteAccountChanged), fresh)
	}

	r.tb.Write(tk, at(2), Failure, DefaultThreshold)
	for range 4 {
		r.tb.Write(r.mustEnter(2, at(2)), at(2), Failure, DefaultThreshold)
	}
	opened := r.st("a", at(3))
	if opened.State != Open || opened.Generation != 2 {
		t.Fatalf("status %+v, want generation 2 open", opened)
	}

	if shut, _ := r.tb.Look("a", 2, at(3)); !shut {
		t.Fatal("Look of generation 2: not shut by its own open breaker")
	}
	if shut, _ := r.tb.Look("a", 1, at(3)); shut {
		t.Fatal("Look of generation 1: shut by the state of generation 2")
	}
	for _, now := range []time.Time{at(3), opened.Until.Add(time.Hour)} {
		stale, until := r.tb.Enter("a", 1, now, "g1")
		if stale == nil || stale.Probe || !until.IsZero() {
			t.Fatalf("Enter of generation 1 at t0+%v: %+v, want an ordinary attempt", now.Sub(t0), stale)
		}
		r.tb.Write(stale, now, Failure, DefaultThreshold)
		if s := r.st("a", at(3)); s != opened {
			t.Fatalf("an attempt of generation 1 changed generation 2's state:\n%+v\n%+v", opened, s)
		}
	}
	if r.n(EventWriteAccountChanged) != 3 {
		t.Fatalf("%d drops counted, want 3", r.n(EventWriteAccountChanged))
	}
}

func (r *rig) mustEnter(gen uint64, now time.Time) *Ticket {
	r.t.Helper()
	r.seq++
	tk, _ := r.tb.Enter("a", gen, now, fmt.Sprintf("m%d", r.seq))
	if tk == nil {
		r.t.Fatalf("Enter(a, generation %d) was turned away", gen)
	}
	return tk
}

func TestRetainDropsTheStateOfRemovedAccounts(t *testing.T) {
	r := newRig(t)
	gone := r.enter("b", t0)
	for _, id := range []string{"a", "b", "c"} {
		r.run(id, t0, "FFFFF")
	}
	r.tb.Retain([]string{"a", "c", "not-an-account"})
	var ids []string
	for _, s := range r.tb.Snapshot(at(1)) {
		ids = append(ids, s.ID)
		if s.State != Open {
			t.Errorf("account %s: %+v, want its state kept", s.ID, s)
		}
	}
	if !slices.Equal(ids, []string{"a", "c"}) {
		t.Fatalf("accounts left %v, want [a c]", ids)
	}
	r.write(gone, at(1), Failure)
	if r.n(EventWriteAccountChanged) != 1 || len(r.tb.Snapshot(at(1))) != 2 {
		t.Fatalf("a result for a removed account was not dropped, or made its state again: %v", r.tb.Snapshot(at(1)))
	}
	if shut, _ := r.tb.Look("b", gen1, at(1)); shut {
		t.Fatal("Look: a removed account is shut")
	}

	if tk := r.enter("b", at(1)); tk.Probe || tk.Epoch != 0 {
		t.Fatalf("ticket %+v, want an ordinary attempt at epoch 0", tk)
	}
}

func TestStaleEnterAfterRetainIsGoneWithTheNextRetain(t *testing.T) {
	r := newRig(t)
	old := r.enter("a", t0)
	r.run("a", t0, "FFFFF")
	r.tb.Retain([]string{"b"})
	if len(r.tb.Snapshot(at(1))) != 0 {
		t.Fatal("Retain left the state of a removed account")
	}

	r.enter("a", at(1))
	r.write(old, at(1), Failure)
	if s := r.st("a", at(1)); s.State != Closed || s.Generation != 1 || s.Consecutive != 1 || r.n(EventWriteSuperseded) != 0 {
		t.Fatalf("status %+v, want the made-again state of generation 1 to have taken the failure", s)
	}
	r.tb.Retain([]string{"b"})
	if len(r.tb.Snapshot(at(1))) != 0 {
		t.Fatal("the next Retain left the state made for nothing")
	}

	r.write(r.enter("a", at(2)), at(2), Failure)
	if tk, _ := r.tb.Enter("a", 2, at(3), "g2"); tk == nil || tk.Probe {
		t.Fatalf("Enter of generation 2: %+v", tk)
	}
	if s := r.st("a", at(3)); s.Generation != 2 || s.State != Closed || s.Consecutive != 0 || s.Samples != 0 || s.Health != 1 {
		t.Fatalf("status %+v, want generation 2 afresh", s)
	}
}

func TestOneProbeUnderContention(t *testing.T) {
	r := newRig(t)
	r.run("a", t0, "FFFFF")
	const n = 64
	tickets := make([]*Ticket, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tickets[i], _ = r.tb.Enter("a", gen1, at(60), fmt.Sprintf("g%d", i))
		}()
	}
	wg.Wait()
	given := 0
	for _, tk := range tickets {
		if tk != nil {
			given++
			if !tk.Probe {
				t.Errorf("ticket %+v given with the breaker open, not the probe", tk)
			}
		}
	}
	if given != 1 || r.n(EventHalfOpen) != 1 {
		t.Fatalf("%d probes given and %d half-open events, want 1 and 1", given, r.n(EventHalfOpen))
	}
}

func TestConcurrentUse(t *testing.T) {
	r := newRig(t)
	ids := []string{"a", "b", "c"}
	outcomes := []Outcome{Success, Failure, Pushback, Answered, NoResult, Failure, Stopped, Success, Failure}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 500 {
				id, now := ids[(g+i)%3], at(i%500)
				r.tb.Look(id, gen1, now)
				if tk, _ := r.tb.Enter(id, gen1, now, fmt.Sprintf("g%d-%d", g, i)); tk != nil {
					r.tb.Write(tk, now, outcomes[(g+i)%len(outcomes)], DefaultThreshold)
				}
				switch i % 50 {
				case 0:
					r.tb.Snapshot(now)
				case 1:
					r.tb.Retain(ids)
				case 2:
					r.tb.Health(id, gen1)
				}
			}
		}()
	}
	wg.Wait()
	for _, s := range r.tb.Snapshot(at(0)) {
		bad := s.Health < 0 || s.Health > 1 || s.Failures > s.Samples || s.Consecutive < 0 ||
			s.State == HalfOpen && s.LeaseUntil.IsZero() || s.State == Open && s.Until.IsZero()
		if bad {
			t.Errorf("an impossible state after the run: %+v", s)
		}
	}
}
