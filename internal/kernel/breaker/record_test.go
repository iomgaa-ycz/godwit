package breaker

import (
	"slices"
	"strings"
	"testing"
)

func TestWhatEachOutcomeRecords(t *testing.T) {
	for _, tc := range []struct {
		name        string
		o           Outcome
		consecutive int
		samples     int
		failures    int
		health      float64
	}{
		{"success", Success, 0, 3, 2, 0.712},
		{"failure", Failure, 3, 3, 3, 0.512},
		{"pushback", Pushback, 2, 2, 2, 0.512},
		{"source dead", SourceDead, 2, 2, 2, 0.512},
		{"answered", Answered, 0, 2, 2, 0.64},
		{"unreached", Unreached, 2, 2, 2, 0.64},
		{"stopped", Stopped, 2, 2, 2, 0.64},
		{"internal fault", InternalFault, 2, 2, 2, 0.64},
		{"rejected locally", RejectedLocally, 2, 2, 2, 0.64},
		{"no result", NoResult, 2, 2, 2, 0.64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.run("a", t0, "FF")
			if s := r.st("a", t0); s.Consecutive != 2 || s.Samples != 2 || s.Failures != 2 || !near(s.Health, 0.64) {
				t.Fatalf("before: %+v, want 2 in a row, 2 samples, 2 failures, health 0.64", s)
			}
			r.write(r.enter("a", t0), at(1), tc.o)
			s := r.st("a", at(1))
			if s.Consecutive != tc.consecutive || s.Samples != tc.samples || s.Failures != tc.failures || !near(s.Health, tc.health) {
				t.Fatalf("after: %+v, want %d in a row, %d samples, %d failures, health %v", s, tc.consecutive, tc.samples, tc.failures, tc.health)
			}
			if s.State != Closed || s.Epoch != 0 || s.ReopenStreak != 0 {
				t.Fatalf("after: %+v, want the breaker closed and untouched", s)
			}
		})
	}
}

func TestNothingToRecordIsNeverDropped(t *testing.T) {
	r := newRig(t)
	var tickets []*Ticket
	for range 6 {
		tickets = append(tickets, r.enter("a", t0))
	}
	r.run("a", t0, "FFFFF")
	before := r.tb.Snapshot(at(1))
	for i, o := range []Outcome{Stopped, Unreached, InternalFault, RejectedLocally, NoResult} {
		r.write(tickets[i], at(1), o)
	}
	if n := r.n(EventWriteSuperseded) + r.n(EventWriteAccountChanged); n != 0 {
		t.Fatalf("%d drops counted for results that record nothing", n)
	}
	if after := r.tb.Snapshot(at(1)); !slices.Equal(before, after) {
		t.Fatalf("a result that records nothing changed the table:\n%+v\n%+v", before, after)
	}

	r.write(tickets[5], at(1), Pushback)
	if r.n(EventWriteSuperseded) != 1 {
		t.Fatalf("%d drops counted for a pushback, want 1", r.n(EventWriteSuperseded))
	}
}

func TestUnknownOutcomePanics(t *testing.T) {
	r := newRig(t)
	tk := r.enter("a", t0)
	for _, o := range []Outcome{0, 99} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Write with outcome %d did not panic", o)
				}
			}()
			r.tb.Write(tk, t0, o, DefaultThreshold)
		}()
	}
}

func TestTransitionsAreLoggedAndCounted(t *testing.T) {
	r := newRig(t)
	r.run("acct-1", t0, "FFFFF")
	r.write(r.probe("acct-1", at(60)), at(61), Success)
	for _, event := range []string{EventOpened, EventHalfOpen, EventClosed} {
		if r.n(event) != 1 {
			t.Errorf("%s counted %d times, want 1", event, r.n(event))
		}
	}
	lines := strings.Split(strings.TrimSpace(r.logs.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d log lines, want 3:\n%s", len(lines), r.logs)
	}
	for i, want := range []string{
		"level=WARN msg=\"breaker opened",
		"level=INFO msg=\"breaker half open",
		"level=INFO msg=\"breaker closed",
	} {
		if !strings.Contains(lines[i], want) || !strings.Contains(lines[i], "account=acct-1") {
			t.Errorf("line %d is\n%s\nwant it to have %q and the account", i, lines[i], want)
		}
	}
	for i, reason := range []string{"reason=consecutive_failures", "reason=cooldown_over", "reason=probe_succeeded"} {
		if !strings.Contains(lines[i], reason) {
			t.Errorf("line %d is\n%s\nwant %s", i, lines[i], reason)
		}
	}
}

func TestNewNeedsALoggerAndACounter(t *testing.T) {
	r := newRig(t)
	if _, err := New(nil, func(string) {}); err == nil {
		t.Error("New without a logger: no error")
	}
	if _, err := New(r.tb.log, nil); err == nil {
		t.Error("New without a counter: no error")
	}
}
