package admin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var pathBase = time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)

func pathAt(ms int) time.Time { return pathBase.Add(time.Duration(ms) * time.Millisecond) }

func attemptRec(seq, round, startMS int, account string, mutate func(*contract.AttemptRecord)) contract.AttemptRecord {
	a := contract.AttemptRecord{Seq: seq, Round: round, Account: account, Model: "model-x", Start: pathAt(startMS), End: contract.AttemptFailure, Status: 503, Category: contract.Transient, Next: contract.NextCandidate}
	if mutate != nil {
		mutate(&a)
	}
	return a
}

func succeeded(a *contract.AttemptRecord) {
	a.End, a.Status, a.Category, a.Next = contract.AttemptSuccess, 0, "", contract.NextAnswered
}

func cooled(until int, reason string) func(*contract.AttemptRecord) {
	return func(a *contract.AttemptRecord) {
		a.Cooled = &contract.Cooldown{Scope: contract.CooldownAccount, Reason: reason, Until: pathAt(until)}
	}
}

func compact(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAttemptPathGoldenExamples(t *testing.T) {
	ended := func(attempts []contract.AttemptRecord, waits ...contract.WaitRecord) string {
		return compact(t, endedPath(&contract.CallRecord{Attempts: attempts, Waits: waits}))
	}
	gold := map[string]string{
		"a": `[{"kind":"attempt","from":"2026-12-13T08:00:00.123Z","to":"2026-12-13T08:00:00.123Z","count":1,"account":"acct-a","model":"model-x","status":null,"category":null,"marks":[],"effect":null,"next":"answered"}]`,
		"b": `[{"kind":"attempt","from":"2026-12-13T08:00:00.100Z","to":"2026-12-13T08:00:01.400Z","count":2,"account":"acct-a","model":"model-x","status":503,"category":"transient","marks":[],"effect":{"cooldown":{"scope":"account","model":null,"reason":"other","until":"2026-12-13T08:00:31.400Z"},"breaker":null},"next":"next_candidate"},{"kind":"attempt","from":"2026-12-13T08:00:01.900Z","to":"2026-12-13T08:00:01.900Z","count":1,"account":"acct-b","model":"model-x","status":null,"category":null,"marks":[],"effect":null,"next":"answered"}]`,
		"c": `[{"kind":"attempt","from":"2026-12-13T08:00:00.100Z","to":"2026-12-13T08:00:00.600Z","count":2,"account":"acct-a","model":"model-x","status":503,"category":"transient","marks":[],"effect":null,"next":"next_candidate"},{"kind":"attempt","from":"2026-12-13T08:00:04.100Z","to":"2026-12-13T08:00:04.600Z","count":2,"account":"acct-a","model":"model-x","status":503,"category":"transient","marks":[],"effect":null,"next":"next_candidate"}]`,
		"d": `[{"kind":"attempt","from":"2026-12-13T08:00:00.100Z","to":"2026-12-13T08:00:00.100Z","count":1,"account":"acct-a","model":"model-x","status":429,"category":"transient","marks":[],"effect":null,"next":"new_round"},{"kind":"wait","stage":"round","account":null,"start":"2026-12-13T08:00:00.700Z","duration_ms":1000},{"kind":"attempt","from":"2026-12-13T08:00:01.700Z","to":"2026-12-13T08:00:01.700Z","count":1,"account":"acct-a","model":"model-x","status":null,"category":null,"marks":[],"effect":null,"next":null}]`,
		"e": `[{"kind":"attempt","from":"2026-12-13T08:00:00.100Z","to":"2026-12-13T08:00:00.700Z","count":2,"account":"acct-a","model":"model-x","status":503,"category":"transient","marks":[],"effect":{"cooldown":{"scope":"account","model":null,"reason":"other","until":"2026-12-13T08:00:30.700Z"},"breaker":"opened"},"next":"next_candidate"},{"kind":"attempt","from":"2026-12-13T08:00:01.300Z","to":"2026-12-13T08:00:01.300Z","count":1,"account":"acct-a","model":"model-x","status":503,"category":"transient","marks":[],"effect":{"cooldown":{"scope":"account","model":null,"reason":"other","until":"2026-12-13T08:00:31.300Z"},"breaker":"probe_returned"},"next":"next_candidate"}]`,
	}
	got := map[string]string{
		"a": ended([]contract.AttemptRecord{attemptRec(1, 0, 123, "acct-a", succeeded)}),
		"b": ended([]contract.AttemptRecord{
			attemptRec(1, 0, 100, "acct-a", cooled(30100, "raw-a")), attemptRec(2, 0, 1400, "acct-a", cooled(31400, "raw-b")),
			attemptRec(3, 0, 1900, "acct-b", succeeded),
		}),
		"c": ended([]contract.AttemptRecord{
			attemptRec(1, 0, 100, "acct-a", nil), attemptRec(2, 0, 600, "acct-a", nil), attemptRec(9, 0, 4100, "acct-a", nil), attemptRec(10, 0, 4600, "acct-a", nil),
		}),
	}
	next := contract.NextRound
	open := ledgerapi.AdminAttempt{Seq: 2, Account: "acct-a", Model: "model-x", Start: pathAt(1700)}
	failed := ledgerapi.AdminAttempt{Seq: 1, Account: "acct-a", Model: "model-x", Start: pathAt(100), End: contract.AttemptFailure, Status: 429, Category: contract.Transient, Next: &next}
	got["d"] = compact(t, runningPath(ledgerapi.AdminCallDetail{Detail: true, Attempts: []ledgerapi.AdminAttempt{failed, open}, Waits: []ledgerapi.AdminWait{{Stage: contract.WaitRound, Start: pathAt(700), Duration: ptr(time.Second)}}}))
	opened := func(until int, change contract.BreakerChange) func(*contract.AttemptRecord) {
		return func(a *contract.AttemptRecord) { cooled(until, "raw")(a); a.Breaker = change }
	}
	got["e"] = ended([]contract.AttemptRecord{
		attemptRec(1, 0, 100, "acct-a", opened(30100, contract.BreakerOpened)), attemptRec(2, 0, 700, "acct-a", opened(30700, contract.BreakerOpened)),
		attemptRec(3, 0, 1300, "acct-a", opened(31300, contract.BreakerProbeReturned)),
	})
	for name, want := range gold {
		if got[name] != want {
			t.Errorf("example (%s)\n got %s\nwant %s", name, got[name], want)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestAttemptPathMergeKeys(t *testing.T) {
	pair := func(first, second func(*contract.AttemptRecord)) int {
		return len(endedPath(&contract.CallRecord{Attempts: []contract.AttemptRecord{attemptRec(1, 0, 100, "a", first), attemptRec(2, 0, 200, "a", second)}}))
	}
	with := func(fns ...func(*contract.AttemptRecord)) func(*contract.AttemptRecord) {
		return func(a *contract.AttemptRecord) {
			for _, fn := range fns {
				fn(a)
			}
		}
	}
	breaker := func(c contract.BreakerChange) func(*contract.AttemptRecord) {
		return func(a *contract.AttemptRecord) { a.Breaker = c }
	}
	for _, tc := range []struct {
		name          string
		first, second func(*contract.AttemptRecord)
		items         int
	}{
		{"identical", nil, nil, 1},
		{"other account", nil, func(a *contract.AttemptRecord) { a.Account = "b" }, 2},
		{"other model", nil, func(a *contract.AttemptRecord) { a.Model = "y" }, 2},
		{"other status", nil, func(a *contract.AttemptRecord) { a.Status = 429 }, 2},
		{"other category", nil, func(a *contract.AttemptRecord) { a.Category = contract.SourceDead }, 2},
		{"other next", nil, func(a *contract.AttemptRecord) { a.Next = contract.NextRound }, 2},
		{"marks order is irrelevant", func(a *contract.AttemptRecord) {
			a.Marks = []contract.FailureMark{contract.MarkPushback, contract.MarkRefused}
		}, func(a *contract.AttemptRecord) {
			a.Marks = []contract.FailureMark{contract.MarkRefused, contract.MarkPushback}
		}, 1},
		{"other marks", nil, func(a *contract.AttemptRecord) { a.Marks = []contract.FailureMark{contract.MarkPushback} }, 2},
		{"only breaker differs", breaker(contract.BreakerOpened), breaker(contract.BreakerProbeReturned), 2},
		{"breaker against none", breaker(contract.BreakerOpened), nil, 2},
		{"cooldown against none", cooled(1000, "quota"), nil, 2},
		{"cooldown until differs", cooled(1000, "quota"), cooled(2000, "quota"), 1},
		{"cooldown scopes differ", cooled(1000, "quota"), with(cooled(1000, "quota"), func(a *contract.AttemptRecord) { a.Cooled.Scope = contract.CooldownModel }), 2},
		{"cooldown reasons differ", cooled(1000, "quota"), cooled(1000, "rate_limit"), 2},
		{"two raw reasons map to the same word", cooled(1000, "alpha"), cooled(1000, "beta"), 1},
		{"cooldown and breaker against cooldown", with(cooled(1000, "quota"), breaker(contract.BreakerOpened)), cooled(1000, "quota"), 2},
	} {
		if got := pair(tc.first, tc.second); got != tc.items {
			t.Errorf("%s: %d items want %d", tc.name, got, tc.items)
		}
	}
	merged := endedPath(&contract.CallRecord{Attempts: []contract.AttemptRecord{attemptRec(1, 0, 100, "a", cooled(1000, "alpha")), attemptRec(2, 0, 200, "a", cooled(2000, "beta"))}})
	if got := compact(t, merged); !strings.Contains(got, `"until":"2026-12-13T08:00:02.000Z"`) || strings.Contains(got, "alpha") || strings.Contains(got, "beta") {
		t.Fatalf("merged group %s", got)
	}
}

func TestAttemptPathSkipsWaitsAndOpenAttempts(t *testing.T) {
	call := &contract.CallRecord{
		Attempts: []contract.AttemptRecord{attemptRec(1, 0, 100, "a", nil), attemptRec(2, 1, 5000, "a", nil)},
		Waits:    []contract.WaitRecord{{Stage: contract.WaitRound, Account: "a", Seq: 1, Start: pathAt(300), Duration: 4 * time.Second}},
		Skips: []contract.SkipRecord{
			{Round: 0, Account: "b", Reason: contract.SkipCooling, Cause: "rate_limit", Until: pathAt(9000)},
			{Round: 0, Account: "c", Reason: contract.SkipCooling, Cause: "rate_limit", Until: pathAt(8000)},
			{Round: 0, Account: "b", Reason: contract.SkipCooling, Cause: "rate_limit", Until: pathAt(7000)},
			{Round: 0, Account: "d", Reason: contract.SkipCooling, Cause: "quota"},
			{Round: 1, Account: "b", Reason: contract.SkipBreakerOpen},
		},
	}
	want := `[{"kind":"skip","round":0,"reason":"cooling","cause":"rate_limit","until":"2026-12-13T08:00:09.000Z","count":3,"accounts":["b","c"]},` +
		`{"kind":"skip","round":0,"reason":"cooling","cause":"quota","until":null,"count":1,"accounts":["d"]},` +
		`{"kind":"attempt","from":"2026-12-13T08:00:00.100Z","to":"2026-12-13T08:00:00.100Z","count":1,"account":"a","model":"model-x","status":503,"category":"transient","marks":[],"effect":null,"next":"next_candidate"},` +
		`{"kind":"wait","stage":"round","account":"a","start":"2026-12-13T08:00:00.300Z","duration_ms":4000},` +
		`{"kind":"skip","round":1,"reason":"breaker_open","cause":null,"until":null,"count":1,"accounts":["b"]},` +
		`{"kind":"attempt","from":"2026-12-13T08:00:05.000Z","to":"2026-12-13T08:00:05.000Z","count":1,"account":"a","model":"model-x","status":503,"category":"transient","marks":[],"effect":null,"next":"next_candidate"}]`
	if got := compact(t, endedPath(call)); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := compact(t, endedPath(&contract.CallRecord{})); got != "[]" {
		t.Fatalf("empty path %s", got)
	}
	open := func(seq, ms int) ledgerapi.AdminAttempt {
		return ledgerapi.AdminAttempt{Seq: seq, Account: "a", Model: "m", Start: pathAt(ms)}
	}
	got := runningPath(ledgerapi.AdminCallDetail{Detail: true, Attempts: []ledgerapi.AdminAttempt{open(1, 100), open(2, 200)}})
	if len(got) != 2 {
		t.Fatalf("open attempts merged: %s", compact(t, got))
	}
	if got := compact(t, runningPath(ledgerapi.AdminCallDetail{Detail: true})); got != "[]" {
		t.Fatalf("running with no retained items %s", got)
	}
	current := runningPath(ledgerapi.AdminCallDetail{Detail: true, Waits: []ledgerapi.AdminWait{{Stage: contract.WaitAdmission, Start: pathAt(10)}}})
	if got := compact(t, current); got != `[{"kind":"wait","stage":"admission","account":null,"start":"2026-12-13T08:00:00.010Z","duration_ms":null}]` {
		t.Fatalf("current wait %s", got)
	}
}
