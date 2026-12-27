package breaker

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHalfOpenLease(t *testing.T) {
	r := newRig(t)
	r.run("a", t0, "FFFFF")
	look := func(now time.Time) (bool, time.Time) { return r.tb.Look("a", gen1, now) }

	before := r.tb.Snapshot(at(30))
	if shut, until := look(at(30)); !shut || !until.Equal(at(60)) {
		t.Fatalf("Look at t0+30s: %v until t0+%v, want shut until t0+60s", shut, until.Sub(t0))
	}
	if tk, until := r.tb.Enter("a", gen1, at(30), "x"); tk != nil || !until.Equal(at(60)) {
		t.Fatalf("Enter at t0+30s: %v until t0+%v, want turned away until t0+60s", tk, until.Sub(t0))
	}
	if after := r.tb.Snapshot(at(30)); !slices.Equal(before, after) {
		t.Fatalf("Look and a turned-away Enter changed the table:\n%+v\n%+v", before, after)
	}

	if shut, _ := look(at(60)); shut {
		t.Fatal("Look at t0+60s: shut, want not shut once the cooldown is over")
	}
	if s := r.st("a", at(60)); s.State != Open || r.n(EventHalfOpen) != 0 {
		t.Fatalf("Look took the probe: %+v, %d half-open events", s, r.n(EventHalfOpen))
	}

	p1, _ := r.tb.Enter("a", gen1, at(60), "h1")
	if p1 == nil || !p1.Probe || p1.Epoch != 1 {
		t.Fatalf("first Enter: %+v, want the probe at epoch 1", p1)
	}
	if s := r.st("a", at(60)); s.State != HalfOpen || !s.LeaseUntil.Equal(at(300)) || r.gate("a").probeHolder != "h1" {
		t.Fatalf("status %+v, probe holder %q, want half open, lease until t0+300s, held by h1", s, r.gate("a").probeHolder)
	}

	before = r.tb.Snapshot(at(61))
	for _, now := range []time.Time{at(61), at(299)} {
		if tk, until := r.tb.Enter("a", gen1, now, "h2"); tk != nil || !until.IsZero() {
			t.Fatalf("Enter at t0+%v: %v until %v, want turned away with no time", now.Sub(t0), tk, until)
		}
		if shut, until := look(now); !shut || !until.IsZero() {
			t.Fatalf("Look at t0+%v: shut=%v until %v, want shut with no time", now.Sub(t0), shut, until)
		}
	}
	if after := r.tb.Snapshot(at(61)); !slices.Equal(before, after) {
		t.Fatalf("turned-away attempts changed the table:\n%+v\n%+v", before, after)
	}

	if shut, _ := look(at(300)); shut {
		t.Fatal("Look at t0+300s: shut, want not shut with the lease run out")
	}
	p3, _ := r.tb.Enter("a", gen1, at(300), "h3")
	if p3 == nil || !p3.Probe || r.n(EventHalfOpen) != 2 {
		t.Fatalf("takeover: %+v, %d half-open events, want the probe and 2", p3, r.n(EventHalfOpen))
	}

	before = r.tb.Snapshot(at(301))
	r.write(p1, at(301), Success)
	after := r.tb.Snapshot(at(301))
	if !near(after[0].Health, 0.462144) {
		t.Fatalf("health %v, want 0.462144", after[0].Health)
	}
	after[0].Health = before[0].Health
	if !slices.Equal(before, after) {
		t.Fatalf("a probe that lost the lease changed the table:\n%+v\n%+v", before, after)
	}
	if r.n(EventWriteSuperseded) != 1 || !strings.Contains(r.logs.String(), "level=INFO") ||
		!strings.Contains(r.logs.String(), "no longer holds the probe") || !strings.Contains(r.logs.String(), "account=a") {
		t.Fatalf("%d drops counted, log:\n%s", r.n(EventWriteSuperseded), r.logs)
	}

	r.write(p3, at(302), Success)
	if s := r.st("a", at(302)); s.State != Closed || r.n(EventClosed) != 1 {
		t.Fatalf("status %+v, %d closes, want closed once", s, r.n(EventClosed))
	}
}

