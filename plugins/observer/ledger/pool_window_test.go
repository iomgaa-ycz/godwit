package ledger

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func poolHotFloor(at time.Duration) func(*snapshot) {
	return func(v *snapshot) { v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(at)}, true }
}

func poolCallFloor(at time.Duration) func(*snapshot) {
	return func(v *snapshot) { v.status.CallsTrimmed, v.floor = true, poolTAt(at) }
}

func poolBothFloors(hot, calls time.Duration) func(*snapshot) {
	return func(v *snapshot) {
		poolHotFloor(hot)(v)
		poolCallFloor(calls)(v)
	}
}

func TestPoolBoundedListWindowFollowsTheFloor(t *testing.T) {
	cases := []struct {
		name    string
		tweak   func(*snapshot)
		from    time.Duration
		until   time.Duration
		wantAt  time.Time
		wantEnd time.Time
		clipped bool
		partial bool
		total   int
	}{
		{"hot floor only", poolHotFloor(30 * poolMin), 5 * poolMin, 0, poolTAt(30*poolMin + 1), poolTAt(120 * poolMin), true, true, 3},
		{"call floor only keeps the event spanning it", poolCallFloor(15 * poolMin), 5 * poolMin, 0, poolTAt(15 * poolMin), poolTAt(120 * poolMin), true, true, 4},
		{"both, the call floor is later", poolBothFloors(20*poolMin, 30*poolMin), 5 * poolMin, 0, poolTAt(30 * poolMin), poolTAt(120 * poolMin), true, true, 3},
		{"both, the hot floor is later", poolBothFloors(40*poolMin, 30*poolMin), 5 * poolMin, 0, poolTAt(40*poolMin + 1), poolTAt(120 * poolMin), true, true, 2},
		{"window before the call floor", poolCallFloor(60 * poolMin), 5 * poolMin, 25 * poolMin, poolTAt(60 * poolMin), poolTAt(25 * poolMin), true, true, 0},
		{"window before the hot floor", poolHotFloor(60 * poolMin), 5 * poolMin, 25 * poolMin, poolTAt(60*poolMin + 1), poolTAt(25 * poolMin), true, true, 0},
		{"hot floor on the request start", poolHotFloor(10 * poolMin), 10 * poolMin, 0, poolTAt(10*poolMin + 1), poolTAt(120 * poolMin), true, true, 4},
		{"call floor on the request start", poolCallFloor(10 * poolMin), 10 * poolMin, 0, poolTAt(10 * poolMin), poolTAt(120 * poolMin), false, true, 4},
		{"floor before the request start", poolCallFloor(5 * poolMin), 10 * poolMin, 0, poolTAt(10 * poolMin), poolTAt(120 * poolMin), false, false, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := poolWorldFix(t)
			f.tweak = tc.tweak
			w := ledgerapi.Window{From: poolTAt(tc.from)}
			if tc.until != 0 {
				w.Until = poolTAt(tc.until)
			}
			got := f.poolViewOf().poolList(ledgerapi.Request{Window: w}, ledgerapi.EventQuery{})
			if !got.Window.From.Equal(tc.wantAt) || !got.Window.Until.Equal(tc.wantEnd) {
				t.Fatalf("window %v..%v, want %v..%v", got.Window.From, got.Window.Until, tc.wantAt, tc.wantEnd)
			}
			if got.Clipped != tc.clipped || got.Partial != tc.partial || got.Total != tc.total || len(got.PoolEvents) != tc.total {
				t.Fatalf("clipped %v partial %v total %d rows %d", got.Clipped, got.Partial, got.Total, len(got.PoolEvents))
			}
		})
	}
}

func TestPoolBoundedListPartialCountsFromTheRequestedStart(t *testing.T) {
	f := poolWorldFix(t)
	f.cfg.MergeGap = 0
	f.tweak = poolCallFloor(60 * poolMin)
	got := f.poolViewOf().poolList(ledgerapi.Request{Window: ledgerapi.Window{From: poolTAt(5 * poolMin), Until: poolTAt(25 * poolMin)}}, ledgerapi.EventQuery{})
	if !got.Partial || !got.Clipped || got.Total != 0 {
		t.Fatalf("partial %v clipped %v total %d", got.Partial, got.Clipped, got.Total)
	}
}

func TestPoolBoundedListDropsEventsEndedBeforeTheFloor(t *testing.T) {
	f := poolWorldFix(t)
	f.tweak = poolCallFloor(25 * poolMin)
	got := f.poolViewOf().poolList(ledgerapi.Request{Window: ledgerapi.Window{From: poolTAt(5 * poolMin)}}, ledgerapi.EventQuery{})
	if got.Total != 3 || poolKindsOf(got) != poolTJoin([]string{"rate_limited", "credential_locked", "slow_first_token"}) {
		t.Fatalf("total %d kinds %q", got.Total, poolKindsOf(got))
	}
	wide := f.poolViewOf().poolList(ledgerapi.Request{}, ledgerapi.EventQuery{})
	if wide.Total != 4 || !wide.Window.From.Equal(poolTAt(10*poolMin)) || !wide.Clipped {
		t.Fatalf("period=all total %d from %v clipped %v", wide.Total, wide.Window.From, wide.Clipped)
	}
}

func TestPoolDetailWindowStaysOnTheEventStart(t *testing.T) {
	cases := []struct {
		name    string
		tweak   func(*snapshot)
		kind    string
		clipped bool
	}{
		{"call floor after the start", poolCallFloor(15 * poolMin), "quota_exhausted", true},
		{"call floor before the start", poolCallFloor(15 * poolMin), "rate_limited", false},
		{"call floor on the start", poolCallFloor(30 * poolMin), "rate_limited", false},
		{"hot floor on the start", poolHotFloor(30 * poolMin), "rate_limited", true},
		{"no floor", func(*snapshot) {}, "quota_exhausted", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := poolWorldFix(t)
			f.tweak = func(*snapshot) {}
			var id string
			var start time.Time
			for _, e := range f.poolViewOf().poolList(ledgerapi.Request{}, ledgerapi.EventQuery{}).PoolEvents {
				if e.Kind == tc.kind {
					id, start = e.ID, e.Start
				}
			}
			f.tweak = tc.tweak
			got, err := f.poolViewOf().poolDetail(id)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Window.From.Equal(start) || !got.Window.Until.Equal(f.now) || got.Clipped != tc.clipped {
				t.Fatalf("window %v..%v clipped %v, start %v", got.Window.From, got.Window.Until, got.Clipped, start)
			}
		})
	}
}
