package ledger

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var _ = map[ledgerapi.Request]struct{}{}

func TestRequestStaysAKeyAndSerialisable(t *testing.T) {
	req := ledgerapi.Request{Kind: "calls", Sort: "usage", Measure: "tokens", Filter: ledgerapi.Filter{Segment: "recovered", CallID: "1", ProjectNone: true}}
	if _, err := json.Marshal(req); err != nil {
		t.Fatal(err)
	}
	if err := validateQuery(ledgerapi.Request{Kind: "calls", Sort: "usage"}); err == nil {
		t.Fatal("usage sort without a measure was accepted")
	}
	if err := validateQuery(ledgerapi.Request{Kind: "calls", Measure: "tokens"}); err == nil {
		t.Fatal("a measure without the usage sort was accepted")
	}
	if err := validateQuery(req); err != nil {
		t.Fatal(err)
	}
}

func attempt(account string, status int, mutate func(*contract.AttemptRecord)) contract.AttemptRecord {
	a := contract.AttemptRecord{Account: account, Model: "m", Adapter: "ad", Status: status, End: contract.AttemptFailure, Category: contract.Transient, Next: contract.NextCandidate}
	if status == 0 {
		a.End, a.Category, a.Next = contract.AttemptSuccess, "", contract.NextAnswered
	}
	if mutate != nil {
		mutate(&a)
	}
	return a
}

