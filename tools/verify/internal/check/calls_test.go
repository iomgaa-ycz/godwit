package check

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func failing() (*fx, []ref) {
	f, r := base()
	f.fail(r[3], 503, "no_sources", "exhausted", "final_failure")
	u := f.up(r[3])
	u.Status, u.Fault, u.FirstNS, u.LastNS, u.ContentBytes = 500, "5xx", 0, 0, 0
	f.att(r[3], 0).Status, f.att(r[3], 0).End = 500, "failed"
	return f, r
}

func bare(f *fx, r ref) {
	f.lc(r).Attempts = nil
	f.in.Upstream = append(f.in.Upstream[:r.up], f.in.Upstream[r.up+1:]...)
}

func TestReasonCodesNeedShapeCodeAndLedgerAgreement(t *testing.T) {
	f, _ := failing()
	only(t, f.in, (*world).reasonCodes, Pass, "1 HTTP and 0 in-stream error(s)")
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"no code", "no reason code", func(f *fx, r []ref) { f.cl(r[3]).ErrorCode = "" }},
		{"wrong shape", "error body is not the chat error shape", func(f *fx, r []ref) { f.cl(r[3]).ErrorShape = false }},
		{"ledger disagrees", "answered no_sources but the ledger says stalled", func(f *fx, r []ref) { f.lc(r[3]).Code = "stalled" }},
		{"no ledger call", "no ledger call to match the code against", func(f *fx, r []ref) { f.cl(r[3]).CallID = "call-x" }},
		{"in-stream error missing", "the scene requires an stream error", func(f *fx, _ []ref) { f.in.ErrorShapes = []string{"http", "stream"} }},
		{"HTTP error missing", "the scene requires an http error", func(f *fx, r []ref) { f.in.ErrorShapes = []string{"http"}; f.cl(r[3]).Status = 200 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := failing()
			tc.mut(f, r)
			only(t, f.in, (*world).reasonCodes, Fail, tc.contains)
		})
	}
	f, r := failing()
	f.in.ErrorShapes = []string{"http", "stream"}
	f.fail(r[0], 200, "deadline_exceeded", "deadline_exceeded", "deadline")
	only(t, f.in, (*world).reasonCodes, Pass, "1 HTTP and 1 in-stream error(s)")
}

