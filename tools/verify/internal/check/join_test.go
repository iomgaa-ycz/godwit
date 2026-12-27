package check

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func TestJoinRejectsEveryLostOrAmbiguousIdentity(t *testing.T) {
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"missing upstream row", "ledger_request_id_without_upstream_row", func(f *fx, r []ref) {
			f.in.Upstream = append(f.in.Upstream[:r[1].up], f.in.Upstream[r[1].up+1:]...)
		}},
		{"duplicate client call id", "duplicate_client_call_id", func(f *fx, r []ref) { f.cl(r[1]).CallID = f.cl(r[0]).CallID }},
		{"duplicate upstream request id", "duplicate_upstream_request_id", func(f *fx, r []ref) { f.in.Upstream = append(f.in.Upstream, *f.up(r[0])) }},
		{"duplicate request id in the ledger", "duplicate_request_id_in_ledger", func(f *fx, r []ref) { f.att(r[3], 0).RequestID = f.att(r[0], 0).RequestID }},
		{"cross-project swap", "marker_differs", func(f *fx, r []ref) {
			f.up(r[0]).Marker, f.up(r[3]).Marker = f.up(r[3]).Marker, f.up(r[0]).Marker
		}},
		{"account differs", "account_differs", func(f *fx, r []ref) { f.up(r[1]).Account = "a3" }},
		{"unknown key", "unknown_account", func(f *fx, _ []ref) {
			f.in.Upstream = append(f.in.Upstream, record.Upstream{RequestID: "up-x", Fault: "unknown_key", ArriveNS: int64(time.Second)})
		}},
		{"unknown account", "unknown_account", func(f *fx, r []ref) { f.up(r[0]).Account = "zz" }},
		{"unknown path", "unknown_path", func(f *fx, _ []ref) {
			f.in.Upstream = append(f.in.Upstream, record.Upstream{RequestID: "up-y", Account: "a1", Fault: "unknown_path", ArriveNS: int64(time.Second)})
		}},
		{"nonzero omission", "omitted_detail", func(f *fx, r []ref) { f.lc(r[0]).OmittedWaits = 1 }},
		{"intent without completion", "intent_without_completion", func(f *fx, _ []ref) {
			f.in.Intents = append(f.in.Intents, record.Intent{Marker: "@@vfy:0000abcd:j:0:9@@", Job: "j"})
		}},
		{"intent without marker", "intent_without_marker", func(f *fx, _ []ref) { f.in.Intents = append(f.in.Intents, record.Intent{Job: "j"}) }},
		{"duplicate intent", "duplicate_intent", func(f *fx, _ []ref) { f.in.Intents = append(f.in.Intents, f.in.Intents[0]) }},
		{"completion without intent", "completion_without_intent", func(f *fx, _ []ref) { f.in.Intents = f.in.Intents[1:] }},
		{"duplicate completion", "duplicate_completion", func(f *fx, r []ref) { f.cl(r[1]).Marker = f.cl(r[0]).Marker }},
		{"completion differs from intent in job", "completion_differs_from_intent", func(f *fx, _ []ref) { f.in.Intents[0].Job = "k" }},
		{"completion differs from intent in agent", "completion_differs_from_intent", func(f *fx, _ []ref) { f.in.Intents[0].Agent = 7 }},
		{"completion differs from intent in step", "completion_differs_from_intent", func(f *fx, _ []ref) { f.in.Intents[0].Seq = 7 }},
		{"completion differs from intent in project", "completion_differs_from_intent", func(f *fx, _ []ref) { f.in.Intents[0].Project = "q" }},
		{"completion differs from intent in model", "completion_differs_from_intent", func(f *fx, _ []ref) { f.in.Intents[0].Model = "other" }},
		{"completion differs from intent in ingress", "completion_differs_from_intent", func(f *fx, _ []ref) { f.in.Intents[0].Ingress = "messages" }},
		{"completion without call id", "completion_without_call_id", func(f *fx, r []ref) { f.cl(r[0]).CallID = "" }},
		{"client call missing in the ledger", "client_call_missing_in_ledger", func(f *fx, r []ref) { f.cl(r[0]).CallID = "call-x" }},
		{"ledger call without client", "ledger_call_without_client", func(f *fx, _ []ref) {
			f.in.Ledger = append(f.in.Ledger, record.LedgerRecord{Kind: "call_end", At: at(time.Second), CallID: "call-y", Outcome: "success", Call: &record.LedgerCall{Start: t0}})
		}},
		{"ledger call without id", "ledger_call_without_id", func(f *fx, r []ref) { f.rec(r[3]).CallID = "" }},
		{"duplicate ledger call", "duplicate_ledger_call", func(f *fx, r []ref) { f.in.Ledger = append(f.in.Ledger, *f.rec(r[0])) }},
		{"project mismatch", "project \"p\" vs \"q\"", func(f *fx, r []ref) { f.lc(r[0]).Project, f.cl(r[0]).ProjectEcho = "q", "q" }},
		{"model mismatch", "model \"m\" vs \"other\"", func(f *fx, r []ref) { f.lc(r[0]).Model, f.up(r[0]).Model = "other", "other" }},
		{"ingress mismatch", "ingress", func(f *fx, r []ref) { f.lc(r[0]).Ingress = "anthropic-messages" }},
		{"terminal against outcome", "terminal done vs outcome exhausted", func(f *fx, r []ref) { f.rec(r[0]).Outcome = "exhausted" }},
		{"answer header against last attempt", "answer header a2", func(f *fx, r []ref) { f.cl(r[0]).Account = "a2" }},
		{"marked row without call", "upstream_marker_without_call", func(f *fx, _ []ref) {
			f.row("a1", 0, 2*time.Second, 2*time.Second).Marker = "@@vfy:0000abcd:z:0:0@@"
		}},
		{"row without marker", "ambiguous", func(f *fx, _ []ref) { f.row("a1", 0, 2*time.Second, 2*time.Second).GoneEarly = true }},
		{"sent attempt without arrival", "sent_attempt_without_arrival", func(f *fx, r []ref) {
			f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a2", Sent: true, Start: at(time.Second)}}, f.lc(r[0]).Attempts...)
		}},
		{"re-ask without arrival", "reask_without_arrival", func(f *fx, r []ref) { f.att(r[0], 0).Reasks = 1 }},
		{"pre-header row for an attempt never sent", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			f.lc(r[0]).Attempts = append(f.lc(r[0]).Attempts, record.LedgerAttempt{Seq: 2, Account: "a1"})
			pre := f.row("a1", 0, 1500*ms, 1600*ms)
			pre.Marker = f.cl(r[0]).Marker
		}},
		{"re-ask row with content", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			f.att(r[0], 0).Reasks = 1
			reask := f.row("a1", 200, 1500*ms, 1600*ms)
			reask.Marker, reask.ContentBytes = f.cl(r[0]).Marker, 10
		}},
		{"cut row taken for a re-ask", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			f.att(r[0], 0).Reasks = 1
			reask := f.row("a1", 200, 1500*ms, 1600*ms)
			reask.Marker, reask.CutByUs = f.cl(r[0]).Marker, true
		}},
		{"re-ask row without a re-ask", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			reask := f.row("a1", 200, 1500*ms, 1600*ms)
			reask.Marker, reask.Fault = f.cl(r[0]).Marker, "ok"
		}},
		{"unmatched cut paired with an unrelated re-ask", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			f.att(r[0], 0).Reasks = 1
			f.row("a1", 0, 8*time.Second, 8*time.Second).Marker = f.cl(r[2]).Marker
			reask := f.row("a1", 200, 1500*ms, 1600*ms)
			reask.Marker, reask.Fault = f.cl(r[0]).Marker, "ok"
		}},
		{"pre-header row on another account", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a2", Adapter: "openai-compat", Sent: true, Start: at(time.Second)}}, f.lc(r[0]).Attempts...)
			f.row("a1", 0, 1000300*time.Microsecond, 1000400*time.Microsecond).Marker = f.cl(r[0]).Marker
		}},
		{"two pre-header rows for one attempt", "upstream_row_not_reconciled", func(f *fx, r []ref) {
			f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a1", Adapter: "openai-compat", Sent: true, Start: at(time.Second)}}, f.lc(r[0]).Attempts...)
			f.row("a1", 0, 1000300*time.Microsecond, 1000400*time.Microsecond).Marker = f.cl(r[0]).Marker
			f.row("a1", 0, 1000600*time.Microsecond, 1000700*time.Microsecond).Marker = f.cl(r[0]).Marker
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := base()
			tc.mut(f, r)
			run(t, f.in, "no_lost_calls", Fail, tc.contains)
			res := Run(f.in)
			if n := build(f.in).join.unresolved(); n == 0 {
				t.Fatal("no unresolved join recorded")
			}
			for _, x := range res {
				if x.Name != "no_outbound" && x.Name != "no_lost_calls" && x.Status != Info && x.Status != Fail {
					t.Fatalf("%s = %s although the join is unresolved", x.Name, x.Status)
				}
			}
			expect(t, find(res, "project_concurrency"), Fail, "refused:")
		})
	}
}