func TestAttemptConditionsMustHoldOnTheSameAttempt(t *testing.T) {
	s := ledgerapi.Summary{Exact: true, Record: contract.Record{Outcome: contract.OutcomeSuccess, Call: &contract.CallRecord{
		Attempts: []contract.AttemptRecord{
			attempt("a", 429, func(a *contract.AttemptRecord) { a.Admission = contract.AdmissionImmediate }),
			attempt("b", 503, func(a *contract.AttemptRecord) {
				a.Admission = contract.AdmissionRPM
				a.Marks = []contract.FailureMark{contract.MarkPushback}
			}),
		},
		Skips: []contract.SkipRecord{{Account: "c", Reason: contract.SkipCooling}},
	}}}
	for _, tc := range []struct {
		name string
		f    ledgerapi.Filter
		want bool
	}{
		{"account and status of the same attempt", ledgerapi.Filter{Account: "a", UpstreamStatus: 429}, true},
		{"account of one attempt, status of the other", ledgerapi.Filter{Account: "a", UpstreamStatus: 503}, false},
		{"mark of one attempt, account of the other", ledgerapi.Filter{Account: "a", Mark: "pushback"}, false},
		{"mark and admission of the same attempt", ledgerapi.Filter{Mark: "pushback", Admission: "rpm", Account: "b"}, true},
		{"admission of one attempt, category of both", ledgerapi.Filter{Admission: "immediate", UpstreamStatus: 503}, false},
		{"adapter and candidate model", ledgerapi.Filter{Adapter: "ad", CandidateModel: "M", Category: "transient"}, true},
		{"skip reason is independent of the attempt conditions", ledgerapi.Filter{SkipReason: "cooling", Account: "a", UpstreamStatus: 429}, true},
		{"skip reason absent", ledgerapi.Filter{SkipReason: "rpm"}, false},
	} {
		if got := matches(viewOf(t, s), tc.f); got != tc.want {
			t.Errorf("%s: %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestSummarizeKeepsOneFailureCriterion(t *testing.T) {
	record := func(outcome contract.OutcomeKind, attempts ...contract.AttemptRecord) contract.Record {
		return contract.Record{Kind: contract.RecordCallEnd, Outcome: outcome, Call: &contract.CallRecord{Attempts: attempts}}
	}
	internal := attempt("a", 0, func(a *contract.AttemptRecord) { a.End = contract.AttemptInternal })
	unsupported := attempt("a", 0, func(a *contract.AttemptRecord) { a.End = contract.AttemptUnsupported })
	stopped := attempt("a", 0, func(a *contract.AttemptRecord) { a.End, a.Category = contract.AttemptStopped, contract.Transient })
	got := summarize(record(contract.OutcomeSuccess, internal, unsupported, attempt("a", 0, nil)), ledgerapi.Summary{})
	if got.FailedAttempts != 0 || got.BlockedFailures != 0 {
		t.Fatalf("attempts without a category counted as failures: %+v", got)
	}
	got = summarize(record(contract.OutcomeSuccess, stopped, attempt("a", 0, nil)), ledgerapi.Summary{})
	if got.FailedAttempts != 1 || got.BlockedFailures != 1 {
		t.Fatalf("a stopped attempt with a category must count: %+v", got)
	}
	got = summarize(record(contract.OutcomeExhausted, attempt("a", 503, nil)), ledgerapi.Summary{})
	if got.FailedAttempts != 1 || got.BlockedFailures != 0 {
		t.Fatalf("an unrecovered failure is not blocked: %+v", got)
	}
	for _, tc := range []struct {
		name     string
		accounts []string
		want     int
	}{
		{"one change", []string{"a", "b"}, 1},
		{"back and forth", []string{"a", "a", "b", "a"}, 2},
		{"a hole between different accounts counts once", []string{"a", "", "b"}, 1},
		{"a hole between equal accounts counts nothing", []string{"a", "", "a"}, 0},
		{"no accounts", []string{"", ""}, 0},
	} {
		attempts := make([]contract.AttemptRecord, len(tc.accounts))
		for i, account := range tc.accounts {
			attempts[i] = attempt(account, 429, nil)
		}
		if got := summarize(record(contract.OutcomeExhausted, attempts...), ledgerapi.Summary{}); got.Switches != tc.want || got.Switched != (tc.want > 0) {
			t.Errorf("%s: switches %d switched %v want %d", tc.name, got.Switches, got.Switched, tc.want)
		}
	}
	exact := record(contract.OutcomeSuccess, attempt("a", 429, nil), attempt("b", 0, nil))
	exact.Call.Stats = &contract.CallStats{Version: 1, FailedAttempts: 5, BlockedFailures: 5, Switches: 4}
	if got := summarize(exact, ledgerapi.Summary{}); got.FailedAttempts != 5 || got.Switches != 4 || !got.Exact {
		t.Fatalf("new records must take their counters: %+v", got)
	}
}

func callsIndex(t *testing.T) (*store, time.Time) {
	t.Helper()
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	for i := 0; i < 12; i++ {
		r := recordAt(strconv.Itoa(100+i), now.Add(time.Duration(i)*time.Second))
		r.ProcessStart = now.Add(-time.Hour)
		r.Usage = contract.Usage{"tokens": {Value: float64(i%4) * 10, Source: contract.SourceMeasured}}
		switch i % 3 {
		case 0:
			r.Call.Project = ""
			r.Call.Code = ""
		case 1:
			r.Call.Project = "none"
			r.Call.Code = "c"
			r.Call.Stats = &contract.CallStats{Version: 1, QueuedNS: 999999, WaitedNS: 2000000}
		default:
			r.Call.Project = "~x"
			r.Call.Stats = &contract.CallStats{Version: 1, FailedAttempts: 1, BlockedFailures: 1, QueuedNS: 3000000}
			r.Call.Attempts = append([]contract.AttemptRecord{attempt("a", 429, nil)}, r.Call.Attempts...)
		}
		s.ObserveRecord(context.Background(), r)
	}
	flushWithin(t, s)
	return s, now
}

func TestCallsFiltersAndSortAgainstTheIndex(t *testing.T) {
	s, _ := callsIndex(t)
	yes, no := true, false
	for _, tc := range []struct {
		name string
		f    ledgerapi.Filter
		want int
	}{
		{"project none matches empty and the literal", ledgerapi.Filter{ProjectNone: true}, 8},
		{"tilde is plain text", ledgerapi.Filter{Project: "~x"}, 4},
		{"no project filter", ledgerapi.Filter{}, 12},
		{"code missing", ledgerapi.Filter{CodeMissing: &yes}, 8},
		{"code present", ledgerapi.Filter{CodeMissing: &no}, 4},
		{"queued is judged in whole milliseconds", ledgerapi.Filter{Queued: &yes}, 4},
		{"not queued", ledgerapi.Filter{Queued: &no}, 8},
		{"waited", ledgerapi.Filter{Waited: &yes}, 4},
		{"call id", ledgerapi.Filter{CallID: "103"}, 1},
		{"recovered segment", ledgerapi.Filter{Segment: ledgerapi.SegmentRecovered}, 4},
		{"first try segment", ledgerapi.Filter{Segment: ledgerapi.SegmentFirstTry}, 8},
		{"failed attempts", ledgerapi.Filter{FailedAttempts: &yes}, 4},
		{"declared project none", ledgerapi.Filter{DeclaredProjectNone: true}, 12},
	} {
		if got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: tc.f}).Total; got != tc.want {
			t.Errorf("%s: %d want %d", tc.name, got, tc.want)
		}
	}
}

func TestUsageSortHappensBeforePaging(t *testing.T) {
	s, _ := callsIndex(t)
	var rows []float64
	for offset := 0; offset < 12; offset += 4 {
		page := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "usage", Measure: "tokens", Desc: true, Offset: offset, Limit: 4})
		if page.Total != 12 || len(page.Calls) != 4 {
			t.Fatalf("page at %d: %d rows total %d", offset, len(page.Calls), page.Total)
		}
		for _, c := range page.Calls {
			rows = append(rows, c.Record.Usage["tokens"].Value)
		}
	}
	for i := 1; i < len(rows); i++ {
		if rows[i] > rows[i-1] {
			t.Fatalf("descending usage violated across pages: %v", rows)
		}
	}
	asc := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "usage", Measure: "tokens", Limit: 12})
	for i := 1; i < len(asc.Calls); i++ {
		if asc.Calls[i].Record.Usage["tokens"].Value < asc.Calls[i-1].Record.Usage["tokens"].Value {
			t.Fatal("ascending order broken")
		}
	}
	missing := ledgerapi.Summary{Record: contract.Record{Usage: contract.Usage{"other": {Value: 5}}, Call: &contract.CallRecord{}}}
	empty := ledgerapi.Summary{Record: contract.Record{Call: &contract.CallRecord{}}}
	if viewOf(t, missing).usageValue("tokens") != 0 || viewOf(t, empty).usageValue("tokens") != 0 {
		t.Fatal("a call without the measure must compare as zero")
	}
}