func TestFailuresAreExplainedOnlyByTheirOwnCause(t *testing.T) {
	f, _ := failing()
	only(t, f.in, (*world).failuresExplained, Pass, "1 failed call(s)")
	cases := []struct {
		name string
		mut  func(f *fx, r []ref)
	}{
		{"healthy final request on an account that failed earlier", func(f *fx, r []ref) {
			u := f.up(r[3])
			u.Status, u.Fault = 200, "ok"
			f.in.Events = []record.Event{{TNS: 0, Kind: "fault", Account: "a3"}}
		}},
		{"fault outside the call", func(f *fx, r []ref) { f.up(r[3]).ArriveNS = f.cl(r[3]).StartNS - int64(100*ms) }},
		{"fault after the call", func(f *fx, r []ref) { f.up(r[3]).ArriveNS = f.cl(r[3]).EndNS + int64(100*ms) }},
		{"deadline stop without its deadline", func(f *fx, r []ref) { f.lc(r[3]).Stop = "deadline" }},
		{"no code and no reason", func(f *fx, r []ref) { f.lc(r[3]).Code, f.lc(r[3]).Reason = "", "" }},
		{"fault only in an earlier request", func(f *fx, r []ref) {
			last := *f.up(r[3])
			last.RequestID, last.Status, last.Fault, last.ArriveNS = "up-late", 200, "ok", int64(1500*ms)
			f.in.Upstream = append(f.in.Upstream, last)
			f.lc(r[3]).Attempts = append(f.lc(r[3]).Attempts, record.LedgerAttempt{Seq: 2, Account: "a3", Admission: "immediate", Start: at(1500 * ms), Sent: true, End: "answered", Status: 200, RequestID: "up-late"})
		}},
		{"answered stop", func(f *fx, r []ref) { f.lc(r[3]).Stop = "answered" }},
		{"stalled stop", func(f *fx, r []ref) { f.lc(r[3]).Stop = "stalled" }},
		{"no request", func(f *fx, r []ref) { bare(f, r[3]) }},
		{"allowance for another project", func(f *fx, r []ref) {
			bare(f, r[3])
			f.in.Allow = []Allowance{{Project: "p", Job: "k", Code: "no_sources"}}
		}},
		{"allowance for another job", func(f *fx, r []ref) {
			bare(f, r[3])
			f.in.Allow = []Allowance{{Project: "q", Job: "other", Code: "no_sources"}}
		}},
		{"allowance for another code", func(f *fx, r []ref) {
			bare(f, r[3])
			f.in.Allow = []Allowance{{Project: "q", Job: "k", Code: "stalled"}}
		}},
		{"allowance for a later phase", func(f *fx, r []ref) {
			bare(f, r[3])
			f.in.Allow = []Allowance{{Project: "q", Job: "k", Code: "no_sources", From: 5 * time.Second}}
		}},
		{"allowance for an earlier phase", func(f *fx, r []ref) {
			bare(f, r[3])
			f.in.Allow = []Allowance{{Project: "q", Job: "k", Code: "no_sources", Until: 500 * ms}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := failing()
			tc.mut(f, r)
			only(t, f.in, (*world).failuresExplained, Fail, "status=503 code=no_sources")
		})
	}
	f, r := failing()
	bare(f, r[3])
	f.in.Allow = []Allowance{{Project: "q", Job: "k", Code: "no_sources", From: 500 * ms, Until: 5 * time.Second}}
	only(t, f.in, (*world).failuresExplained, Pass, "")
}

func deadlineCall(stop, code, message string, took, retry time.Duration) (*fx, ref) {
	f, r := failing()
	bare(f, r[3])
	c := f.cl(r[3])
	c.EndNS = c.StartNS + int64(took)
	f.fail(r[3], 503, code, "exhausted", stop)
	lc := f.lc(r[3])
	lc.Deadline, lc.DeadlineSource, lc.Message, lc.RetryAfter = 8*time.Second, "header", message, retry
	c.Deadline = "8"
	return f, r[3]
}

func TestDeadlineAttributionNeedsTheDeadlineBranch(t *testing.T) {
	explained := func(t *testing.T, f *fx, want string) {
		t.Helper()
		only(t, f.in, (*world).failuresExplained, want, "")
	}
	f, _ := deadlineCall("deadline", "deadline_exceeded", "", 7500*ms, 0)
	explained(t, f, Pass)
	f, _ = deadlineCall("deadline", "deadline_exceeded", "", 3*time.Second, 0)
	explained(t, f, Fail)
	f, _ = deadlineCall("deadline", "no_sources", "", 7500*ms, 0)
	explained(t, f, Fail)
	f, _ = deadlineCall("wait_too_long", "no_sources", deadlineWaitMessage, 2*time.Second, time.Minute)
	explained(t, f, Pass)
	f, _ = deadlineCall("wait_too_long", "no_sources", "", 2*time.Second, time.Minute)
	explained(t, f, Fail)
	f, _ = deadlineCall("wait_too_long", "no_sources", deadlineWaitMessage, 2*time.Second, time.Second)
	explained(t, f, Fail)
}

func TestHealthySuccessNeedsIsolationInEveryDegradedInterval(t *testing.T) {
	degraded := func() (*fx, []ref) {
		f, r := base()
		f.in.Degraded = []Degraded{{Accounts: []string{"a1"}, From: 0, Until: 10 * time.Second, Transition: "cooldown", Reason: "rate_limit"}}
		f.change("a1", "cooldown", "rate_limit", 500*ms, 400*ms)
		return f, r
	}
	f, _ := degraded()
	r := only(t, f.in, (*world).healthySuccess, Pass, "1 degraded interval(s)")
	if v := r.Values["degraded"].([]map[string]any)[0]; v["eligible"] != 2 || v["succeeded"] != 2 {
		t.Fatalf("values %v", v)
	}
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"transition never seen", "a1: no cooldown(rate_limit)", func(f *fx, _ []ref) { f.in.Ledger = f.in.Ledger[:len(f.in.Ledger)-1] }},
		{"transition for another reason", "a1: no cooldown(rate_limit)", func(f *fx, _ []ref) { f.in.Ledger[len(f.in.Ledger)-1].AccountChange.Reason = "source_dead" }},
		{"transition outside the interval", "a1: no cooldown(rate_limit)", func(f *fx, _ []ref) { f.in.Degraded[0].From = time.Second }},
		{"all healthy calls fail in the interval after one success before it", "0 eligible call(s) on unaffected accounts, 0 succeeded", func(f *fx, r []ref) {
			f.in.Degraded[0].From = 3500 * ms
			f.change("a1", "cooldown", "rate_limit", 3600*ms, 100*ms)
			f.fail(r[1], 503, "no_sources", "exhausted", "final_failure")
			f.up(r[1]).Status, f.up(r[1]).Fault = 500, "5xx"
		}},
		{"healthy calls fail in the interval although their requests were clean", "1 eligible call(s) on unaffected accounts, 0 succeeded", func(f *fx, r []ref) {
			f.in.Degraded[0].From = 3500 * ms
			f.change("a1", "cooldown", "rate_limit", 3600*ms, 100*ms)
			f.fail(r[1], 503, "no_sources", "exhausted", "final_failure")
		}},
		{"failure before an account was assigned", "failed before it was assigned an account", func(f *fx, r []ref) {
			f.fail(r[3], 503, "no_sources", "exhausted", "wait_too_long")
			bare(f, r[3])
		}},
		{"clean final request that failed", "failed although its last request reached a healthy account cleanly", func(f *fx, r []ref) {
			f.fail(r[3], 503, "no_sources", "exhausted", "final_failure")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := degraded()
			tc.mut(f, r)
			only(t, f.in, (*world).healthySuccess, Fail, tc.contains)
		})
	}
}

