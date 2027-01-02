package check

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func cohortFixture() (*fx, []ref) {
	f := newFx(AccountLimit{ID: "q1"})
	f.in.Projects = []ProjectLimit{{Name: "cohort", MaxConcurrency: 2, Experiment: true, Accounts: []string{"q1"}}}
	f.in.Jobs = []JobSpec{{Name: "cohort", Project: "cohort", Model: "m", Agents: 3, Calls: 1}}
	f.in.Cohorts = []string{"cohort"}
	r := []ref{
		f.call(spec{job: "cohort", project: "cohort", account: "q1", agent: 0, from: time.Second, to: 5 * time.Second}),
		f.call(spec{job: "cohort", project: "cohort", account: "q1", agent: 1, from: time.Second, to: 5 * time.Second}),
		f.call(spec{job: "cohort", project: "cohort", account: "q1", agent: 2, from: time.Second, to: 9 * time.Second}),
	}
	f.wait(r[2], "project", "", time.Second, 4*time.Second)
	f.att(r[2], 0).Start, f.up(r[2]).ArriveNS = at(5*time.Second), int64(5010*ms)
	for _, x := range r {
		f.lc(x).Policy = "experiment"
	}
	return f, r
}

func TestExperimentCohortMustQueueAndSucceed(t *testing.T) {
	f, _ := cohortFixture()
	r := only(t, f.in, (*world).experimentNoFull, Pass, "1 saturated cohort(s) queued")
	if v := r.Values["cohort_cohort"].(map[string]any); v["ok"] != true {
		t.Fatalf("witness %v", v)
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"nobody queued", "no call waited at the project gate while the cap was occupied", func(f *fx, r []ref) { f.lc(r[2]).Waits = nil }},
		{"queued while the cap was free", "no call waited at the project gate while the cap was occupied", func(f *fx, r []ref) {
			f.lc(r[2]).Waits[0].Start = at(5500 * ms)
			f.lc(r[2]).Waits[0].Duration = 100 * ms
		}},
		{"cohort call failed in the ledger only", "ended exhausted/done", func(f *fx, r []ref) { f.rec(r[2]).Outcome = "exhausted" }},
		{"cohort call failed at the client only", "ended success/error", func(f *fx, r []ref) { f.cl(r[2]).Terminal = "error" }},
		{"zero project wait", "no call waited at the project gate while the cap was occupied", func(f *fx, r []ref) { f.lc(r[2]).Waits[0].Duration = 0 }},
		{"uncapped project", "not an experiment project with a cap", func(f *fx, _ []ref) { f.in.Projects[0].MaxConcurrency = 0 }},
		{"cohort call failed", "ended exhausted/error", func(f *fx, r []ref) {
			f.fail(r[2], 503, "no_sources", "exhausted", "final_failure")
			f.up(r[2]).Status, f.up(r[2]).Fault = 500, "5xx"
		}},
		{"capacity retry", "needed 2 attempts", func(f *fx, r []ref) {
			f.lc(r[2]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "q1"}}, f.lc(r[2]).Attempts...)
		}},
		{"account cooled", "q1 changed state (cooldown)", func(f *fx, _ []ref) { f.change("q1", "cooldown", "rate_limit", 2*time.Second, time.Second) }},
		{"refused with 429", "refused as full: status 429 code rate_limited", func(f *fx, r []ref) {
			f.fail(r[2], 429, "rate_limited", "rejected", "refused")
		}},
		{"refused as project_full", "refused as full: status 503 code project_full", func(f *fx, r []ref) {
			f.fail(r[2], 503, "project_full", "rejected", "project_full")
		}},
		{"not an experiment project", "not an experiment project with a cap", func(f *fx, _ []ref) { f.in.Projects[0].Experiment = false }},
		{"unknown cohort", "not a job of the scene", func(f *fx, _ []ref) { f.in.Cohorts = []string{"ghost"} }},
		{"no call", "the cohort job made no call", func(f *fx, _ []ref) {
			f.in.Jobs = append(f.in.Jobs, JobSpec{Name: "idle", Project: "cohort"})
			f.in.Cohorts = []string{"idle"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := cohortFixture()
			tc.mut(f, r)
			only(t, f.in, (*world).experimentNoFull, Fail, tc.contains)
		})
	}
}