func TestCallLookupReturnsTheIndexedSummary(t *testing.T) {
	s, _ := callsIndex(t)
	got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "102"})
	if got.Record == nil || len(got.Calls) != 1 || got.Calls[0].Record.CallID != "102" || got.Calls[0].Attempts != 2 {
		t.Fatalf("%+v", got)
	}
	if query(t, s, ledgerapi.Request{Kind: "call", CallID: "9999"}).Record != nil {
		t.Fatal("unknown call returned a record")
	}
}

func TestCallLookupHonoursAnExplicitZeroProcessStart(t *testing.T) {
	s, now := callsIndex(t)
	if query(t, s, ledgerapi.Request{Kind: "call", CallID: "102", ProcessGiven: true}).Record != nil {
		t.Fatal("an explicit zero qualifier matched a real process")
	}
	start := now.Add(-time.Hour)
	if query(t, s, ledgerapi.Request{Kind: "call", CallID: "102", ProcessStart: start, ProcessGiven: true}).Record == nil {
		t.Fatal("the matching qualifier found nothing")
	}
	if query(t, s, ledgerapi.Request{Kind: "call", CallID: "102", ProcessStart: start.Add(time.Second)}).Record != nil {
		t.Fatal("a non-matching qualifier matched")
	}
}

type zeroEndBackend struct{ admin.Backend }

func (zeroEndBackend) AdminMeasures() []ledgerapi.AdminCallKindMeasures { return nil }

func TestCallsEndingAtTheZeroInstantAreExcludedByAGivenZeroEnd(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	ready(t, s)
	s.stopMaintenance()
	s.ObserveRecord(t.Context(), recordAt("51", time.Time{}))
	if _, err := s.barrier(t.Context(), false, true); err != nil {
		t.Fatal(err)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 1 {
		t.Fatalf("the zero-instant call was not recorded: %+v", got.Status)
	}
	log := slog.New(slog.DiscardHandler)
	h := admin.New("review-dummy", false, zeroEndBackend{}, nil, nil, hook.NewGuard(log), log, admin.CallsConfig{Location: time.UTC, Ledger: s.Query})
	t.Cleanup(h.Close)
	total := func(query string) float64 {
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/calls?"+query, nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		req.Header.Set("Authorization", "Bearer review-dummy")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var body struct{ Total float64 }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %v", query, w.Code, err)
		}
		return body.Total
	}
	for _, query := range []string{
		"start_time=0000-12-31T00:00:00Z&end_time=0001-01-01T00:00:00Z",
		"start_time=0000-12-31T00:00:00Z&end_time=0001-01-01T01:00:00%2B01:00",
		"start_time=0000-12-31T00:00:00Z&end_time=0000-12-31T23:59:59.999999999Z",
		"period=0000-12-31..0000-12-31",
	} {
		if got := total(query); got != 0 {
			t.Fatalf("%s counted %v calls", query, got)
		}
	}
	if got := total("start_time=0000-12-31T00:00:00Z&end_time=0001-01-01T00:00:00.000000001Z"); got != 1 {
		t.Fatalf("one nanosecond after the instant counted %v calls", got)
	}
}
