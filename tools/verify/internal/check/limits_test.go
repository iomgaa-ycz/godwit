package check

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func outboundFixture() *fx {
	f := newFx(AccountLimit{ID: "c1"}, AccountLimit{ID: "c2"})
	f.in.Events = []record.Event{{TNS: int64(10 * time.Second), Kind: "kill", Account: "c1"}, {TNS: int64(10 * time.Second), Kind: "kill", Account: "c2"}}
	for i, a := range []string{"c1", "c2"} {
		u := f.row(a, 401, 20*time.Second+time.Duration(i)*time.Second, 20*time.Second+time.Duration(i)*time.Second+10*ms)
		u.Protocol, u.Fault, u.LastNS = "responses", "dead", u.EndNS
	}
	f.in.Outbound = []record.Outbound{
		{TNS: int64(20*time.Second + 300*ms), Method: "CONNECT", Destination: codexRefreshDest, Disposition: "refused"},
		{TNS: int64(21*time.Second + 300*ms), Method: "CONNECT", Destination: codexRefreshDest, Disposition: "refused"},
	}
	return f
}

func TestNoOutboundAllowsOnlyBoundedRefreshes(t *testing.T) {
	only(t, outboundFixture().in, (*world).noOutbound, Pass, "2 refused codex token refresh(es)")
	cases := []struct {
		name string
		mut  func(f *fx)
	}{
		{"unrelated destination", func(f *fx) { f.in.Outbound[0].Destination = "api.example.com:443" }},
		{"plain request", func(f *fx) { f.in.Outbound[0].Method = "GET" }},
		{"before load", func(f *fx) { f.in.Outbound[0].BeforeLoad = true }},
		{"before its 401", func(f *fx) { f.in.Outbound[0].TNS = int64(20*time.Second - 100*ms) }},
		{"later than five seconds", func(f *fx) { f.in.Outbound[1].TNS = int64(26*time.Second + 100*ms) }},
		{"excess refresh", func(f *fx) { f.in.Outbound = append(f.in.Outbound, f.in.Outbound[1]) }},
		{"401 before the revocation", func(f *fx) { f.in.Events[1].TNS = int64(22 * time.Second) }},
		{"401 never sent", func(f *fx) { f.in.Upstream[1].LastNS = 0 }},
		{"401 of another protocol", func(f *fx) { f.in.Upstream[1].Protocol = "chat" }},
		{"401 not from a revocation", func(f *fx) { f.in.Upstream[1].Fault = "ok" }},
		{"a response other than 401", func(f *fx) { f.in.Upstream[1].Status = 403 }},
		{"401 never sent, early in the run", func(f *fx) {
			shift := int64(19 * time.Second)
			for i := range f.in.Events {
				f.in.Events[i].TNS = 0
			}
			for i := range f.in.Upstream {
				u := &f.in.Upstream[i]
				u.ArriveNS, u.EndNS, u.LastNS = u.ArriveNS-shift, u.EndNS-shift, u.LastNS-shift
			}
			for i := range f.in.Outbound {
				f.in.Outbound[i].TNS -= shift
			}
			f.in.Upstream[1].LastNS = 0
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := outboundFixture()
			tc.mut(f)
			only(t, f.in, (*world).noOutbound, Fail, "(refused)")
		})
	}
	t.Run("a request admitted just after the revocation it arrived before", func(t *testing.T) {
		f := outboundFixture()
		f.in.Events[1].TNS = f.in.Upstream[1].ArriveNS + int64(2*ms)
		only(t, f.in, (*world).noOutbound, Pass, "2 refused codex token refresh(es)")
	})
	t.Run("unrelated destination is named", func(t *testing.T) {
		f := outboundFixture()
		f.in.Outbound[0].Destination = "api.example.com:443"
		only(t, f.in, (*world).noOutbound, Fail, "api.example.com:443")
	})
}

