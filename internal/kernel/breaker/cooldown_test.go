package breaker

import (
	"testing"
	"time"
)

func TestCooldownDoubles(t *testing.T) {
	sec := func(n ...int) []time.Duration {
		var out []time.Duration
		for _, s := range n {
			out = append(out, time.Duration(s)*time.Second)
		}
		return out
	}
	t.Run("failure-rate openings in a row", func(t *testing.T) {
		r := newRig(t)
		now := t0
		for i, want := range sec(60, 120, 240, 300, 300) {
			if i > 0 {
				r.write(r.probe("a", now), now, Answered)
			}
			r.openByRate("a", now)
			s := r.st("a", now)
			if got := s.Until.Sub(now); got != want || s.Epoch != uint64(i+1) || s.ReopenStreak != i+1 {
				t.Fatalf("opening %d lasts %v at epoch %d with %d reopens, want %v at epoch %d with %d", i+1, got, s.Epoch, s.ReopenStreak, want, i+1, i+1)
			}
			now = s.Until
		}
	})
	for _, tc := range []struct {
		name string
		open func(r *rig)
		want []time.Duration
	}{
		{"probe failures after a consecutive opening", func(r *rig) { r.run("a", t0, "FFFFF") }, sec(60, 60, 120, 240, 300, 300)},

		{"probe failures after a failure-rate opening", func(r *rig) { r.openByRate("a", t0) }, sec(60, 120, 240, 300, 300)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			tc.open(r)
			now := t0
			for i, want := range tc.want {
				s := r.st("a", now)
				if s.State != Open || s.Until.Sub(now) != want {
					t.Fatalf("opening %d: %+v at t0+%v, want open for %v", i+1, s, now.Sub(t0), want)
				}
				now = s.Until
				r.write(r.probe("a", now), now, Failure)
			}
		})
	}
}

func TestReopenForgetsTheLastClose(t *testing.T) {
	r := newRig(t)
	r.openByRate("a", t0)
	r.write(r.probe("a", at(60)), at(60), Answered)
	r.openByRate("a", at(60))
	r.write(r.probe("a", at(310)), at(310), Success)
	if s := r.st("a", at(310)); s.State != Closed || s.ReopenStreak != 2 {
		t.Fatalf("status %+v, want closed with the reopen count still 2", s)
	}
}

func TestReopenCountClears(t *testing.T) {
	for _, tc := range []struct {
		streak int
		wait   time.Duration
	}{
		{1, 120 * time.Second},
		{2, 240 * time.Second},
		{4, 600 * time.Second},
	} {
		r := newRig(t)
		r.openByRate("a", t0)
		now := r.st("a", t0).Until
		for i := 1; i < tc.streak; i++ {
			r.write(r.probe("a", now), now, Failure)
			now = r.st("a", now).Until
		}
		r.write(r.probe("a", now), now, Success)
		if s := r.st("a", now); s.State != Closed || s.ReopenStreak != tc.streak {
			t.Fatalf("count %d: after the probe %+v, want closed with the count kept", tc.streak, s)
		}

		r.run("a", now.Add(10*time.Second), "F")
		r.run("a", now.Add(tc.wait-time.Second), "S")
		if s := r.st("a", now.Add(tc.wait)); s.ReopenStreak != tc.streak {
			t.Fatalf("count %d: %v - 1s after the probe, the count is %d, want it kept", tc.streak, tc.wait, s.ReopenStreak)
		}
		r.run("a", now.Add(tc.wait), "S")
		if s := r.st("a", now.Add(tc.wait)); s.ReopenStreak != 0 || s.State != Closed {
			t.Fatalf("count %d: %v after the probe, %+v, want the count cleared", tc.streak, tc.wait, s)
		}
	}
}
