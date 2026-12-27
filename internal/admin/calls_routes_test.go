package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var callsNow = time.Date(2026, 1, 2, 0, 0, 0, 123456789, time.UTC)

func TestCallsRoutesMatchAndAuthenticateBeforeAnyRead(t *testing.T) {
	r := newCallsRig(t, callsNow)
	for _, tc := range []struct {
		method, path string
		status       int
		code         string
	}{
		{"GET", "/admin/v1/calls/", 404, "not_found"},
		{"GET", "/admin/v1/calls/1/x", 404, "not_found"},
		{"GET", "/admin/v1/calls/1%2F2", 404, "not_found"},
		{"POST", "/admin/v1/calls", 405, "method_not_allowed"},
		{"POST", "/admin/v1/calls/1", 405, "method_not_allowed"},
		{"DELETE", "/admin/v1/calls", 405, "method_not_allowed"},
	} {
		w := request(t, r.h, r.key, tc.method, tc.path, "", nil)
		wantCode(t, w, tc.status, tc.code)
	}
	for _, path := range []string{"/admin/v1/calls", "/admin/v1/calls/1", "/admin/v1/calls?segment=running"} {
		w := request(t, r.h, "", "GET", path, "", nil)
		wantCode(t, w, 401, "unauthorized")
	}
	if l, e := r.calls(); l != 0 || e != 0 {
		t.Fatalf("reads before authentication: ledger %d engine %d", l, e)
	}
}

func TestCallsParametersAreRejectedBeforeAnyRead(t *testing.T) {
	r := newCallsRig(t, callsNow)
	for _, query := range []string{
		"x=1", "limit=1&limit=2", "project=", "project", "project=%zz", "project=%FF",
		"start_time=2026-01-01T00:00:00Z&end_time=2026-01-01T00:00:00Z", "start_time=2026-01-02T00:00:00Z&end_time=2026-01-01T00:00:00Z",
		"start_time=garbage", "end_time=2026-01-01", "period=yesterday", "period=last:0s", "period=last:5w", "period=2026-02-01..2026-01-01", "period=2026-13-01..2026-13-02",
		"offset=-1", "offset=x", "limit=0", "limit=501", "limit=x", "dimension=model", "measure=tokens", "sort_by=usage", "sort_by=nope", "order=up",
		"stream=True", "stream=1", "stream=yes", "cache_hit=TRUE", "failed=1", "queued=maybe",
		"status=0", "status=99", "status=600", "upstream_status=0", "upstream_status=700",
		"call_id=abc", "call_id=" + strings.Repeat("1", 33), "call_id=17@2026-01-01T00:00:00Z",
		"code=a&code_missing=true", "phase=queued", "phase=in_flight", "segment=running&phase=nope",
		"segment=running&period=7d", "segment=running&start_time=2026-01-01T00:00:00Z", "segment=running&end_time=2026-01-01T00:00:00Z",
		"segment=running&sort_by=end", "segment=running&sort_by=status", "segment=running&sort_by=usage&measure=tokens",
		"segment=bad", "outcome=nope", "reason=nope", "stop=nope", "category=nope", "mark=nope", "admission=nope", "skip_reason=nope", "policy_source=nope", "deadline_source=nope", "policy_source=projectx", "deadline_source=projectx",
		"event=x", "event_impact=x", "failed_attempts=true", "sort_by=usage&measure=tokens&order=asc&limit=0",
	} {
		for _, body := range []string{"", ""} {
			w := request(t, r.h, r.key, "GET", "/admin/v1/calls?"+query, body, nil)
			wantCode(t, w, 400, "bad_request")
			if w.Body.String() != `{"error":{"code":"bad_request","message":"Bad Request"}}`+"\n" && w.Body.String() != `{"error":{"code":"bad_request","message":"Bad Request"}}` {
				t.Fatalf("%s: body %q", query, w.Body.String())
			}
		}
	}
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "x", nil), 400, "bad_request")
	for _, path := range []string{"/admin/v1/calls/1?x=1", "/admin/v1/calls/1?period=all", "/admin/v1/calls/1?segment=running", "/admin/v1/calls/1?limit=1", "/admin/v1/calls/abc", "/admin/v1/calls/1@", "/admin/v1/calls/@2026-01-01T00:00:00Z"} {
		wantCode(t, request(t, r.h, r.key, "GET", path, "", nil), 400, "bad_request")
	}
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls/1", "x", nil), 400, "bad_request")
	if l, e := r.calls(); l != 0 || e != 0 {
		t.Fatalf("a rejected request reached a source: ledger %d engine %d", l, e)
	}
}

