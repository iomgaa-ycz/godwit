package check

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func rpmContinuationFixture(continues ...int) *fx {
	f := newFx(AccountLimit{ID: "c1", MaxConcurrency: 1, MaxRPM: 2})
	f.in.Jobs = []JobSpec{{Name: "one", Model: "m", Agents: 1, Calls: 1}}
	r := f.call(spec{job: "one", account: "c1", from: time.Second, to: 6 * time.Second})
	u := *f.up(r)
	f.up(r).LastNS, f.up(r).EndNS = int64(1400*ms), int64(1400*ms)
	for i, k := range continues {
		rid := fmt.Sprintf("up-c%d", k)
		arrive := time.Duration(i+1) * 1500 * ms
		f.lc(r).Attempts = append(f.lc(r).Attempts, record.LedgerAttempt{Seq: i + 2, Continues: k, Account: "c1", Adapter: "openai-compat", Admission: "none", Start: at(arrive + time.Second), Sent: true, RequestID: rid})
		u.Chained, u.RequestID, u.ArriveNS, u.FirstNS, u.LastNS, u.EndNS = true, rid, int64(arrive+time.Second), int64(arrive+time.Second+50*ms), int64(arrive+time.Second+400*ms), int64(arrive+time.Second+400*ms)
		f.in.Upstream = append(f.in.Upstream, u)
	}
	return f
}

func held(t *testing.T, in Input, id string, want bool, contains string) {
	t.Helper()
	r := Reproduce(in, id, ReproducibleChecks[id])
	if r.Held != want || !strings.Contains(r.Detail, contains) {
		t.Fatalf("%s held=%v %q, want %v containing %q", id, r.Held, r.Detail, want, contains)
	}
}

func TestRPMContinuationNeedsTheExactPattern(t *testing.T) {
	held(t, rpmContinuationFixture(1, 2).in, "rpm-continuation", true, "one root and continuations 1, 2")
	held(t, rpmContinuationFixture(1).in, "rpm-continuation", false, "want the root first and continuations 1 and 2")
	held(t, rpmContinuationFixture(1, 2, 3).in, "rpm-continuation", false, "continuations [1 2 3]")
	held(t, rpmContinuationFixture(2, 1).in, "rpm-continuation", false, "continuations [2 1]")
	f := rpmContinuationFixture(1, 2)
	f.in.Ledger[2].Call.Attempts = append(f.in.Ledger[2].Call.Attempts, record.LedgerAttempt{Seq: 9, Account: "c1", Adapter: "openai-compat", Admission: "none"})
	held(t, f.in, "rpm-continuation", false, "roots [1 9]")
	f = rpmContinuationFixture(1, 2)
	f.in.Accounts = append(f.in.Accounts, AccountLimit{ID: "c2", MaxRPM: 5})
	held(t, f.in, "rpm-continuation", false, "exactly one account with max_rpm 2")
	f = rpmContinuationFixture(1, 2)
	f.in.Ledger[2].Call.Attempts[0].Reasks = 1
	reask := f.row("c1", 200, 1450*ms, 1451*ms)
	reask.Marker, reask.LastNS = f.in.Client[0].Marker, int64(1451*ms)
	held(t, f.in, "rpm-continuation", false, "4 arrivals, 4 in one literal minute")
	f = rpmContinuationFixture(1, 2)
	f.in.Client[0].EndNS, f.in.Ledger[2].At = int64(70*time.Second), at(70*time.Second)
	f.in.Ledger[2].Call.Attempts[2].Reasks = 1
	late := f.row("c1", 200, 65*time.Second, 65*time.Second+ms)
	late.Marker, late.LastNS = f.in.Client[0].Marker, int64(65*time.Second+ms)
	held(t, f.in, "rpm-continuation", false, "4 arrivals, 3 in one literal minute")
	f = rpmContinuationFixture(1, 2)
	f.in.Accounts[0].MaxRPM = 3
	held(t, f.in, "rpm-continuation", false, "exactly one account with max_rpm 2")
	f = rpmContinuationFixture(1, 2)
	f.in.Upstream[2].ArriveNS = int64(70 * time.Second)
	held(t, f.in, "rpm-continuation", false, "3 arrivals, 2 in one literal minute")
	f = rpmContinuationFixture(1, 2)
	f.in.Ledger[2].Call.Attempts[0].Admission = "none"
	held(t, f.in, "rpm-continuation", false, "the admission diagnostic does not pass")
	f = rpmContinuationFixture(1, 2)
	f.in.Ledger[2].Call.Attempts[1].Account = "c2"
	held(t, f.in, "rpm-continuation", false, "")
	f = rpmContinuationFixture(1, 2)
	f.in.Upstream = f.in.Upstream[:2]
	held(t, f.in, "rpm-continuation", false, "unresolved join")
	f = rpmContinuationFixture(1, 2)
	f.call(spec{job: "two", account: "c1", from: 30 * time.Second, to: 31 * time.Second})
	held(t, f.in, "rpm-continuation", false, "exactly one call, found 2")
	f = rpmContinuationFixture(1, 2)
	f.in.Upstream[1].Chained = false
	held(t, f.in, "rpm-continuation", false, "chain order")
	f = rpmContinuationFixture(1, 2)
	f.in.Ledger[2].Call.Attempts[2].Start = at(2450 * ms)
	f.in.Upstream[2].ArriveNS, f.in.Upstream[2].FirstNS = int64(2450*ms), int64(2460*ms)
	held(t, f.in, "rpm-continuation", false, "chain order")
	f = rpmContinuationFixture(1, 2)
	at := f.in.Ledger[2].Call.Attempts
	at[0], at[1] = at[1], at[0]
	held(t, f.in, "rpm-continuation", false, "want the root first")
	held(t, rpmContinuationFixture(1, 2).in, "unknown-id", false, "is not defined")
	if r := Reproduce(rpmContinuationFixture(1, 2).in, "rpm-continuation", "experiment_stalled"); r.Held || !strings.Contains(r.Detail, "is not defined for check experiment_stalled") {
		t.Fatalf("rpm-continuation reproduced a check it does not belong to: %+v", r)
	}
}

