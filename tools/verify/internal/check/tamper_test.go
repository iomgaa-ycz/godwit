package check

import (
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func killFx() (*fx, ref, ref) {
	f := newFx(AccountLimit{ID: "k1"}, AccountLimit{ID: "k2"}, AccountLimit{ID: "k3"})
	f.in.Steps = []Step{{At: 4 * time.Second, Kind: "kill", Accounts: []string{"k1", "k2"}}}
	f.in.Inventory = []string{"kill"}
	f.in.KillWitnesses = []KillWitness{{Job: "kill-after", Phase: PhaseAfter}, {Job: "kill-before", Phase: PhaseBefore, Want: []string{"k3"}}}
	after := f.call(spec{job: "kill-after", account: "k1", from: time.Second, to: 4*time.Second + 2*ms})
	u := f.up(after)
	u.CutByUs, u.CutByKill, u.ContentBytes, u.ContentFrames, u.LastNS, u.EndNS = true, true, 30, 10, int64(4*time.Second), int64(4*time.Second)
	f.att(after, 0).Status, f.att(after, 0).End = 502, "failure"
	c := f.cl(after)
	c.Terminal, c.Outcome, c.ErrorCode, c.ErrorShape, c.ContentBytes, c.ContentFrames = "error", "exhausted", "no_sources", true, 30, 10
	f.rec(after).Outcome = "exhausted"
	f.lc(after).Code, f.lc(after).Stop = "no_sources", "final_failure"
	before := f.call(spec{job: "kill-before", account: "k3", from: time.Second, to: 5 * time.Second})
	f.att(before, 0).Seq, f.att(before, 0).Start = 2, at(4005*ms)
	f.up(before).ArriveNS, f.up(before).FirstNS = int64(4006*ms), int64(4050*ms)
	f.lc(before).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "k2", Adapter: "openai-compat", Admission: "immediate", Start: at(1001 * ms), Sent: true, End: "failure"}}, f.lc(before).Attempts...)
	pre := f.row("k2", 0, 1002*ms, 4*time.Second)
	pre.Marker, pre.CutByUs, pre.CutByKill, pre.LastNS = f.cl(before).Marker, true, true, int64(4*time.Second)
	f.in.Events = []record.Event{
		{TNS: int64(4001 * ms), Kind: "kill", Account: "k1", Requests: []string{f.up(after).RequestID}},
		{TNS: int64(4001 * ms), Kind: "kill", Account: "k2", Requests: []string{pre.RequestID}},
	}
	return f, after, before
}

func TestScriptedDropsStayOutOfTheKillRows(t *testing.T) {
	f, _, _ := killFx()
	f.in.Inventory = []string{"kill", "drop"}
	d := f.call(spec{job: "drop", account: "k3", from: 6 * time.Second, to: 7 * time.Second})
	f.up(d).CutByUs, f.up(d).Fault = true, "drop_mid"
	r := only(t, f.in, (*world).scriptedFaults, Pass, "1 kill cut(s) before and 1 after content")
	if inv := r.Values["inventory"].(map[string]int); inv["kill"] != 2 || inv["drop"] != 1 {
		t.Fatalf("inventory %v", inv)
	}
	if cuts := Cuts(f.in); len(cuts) != 2 || cuts[f.cl(d).CallID] != "" {
		t.Fatalf("cuts %v", cuts)
	}
}