func TestCallsFiltersReachTheLedger(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		query string
		check func(ledgerapi.Request) bool
	}{
		{"call_id=0017", func(q ledgerapi.Request) bool { return q.Filter.CallID == "0017" }},
		{"project=none", func(q ledgerapi.Request) bool { return q.Filter.ProjectNone && q.Filter.Project == "" }},
		{"project=~alpha", func(q ledgerapi.Request) bool { return !q.Filter.ProjectNone && q.Filter.Project == "~alpha" }},
		{"declared_project=none", func(q ledgerapi.Request) bool { return q.Filter.DeclaredProjectNone && q.Filter.DeclaredProject == "" }},
		{"declared_project=x", func(q ledgerapi.Request) bool { return q.Filter.DeclaredProject == "x" }},
		{"key_id=k&session=s&call_kind=chat&protocol=p&ingress=i&policy=pol&account=a&adapter=ad&code=c", func(q ledgerapi.Request) bool {
			f := q.Filter
			return f.KeyID == "k" && f.Session == "s" && f.CallKind == "chat" && f.Protocol == "p" && f.Ingress == "i" && f.Policy == "pol" && f.Account == "a" && f.Adapter == "ad" && f.Code == "c"
		}},
		{"model=M&candidate_model=C", func(q ledgerapi.Request) bool { return q.Filter.Model == "M" && q.Filter.CandidateModel == "C" }},
		{"policy_source=header&deadline_source=kind&outcome=exhausted&reason=no_sources&stop=deadline", func(q ledgerapi.Request) bool {
			f := q.Filter
			return f.PolicySource == "header" && f.DeadlineSource == "kind" && f.Outcome == "exhausted" && f.Reason == "no_sources" && f.Stop == "deadline"
		}},
		{"policy_source=project&deadline_source=project", func(q ledgerapi.Request) bool {
			return q.Filter.PolicySource == "project" && q.Filter.DeadlineSource == "project"
		}},
		{"category=transient&mark=refused&admission=rpm&skip_reason=breaker_gate", func(q ledgerapi.Request) bool {
			f := q.Filter
			return f.Category == "transient" && f.Mark == "refused" && f.Admission == "rpm" && f.SkipReason == "breaker_gate"
		}},
		{"segment=undetermined", func(q ledgerapi.Request) bool { return q.Filter.Segment == "undetermined" }},
		{"status=503&upstream_status=429", func(q ledgerapi.Request) bool { return q.Filter.Status == 503 && q.Filter.UpstreamStatus == 429 }},
		{"stream=true&cache_hit=false&direct_key=true&queued=false&waited=true&failed=true&switched=false&code_missing=true", func(q ledgerapi.Request) bool {
			f := q.Filter
			return *f.Stream == yes && *f.CacheHit == no && *f.DirectKey == yes && *f.Queued == no && *f.Waited == yes && *f.FailedAttempts == yes && *f.Switched == no && *f.CodeMissing == yes
		}},
		{"sort_by=usage&measure=tokens&order=asc&offset=3&limit=7", func(q ledgerapi.Request) bool {
			return q.Sort == "usage" && q.Measure == "tokens" && !q.Desc && q.Offset == 3 && q.Limit == 7
		}},
		{"", func(q ledgerapi.Request) bool {
			return q.Kind == "calls" && q.Sort == "start" && q.Desc && q.Offset == 0 && q.Limit == 100 && q.Filter == (ledgerapi.Filter{})
		}},
	} {
		r := newCallsRig(t, callsNow)
		code, body := r.get("/admin/v1/calls?" + tc.query)
		if code != 200 {
			t.Fatalf("%s: %d %v", tc.query, code, body)
		}
		if q := r.lastRequest(); !tc.check(q) {
			t.Fatalf("%s: request %+v", tc.query, q)
		}
		if q := r.qctx[0]; q != (ledgerapi.QueryContext{}) {
			t.Fatalf("%s: query context %+v bypasses the cache", tc.query, q)
		}
	}
}

