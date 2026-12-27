package ledger

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestFactsNSSaturatesAtTheEdgesOfTheRange(t *testing.T) {
	low, high := time.Unix(0, math.MinInt64), time.Unix(0, math.MaxInt64)
	for _, tc := range []struct {
		name string
		at   time.Time
		want int64
	}{
		{"year 1600", time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC), math.MinInt64},
		{"the low edge", low, math.MinInt64},
		{"one nanosecond below the low edge", low.Add(-time.Nanosecond), math.MinInt64},
		{"one nanosecond above the low edge", low.Add(time.Nanosecond), math.MinInt64 + 1},
		{"the high edge", high, math.MaxInt64},
		{"one nanosecond above the high edge", high.Add(time.Nanosecond), math.MaxInt64},
		{"one nanosecond below the high edge", high.Add(-time.Nanosecond), math.MaxInt64 - 1},
		{"year 2300", time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC), math.MaxInt64},
		{"the epoch", time.Unix(0, 0), 0},
		{"the zero time", time.Time{}, 0},
	} {
		if got := factsNS(tc.at); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

func leftoverEventStore(t *testing.T) (*store, time.Time) {
	t.Helper()
	s := newStore(t, t.TempDir(), 1000)
	now := time.Now().Truncate(time.Second)
	for _, r := range poolStoreRecords(now) {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	return s, now
}

func TestPoolEventListWindowEndsAreEchoedAcrossTheCalendar(t *testing.T) {
	s, now := leftoverEventStore(t)
	ask := func(w ledgerapi.Window) ledgerapi.Result {
		t.Helper()
		res, err := s.Query(t.Context(), poolStoreContext(now), ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Window: w})
		if err != nil {
			t.Fatalf("%+v: %v", w, err)
		}
		return res
	}
	day := func(year int, month time.Month, d, hour int) time.Time {
		return time.Date(year, month, d, hour, 0, 0, 0, time.UTC)
	}
	unbounded := ask(ledgerapi.Window{})
	if unbounded.Total != 1 {
		t.Fatalf("the world has %d events", unbounded.Total)
	}
	if got := ask(ledgerapi.Window{From: day(1600, 1, 1, 0)}); got.Total != unbounded.Total || !got.Window.Until.Equal(now) {
		t.Errorf("from 1600: total %d of %d, until %v, want %v", got.Total, unbounded.Total, got.Window.Until, now)
	}
	for _, w := range []ledgerapi.Window{
		{From: day(1969, 12, 31, 23), Until: day(1970, 1, 1, 0)},
		{From: day(2300, 1, 1, 0), Until: day(2301, 1, 1, 0)},
		{From: day(1600, 1, 1, 0), Until: day(1601, 1, 1, 0)},
	} {
		if got := ask(w); !got.Window.Until.Equal(w.Until) {
			t.Errorf("%v: until %v", w, got.Window.Until)
		}
	}
}

func TestPoolChannelIsPartOfTheEventID(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "source_dead", 40*poolMin, poolTTrigger("x", 1))
	f.poolChange(10*poolMin, "a1", contract.TransitionBreakerOpened, poolTTrigger("y", 1))
	f.poolCall("x", 5*poolMin, 6*poolMin, poolTAttempt("a1", "M1", 5*poolMin, time.Second))
	f.poolCall("y", 5*poolMin, 6*poolMin, poolTAttempt("a1", "M2", 5*poolMin, time.Second))
	v := f.poolViewOf()
	if len(v.mem.events) != 2 || v.mem.events[0].ID == v.mem.events[1].ID {
		t.Fatalf("events %v", v.poolKindList())
	}
}

func TestPoolWatchdogStopWithAFirstEventIsNotSlow(t *testing.T) {
	f := poolNewFix(t)
	f.poolCall("c1", 9*poolMin, 12*poolMin, poolTAttempt("a1", "M1", 10*poolMin, 2*time.Second), func(s *ledgerapi.Summary) {
		a := &s.Record.Call.Attempts[0]
		a.End, a.StopReason = contract.AttemptStopped, contract.StopWatchdog
	})
	if got := poolSlowKinds(f.poolViewOf()); got != 0 {
		t.Fatalf("%d slow events from a watchdog stop that had a first event", got)
	}
}

