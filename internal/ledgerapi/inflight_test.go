package ledgerapi

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestPhaseFollowsStage(t *testing.T) {
	for stage, want := range map[contract.WaitStage]Phase{
		"": PhaseAttempting, contract.WaitAdmission: PhaseQueued, contract.WaitRPM: PhaseQueued,
		contract.WaitRound: PhaseWaiting, contract.WaitQuotaRestore: PhaseWaiting, contract.WaitContinuation: PhaseWaiting,
	} {
		if got := PhaseOf(stage); got != want {
			t.Errorf("stage %q: phase %q, want %q", stage, got, want)
		}
	}
}

func TestCurrentWaitJoinsTheCompletedTotals(t *testing.T) {
	start := time.Unix(1000, 0)
	for _, tc := range []struct {
		name         string
		call         AdminCall
		now          time.Time
		queued, wait int64
	}{
		{"attempting", AdminCall{PhaseStart: start, Stats: &contract.CallStats{QueuedNS: 5e6, WaitedNS: 7e6}}, start.Add(time.Hour), 5e6, 7e6},
		{"queued adds to queued", AdminCall{Stage: contract.WaitRPM, PhaseStart: start, Stats: &contract.CallStats{QueuedNS: 5e6, WaitedNS: 7e6}}, start.Add(3 * time.Second), 5e6 + 3e9, 7e6},
		{"waiting adds to waited", AdminCall{Stage: contract.WaitRound, PhaseStart: start, Stats: &contract.CallStats{QueuedNS: 5e6}}, start.Add(2 * time.Second), 5e6, 2e9},
		{"now before the phase start adds nothing", AdminCall{Stage: contract.WaitAdmission, PhaseStart: start}, start.Add(-time.Second), 0, 0},
		{"no stats", AdminCall{Stage: contract.WaitContinuation, PhaseStart: start}, start.Add(1500 * time.Millisecond), 0, 1500e6},
	} {
		if got := tc.call.QueuedNS(tc.now); got != tc.queued {
			t.Errorf("%s: queued %d, want %d", tc.name, got, tc.queued)
		}
		if got := tc.call.WaitedNS(tc.now); got != tc.wait {
			t.Errorf("%s: waited %d, want %d", tc.name, got, tc.wait)
		}
		if tc.call.QueuedMS(tc.now) != tc.queued/1e6 || tc.call.WaitedMS(tc.now) != tc.wait/1e6 {
			t.Errorf("%s: milliseconds are not the floor of the nanoseconds", tc.name)
		}
	}
}

func TestQueryContextBypassNeedsAnExplicitSnapshotOrEventConfig(t *testing.T) {
	cfg := DefaultEventConfig()
	for name, tc := range map[string]struct {
		q    QueryContext
		want bool
	}{
		"empty":          {QueryContext{}, false},
		"now only":       {QueryContext{Now: time.Now()}, false},
		"empty snapshot": {QueryContext{Inflight: &InflightSnapshot{}}, true},
		"snapshot":       {QueryContext{Inflight: &InflightSnapshot{Calls: []AdminCallDetail{{}}}}, true},
		"event config":   {QueryContext{EventConfig: &cfg}, true},
	} {
		if got := tc.q.Bypass(); got != tc.want {
			t.Errorf("%s: bypass %v, want %v", name, got, tc.want)
		}
	}
	var a, b Request
	if a != b {
		t.Fatal("Request is not comparable")
	}
}