func TestProbeWithoutResultIsLoggedAndCounted(t *testing.T) {
	r := newRig(t)
	r.run("acct-1", t0, "FFFFF")
	p := r.probe("acct-1", at(60))
	w := at(67)
	before := r.logs.Len()
	r.write(p, w, NoResult)
	if s := r.st("acct-1", w); s.State != Open || s.Epoch != 1 || !s.Until.Equal(w) {
		t.Fatalf("status %+v, want open at epoch 1 until t0+67s", s)
	}
	if r.n(EventProbeReturned) != 1 || r.n(EventOpened) != 1 || r.n(EventHalfOpen) != 1 || r.n(EventClosed) != 0 {
		t.Fatalf("%d returns, %d opens, %d half opens, %d closes, want 1, 1, 1 and none",
			r.n(EventProbeReturned), r.n(EventOpened), r.n(EventHalfOpen), r.n(EventClosed))
	}
	lines := strings.Split(strings.TrimSpace(r.logs.String()[before:]), "\n")
	if len(lines) != 1 {
		t.Fatalf("%d log lines, want 1:\n%s", len(lines), r.logs)
	}
	fields := strings.Fields(lines[0])
	for _, want := range []string{"level=INFO", "account=acct-1", "epoch=1"} {
		if !slices.Contains(fields, want) {
			t.Errorf("log line\n%s\nwant the field %q", lines[0], want)
		}
	}

	r.write(p, w, NoResult)
	if r.n(EventProbeReturned) != 1 || r.n(EventWriteSuperseded) != 1 {
		t.Fatalf("%d returns and %d drops after the probe came back twice, want 1 and 1",
			r.n(EventProbeReturned), r.n(EventWriteSuperseded))
	}
	if s := r.st("acct-1", w); s.State != Open || s.Epoch != 1 || !s.Until.Equal(w) {
		t.Fatalf("status %+v after the second return, want open at epoch 1 until t0+67s", s)
	}
}

func TestProbeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		o     Outcome
		state State
		epoch uint64
		until time.Duration
	}{
		{Success, Closed, 1, 0},
		{Answered, Closed, 1, 0},
		{Failure, Open, 2, 60 * time.Second},
		{Pushback, Open, 1, 0},
		{Unreached, Open, 1, 0},
		{SourceDead, Open, 1, 0},
		{Stopped, Open, 1, 0},
		{InternalFault, Open, 1, 0},
		{RejectedLocally, Open, 1, 0},
		{NoResult, Open, 1, 0},
	} {
		r := newRig(t)
		r.run("a", t0, "FFFFF")
		p := r.probe("a", at(60))
		w := at(67)
		r.write(p, w, tc.o)
		s := r.st("a", w)
		if s.State != tc.state || s.Epoch != tc.epoch || (tc.state == Open && !s.Until.Equal(w.Add(tc.until))) {
			t.Fatalf("probe outcome %d: %+v, want %v at epoch %d until %v after the write", tc.o, s, tc.state, tc.epoch, tc.until)
		}
		if g := r.gate("a"); g.probeHolder != "" || !g.probeExpires.IsZero() {
			t.Fatalf("probe outcome %d: the probe is still held by %q until %v", tc.o, g.probeHolder, g.probeExpires)
		}

		if tc.o == Failure && (s.Samples != 0 || s.Consecutive != DefaultThreshold) {
			t.Fatalf("after a probe's failure: %d samples, %d in a row, want 0 and %d", s.Samples, s.Consecutive, DefaultThreshold)
		}
		if tc.state == Open && tc.until == 0 {
			if p2 := r.probe("a", w); p2.Epoch != 1 {
				t.Fatalf("probe outcome %d: the next probe is at epoch %d, want 1", tc.o, p2.Epoch)
			}
		}
	}
}

func TestEpochDropsLateResults(t *testing.T) {
	for _, tc := range []struct {
		o      Outcome
		health float64
	}{{Failure, 0.262144}, {Success, 0.462144}} {
		r := newRig(t)
		n := r.enter("a", t0)
		r.run("a", t0, "FFFFF")
		before := r.st("a", at(1))
		r.write(n, at(1), tc.o)
		after := r.st("a", at(1))
		if !near(after.Health, tc.health) || r.n(EventWriteSuperseded) != 1 {
			t.Fatalf("outcome %d: health %v and %d drops, want %v and 1", tc.o, after.Health, r.n(EventWriteSuperseded), tc.health)
		}
		after.Health = before.Health
		if after != before || after.State != Open || after.Consecutive != 5 || after.Samples != 5 {
			t.Fatalf("outcome %d: a late result changed the state:\n%+v\n%+v", tc.o, before, after)
		}
	}

	r := newRig(t)
	n := r.enter("a", t0)
	r.run("a", t0, "FFFFF")
	r.write(r.probe("a", at(60)), at(60), Success)
	r.write(n, at(61), Failure)
	if s := r.st("a", at(61)); s.State != Closed || s.Consecutive != 0 || s.Samples != 1 || r.n(EventWriteSuperseded) != 1 {
		t.Fatalf("status %+v, %d drops, want closed with nothing counted, 1 drop", s, r.n(EventWriteSuperseded))
	}

	r = newRig(t)
	r.run("a", t0, "FFFFF")
	r.write(r.probe("a", at(60)), at(60), Success)
	n = r.enter("a", at(61))
	if n.Epoch != 1 || n.Probe {
		t.Fatalf("ticket %+v, want an ordinary attempt at epoch 1", n)
	}
	r.run("a", at(62), "FFFFF")
	if s := r.st("a", at(62)); s.State != Open || s.Epoch != 2 {
		t.Fatalf("status %+v, want open at epoch 2", s)
	}
	before := r.st("a", at(63))
	r.write(n, at(63), Failure)
	after := r.st("a", at(63))
	after.Health = before.Health
	if after != before || r.n(EventWriteSuperseded) != 1 {
		t.Fatalf("an attempt of epoch 1 changed epoch 2's state:\n%+v\n%+v", before, after)
	}
}