func TestExperimentCallsMustNotAnswer503ForWaiting(t *testing.T) {
	f, r := failing()
	f.lc(r[3]).Policy = "demo-experiment"
	f.in.ExperimentPolicies = []string{"demo-experiment"}
	only(t, f.in, (*world).experimentNoFull, Pass, "1 experiment call(s)")
	bare(f, r[3])
	only(t, f.in, (*world).experimentNoFull, Fail, "answered 503 no_sources while it could have waited")
	f, _ = base()
	only(t, f.in, (*world).experimentNoFull, Skip, "")
}

func TestExperimentCallsMayEndOnASpentBudget(t *testing.T) {
	for _, tc := range []struct{ code, status, contains string }{
		{"budget_exceeded", Pass, "1 experiment call(s)"},
		{"rate_limited", Fail, "refused as full: status 429 code rate_limited"},
		{"project_full", Fail, "refused as full: status 429 code project_full"},
		{"", Fail, "refused as full: status 429"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f, r := base()
			f.lc(r[3]).Policy = "experiment"
			f.fail(r[3], 429, tc.code, "refused", tc.code)
			bare(f, r[3])
			only(t, f.in, (*world).experimentNoFull, tc.status, tc.contains)
		})
	}
}

func TestAccountScopeChecksEveryPathOutOfTheList(t *testing.T) {
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"attempt", "p call call-1 attempt on a3", func(f *fx, r []ref) {
			f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a3"}}, f.lc(r[0]).Attempts...)
		}},
		{"skip", "p call call-1 considered a3 (cooling)", func(f *fx, r []ref) {
			f.lc(r[0]).Skips = []record.LedgerSkip{{Account: "a3", Reason: "cooling"}}
		}},
		{"answer header", "p call call-1 answered by a3", func(f *fx, r []ref) { f.cl(r[0]).Account = "a3" }},
		{"upstream request", "p upstream request up-1 on a3", func(f *fx, r []ref) { f.up(r[0]).Account = "a3" }},
		{"no call", "empty: no call, the account list has no evidence", func(f *fx, _ []ref) {
			f.in.Projects = append(f.in.Projects, ProjectLimit{Name: "empty", Accounts: []string{"a1"}})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := base()
			tc.mut(f, r)
			only(t, f.in, (*world).accountScope, Fail, tc.contains)
		})
	}
}

func witnessScene() (*fx, map[string][]ref) {
	f := newFx(AccountLimit{ID: "f0"}, AccountLimit{ID: "f1"}, AccountLimit{ID: "f2"}, AccountLimit{ID: "w1"}, AccountLimit{ID: "w2"}, AccountLimit{ID: "w3"}, AccountLimit{ID: "v2"}, AccountLimit{ID: "v3"})
	refs := map[string][]ref{}
	add := func(job string, from time.Duration, accounts ...string) {
		for i, a := range accounts {
			s := from + time.Duration(i)*time.Second
			refs[job] = append(refs[job], f.call(spec{job: job, project: "open", account: a, from: s, to: s + 500*ms}))
		}
	}
	add("holder", time.Second, "f1")
	f.cl(refs["holder"][0]).EndNS, f.up(refs["holder"][0]).LastNS = int64(8*time.Second), int64(8*time.Second)
	add("control", 3*time.Second, "f0")
	add("probe", 4*time.Second, "f2")
	add("w-probe", 20*time.Second, "w3", "w2", "w3", "w3", "w2", "w3")
	add("w-pair", 20*time.Second, "v3", "v2", "v3", "v3", "v2", "v3")
	add("w-control", 20*time.Second, "w1", "w3", "w1", "w2", "w3", "w1")
	f.in.Witnesses = []Witness{
		{Path: "full", Job: "holder", Want: []string{"f1"}},
		{Path: "full", Job: "control", Want: []string{"f0"}, Holder: "holder"},
		{Path: "full", Job: "probe", Want: []string{"f2"}, Holder: "holder"},
		{Path: "weighted", Job: "w-probe", Pair: "w-pair", Map: map[string]string{"w2": "v2", "w3": "v3"}},
		{Path: "weighted", Job: "w-control", Has: "w1"},
	}
	return f, refs
}