func TestKillCutsAreReconciledPerPhase(t *testing.T) {
	f, _, _ := killFx()
	r := run(t, f.in, "scripted_faults", Pass, "1 kill cut(s) before and 1 after content")
	expect(t, find(Run(f.in), "no_lost_calls"), Pass, "")
	if cuts := Cuts(f.in); cuts["call-1"] != PhaseAfter || cuts["call-2"] != PhaseBefore || len(cuts) != 2 {
		t.Fatalf("cuts %v", cuts)
	}
	if v := r.Values["witness_"+PhaseBefore+"/kill-before"].(map[string]any); v["ok"] != true {
		t.Fatalf("before-content witness %v", v)
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx, a, b ref)
	}{
		{"shortened prefix after content", "the client got 3 bytes in 1 frames of the 30 in 10", func(f *fx, a, _ ref) { f.cl(a).ContentBytes, f.cl(a).ContentFrames = 3, 1 }},
		{"retry with truncated final content", "the retry delivered 9 bytes in 5 frames of the 10 in 5", func(f *fx, _, b ref) { f.cl(b).ContentBytes = 9 }},
		{"HTTP 503 replaces the started stream", "the client got HTTP 503 instead of the started 200 stream", func(f *fx, a, _ ref) {
			c := f.cl(a)
			c.Status, c.FirstContentNS, c.ContentBytes, c.ContentFrames = 503, 0, 0, 0
		}},
		{"kill events lost", "scripted kill of k1 at 4s left no event", func(f *fx, _, _ ref) { f.in.Events = nil }},
		{"kill lists no request", "listed 0 time(s) by the kill events", func(f *fx, _, _ ref) { f.in.Events[0].Requests = nil }},
		{"kill lists a request it did not cut", "which it did not cut", func(f *fx, _, _ ref) { f.in.Events[0].Requests = []string{"up-2"} }},
		{"cut away from the kill", "away from the kill of k1", func(f *fx, a, _ ref) { f.up(a).LastNS = int64(2500 * ms) }},
		{"retry after content", "the gateway retried after content had reached the client", func(f *fx, _, _ ref) {
			pre := &f.in.Upstream[len(f.in.Upstream)-1]
			pre.FirstNS, pre.ContentBytes, pre.ContentFrames = int64(1500*ms), 3, 1
		}},
		{"stream error without its shape", "want exactly one in-stream no_sources error", func(f *fx, a, _ ref) { f.cl(a).ErrorShape = false }},
		{"ledger outcome after content", "want exhausted/final_failure/no_sources", func(f *fx, a, _ ref) { f.lc(a).Stop = "deadline" }},
		{"unscripted event", "unscripted kill event for k3", func(f *fx, _, _ ref) {
			f.in.Events = append(f.in.Events, record.Event{TNS: int64(4002 * ms), Kind: "kill", Account: "k3"})
		}},
		{"witness answered elsewhere", "answered by [k3], want [k1]", func(f *fx, _, _ ref) { f.in.KillWitnesses[1].Want = []string{"k1"} }},
		{"required fault removed", "the scene requires a 5xx observation", func(f *fx, _, _ ref) { f.in.Inventory = append(f.in.Inventory, "5xx") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, a, b := killFx()
			tc.mut(f, a, b)
			only(t, f.in, (*world).scriptedFaults, Fail, tc.contains)
		})
	}
}

func TestTamperedIdentityFailsTheJoin(t *testing.T) {
	preHeader := func(f *fx, r []ref) *record.Upstream {
		f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a1", Adapter: "openai-compat", Admission: "immediate", Sent: true, Start: at(time.Second)}}, f.lc(r[0]).Attempts...)
		u := f.row("a1", 0, 1000300*time.Microsecond, 1000400*time.Microsecond)
		u.Marker = f.cl(r[0]).Marker
		return u
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"upstream protocol relabelled", "protocol_differs: up-1 on a1 spoke \"responses\"", func(f *fx, r []ref) { f.up(r[0]).Protocol = "responses" }},
		{"attempt adapter changed", "attempt on a1 via \"codex\"", func(f *fx, r []ref) { f.att(r[0], 0).Adapter = "codex" }},
		{"ledger session drift", "session \"j-0\" vs \"unrelated\"", func(f *fx, r []ref) { f.lc(r[0]).Session = "unrelated" }},
		{"cohort under another policy", "policy \"standard\", fixture \"demo\"", func(f *fx, _ []ref) { f.in.Jobs[0].Policy = "demo" }},
		{"arrival without request id", "arrival_without_request_id", func(f *fx, r []ref) { preHeader(f, r).RequestID = "" }},
		{"success stripped of its evidence", "success_without_sent_attempt: call-4", func(f *fx, r []ref) {
			bare(f, r[3])
			f.cl(r[3]).Account = ""
		}},
		{"lost project echo", "project echo \"\" vs \"p\"", func(f *fx, r []ref) { f.cl(r[0]).ProjectEcho = "" }},
		{"marker from another run", "intent_marker_not_bound_to_run", func(f *fx, _ []ref) { f.in.RunID = "0000ffff" }},
		{"tied pre-header arrival", "tie: up-5 fits attempts [0 1]", func(f *fx, r []ref) {
			preHeader(f, r)
			f.att(r[0], 1).RequestID = ""
			f.in.Upstream[r[0].up].Marker = ""
		}},
		{"joined status disagrees", "status_differs: up-2 upstream 503", func(f *fx, r []ref) { f.up(r[1]).Status, f.up(r[1]).Fault = 503, "err5xx" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := base()
			tc.mut(f, r)
			res := run(t, f.in, "no_lost_calls", Fail, tc.contains)
			if strings.HasPrefix(tc.contains, "tie:") && res.Values["ambiguous"] != 2 {
				t.Fatalf("ambiguous = %v, want the tie and the unmarked row", res.Values["ambiguous"])
			}
		})
	}
}