func TestCallsLedgerErrorsAreClassifiedByIdentity(t *testing.T) {
	wrapped := func(err error) error {
		return fmt.Errorf("outer: %w", errors.Join(io.EOF, fmt.Errorf("inner: %w", err)))
	}
	for _, tc := range []struct {
		name   string
		err    error
		detail bool
		status int
		code   string
	}{
		{"unavailable", wrapped(ErrLedgerUnavailable), false, 503, "ledger_unavailable"},
		{"not ready", wrapped(ledgerapi.ErrNotReady), false, 503, "ledger_not_ready"},
		{"failed", errors.New("decode: SECRET-DETAIL"), false, 503, "ledger_failed"},
		{"query refusal", errors.New("ledger: invalid query"), false, 503, "ledger_failed"},
		{"removed on list", wrapped(ledgerapi.ErrRecordRemoved), false, 503, "ledger_failed"},
		{"removed on detail", wrapped(ledgerapi.ErrRecordRemoved), true, 404, "call_not_found"},
		{"unavailable on detail", wrapped(ErrLedgerUnavailable), true, 503, "ledger_unavailable"},
		{"not ready on detail", wrapped(ledgerapi.ErrNotReady), true, 503, "ledger_not_ready"},
		{"failed on detail", wrapped(errors.New("io")), true, 503, "ledger_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCallsRig(t, callsNow)
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, tc.err
			}
			path := "/admin/v1/calls"
			if tc.detail {
				path += "/17"
			}
			w := request(t, r.h, r.key, "GET", path, "", nil)
			wantCode(t, w, tc.status, tc.code)
			if strings.Contains(w.Body.String(), "SECRET-DETAIL") || strings.Contains(w.Body.String(), "outer") {
				t.Fatalf("error text reached the reply: %s", w.Body.String())
			}
			if tc.code == "ledger_failed" {
				if r.count("ledger_failed") != 1 || !strings.Contains(r.logs.String(), "level=ERROR") {
					t.Fatalf("ledger_failed not counted and logged: %s", r.logs)
				}
			}
		})
	}
}

func TestCallsMissingLedgerServiceIsUnavailableThroughWrapping(t *testing.T) {
	r := newCallsRig(t, callsNow)
	r.h.setCalls(CallsConfig{Location: time.UTC, Ledger: func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		return ledgerapi.Result{}, fmt.Errorf("query ledger: %w", ErrLedgerUnavailable)
	}})
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil), 503, "ledger_unavailable")
	r.withoutLedger()
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil), 503, "ledger_unavailable")
}

func TestCallsCancellationWritesNothingAndCountsNothing(t *testing.T) {
	for _, path := range []string{"/admin/v1/calls", "/admin/v1/calls/17", "/admin/v1/calls?segment=running"} {
		r := newCallsRig(t, callsNow)
		ctx, cancel := context.WithCancel(t.Context())
		r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
			cancel()
			return ledgerapi.Result{}, fmt.Errorf("query: %w", context.Canceled)
		}
		r.be.detailsErr = fmt.Errorf("read: %w", context.Canceled)
		req := httptest.NewRequestWithContext(ctx, "GET", path, nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		req.Header.Set("Authorization", "Bearer "+r.key)
		w := httptest.NewRecorder()
		cancel()
		r.h.ServeHTTP(w, req)
		if strings.Contains(w.Body.String(), "ledger_failed") || strings.Contains(w.Body.String(), "internal_error") || strings.Contains(w.Body.String(), `"rows"`) {
			t.Fatalf("%s: wrote %q", path, w.Body.String())
		}
		for _, event := range []string{"ledger_failed", "ledger_unavailable", "ledger_not_ready", "internal_error"} {
			if r.count(event) != 0 {
				t.Fatalf("%s: counted %s", path, event)
			}
		}
	}
}