func TestScopeWitnessesNeedTheirExactPath(t *testing.T) {
	f, _ := witnessScene()
	r := only(t, f.in, (*world).accountScope, Pass, "5 path witness(es) held")
	if v := r.Values["weighted/w-probe"].(map[string]any); v["ok"] != true {
		t.Fatalf("witness %v", v)
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx, r map[string][]ref)
	}{
		{"wrong account", "answered by [f2], want [f0]", func(f *fx, r map[string][]ref) {
			f.att(r["control"][0], 0).Account, f.cl(r["control"][0]).Account = "f2", "f2"
		}},
		{"failed call", "answered by [], want [f0]", func(f *fx, r map[string][]ref) {
			f.fail(r["control"][0], 503, "no_sources", "exhausted", "final_failure")
		}},
		{"probe outside the hold", "outside the holder's request", func(f *fx, r map[string][]ref) {
			f.cl(r["probe"][0]).StartNS = int64(9 * time.Second)
		}},
		{"holder without request", "the holder has no upstream request", func(f *fx, _ map[string][]ref) {
			f.in.Upstream = f.in.Upstream[1:]
		}},
		{"missing job", "no call: evidence missing", func(f *fx, _ map[string][]ref) {
			f.in.Witnesses = append(f.in.Witnesses, Witness{Path: "full", Job: "ghost", Want: []string{"f0"}})
		}},
		{"never the required account", "never by w1", func(f *fx, r map[string][]ref) {
			for _, x := range r["w-control"] {
				if f.att(x, 0).Account == "w1" {
					f.att(x, 0).Account = "w2"
				}
			}
		}},
		{"sequence differs from the paired run", "maps to", func(f *fx, r map[string][]ref) { f.att(r["w-pair"][1], 0).Account = "v3" }},
		{"single account sequence", "maps to", func(f *fx, r map[string][]ref) {
			for _, x := range r["w-probe"] {
				f.att(x, 0).Account = "w3"
			}
			for _, x := range r["w-pair"] {
				f.att(x, 0).Account = "v3"
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := witnessScene()
			tc.mut(f, r)
			only(t, f.in, (*world).accountScope, Fail, tc.contains)
		})
	}
}

func stream(job string, header, content, end time.Duration, keepalives ...time.Duration) record.Client {
	c := record.Client{Job: job, Status: 200, Terminal: "done", HeaderNS: int64(header), FirstContentNS: int64(content), EndNS: int64(end), MaxGapNS: int64(time.Second)}
	for _, k := range keepalives {
		c.KeepaliveNS = append(c.KeepaliveNS, int64(k))
	}
	return c
}

func TestHoldAndKeepalive(t *testing.T) {
	s := time.Second
	cases := []struct {
		name, status, contains string
		c                      record.Client
	}{
		{"immediate content", Pass, "", stream("j", 300*ms, 300*ms, 2*s)},
		{"held with cadence", Pass, "", stream("j", 15*s, 40*s, 41*s, 15*s, 30*s)},
		{"released with content near the boundary", Pass, "", stream("j", 14500*ms, 14500*ms, 16*s)},
		{"released with late content", Fail, "headers only after 16.5s", stream("j", 16500*ms, 16500*ms, 18*s)},
		{"early header without content", Fail, "headers at 1.0s with no content (error)", func() record.Client {
			c := stream("j", s, 0, 3*s)
			c.Terminal = "error"
			return c
		}()},
		{"early header long before content", Fail, "4.0s before any content", stream("j", s, 5*s, 6*s)},
		{"late header", Fail, "headers only after 17.0s", stream("j", 17*s, 17*s, 18*s)},
		{"held without keepalive", Fail, "held: no keepalive", stream("j", 15*s, 20*s, 21*s)},
		{"missing heartbeat", Fail, "25.0s without a keepalive", stream("j", 15*s, 40*s, 41*s, 15*s)},
		{"heartbeats only after the content", Fail, "no keepalive before the content", stream("j", 15*s, 45*s, 50*s, 46*s)},
		{"gap before the content hidden by a later heartbeat", Fail, "30.0s without a keepalive", stream("j", 15*s, 45*s, 50*s, 15*s, 46*s)},
		{"heartbeat continuing after the content", Pass, "", stream("j", 15*s, 40*s, 50*s, 15*s, 30*s, 45*s)},
		{"only heartbeat after the content", Fail, "no keepalive before the content", stream("j", 15*s, 20*s, 25*s, 21*s)},
		{"first heartbeat late", Fail, "16.5s without a keepalive", stream("j", 15*s, 40*s, 41*s, 31500*ms)},
		{"held error stream ending without heartbeat", Fail, "17.0s without a keepalive", func() record.Client {
			c := stream("j", 15*s, 0, 32*s, 15*s)
			c.Terminal = "error"
			return c
		}()},
		{"silent stream", Fail, "silent for 17.0s", func() record.Client {
			c := stream("j", 300*ms, 300*ms, 30*s)
			c.MaxGapNS = int64(17 * s)
			return c
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFx()
			f.in.Client = []record.Client{tc.c}
			only(t, f.in, (*world).holdKeepalive, tc.status, tc.contains)
		})
	}
}

