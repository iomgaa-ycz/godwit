package check

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func TestJoinBindsRouteIntentSessionStatusAndSpans(t *testing.T) {
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"fixture adapter cannot serve the ingress", "attempt on a1 via \"codex\", fixture adapter \"codex\", ingress chat", func(f *fx, r []ref) {
			f.in.Accounts[0].Adapter = "codex"
			for _, x := range []ref{r[0], r[2]} {
				f.att(x, 0).Adapter, f.up(x).Protocol = "codex", "responses"
			}
		}},
		{"intent agent out of range", "intent_agent_out_of_range", func(f *fx, _ []ref) { f.in.Jobs[0].Agents = 0 }},
		{"job declares another ingress", "intent_differs_from_job", func(f *fx, _ []ref) { f.in.Jobs[0].Ingress = "messages" }},
		{"job declares another session", "intent_differs_from_job", func(f *fx, _ []ref) { f.in.Jobs[0].Session = "fixed" }},
		{"intent outside the job window", "intent_outside_job_window", func(f *fx, _ []ref) { f.in.Jobs[0].Until = 2 * time.Second }},
		{"sequence gap", "intent_sequence_gap", func(f *fx, r []ref) {
			f.in.Intents, f.in.Client = f.in.Intents[1:], f.in.Client[1:]
			f.in.Ledger = append(f.in.Ledger[:r[0].led], f.in.Ledger[r[0].led+1:]...)
			f.in.Upstream = f.in.Upstream[1:]
		}},
		{"client and ledger agree on another session", "completion_differs_from_intent", func(f *fx, r []ref) { f.cl(r[0]).Session, f.lc(r[0]).Session = "x", "x" }},
		{"policy header differs", "policy header \"experiment\" vs \"standard\"", func(f *fx, r []ref) { f.cl(r[0]).Policy = "experiment" }},
		{"answer without account header", "no account header on a 200 answer", func(f *fx, r []ref) { f.cl(r[0]).Account = "" }},
		{"cut row with a clean attempt", "status_differs: up-2", func(f *fx, r []ref) { f.up(r[1]).CutByUs = true }},
		{"clean row with an HTTP attempt status", "status_differs: up-2", func(f *fx, r []ref) { f.att(r[1], 0).Status = 200 }},
		{"pre-header row with an HTTP attempt status", "status_differs: up-5", func(f *fx, r []ref) {
			f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a1", Adapter: "openai-compat", Admission: "immediate", Sent: true, Start: at(time.Second), Status: 503}}, f.lc(r[0]).Attempts...)
			f.row("a1", 0, 1000300*time.Microsecond, 1000400*time.Microsecond).Marker = f.cl(r[0]).Marker
		}},
		{"success from an attempt never sent", "success_without_sent_attempt: call-1", func(f *fx, r []ref) { f.att(r[0], 0).Sent = false }},
		{"success from an unclean answer", "success_without_clean_upstream_answer: call-1", func(f *fx, r []ref) {
			f.up(r[0]).Fault, f.up(r[0]).Status, f.att(r[0], 0).Status = "err5xx", 503, 503
		}},
		{"client span out of order", "client_span_out_of_order", func(f *fx, r []ref) { f.cl(r[0]).HeaderNS = f.cl(r[0]).EndNS + 1 }},
		{"upstream span out of order", "upstream_span_out_of_order: up-1", func(f *fx, r []ref) { f.up(r[0]).FirstNS = f.up(r[0]).ArriveNS - 1 }},
		{"attempt before its call", "ledger_span_out_of_order: call-1", func(f *fx, r []ref) { f.att(r[0], 0).Start = at(500 * ms) }},
		{"wait past the ledger end", "ledger_span_out_of_order: call-1", func(f *fx, r []ref) { f.wait(r[0], "admission", "a1", 2*time.Second, 2*time.Second) }},
		{"ledger end after the client end", "ledger_span_outside_client_call", func(f *fx, r []ref) { f.rec(r[0]).At = at(3200 * ms) }},
		{"arrival before its attempt", "upstream_span_outside_call: up-1", func(f *fx, r []ref) { f.att(r[0], 0).Start = at(1500 * ms) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := base()
			tc.mut(f, r)
			run(t, f.in, "no_lost_calls", Fail, tc.contains)
		})
	}
	f, r := base()
	f.in.Accounts[0].Adapter = "anthropic"
	for _, x := range []ref{r[0], r[2]} {
		f.att(x, 0).Adapter, f.up(x).Protocol = "anthropic", "messages"
	}
	run(t, f.in, "no_lost_calls", Pass, "")
	f, r = base()
	c := f.cl(r[0])
	c.Account, c.HeaderNS, c.FirstByteNS, c.KeepaliveNS = "", c.StartNS+int64(50*ms), c.StartNS+int64(50*ms), []int64{c.StartNS + int64(50*ms)}
	run(t, f.in, "no_lost_calls", Pass, "")
}