func TestTamperedLimitsAndProofsFail(t *testing.T) {
	t.Run("project peak 4 against a cap of 3", func(t *testing.T) {
		f := newFx(AccountLimit{ID: "q1"}, AccountLimit{ID: "q2"}, AccountLimit{ID: "q3"}, AccountLimit{ID: "q4"})
		f.in.Projects = []ProjectLimit{{Name: "cohort", MaxConcurrency: 3}}
		for i, a := range []string{"q1", "q2", "q3", "q4"} {
			f.call(spec{job: "cohort", project: "cohort", account: a, agent: i, from: time.Second + time.Duration(i)*ms, to: 3 * time.Second})
		}
		only(t, f.in, (*world).projectConcurrency, Fail, "4 distinct calls were in flight upstream at 1.005s, above the cap of 3")
	})
	t.Run("wait 500 ms past the deadline", func(t *testing.T) {
		f, r := base()
		f.cl(r[3]).Deadline = "8"
		f.lc(r[3]).Deadline, f.lc(r[3]).DeadlineSource = 8*time.Second, "header"
		f.wait(r[3], "rpm", "a3", time.Second, 8500*ms)
		only(t, f.in, (*world).deadlineBound, Fail, "rpm wait ends 0.500s after its deadline (timer bound 50ms)")
	})
	t.Run("rate-limit record for another model", func(t *testing.T) {
		f := cooldownFixture()
		for _, k := range []int{2, 3} {
			f.in.Ledger[k].AccountChange.Model = "unrelated"
		}
		only(t, f.in, (*world).cooldownOncePerBatch, Fail, "a1 cooldown(rate_limit) at 10.00s with scope \"unrelated\": a 429 from the fixture rests the whole account")
		f = cooldownFixture()
		for _, k := range []int{2, 3} {
			f.in.Ledger[k].AccountChange.Transition, f.in.Ledger[k].AccountChange.Model = "model_cooldown", "unrelated"
		}
		only(t, f.in, (*world).cooldownOncePerBatch, Fail, "a1 model_cooldown(rate_limit) at 10.00s with scope \"unrelated\": a 429 from the fixture rests the whole account")
	})
	t.Run("refusal not confirmed", func(t *testing.T) {
		f := outboundFixture()
		f.in.Outbound[0].Disposition = "unknown"
		only(t, f.in, (*world).noOutbound, Fail, "(unknown)")
	})
	t.Run("isolation not recorded", func(t *testing.T) {
		f := outboundFixture()
		f.in.Isolation = ""
		only(t, f.in, (*world).noOutbound, Fail, "no verified loopback-only launch record")
	})
	t.Run("listener error recorded", func(t *testing.T) {
		f := outboundFixture()
		f.in.Outbound = append(f.in.Outbound, record.Outbound{TNS: int64(30 * time.Second), Method: "(listener)", Disposition: "listener_error"})
		only(t, f.in, (*world).noOutbound, Fail, "(listener)")
	})
}
