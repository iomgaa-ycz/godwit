package breaker

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func (r *rig) advance(id string, now time.Time) bool {
	r.t.Helper()
	return r.tb.AdvanceProbes([]OpenAccount{{ID: id, Generation: gen1, Until: r.st(id, now).Until}}, now)
}

func (r *rig) logLine(text string) []string {
	r.t.Helper()
	var found []string
	for line := range strings.SplitSeq(r.logs.String(), "\n") {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		r.t.Fatalf("%d log lines with %q, want 1:\n%s", len(found), text, r.logs)
	}
	return strings.Fields(found[0])
}

func (r *rig) wantFields(line []string, fields ...string) {
	r.t.Helper()
	for _, want := range fields {
		if !slices.Contains(line, want) {
			r.t.Errorf("log line %q, want the field %q", line, want)
		}
	}
}

func TestAdvanceEndsAnOpeningOnce(t *testing.T) {
	r := newRig(t)
	r.run("a", t0, "FFFFF")
	first := []OpenAccount{{ID: "a", Generation: gen1, Until: at(60)}}
	if !r.tb.AdvanceProbes(first, at(3)) {
		t.Fatal("the advance did not ask for another view")
	}
	want := r.st("a", at(3))
	if want.State != Open || want.Epoch != 1 || want.ReopenStreak != 0 || !want.Until.Equal(at(15)) {
		t.Fatalf("status %+v, want open at epoch 1 until t0+15s", want)
	}
	if !r.tb.AdvanceProbes(first, at(3)) {
		t.Fatal("a view taken before another call's advance is not taken again")
	}
	if r.advance("a", at(4)) {
		t.Fatal("a view that holds the advanced end is taken again")
	}
	if got := r.st("a", at(4)); got != want || r.n(EventProbeAdvanced) != 1 {
		t.Fatalf("status %+v, %d advances; want %+v and one advance", got, r.n(EventProbeAdvanced), want)
	}
	r.wantFields(r.logLine("breaker probe advanced"), "level=INFO", "account=a", "epoch=1",
		"until=2026-10-23T10:00:15.000Z", "previous_until=2026-10-23T10:01:00.000Z")
	if tk, until := r.tb.Enter("a", gen1, at(15).Add(-1), "early"); tk != nil || !until.Equal(at(15)) {
		t.Fatalf("an attempt entered before t0+15s: %+v until %v", tk, until)
	}
	r.probe("a", at(15))
	if tk, _ := r.tb.Enter("a", gen1, at(15), "second"); tk != nil {
		t.Fatalf("a second attempt entered beside the probe: %+v", tk)
	}
}

func TestAdvanceLeavesEveryOtherStateAlone(t *testing.T) {
	for _, tc := range []struct {
		name string
		gen  uint64
		now  time.Time
		act  func(r *rig)
	}{
		{"another generation", gen1 + 1, at(1), func(*rig) {}},
		{"the cooldown is over", gen1, at(60), func(*rig) {}},
		{"the probe is out", gen1, at(61), func(r *rig) { r.probe("a", at(60)) }},
		{"the probe came back later than this view's clock", gen1, at(61), func(r *rig) { r.write(r.probe("a", at(60)), at(62), NoResult) }},
		{"reset by hand", gen1, at(4), func(r *rig) { r.tb.Reset("a", gen1, at(5)) }},
		{"closed", gen1, at(61), func(r *rig) { r.write(r.probe("a", at(60)), at(60), Success) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.run("a", t0, "FFFFF")
			tc.act(r)
			before := r.gate("a")
			r.tb.AdvanceProbes([]OpenAccount{{ID: "a", Generation: tc.gen, Until: at(60)}, {ID: "gone", Generation: gen1, Until: at(60)}}, tc.now)
			if after := r.gate("a"); after != before || r.n(EventProbeAdvanced) != 0 {
				t.Fatalf("%d advances\nbefore %+v\nafter  %+v", r.n(EventProbeAdvanced), before, after)
			}
		})
	}
}

func TestOnlyAProbeAfterTheWholeCooldownRaisesTheCount(t *testing.T) {
	r := newRig(t)
	r.openByRate("a", t0)
	now := t0
	for i, step := range []struct {
		advance  bool
		wait     time.Duration
		streak   int
		cooldown time.Duration
	}{
		{true, 15 * time.Second, 1, time.Minute},
		{true, 59 * time.Second, 1, time.Minute},
		{true, 60 * time.Second, 2, 2 * time.Minute},
		{true, 15 * time.Second, 2, 2 * time.Minute},
		{false, 120 * time.Second, 3, 4 * time.Minute},
		{false, 240 * time.Second, 4, 5 * time.Minute},
		{true, 299 * time.Second, 4, 5 * time.Minute},
	} {
		if step.advance && !r.advance("a", now) {
			t.Fatalf("step %d: not advanced", i+1)
		}
		now = now.Add(step.wait)
		r.write(r.probe("a", now), now, Failure)
		if s := r.st("a", now); s.State != Open || s.ReopenStreak != step.streak || s.Until.Sub(now) != step.cooldown {
			t.Fatalf("step %d: %+v, want %d reopenings and %v to go", i+1, s, step.streak, step.cooldown)
		}
	}
}

func TestAGoodProbeForgetsTheSamplesOfTheOutage(t *testing.T) {
	for o, samples := range map[Outcome]int{Success: 1, Answered: 0} {
		r := newRig(t)
		r.openByRate("a", t0)
		r.advance("a", t0)
		r.write(r.probe("a", at(15)), at(15), o)
		if s := r.st("a", at(15)); s.State != Closed || s.Samples != samples || s.Failures != 0 || s.ReopenStreak != 1 {
			t.Fatalf("outcome %d: %+v, want closed with %d samples, no failure and the count kept", o, s, samples)
		}
		r.run("a", at(16), "F")
		if s := r.st("a", at(16)); s.State != Closed {
			t.Fatalf("outcome %d: one failure after the recovery reopened the breaker: %+v", o, s)
		}
	}
}