func TestJoinReconcilesAbortsAndReasksInsideTheirOwnCall(t *testing.T) {
	f, r := base()
	f.lc(r[0]).Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a1", Adapter: "openai-compat", Admission: "immediate", Sent: true, Start: at(time.Second)}}, f.lc(r[0]).Attempts...)
	abort := f.row("a1", 0, 1000300*time.Microsecond, 1000400*time.Microsecond)
	abort.Marker, abort.GoneEarly = f.cl(r[0]).Marker, true
	f.att(r[2], 0).Reasks = 1
	reask := f.row("a1", 200, 7100*ms, 7200*ms)
	reask.Marker, reask.LastNS = f.cl(r[2]).Marker, int64(7200*ms)
	res := run(t, f.in, "no_lost_calls", Pass, "1 pre-header aborts and 1 re-asks")
	if j := res.Values["upstream_joins"].(map[string]int); j[joinByRequestID] != 4 || j[joinPreHeader] != 1 || j[joinReask] != 1 {
		t.Fatalf("joins %v", j)
	}
}

func TestLegacyRunsAreNeverAccepted(t *testing.T) {
	f, _ := base()
	f.in.Legacy, f.in.Intents = true, nil
	run(t, f.in, "no_lost_calls", Fail, "legacy run without intent and draw records")
}