func TestPoolEventEndsAtItsLatestFragment(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 40*poolMin)
	f.poolCool(12*poolMin, "a2", "quota", 20*poolMin)
	f.poolCall("c1", 10*poolMin, 11*poolMin, poolTAttempt("a1", "M1", 10*poolMin, time.Second))
	f.poolCall("c2", 12*poolMin, 13*poolMin, poolTAttempt("a2", "M1", 12*poolMin, time.Second))
	e := f.poolViewOf().poolOne(t)
	if !e.End.Equal(poolTAt(40 * poolMin)) {
		t.Fatalf("event ends at %v, want the first fragment's end %v", e.End, poolTAt(40*poolMin))
	}
}

func TestPoolTriggerFromAnotherProcessDoesNotAttribute(t *testing.T) {
	other := poolBase.Add(-time.Hour)
	for _, tc := range []struct {
		name string
		in   func(*ledgerapi.Summary)
		want string
	}{
		{"same process", func(*ledgerapi.Summary) {}, "x"},
		{"another process", func(s *ledgerapi.Summary) { s.Record.ProcessStart = other }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := poolQuotaFix(t, poolTTrigger("x", 1))
			f.poolRecordProcess(other, contract.ProcessStarted, -time.Hour)
			f.poolCall("x", 5*poolMin, 6*poolMin, poolTAttempt("a9", "M1", 5*poolMin, time.Second), tc.in)
			v := f.poolViewOf()
			if members := poolTJoin(v.poolMembers(v.poolOne(t).ID)); members != tc.want {
				t.Fatalf("members %q, want %q", members, tc.want)
			}
		})
	}
}

func TestPoolAttemptAtTheCooldownUntilBelongsToIt(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 90*poolMin, 91*poolMin, poolTAttempt("a1", "M1", 90*poolMin, time.Second))
	v := f.poolViewOf()
	if members := poolTJoin(v.poolMembers(v.poolOne(t).ID)); members != "x" {
		t.Fatalf("members %q", members)
	}
}

func TestPoolGroupObservesCancelInBothLoops(t *testing.T) {
	for _, steps := range []int{1022, 1023} {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		m := &poolMeter{ctx: ctx, budget: ledgerapi.DefaultEventConfig().Budget, steps: steps}
		frag := &poolFrag{kind: ledgerapi.PoolEventQuota, channel: ledgerapi.ChannelCooldown, account: "a1", start: 1, end: 2}
		if _, err := poolGroup(m, []*poolFrag{frag}, 3, 0, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("steps %d: %v", steps, err)
		}
	}
}

func TestPoolBudgetErrorsNameTheirBudget(t *testing.T) {
	quota := func(f *poolFix) {
		f.poolCool(10*poolMin, "a1", "quota", 90*poolMin)
		f.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
	}
	cases := []struct {
		key   string
		set   func(*ledgerapi.EventBudget)
		world func(*poolFix)
	}{
		{"records", func(b *ledgerapi.EventBudget) { b.Records = 1 }, quota},
		{"fragments", func(b *ledgerapi.EventBudget) { b.Fragments = 0 }, quota},
		{"fragments", func(b *ledgerapi.EventBudget) { b.Fragments = 0 }, func(f *poolFix) {
			f.poolCall("s", 9*poolMin, 12*poolMin, poolTAttempt("a1", "M1", 10*poolMin, poolThreshold))
		}},
		{"associations", func(b *ledgerapi.EventBudget) { b.Associations = 0 }, quota},
		{"summaries", func(b *ledgerapi.EventBudget) { b.Summaries = 0 }, quota},
		{"detail_items", func(b *ledgerapi.EventBudget) { b.DetailItems = 0 }, quota},
		{"edges", func(b *ledgerapi.EventBudget) { b.Edges = 0 }, func(f *poolFix) {
			f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
			f.poolCool(12*poolMin, "a2", "quota", 22*poolMin)
		}},
		{"hits", func(b *ledgerapi.EventBudget) { b.Hits = 0 }, quota},
		{"groups", func(b *ledgerapi.EventBudget) { b.Groups = 0 }, quota},
		{"inflight", func(b *ledgerapi.EventBudget) { b.Inflight = 0 }, func(f *poolFix) {
			f.poolFlight("r1", 5*poolMin, true)
		}},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			f := poolNewFix(t)
			c.world(f)
			c.set(&f.cfg.Budget)
			err := f.poolDeriveErr()
			if !errors.Is(err, errPoolBudget) || !strings.HasSuffix(err.Error(), ": "+c.key) {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func TestPoolBudgetErrorsYieldToCancellation(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
	f.cfg.Budget.Fragments = 0
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := eventMembership(ctx, f.poolSnap(), f.poolQctx(), nil)
	if !errors.Is(err, context.Canceled) || errors.Is(err, errPoolBudget) {
		t.Fatalf("error %v", err)
	}
}