func TestHeldCohortMustReachTheBoundaryAndDeliver(t *testing.T) {
	s := time.Second
	f := newFx()
	f.in.HeldJobs = []string{"held"}
	f.in.Client = []record.Client{stream("held", 15*s, 40*s, 41*s, 15*s, 30*s), stream("held", 15*s, 40*s, 41*s, 15*s, 30*s)}
	r := only(t, f.in, (*world).holdKeepalive, Pass, "")
	if v := r.Values["held_held"].(map[string]any); v["ok"] != true {
		t.Fatalf("witness %v", v)
	}
	f.in.Client[1] = stream("held", 300*ms, 300*ms, s)
	only(t, f.in, (*world).holdKeepalive, Fail, "held cohort held: 1 of 2 call(s) reached the hold boundary")
	f.in.Client[1] = stream("held", 15*s, 40*s, 41*s, 15*s, 30*s)
	f.in.Client[1].Terminal = "error"
	only(t, f.in, (*world).holdKeepalive, Fail, "1 delivered their answer")
	f.in.Client = nil
	only(t, f.in, (*world).holdKeepalive, Fail, "0 of 0 call(s)")
}

func cooldownFixture() *fx {
	f := newFx(AccountLimit{ID: "a1"})
	for _, o := range []time.Duration{10 * time.Second, 10001 * ms, 10002 * ms} {
		f.row("a1", 429, o, o+ms)
	}
	f.change("a1", "cooldown", "rate_limit", 10002*ms, time.Minute)
	f.change("a1", "cooldown", "rate_limit", 10003*ms, time.Minute)
	f.in.Cooldowns = []CooldownExpect{{Account: "a1", Rests: []time.Duration{time.Minute}}}
	f.in.MultiBatch = true
	return f
}