func TestDeadlineBoundChecksSourceWaitsAndEnd(t *testing.T) {
	withDeadline := func() (*fx, []ref) {
		f, r := base()
		f.cl(r[3]).Deadline = "8"
		f.lc(r[3]).Deadline, f.lc(r[3]).DeadlineSource = 8*time.Second, "header"
		f.wait(r[3], "rpm", "a3", time.Second, 500*ms)
		return f, r
	}
	f, _ := withDeadline()
	f.in.DeadlineStages = []string{"rpm"}
	only(t, f.in, (*world).deadlineBound, Pass, "1 call(s) with an effective ledger deadline")
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"wrong source", "ledger deadline 8s from \"policy\", want 8s from \"header\"", func(f *fx, r []ref) { f.lc(r[3]).DeadlineSource = "policy" }},
		{"wrong value", "want 8s from \"header\"", func(f *fx, r []ref) { f.lc(r[3]).Deadline = 9 * time.Second }},
		{"missing ledger deadline", "want 8s from \"header\"", func(f *fx, r []ref) { f.lc(r[3]).Deadline, f.lc(r[3]).DeadlineSource = 0, "" }},
		{"project deadline not applied", "want 1m30s from \"project\"", func(f *fx, _ []ref) { f.in.Projects[0].Deadline = 90 * time.Second }},
		{"unreadable header", "unreadable deadline header", func(f *fx, r []ref) { f.cl(r[3]).Deadline = "soon" }},
		{"ran past it", "took 9.50s, deadline 8s", func(f *fx, r []ref) { f.cl(r[3]).EndNS = f.cl(r[3]).StartNS + int64(9500*ms) }},
		{"wait past it", "rpm wait ends 1.500s after its deadline", func(f *fx, r []ref) { f.lc(r[3]).Waits[0].Duration = 9500 * ms }},
		{"no end", "the client saw no end", func(f *fx, r []ref) { f.cl(r[3]).EndNS = 0 }},
		{"stage not exercised", "no admission wait among calls with a deadline", func(f *fx, _ []ref) { f.in.DeadlineStages = []string{"rpm", "admission"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := withDeadline()
			tc.mut(f, r)
			only(t, f.in, (*world).deadlineBound, Fail, tc.contains)
		})
	}
	f, r := withDeadline()
	f.in.Projects = append(f.in.Projects, ProjectLimit{Name: "late", Deadline: 90 * time.Second})
	f.cl(r[0]).Project, f.lc(r[0]).Project = "late", "late"
	f.lc(r[0]).Deadline, f.lc(r[0]).DeadlineSource = 90*time.Second, "project"
	r2 := only(t, f.in, (*world).deadlineBound, Pass, "2 call(s)")
	if s := r2.Values["sources"].(map[string]int); s["project"] != 1 || s["header"] != 1 {
		t.Fatalf("sources %v", s)
	}
	f, _ = base()
	only(t, f.in, (*world).deadlineBound, Skip, "no call carries a deadline")
}