func stallShortFixture() (*fx, []ref) {
	f := newFx(AccountLimit{ID: "x1"}, AccountLimit{ID: "x2"}, AccountLimit{ID: "y1"})
	f.in.Projects = []ProjectLimit{{Name: "scoped", Experiment: true, ExpectStalled: true, Stall: 30 * time.Second, Accounts: []string{"x1", "x2"}}}
	f.in.Jobs = []JobSpec{{Name: "scoped", Project: "scoped", Model: "m", Agents: 3, Calls: 1}}
	var rs []ref
	for a := range 3 {
		r := f.call(spec{job: "scoped", project: "scoped", account: "x1", agent: a, from: 3 * time.Second, to: 3500 * ms})
		rs = append(rs, r)
	}
	for i := len(rs) - 1; i >= 0; i-- {
		bare(f, rs[i])
		f.fail(rs[i], 503, "no_sources", "exhausted", "wait_too_long")
		f.lc(rs[i]).RetryAfter = 30 * time.Minute
	}
	return f, rs
}

func TestStallShortNeedsThePromptPolicyRefusal(t *testing.T) {
	f, _ := stallShortFixture()
	held(t, f.in, "stall-short", true, "all 3 scoped calls ended at once")
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"deadline branch", "want wait_too_long from the policy limit", func(f *fx, r []ref) { f.lc(r[1]).Message = deadlineWaitMessage }},
		{"stalled instead", "want 503 no_sources", func(f *fx, r []ref) { f.cl(r[0]).ErrorCode = "stalled" }},
		{"another status", "want 503 no_sources", func(f *fx, r []ref) { f.cl(r[0]).Status = 200 }},
		{"another stop", "want wait_too_long", func(f *fx, r []ref) { f.lc(r[2]).Stop = "final_failure" }},
		{"deadline present", "carries a deadline", func(f *fx, r []ref) { f.lc(r[0]).Deadline = 8 * time.Second }},
		{"short next wait", "want longer than the 30s window", func(f *fx, r []ref) { f.lc(r[0]).RetryAfter = 20 * time.Second }},
		{"slow end", "want an end within 5s", func(f *fx, r []ref) { f.cl(r[0]).EndNS = f.cl(r[0]).StartNS + int64(6*time.Second) }},
		{"call missing", "2 scoped call(s), want 3", func(f *fx, _ []ref) {
			f.in.Jobs[0].Agents = 3
			f.in.Client = f.in.Client[1:]
			f.in.Intents = f.in.Intents[1:]
			f.in.Ledger = append(f.in.Ledger[:2], f.in.Ledger[3:]...)
		}},
		{"no stalled project", "stall-short needs a project that expects stalled", func(f *fx, _ []ref) { f.in.Projects[0].ExpectStalled = false }},
		{"no scoped call at all", "0 scoped call(s), want 0", func(f *fx, _ []ref) {
			f.in.Jobs[0].Calls = 0
			f.in.Client, f.in.Intents, f.in.Ledger = nil, nil, f.in.Ledger[:2]
		}},
		{"no ledger record", "unresolved join", func(f *fx, r []ref) { f.cl(r[0]).CallID = "call-x" }},
		{"signature outside the project", "outside project scoped shows the stall-short signature", func(f *fx, _ []ref) {
			o := f.call(spec{job: "other", account: "y1", from: 3 * time.Second, to: 3500 * ms})
			bare(f, o)
			f.fail(o, 503, "no_sources", "exhausted", "wait_too_long")
		}},
		{"a call from another job", "comes from no job of that project", func(f *fx, _ []ref) {
			o := f.call(spec{job: "intruder", project: "scoped", account: "x1", from: 3 * time.Second, to: 3500 * ms})
			bare(f, o)
			f.fail(o, 503, "no_sources", "exhausted", "wait_too_long")
			f.lc(o).RetryAfter = 30 * time.Minute
			f.in.Jobs[len(f.in.Jobs)-1].Project = "elsewhere"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := stallShortFixture()
			tc.mut(f, r)
			held(t, f.in, "stall-short", false, tc.contains)
		})
	}
}