func TestCooldownOncePerBatch(t *testing.T) {
	r := only(t, cooldownFixture().in, (*world).cooldownOncePerBatch, Pass, "1 batch(es) of 429")
	if r.Values["cooldown_records"] != 2 || r.Values["multi_request_batches"] != 1 {
		t.Fatalf("values %v", r.Values)
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx)
	}{
		{"no record", "a1: 3 429(s) for m from 10.00s left no cooldown record", func(f *fx) { f.in.Ledger = f.in.Ledger[:2] }},
		{"flat longer rest", "a1 batch 1 rested 1m30s, want 1m0s", func(f *fx) {
			for _, k := range []int{2, 3} {
				f.in.Ledger[k].AccountChange.Until = f.in.Ledger[k].At.Add(90 * time.Second)
			}
		}},
		{"extra batch", "a1: 2 cooldown batch(es), want 1", func(f *fx) {
			f.row("a1", 429, 71*time.Second, 71001*ms)
			f.change("a1", "cooldown", "rate_limit", 71001*ms, time.Minute)
		}},
		{"flat wrong rest", "a1 batch 1 rested 30s, want 1m0s", func(f *fx) {
			for _, k := range []int{2, 3} {
				f.in.Ledger[k].AccountChange.Until = f.in.Ledger[k].At.Add(30 * time.Second)
			}
		}},
		{"escalated inside the batch", "rested it for 1m0s and then 2m0s", func(f *fx) { f.in.Ledger[3].AccountChange.Until = f.in.Ledger[3].At.Add(2 * time.Minute) }},
		{"fresh send while resting", "received up-4 at 30.00s while resting (cooldown", func(f *fx) { f.row("a1", 200, 30*time.Second, 31*time.Second) }},
		{"fresh send while the breaker is open", "while resting (breaker_opened", func(f *fx) {
			f.change("a1", "breaker_opened", "", 80*time.Second, time.Minute)
			f.row("a1", 200, 100*time.Second, 101*time.Second)
		}},
		{"second batch missing", "a1: 1 cooldown batch(es), want 2", func(f *fx) { f.in.Cooldowns[0].Rests = []time.Duration{time.Minute, 2 * time.Minute} }},
		{"single-request batches only", "no batch held more than one 429", func(f *fx) { f.in.Upstream = f.in.Upstream[:1] }},
		{"record outside every batch", "rate_limit cooldown at 40.00s matches no batch", func(f *fx) { f.change("a1", "cooldown", "rate_limit", 40*time.Second, time.Second) }},
		{"record for another account", "matches no batch", func(f *fx) { f.in.Ledger[2].AccountID = "a2" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cooldownFixture()
			tc.mut(f)
			only(t, f.in, (*world).cooldownOncePerBatch, Fail, tc.contains)
		})
	}
	f := cooldownFixture()
	f.row("a1", 429, 71*time.Second, 71001*ms)
	f.row("a1", 429, 71001*ms, 71002*ms)
	f.change("a1", "cooldown", "rate_limit", 71002*ms, 2*time.Minute)
	f.in.Cooldowns[0].Rests = []time.Duration{time.Minute, 2 * time.Minute}
	only(t, f.in, (*world).cooldownOncePerBatch, Pass, "2 batch(es)")

	f = cooldownFixture()
	f.change("a1", "breaker_opened", "", 80*time.Second, time.Minute)
	f.in.Ledger[len(f.in.Ledger)-1].AccountChange.Model = "other"
	f.row("a1", 200, 100*time.Second, 101*time.Second)
	only(t, f.in, (*world).cooldownOncePerBatch, Pass, "")
	f.row("a1", 200, 110*time.Second, 111*time.Second).Model = "other"
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "at 110.00s while resting (breaker_opened")

	f = cooldownFixture()
	f.change("a1", "breaker_half_open", "", 75*time.Second, 0)
	f.change("a1", "breaker_opened", "", 80*time.Second, time.Minute)
	f.change("a2", "breaker_half_open", "pool_exhausted", 85*time.Second, 0)
	f.change("a1", "breaker_half_open", "pool_exhausted", 95*time.Second, 0)
	f.row("a1", 200, 95*time.Second, 96*time.Second)
	f.row("a1", 200, 110*time.Second, 111*time.Second)
	only(t, f.in, (*world).cooldownOncePerBatch, Pass, "")
	f.row("a1", 200, 90*time.Second, 91*time.Second)
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "at 90.00s while resting (breaker_opened")
	f.change("a1", "cooldown", "overloaded", 80*time.Second, time.Minute)
	f.change("a1", "breaker_half_open", "pool_exhausted", 100*time.Second, 0)
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "at 110.00s while resting (cooldown")

	only(t, newFx().in, (*world).cooldownOncePerBatch, Skip, "no 429 reached the gateway")
	f = newFx()
	f.change("a1", "cooldown", "rate_limit", 5*time.Second, time.Minute)
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "matches no batch of 429s")
	f = newFx()
	f.in.Cooldowns = []CooldownExpect{{Account: "a1"}}
	only(t, f.in, (*world).cooldownOncePerBatch, Pass, "0 batch(es)")
}