func TestProjectEvidenceCountsDistinctCallsInsideTheirSlots(t *testing.T) {
	f := newFx(AccountLimit{ID: "q1"}, AccountLimit{ID: "q2"}, AccountLimit{ID: "q3"}, AccountLimit{ID: "q4"})
	f.in.Projects = []ProjectLimit{{Name: "cohort", MaxConcurrency: 3}}
	for i, a := range []string{"q1", "q2", "q3"} {
		f.call(spec{job: "cohort", project: "cohort", account: a, agent: i, from: time.Second, to: 3 * time.Second})
	}
	late := f.call(spec{job: "cohort", project: "cohort", account: "q4", agent: 3, from: 2500 * ms, to: 5 * time.Second})
	f.wait(late, "project", "", 2500*ms, 500*ms)
	f.att(late, 0).Start = at(2960 * ms)
	f.up(late).ArriveNS = int64(2970 * ms)
	r := only(t, f.in, (*world).projectConcurrency, Fail, "4 distinct calls were in flight upstream at 2.970s, above the cap of 3")
	if v := r.Values["cohort"].(map[string]any); v["ledger_upper_bound"] != 3 || v["definite_excess"] != 0 {
		t.Fatalf("the ledger alone shows no excess, values %v", v)
	}
	f = newFx()
	f.in.Projects = []ProjectLimit{{Name: "p", MaxConcurrency: 1}}
	one := f.call(spec{job: "j", project: "p", account: "a1", from: time.Second, to: 3 * time.Second})
	f.lc(one).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a1", Adapter: "openai-compat", Admission: "immediate", Sent: true, Start: at(time.Second)}}, f.lc(one).Attempts...)
	f.row("a1", 0, 1000300*time.Microsecond, 1500*ms).Marker = f.cl(one).Marker
	only(t, f.in, (*world).projectConcurrency, Pass, "")
	f = newFx()
	f.in.Projects = []ProjectLimit{{Name: "p", MaxConcurrency: 1}}
	gone := f.call(spec{job: "j", project: "p", account: "a1", from: time.Second, to: 3 * time.Second})
	bare(f, gone)
	f.fail(gone, 503, "no_sources", "exhausted", "final_failure")
	only(t, f.in, (*world).projectConcurrency, Fail, "1 call(s) held a project slot and 0 upstream span(s) were joined")
}

func TestOrderTimeAndTimerLateness(t *testing.T) {
	f, _ := base()
	f.change("a2", "cooldown", "rate_limit", 6*time.Second, time.Second)
	f.change("a2", "recovered", "", 4*time.Second, 0)
	run(t, f.in, "no_lost_calls", Fail, "order and time disagree")
	deadline := func() *fx {
		f, r := base()
		f.cl(r[3]).Deadline = "8"
		f.lc(r[3]).Deadline, f.lc(r[3]).DeadlineSource = 8*time.Second, "header"
		return f
	}
	f = deadline()
	f.in.CutoffNS, f.in.PlannedLoad = int64(10*time.Second+200*ms), 10*time.Second
	only(t, f.in, (*world).deadlineBound, Fail, "measured timer lateness 200.0 ms exceeds the 50ms bound")
	f = deadline()
	f.in.Steps = []Step{{At: time.Second, Kind: "kill", Accounts: []string{"a2"}}}
	f.in.Events = []record.Event{{TNS: int64(1200 * ms), Kind: "kill", Account: "a2"}}
	only(t, f.in, (*world).deadlineBound, Fail, "measured timer lateness 200.0 ms")
	f.in.Events[0].TNS = int64(1010 * ms)
	only(t, f.in, (*world).deadlineBound, Pass, "measured timer lateness 10.0 ms")
}