func TestCallsQuietCodesAreCountedAndSummarisedEveryTenMinutes(t *testing.T) {
	r := newCallsRig(t, callsNow)
	r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		return ledgerapi.Result{}, ledgerapi.ErrNotReady
	}
	for range 3 {
		wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil), 503, "ledger_not_ready")
	}
	if got := r.count("ledger_not_ready"); got != 3 {
		t.Fatalf("counted %d", got)
	}
	if n := strings.Count(r.logs.String(), "management requests rejected"); n != 1 {
		t.Fatalf("summaries in the first ten minutes: %d\n%s", n, r.logs)
	}
	if strings.Contains(r.logs.String(), "127.0.0.1") {
		t.Fatalf("peer address logged: %s", r.logs)
	}
	r.now = r.now.Add(10 * time.Minute)
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil), 503, "ledger_not_ready")
	if n := strings.Count(r.logs.String(), "management requests rejected"); n != 2 {
		t.Fatalf("summaries after ten minutes: %d", n)
	}
}

func TestCallsInflightReadFailureIsInternalError(t *testing.T) {
	r := newCallsRig(t, callsNow)
	r.be.detailsErr = errors.New("registry broken")
	w := request(t, r.h, r.key, "GET", "/admin/v1/calls?segment=running", "", nil)
	wantCode(t, w, 500, "internal_error")
	if strings.Contains(w.Body.String(), "registry") {
		t.Fatal("error text reached the reply")
	}
}

func TestCallsListNeverCarriesRecordedTexts(t *testing.T) {
	s := recoveredSummary()
	s.Record.Call.Message = "FAKE-MARKER-message"
	s.Record.Call.Attempts[0].Error = "FAKE-MARKER-error"
	s.Record.Call.Attempts[0].RequestID = "FAKE-MARKER-request"
	s.Record.Call.SentHeaders = map[string]string{"X-Godwit-Account": "FAKE-MARKER-header"}
	s.Record.Call.UpstreamErrorBody = true
	r := newCallsRig(t, callsNow)
	r.ledger = callsLedger([]ledgerapi.Summary{s})
	w := request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "FAKE-MARKER") || strings.Contains(strings.ToLower(w.Body.String()), "x-godwit") {
		t.Fatalf("list leaked recorded text: %d %s", w.Code, w.Body)
	}
	w = request(t, r.h, r.key, "GET", "/admin/v1/calls/17", "", nil)
	for _, marker := range []string{"FAKE-MARKER-message", "FAKE-MARKER-error", "FAKE-MARKER-request", "FAKE-MARKER-header"} {
		if !strings.Contains(w.Body.String(), marker) {
			t.Fatalf("detail lost %s", marker)
		}
	}
	if strings.Contains(r.logs.String(), "FAKE-MARKER") {
		t.Fatal("recorded text reached the log")
	}
}

func TestCallsRunningIsExemptFromTheLedgerAndEventsFollowIt(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*callsRig)
		events bool
		wantNL bool
	}{
		{"ready", func(*callsRig) {}, false, false},
		{"not enabled", func(r *callsRig) { r.withoutLedger() }, false, true},
		{"not ready", func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{Status: ledgerapi.Status{Ready: false}}, nil
			}
		}, false, true},
		{"not ready by error", func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, ledgerapi.ErrNotReady
			}
		}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newCallsRig(t, callsNow)
			r.be.details = runningDetails()
			tc.setup(r)
			code, body := r.get("/admin/v1/calls?segment=running")
			if code != 200 {
				t.Fatalf("running list %d %v", code, body)
			}
			if len(r.asked) != 0 {
				t.Fatalf("plain running list asked the ledger %v", r.asked)
			}
			for _, row := range listAt(t, body["rows"]) {
				events := objectAt(t, row)["events"]
				if tc.events && events == nil || !tc.events && events != nil {
					t.Fatalf("events %v", events)
				}
			}
			code, body = r.get("/admin/v1/calls/21")
			if code != 200 || (body["events"] == nil) != tc.wantNL {
				t.Fatalf("running detail %d events %v", code, body["events"])
			}
			if q := r.asked; len(q) > 0 {
				for _, req := range q {
					if req.Kind != ledgerapi.KindCallEvents {
						t.Fatalf("running read asked the ledger for %q", req.Kind)
					}
				}
			}
		})
	}
	r := newCallsRig(t, callsNow)
	r.withoutLedger()
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil), 503, "ledger_unavailable")
	r = newCallsRig(t, callsNow)
	r.ledger = func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if req.Kind == "status" {
			return ledgerapi.Result{Status: ledgerapi.Status{Ready: false}}, nil
		}
		return ledgerapi.Result{}, ledgerapi.ErrNotReady
	}
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls", "", nil), 503, "ledger_not_ready")
}