func stallFixture() (*fx, ref) {
	f := newFx(AccountLimit{ID: "x1"}, AccountLimit{ID: "x2"}, AccountLimit{ID: "y1"})
	f.in.Projects = []ProjectLimit{{Name: "st", Experiment: true, ExpectStalled: true, Stall: 150 * time.Second, Accounts: []string{"x1", "x2"}}, {Name: "free", Accounts: []string{"y1"}}}
	f.in.Jobs = []JobSpec{{Name: "st", Project: "st", Model: "m", Agents: 1, Calls: 1}, {Name: "free", Project: "free", Model: "m", Agents: 1}}
	r := f.call(spec{job: "st", project: "st", account: "x1", from: 3 * time.Second, to: 153500 * ms})
	f.fail(r, 200, "stalled", "stalled", "stalled")
	u := f.up(r)
	u.Status, u.Fault, u.FirstNS, u.LastNS, u.EndNS = 429, "rate429", 0, 0, u.ArriveNS+int64(10*ms)
	f.row("x2", 429, 3*time.Second, 3010*ms)
	f.call(spec{job: "free", project: "free", account: "y1", from: 10 * time.Second, to: 12 * time.Second})
	f.call(spec{job: "free", project: "free", account: "y1", from: 20 * time.Second, to: 22 * time.Second})
	return f, r
}

func TestStalledNeedsTheWholePicture(t *testing.T) {
	f, _ := stallFixture()
	only(t, f.in, (*world).stalled, Pass, "1 call(s) stalled at the window")
	cases := []struct {
		name, contains string
		mut            func(f *fx, r ref)
	}{
		{"no outside success", "0 same-model success(es) outside the list", func(f *fx, _ ref) {
			for i := range f.in.Client {
				if f.in.Client[i].Job == "free" {
					f.in.Client[i].Model = "other"
				}
			}
		}},
		{"in-scope success", "in-scope call st2/0/1 succeeded inside the interval", func(f *fx, _ ref) {
			f.call(spec{job: "st2", project: "st", account: "y1", from: 30 * time.Second, to: 31 * time.Second})
		}},
		{"listed account answered", "listed account x2 answered", func(f *fx, _ ref) {
			f.row("x2", 200, 50*time.Second, 51*time.Second).LastNS = int64(51 * time.Second)
		}},
		{"listed account idle", "listed account x2 neither failed nor rested", func(f *fx, _ ref) {
			f.in.Upstream = append(f.in.Upstream[:1], f.in.Upstream[2:]...)
		}},
		{"too early", "stalled after 100.0s, window 2m30s", func(f *fx, r ref) { f.cl(r).EndNS = f.cl(r).StartNS + int64(100*time.Second) }},
		{"too late", "stalled after 160.0s", func(f *fx, r ref) { f.cl(r).EndNS = f.cl(r).StartNS + int64(160*time.Second) }},
		{"ledger stop differs", "wire stalled, ledger stop wait_too_long", func(f *fx, r ref) { f.lc(r).Stop = "wait_too_long" }},
		{"wire code differs", "wire no_sources", func(f *fx, r ref) { f.cl(r).ErrorCode = "no_sources" }},
		{"ledger outcome differs", "outcome exhausted", func(f *fx, r ref) { f.rec(r).Outcome = "exhausted" }},
		{"ledger code differs", "code no_sources", func(f *fx, r ref) { f.lc(r).Code = "no_sources" }},
		{"rest outside the interval", "listed account x2 neither failed nor rested", func(f *fx, _ ref) {
			f.in.Upstream = append(f.in.Upstream[:1], f.in.Upstream[2:]...)
			f.change("x2", "cooldown", "source_dead", 0, time.Second)
		}},
		{"a single outside success", "1 same-model success(es) outside the list", func(f *fx, _ ref) { f.in.Client[2].Model = "other" }},
		{"population short", "job st made 1 call(s), want 2", func(f *fx, _ ref) { f.in.Jobs[0].Calls = 2 }},
		{"no ledger call", "has no ledger call", func(f *fx, r ref) { f.cl(r).CallID = "call-x" }},
		{"no call at all", "no call in a project that expects stalled", func(f *fx, _ ref) { f.in.Client = f.in.Client[1:]; f.in.Jobs[0].Calls = 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := stallFixture()
			tc.mut(f, r)
			only(t, f.in, (*world).stalled, Fail, tc.contains)
		})
	}
	f, _ = stallFixture()
	f.in.Upstream = append(f.in.Upstream[:1], f.in.Upstream[2:]...)
	f.change("x2", "cooldown", "source_dead", 2*time.Second, 30*time.Minute)
	only(t, f.in, (*world).stalled, Pass, "")
	only(t, newFx().in, (*world).stalled, Skip, "")
}