func TestResetByHand(t *testing.T) {
	r := newRig(t)
	late := r.enter("a", t0)
	r.openByRate("a", t0)
	check := func(now time.Time, reset bool) Status {
		t.Helper()
		did, current := r.tb.Reset("a", gen1, now)
		if listed := r.st("a", now); did != reset || current == nil || *current != listed {
			t.Fatalf("reset %t %+v, want %t and the listed %+v", did, current, reset, listed)
		}
		return *current
	}
	open := check(at(5), true)
	if open.State != Open || open.Epoch != 1 || open.ReopenStreak != 0 || !open.Until.Equal(at(5)) {
		t.Fatalf("%+v, want open at epoch 1, due now, with the count at 0", open)
	}
	if again := check(at(6), true); again != open || r.n(EventManuallyReset) != 1 {
		t.Fatalf("%+v and %d resets counted after a second click, want no change", again, r.n(EventManuallyReset))
	}
	r.wantFields(r.logLine("breaker manually reset"), "level=INFO", "account=a", "epoch=1",
		"until=2026-10-23T10:00:05.000Z", "previous_until=2026-10-23T10:01:00.000Z")
	r.write(late, at(6), Success)
	if s := r.st("a", at(6)); s.State != Open || r.n(EventWriteSuperseded) != 1 {
		t.Fatalf("%+v: a result from before the opening closed the breaker", s)
	}

	probe := r.probe("a", at(7))
	if half := check(at(8), false); half.State != HalfOpen || !half.LeaseUntil.Equal(at(247)) {
		t.Fatalf("%+v, want the probe to keep its lease", half)
	}
	if tk, _ := r.tb.Enter("a", gen1, at(8), "second"); tk != nil {
		t.Fatalf("a reset let a second probe in: %+v", tk)
	}
	r.write(probe, at(9), Failure)
	if s := r.st("a", at(9)); s.State != Open || s.Epoch != 2 || s.Until.Sub(at(9)) != time.Minute {
		t.Fatalf("%+v, want open again for a minute", s)
	}
	if late := check(at(70), true); !late.Until.Equal(at(69)) {
		t.Fatalf("%+v, want the end that has passed already", late)
	}
	r.write(r.probe("a", at(70)), at(70), Success)
	if s := check(at(71), false); s.State != Closed {
		t.Fatalf("%+v, want closed", s)
	}
	for _, unknown := range []OpenAccount{{ID: "a", Generation: gen1 + 1}, {ID: "b", Generation: gen1}} {
		if did, current := r.tb.Reset(unknown.ID, unknown.Generation, at(72)); did || current != nil {
			t.Fatalf("%+v: reset %t %+v, want nothing to reset", unknown, did, current)
		}
	}
}

func TestEachProbeNamesItsOwnReason(t *testing.T) {
	type step func(r *rig)
	advance := func(r *rig) { r.advance("a", at(1)) }
	reset := func(r *rig) { r.tb.Reset("a", gen1, at(5)) }
	ends := func(s int, o Outcome) step {
		return func(r *rig) { r.write(r.probe("a", at(s)), at(s), o) }
	}
	for _, tc := range []struct {
		name   string
		before []step
		probe  int
		want   string
		raises bool
	}{
		{"the cooldown ran out", nil, 60, "cooldown_over", true},
		{"no account could take the call", []step{advance}, 15, "pool_exhausted", false},
		{"advanced, then no call until the cooldown ran out", []step{advance}, 60, "cooldown_over", true},
		{"an early probe came back, before the cooldown ran out", []step{advance, ends(20, NoResult)}, 59, "pool_exhausted", false},
		{"an early probe came back, after the cooldown ran out", []step{advance, ends(20, NoResult)}, 60, "cooldown_over", true},
		{"an early probe lost its lease", []step{advance, func(r *rig) { r.probe("a", at(15)) }}, 255, "probe_lease_expired", true},
		{"reset", []step{reset}, 5, "manual_reset", false},
		{"advanced, then reset", []step{advance, reset}, 6, "manual_reset", false},
		{"a probe after a reset came back", []step{reset, ends(6, NoResult)}, 90, "manual_reset", true},
		{"a probe after a reset lost its lease", []step{reset, func(r *rig) { r.probe("a", at(5)) }}, 245, "probe_lease_expired", true},
		{"reopened after a reset", []step{reset, ends(5, Failure)}, 65, "cooldown_over", true},
		{"closed after a reset, then opened again", []step{reset, ends(5, Success), func(r *rig) { r.run("a", at(6), "FFFFF") }}, 66, "cooldown_over", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.run("a", t0, "FFFFF")
			for _, s := range tc.before {
				s(r)
			}
			now := at(tc.probe)
			streak := r.st("a", now).ReopenStreak
			tk, _, rec := r.tb.EnterChanges("a", gen1, now, "probe")
			if tk == nil || !tk.Probe || rec == nil || rec.AccountChange.Reason != tc.want {
				t.Fatalf("ticket %+v, record %+v; want a probe for %s", tk, rec, tc.want)
			}
			if tc.raises {
				streak++
			}
			r.write(tk, now, Failure)
			if s := r.st("a", now); s.ReopenStreak != streak {
				t.Fatalf("%+v after the probe failed, want %d reopenings", s, streak)
			}
		})
	}
}