func TestCallsPathSyntax(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
		code   string
	}{
		{"17", 200, ""},
		{"0017", 404, "call_not_found"},
		{"17@2026-01-01T22:00:00Z", 404, "call_not_found"},
		{"17@2026-01-01T22:00:00.123Z", 404, "call_not_found"},
		{"17@2026-01-01T22:00:00.123456789Z", 200, ""},
		{"17%402026-01-01T22%3A00%3A00.123456789Z", 200, ""},
		{"17@2026-01-01T22:00:00.1234567890Z", 400, "bad_request"},
		{"17@2026-01-01T22:00:00+00:00", 400, "bad_request"},
		{"17@2026-01-01T22:00:00", 400, "bad_request"},
		{"17@2026-01-01T22:00:00.1z", 400, "bad_request"},
		{"17@2026-01-01%2022:00:00Z", 400, "bad_request"},
		{"17@2026-13-01T22:00:00Z", 400, "bad_request"},
		{"17@a@b", 400, "bad_request"},
		{"1a", 400, "bad_request"},
		{"-1", 400, "bad_request"},
		{strings.Repeat("1", 33), 400, "bad_request"},
		{"%2017", 400, "bad_request"},
	} {
		r := newCallsRig(t, callsNow)
		r.ledger = callsLedger([]ledgerapi.Summary{recoveredSummary()})
		w := request(t, r.h, r.key, "GET", "/admin/v1/calls/"+tc.path, "", nil)
		if tc.code == "" {
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
			}
			continue
		}
		wantCode(t, w, tc.status, tc.code)
	}
}

func TestCallsProcessStartRoundTripsFromTheList(t *testing.T) {
	for _, nanos := range []int{123456789, 100000000} {
		start := time.Date(2026, 1, 1, 22, 0, 0, nanos, time.UTC)
		s := recoveredSummary()
		s.Record.ProcessStart = start
		r := newCallsRig(t, callsNow)
		r.ledger = func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
			switch req.Kind {
			case "call":
				if req.CallID != "17" || !req.ProcessStart.Equal(start) {
					return ledgerapi.Result{}, nil
				}
				rec := s.Record
				return withRowEvents(req, ledgerapi.Result{Record: &rec, Calls: []ledgerapi.Summary{s}}), nil
			}
			return ledgerapi.Result{Calls: []ledgerapi.Summary{s}, Total: 1}, nil
		}
		_, list := r.get("/admin/v1/calls")
		row := objectAt(t, listAt(t, list["rows"])[0])
		text := row["process_start"].(string)
		code, detail := r.get("/admin/v1/calls/17@" + text)
		if code != 200 || detail["process_start"] != text {
			t.Fatalf("%s: %d %v", text, code, detail["process_start"])
		}
		if !strings.HasSuffix(text, fmt.Sprintf("%09dZ", nanos)) {
			t.Fatalf("process_start %s lost precision", text)
		}
		if got := detail["started_at"].(string); len(got) != len("2026-01-01T23:00:00.000Z") {
			t.Fatalf("started_at %s", got)
		}
		if _, isInt := detail["queued_ms"].(float64); !isInt {
			t.Fatalf("queued_ms %v", detail["queued_ms"])
		}
	}
}