func drainFixture() (*fx, []ref) {
	f, r := base()
	f.in.Shutdown = Shutdown{Requested: true, SignalNS: int64(5 * time.Second), Drain: 2 * time.Second, Limit: 2 * time.Minute}
	f.in.StopUnderLoad, f.in.ShutdownLimit = true, 2*time.Minute
	return f, r
}

func TestShutdownDrainNeedsLoadAndALedgerStop(t *testing.T) {
	f, _ := drainFixture()
	only(t, f.in, (*world).shutdownDrain, Pass, "of 1 in-flight calls 1 finished")
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"no load", "no call was in flight at the stop", func(f *fx, _ []ref) { f.in.Shutdown.SignalNS = int64(time.Minute) }},
		{"signal failed", "signal failed: no such process", func(f *fx, _ []ref) { f.in.Shutdown.SignalErr = "no such process" }},
		{"killed", "the gateway had to be killed", func(f *fx, _ []ref) { f.in.Shutdown.Killed = true }},
		{"nonzero exit", "exit 3", func(f *fx, _ []ref) { f.in.Shutdown.Exit = 3 }},
		{"slow drain", "drain took 3m0s, limit 2m0s", func(f *fx, _ []ref) { f.in.Shutdown.Drain = 3 * time.Minute }},
		{"not drained", "final drained=false", func(f *fx, _ []ref) { f.in.Ledger[1].Process.Drained = false }},
		{"no ledger stop", "ledger process records [start]", func(f *fx, _ []ref) { f.in.Ledger = append(f.in.Ledger[:1], f.in.Ledger[2:]...) }},
		{"no ledger start", "ledger process records [stop]", func(f *fx, _ []ref) { f.in.Ledger = f.in.Ledger[1:] }},
		{"in-flight call never ended", "in flight at the stop ended canceled", func(f *fx, r []ref) {
			f.cl(r[1]).EndNS, f.cl(r[1]).Terminal = 0, "canceled"
		}},
		{"two starts", "ledger process records [start stop start]", func(f *fx, _ []ref) {
			f.in.Ledger = append(f.in.Ledger, record.LedgerRecord{Kind: "process", Process: &record.LedgerProcess{Phase: "start"}})
		}},
		{"drain under a raised limit", "records the limit 6m40s, the scene sets shutdown_wait 2m0s", func(f *fx, _ []ref) {
			f.in.Shutdown.Drain, f.in.Shutdown.Limit = 130*time.Second, 400*time.Second
		}},
		{"planned stop not requested", "the scene plans a stop under load: true; the run recorded one: false", func(f *fx, _ []ref) { f.in.Shutdown.Requested = false }},
		{"unplanned stop", "the scene plans a stop under load: false; the run recorded one: true", func(f *fx, _ []ref) { f.in.StopUnderLoad = false }},
		{"in-flight call failed", "in flight at the stop ended error no_sources", func(f *fx, r []ref) {
			f.fail(r[1], 503, "no_sources", "exhausted", "final_failure")
		}},
		{"client claims a deadline the ledger does not verify", "in flight at the stop ended error deadline_exceeded", func(f *fx, r []ref) {
			f.fail(r[1], 504, "deadline_exceeded", "deadline_exceeded", "deadline")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := drainFixture()
			tc.mut(f, r)
			only(t, f.in, (*world).shutdownDrain, Fail, tc.contains)
		})
	}
	f, r := drainFixture()
	f.fail(r[1], 504, "deadline_exceeded", "deadline_exceeded", "deadline")
	f.lc(r[1]).Deadline = 2 * time.Second
	only(t, f.in, (*world).shutdownDrain, Pass, "1 ended at their own deadline")
	f.in.Shutdown.Requested, f.in.StopUnderLoad = false, false
	only(t, f.in, (*world).shutdownDrain, Skip, "")
	f.in.Shutdown.Limit = time.Minute
	only(t, f.in, (*world).shutdownDrain, Fail, "records the limit 1m0s")
}