func TestAccountConcurrencyUsesRawSpans(t *testing.T) {
	limited := func() *fx { return newFx(AccountLimit{ID: "a1", MaxConcurrency: 1}) }
	f := limited()
	f.row("a1", 200, 0, 5*time.Second).LastNS = int64(5 * time.Second)
	f.row("a1", 200, 5*time.Second, 6*time.Second).LastNS = int64(6 * time.Second)
	only(t, f.in, (*world).accountConcurrency, Pass, "never above max_concurrency")

	f = limited()
	f.row("a1", 200, 0, 5*time.Second).LastNS = int64(5 * time.Second)
	f.row("a1", 200, 4*time.Second, 6*time.Second).LastNS = int64(6 * time.Second)
	only(t, f.in, (*world).accountConcurrency, Fail, "raw peak 2 > 1")

	f = limited()
	f.row("a1", 0, 0, 5*time.Second).GoneEarly = true
	f.row("a1", 200, 4950*ms, 6*time.Second).LastNS = int64(6 * time.Second)
	r := only(t, f.in, (*world).accountConcurrency, Fail, "attributable only to uncertain abort timing: investigate")
	if v := r.Values["a1"].(map[string]any); v["adjusted_peak_diagnostic"] != 1 || v["raw_peak"] != 2 {
		t.Fatalf("values %v", v)
	}

	only(t, limited().in, (*world).accountConcurrency, Fail, "no upstream request, the limit has no evidence")
	only(t, newFx().in, (*world).accountConcurrency, Skip, "")
}

func rpmFixture(offsets ...time.Duration) *fx {
	f := newFx(AccountLimit{ID: "a1", MaxRPM: 3})
	for _, o := range offsets {
		f.row("a1", 200, o, o+ms)
	}
	return f
}

func TestAccountRPMUpstreamCountsALiteralMinute(t *testing.T) {
	r := only(t, rpmFixture(0, 10*time.Second, 30*time.Second, 59900*ms).in, func(w *world) Result { return w.accountRPM(true) }, Fail, "saw 4 in the 60 s window")
	if v := r.Values["a1"].(map[string]any); v["max_in_59_75s_jitter_diagnostic"] != 3 {
		t.Fatalf("jitter diagnostic %v", v)
	}
	only(t, rpmFixture(0, 10*time.Second, 30*time.Second, time.Minute).in, func(w *world) Result { return w.accountRPM(true) }, Pass, "half-open [t, t+60s)")
	only(t, rpmFixture().in, func(w *world) Result { return w.accountRPM(true) }, Fail, "nothing counted, the limit has no evidence")
}

func admittedFixture(continues ...int) *fx {
	f := newFx(AccountLimit{ID: "a1", MaxRPM: 3})
	for i, offset := range []time.Duration{0, 10 * time.Second, 30 * time.Second, 59900 * ms} {
		a := record.LedgerAttempt{Seq: 1, Account: "a1", Admission: "immediate", Sent: true, Start: at(offset)}
		if i < len(continues) {
			a.Continues = continues[i]
			if a.Continues > 0 {
				a.Admission = "none"
			}
		}
		f.in.Ledger = append(f.in.Ledger, record.LedgerRecord{Kind: "call_end", CallID: "c" + string(rune('0'+i)), At: at(offset + time.Second), Outcome: "success", Call: &record.LedgerCall{Start: at(offset), Attempts: []record.LedgerAttempt{a}}})
	}
	return f
}

func TestAccountRPMAdmittedIsADiagnosticOfOrdinaryAdmissions(t *testing.T) {
	admitted := func(w *world) Result { return w.accountRPM(false) }
	only(t, admittedFixture().in, admitted, Fail, "saw 4 in the 60 s window")
	r := only(t, admittedFixture(0, 0, 0, 1).in, admitted, Pass, "ordinary admissions")
	if v := r.Values["a1"].(map[string]any); v["continuations"] != 1 || v["counted"] != 3 {
		t.Fatalf("values %v", v)
	}
	f := admittedFixture()
	f.in.Ledger[len(f.in.Ledger)-1].Call.Attempts[0].Admission = "none"
	r = only(t, f.in, admitted, Pass, "")
	if v := r.Values["a1"].(map[string]any); v["sent_without_admission"] != 1 {
		t.Fatalf("values %v", v)
	}
	f = admittedFixture()
	f.in.Ledger[len(f.in.Ledger)-1].Call.Attempts[0].Sub = true
	only(t, f.in, admitted, Fail, "saw 4")
}