func TestCallsDetailLookupOrder(t *testing.T) {
	waiting := runningDetails()
	for _, tc := range []struct {
		name    string
		path    string
		details []ledgerapi.AdminCallDetail
		ledger  func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error)
		noLedgr bool
		status  int
		code    string
		running bool
		events  string
	}{
		{name: "running wins over the ledger", path: "21", details: waiting, ledger: callsLedger([]ledgerapi.Summary{recoveredSummary()}), status: 200, running: true, events: "[]"},
		{name: "bare id also in the ledger", path: "17", details: []ledgerapi.AdminCallDetail{{Call: ledgerapi.AdminCall{ID: "17", ProcessStart: callsProcessStart, Start: callsNow}}}, ledger: callsLedger([]ledgerapi.Summary{recoveredSummary()}), status: 200, running: true, events: "null"},
		{name: "running with the current process start", path: "21@2026-01-01T22:00:00.123456789Z", details: waiting, ledger: callsLedger(nil), status: 200, running: true, events: "[]"},
		{name: "running with another process start", path: "21@2026-01-01T21:00:00Z", details: waiting, ledger: callsLedger(nil), status: 404, code: "call_not_found"},
		{name: "running without a ledger", path: "21", details: waiting, noLedgr: true, status: 200, running: true, events: "null"},
		{name: "ended without a ledger", path: "17", noLedgr: true, status: 503, code: "ledger_unavailable"},
		{name: "ended in the ledger", path: "17", ledger: callsLedger([]ledgerapi.Summary{recoveredSummary()}), status: 200},
		{name: "neither source", path: "99", ledger: callsLedger(nil), status: 404, code: "call_not_found"},
		{name: "same id other process start", path: "17@2026-01-01T21:00:00Z", ledger: callsLedger([]ledgerapi.Summary{recoveredSummary()}), status: 404, code: "call_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCallsRig(t, callsNow)
			r.be.details = tc.details
			if tc.noLedgr {
				r.withoutLedger()
			} else {
				r.ledger = tc.ledger
			}
			w := request(t, r.h, r.key, "GET", "/admin/v1/calls/"+tc.path, "", nil)
			if tc.code != "" {
				wantCode(t, w, tc.status, tc.code)
				return
			}
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if (body["ended_at"] == nil) != tc.running {
				t.Fatalf("ended_at %v for running=%v", body["ended_at"], tc.running)
			}
			if tc.running {
				got, _ := json.Marshal(body["events"])
				if string(got) != tc.events {
					t.Fatalf("events %s", got)
				}
			}
			for _, req := range r.asked {
				if req.Kind == "call" && (!req.WithEvents || r.qctx[0].EventConfig == nil || r.qctx[0].Inflight == nil || !r.qctx[0].Now.Equal(callsNow)) {
					t.Fatal("detail lookup did not derive its events")
				}
				if tc.running && req.Kind == "call" {
					t.Fatal("a call found in flight was also looked up in the ledger")
				}
			}
		})
	}
}

func TestCallsRunningTakesOneSnapshotAtTheAnswerInstant(t *testing.T) {
	for _, query := range []string{"segment=running", "segment=running&account=a1&category=transient", "segment=running&project=alpha"} {
		r := newCallsRig(t, callsNow)
		r.be.details = runningDetails()
		code, body := r.get("/admin/v1/calls?" + query)
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, body)
		}
		if l, e := r.calls(); e != 1 || l > 1 {
			t.Fatalf("%s: engine reads %d, ledger reads %d", query, e, l)
		}
		if !r.readsAt[0].Equal(callsNow) || body["snapshot_at"] != "2026-01-02T00:00:00.123456789Z" {
			t.Fatalf("%s: read at %v snapshot %v", query, r.readsAt[0], body["snapshot_at"])
		}
		window := objectAt(t, body["window"])
		if window["from"] != body["snapshot_at"] || window["to"] != body["snapshot_at"] || window["period"] != nil || window["requested_from"] != nil || window["clipped"] != false {
			t.Fatalf("%s: window %v", query, window)
		}
	}
}