func TestScriptedStepsAndDeliveryDetails(t *testing.T) {
	cases := []struct {
		name, contains string
		mut            func(f *fx, a, b ref)
	}{
		{"late event", "scripted kill of k1 at 4s left no event", func(f *fx, _, _ ref) { f.in.Events[0].TNS = int64(6 * time.Second) }},
		{"event of another kind", "scripted kill of k1 at 4s left no event", func(f *fx, _, _ ref) { f.in.Events[0].Kind = "fault" }},
		{"event for another account", "scripted kill of k2 at 4s left no event", func(f *fx, _, _ ref) { f.in.Events[1].Account = "k3" }},
		{"kill lists a request that never arrived", "lists up-99, which never arrived", func(f *fx, _, _ ref) {
			f.in.Events[0].Requests = append(f.in.Events[0].Requests, "up-99")
		}},
		{"final cut before content yet content delivered", "a cut before content ended the call, yet the client saw content", func(f *fx, a, _ ref) {
			u := f.up(a)
			u.FirstNS, u.ContentBytes, u.ContentFrames = 0, 0, 0
		}},
		{"answering retry not clean", "the retry that answered has no clean upstream row", func(f *fx, _, b ref) { f.up(b).CutByUs = true }},
		{"witness in the wrong phase", "no request of the job was cut by a kill in this phase", func(f *fx, _, _ ref) { f.in.KillWitnesses[0].Phase = PhaseBefore }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, a, b := killFx()
			tc.mut(f, a, b)
			only(t, f.in, (*world).scriptedFaults, Fail, tc.contains)
		})
	}
}

func TestCohortPolicyAndSessionWitnesses(t *testing.T) {
	f, r := cohortFixture()
	f.in.Jobs[0].Policy = "experiment"
	only(t, f.in, (*world).experimentNoFull, Pass, "")
	f.lc(r[1]).Policy = "standard"
	only(t, f.in, (*world).experimentNoFull, Fail, "ran under policy \"standard\", the fixture configures \"experiment\"")
	f, r = cohortFixture()
	f.in.Jobs[0].Policy, f.in.ExperimentPolicies = "experiment", []string{"demo-exp"}
	f.lc(r[1]).Policy = "demo-exp"
	only(t, f.in, (*world).experimentNoFull, Fail, "ran under policy \"demo-exp\", the fixture configures \"experiment\"")
	f, r = cohortFixture()
	f.lc(r[0]).Policy = "standard"
	only(t, f.in, (*world).experimentNoFull, Fail, "ran under policy \"standard\", the fixture configures \"\"")

	f, refs := witnessScene()
	f.in.Witnesses[2].SameSession = "control"
	only(t, f.in, (*world).accountScope, Fail, "ran in session \"probe-0\", control ran in \"control-0\"")
	f.lc(refs["probe"][0]).Session = "control-0"
	only(t, f.in, (*world).accountScope, Pass, "")
	f, refs = witnessScene()
	f.in.Witnesses[1].OtherSession = "probe"
	f.lc(refs["control"][0]).Session = "probe-0"
	only(t, f.in, (*world).accountScope, Fail, "ran in session \"probe-0\", probe ran in \"probe-0\"")
}

func TestRateRestsAreAccountWideAcrossModels(t *testing.T) {
	f := newFx(AccountLimit{ID: "a1"})
	f.row("a1", 429, 10*time.Second, 10001*ms)
	f.row("a1", 429, 10*time.Second+500*time.Microsecond, 10001*ms).Model = "n"
	f.change("a1", "cooldown", "rate_limit", 10002*ms, time.Minute)
	f.change("a1", "cooldown", "rate_limit", 10003*ms, time.Minute)
	only(t, f.in, (*world).cooldownOncePerBatch, Pass, "1 batch(es)")
	f.in.Ledger[2].AccountChange.Transition, f.in.Ledger[2].AccountChange.Model = "model_cooldown", "m"
	f.in.Ledger[3].AccountChange.Transition, f.in.Ledger[3].AccountChange.Model = "model_cooldown", "n"
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "a1 model_cooldown(rate_limit) at 10.00s with scope \"m\": a 429 from the fixture rests the whole account")

	g, _ := stallFixture()
	g.in.Upstream = append(g.in.Upstream[:1], g.in.Upstream[2:]...)
	g.change("x2", "model_cooldown", "rate_limit", 2*time.Second, 30*time.Minute)
	g.in.Ledger[len(g.in.Ledger)-1].AccountChange.Model = "other"
	only(t, g.in, (*world).stalled, Fail, "listed account x2 neither failed nor rested")
	g.in.Ledger[len(g.in.Ledger)-1].AccountChange.Model = "m"
	only(t, g.in, (*world).stalled, Pass, "")
}