func TestNoLostCallsRejectsBrokenStreamsAndMissingWork(t *testing.T) {
	cases := []struct {
		name, contains string
		mut            func(f *fx, r []ref)
	}{
		{"invalid terminal", "ended bad_terminal", func(f *fx, r []ref) { f.cl(r[3]).Terminal = "bad_terminal" }},
		{"malformed frame", "malformed frames 2", func(f *fx, r []ref) { f.cl(r[3]).Malformed = 2 }},
		{"content lost on a clean stream", "call-4 delivered 9 content bytes in 5 frames, its final upstream answer up-4 sent 10 in 5", func(f *fx, r []ref) { f.cl(r[3]).ContentBytes = 9 }},
		{"agent missing", "job j: 1 of 2 agents made a call", func(f *fx, _ []ref) { f.in.Jobs[0].Agents = 2 }},
		{"calls missing", "job j agent 0 made 3 of 4 calls", func(f *fx, _ []ref) { f.in.Jobs[0].Calls = 4 }},
		{"account change order gap", "account change order 3 found at position 2", func(f *fx, _ []ref) {
			f.change("a2", "cooldown", "rate_limit", 4*time.Second, time.Second)
			f.change("a2", "recovered", "", 6*time.Second, 0)
			f.in.Ledger[len(f.in.Ledger)-1].AccountChange.Order = 3
		}},
		{"process stop missing", "1 process start and 0 stop", func(f *fx, _ []ref) { f.in.Ledger = append(f.in.Ledger[:1], f.in.Ledger[2:]...) }},
		{"process start missing", "0 process start and 1 stop", func(f *fx, _ []ref) { f.in.Ledger = f.in.Ledger[1:] }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := base()
			tc.mut(f, r)
			run(t, f.in, "no_lost_calls", Fail, tc.contains)
		})
	}
}