func projectFixture(secondStart time.Duration) (*fx, ref, ref) {
	f := newFx()
	f.in.Projects = []ProjectLimit{{Name: "p", MaxConcurrency: 1}}
	a := f.call(spec{job: "a", project: "p", account: "a1", from: time.Second, to: 3 * time.Second})
	b := f.call(spec{job: "b", project: "p", account: "a2", from: secondStart, to: secondStart + 2*time.Second})
	return f, a, b
}

func TestProjectConcurrencySeparatesHandoffFromExcess(t *testing.T) {
	f, _, _ := projectFixture(3*time.Second - 500*time.Microsecond)
	r := only(t, f.in, (*world).projectConcurrency, Pass, "reported unverified")
	if v := r.Values["p"].(map[string]any); v["handoff_overlaps_unverified"] != 1 || v["definite_excess"] != 0 {
		t.Fatalf("values %v", v)
	}
	f, _, _ = projectFixture(2500 * ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "2 distinct calls were in flight upstream at 2.502s, above the cap of 1")
	f, _, b := projectFixture(2500 * ms)
	f.up(b).ArriveNS, f.up(b).FirstNS = int64(3100*ms), int64(3150*ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "1 call(s) held a slot beyond the cap of 1")
	f, _, b = projectFixture(3*time.Second - 500*time.Microsecond)
	f.up(b).LastNS, f.up(b).EndNS = int64(5100*ms), int64(5100*ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "outside the call's slot")
	f, a, b := projectFixture(3*time.Second - 500*time.Microsecond)
	f.up(a).LastNS, f.up(a).EndNS = int64(3200*ms), int64(3200*ms)
	f.up(b).ArriveNS = int64(3100 * ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "outside the call's slot")

	f, _, b = projectFixture(2500 * ms)
	f.wait(b, "project", "", 2500*ms, 500*ms)
	f.att(b, 0).Start = at(3001 * ms)
	f.up(b).ArriveNS, f.up(b).FirstNS = int64(3002*ms), int64(3050*ms)
	r = only(t, f.in, (*world).projectConcurrency, Pass, "")
	if v := r.Values["p"].(map[string]any); v["handoff_overlaps_unverified"] != 0 {
		t.Fatalf("a release and a gate pass at the same instant counted as an overlap: %v", v)
	}

	f = newFx()
	f.in.Projects = []ProjectLimit{{Name: "p", MaxConcurrency: 1}}
	only(t, f.in, (*world).projectConcurrency, Fail, "the cap has no evidence")
}

func TestProjectConcurrencyIgnoresCallsThatTimedOutInTheQueue(t *testing.T) {
	f, _, b := projectFixture(2 * time.Second)
	f.fail(b, 504, "deadline_exceeded", "deadline_exceeded", "deadline")
	f.lc(b).Attempts = nil
	f.in.Upstream = f.in.Upstream[:1]
	f.wait(b, "project", "", 2*time.Second, 500*ms)
	only(t, f.in, (*world).projectConcurrency, Pass, "")
	f.lc(b).Stop = "final_failure"
	only(t, f.in, (*world).projectConcurrency, Fail, "held a slot beyond the cap")
	f.lc(b).Stop = "deadline"
	f.wait(b, "admission", "a2", 2500*ms, 500*ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "held a slot beyond the cap")

	f, _, b = projectFixture(2 * time.Second)
	f.fail(b, 504, "deadline_exceeded", "deadline_exceeded", "deadline")
	f.wait(b, "project", "", 2*time.Second, 500*ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "outside the call's slot")

	f, _, b = projectFixture(2 * time.Second)
	f.fail(b, 504, "deadline_exceeded", "deadline_exceeded", "deadline")
	f.att(b, 0).Start = at(3050 * ms)
	f.up(b).ArriveNS, f.up(b).FirstNS = int64(3100*ms), int64(3150*ms)
	only(t, f.in, (*world).projectConcurrency, Fail, "1 call(s) held a slot beyond the cap of 1")
}

func witnessFixture() (*fx, ref, ref, ref) {
	f := newFx(AccountLimit{ID: "p1", MaxConcurrency: 1})
	f.in.Projects = []ProjectLimit{{Name: "capped", MaxConcurrency: 2, Accounts: []string{"p1"}}}
	f.in.ProjectWitnesses = []ProjectWitness{{Project: "capped", Holder: "holder", Pending: "pending", Waiter: "waiter"}}
	h := f.call(spec{job: "holder", project: "capped", account: "p1", from: time.Second, to: 8 * time.Second})
	p := f.call(spec{job: "pending", project: "capped", account: "p1", from: 2 * time.Second, to: 14 * time.Second})
	f.wait(p, "admission", "p1", 2010*ms, 5990*ms)
	f.att(p, 0).Start = at(8 * time.Second)
	f.up(p).ArriveNS = int64(8010 * ms)
	w := f.call(spec{job: "waiter", project: "capped", account: "p1", from: 3 * time.Second, to: 20 * time.Second})
	f.wait(w, "project", "", 3*time.Second, 5*time.Second)
	f.wait(w, "admission", "p1", 8*time.Second, 6100*ms)
	f.att(w, 0).Start = at(14100 * ms)
	f.up(w).ArriveNS = int64(14200 * ms)
	return f, h, p, w
}

func TestProjectWitnessHoldsTheCap(t *testing.T) {
	f, _, _, _ := witnessFixture()
	r := only(t, f.in, (*world).projectConcurrency, Pass, "")
	if v := r.Values["witness_capped"].(map[string]any); v["ok"] != true {
		t.Fatalf("witness %v", v)
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx, h, p, w ref)
	}{
		{"waiter passes before the first release", "before the first slot was released", func(f *fx, _, _, w ref) { f.lc(w).Waits[0].Duration = 4 * time.Second }},
		{"waiter never waited", "passed the project gate without waiting", func(f *fx, _, _, w ref) { f.lc(w).Waits = f.lc(w).Waits[1:] }},
		{"waiter waited no time", "passed the project gate without waiting", func(f *fx, _, _, w ref) { f.lc(w).Waits[0].Duration = 0 }},
		{"holder without request", "holder has no upstream request", func(f *fx, _, _, _ ref) { f.in.Upstream = f.in.Upstream[1:] }},
		{"pending never waited for an account", "never waited for an account", func(f *fx, _, p, _ ref) { f.lc(p).Waits = nil }},
		{"pending waited only at another stage", "never waited for an account", func(f *fx, _, p, _ ref) { f.lc(p).Waits[0].Stage = "round" }},
		{"pending wait outside the holder's request", "did not overlap", func(f *fx, _, p, _ ref) { f.lc(p).Waits[0].Start = at(9 * time.Second) }},
		{"two upstream requests active", "2 upstream requests active", func(f *fx, _, p, _ ref) { f.up(p).ArriveNS = int64(2 * time.Second) }},
		{"waiter queued before both slots were claimed", "before both slots were claimed", func(f *fx, _, p, _ ref) {
			f.lc(p).Waits = append(f.lc(p).Waits, record.LedgerWait{Stage: "project", Start: at(2 * time.Second), Duration: 1500 * ms})
		}},
		{"holder failed", "want success", func(f *fx, h, _, _ ref) { f.fail(h, 503, "no_sources", "exhausted", "final_failure") }},
		{"job ran twice", "job holder has 2 call(s)", func(f *fx, _, _, _ ref) {
			f.call(spec{job: "holder", project: "capped", account: "p1", from: 30 * time.Second, to: 31 * time.Second})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, h, p, w := witnessFixture()
			tc.mut(f, h, p, w)
			only(t, f.in, (*world).projectConcurrency, Fail, tc.contains)
		})
	}
}
