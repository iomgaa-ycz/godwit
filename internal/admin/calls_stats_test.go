package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func statsRig(t *testing.T, scenario string) *callsRig {
	t.Helper()
	r := newCallsRig(t, callsNow)
	r.ledger = statsLedger(scenario)
	return r
}

func TestCallsStatsParametersAreRejectedBeforeAnyRead(t *testing.T) {
	r := statsRig(t, "")
	for _, query := range []string{
		"x=1", "dimension=session", "dimension=wait_account", "dimension=key", "dimension=", "dimension=project&dimension=model",
		"offset=1", "limit=1", "sort_by=end", "order=asc", "measure=tokens", "phase=queued", "segment=running",
		"project=", "project=%zz", "project=%FF", "code=a&code_missing=true", "code_missing=", "code_missing=yes",
		"period=yesterday", "period=last:0s", "period=2026-02-01..2026-01-01", "start_time=garbage",
		"start_time=2026-01-01T00:00:00Z&end_time=2026-01-01T00:00:00Z", "start_time=2026-01-02T00:00:00Z&end_time=2026-01-01T00:00:00Z",
		"stream=True", "queued=maybe", "status=600", "call_id=abc", "segment=bad", "outcome=nope",
	} {
		wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls/stats?"+query, "", nil), 400, "bad_request")
	}
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls/stats", "x", nil), 400, "bad_request")
	if l, e := r.calls(); l != 0 || e != 0 {
		t.Fatalf("a rejected request reached a source: ledger %d engine %d", l, e)
	}
}

func TestCallsStatsRouteWinsOverTheCallIdentifier(t *testing.T) {
	r := statsRig(t, "")
	code, body := r.get("/admin/v1/calls/stats")
	if code != 200 || body["total"] == nil || body["rows"] != nil {
		t.Fatalf("stats path answered as a call: %d %v", code, body)
	}
	if got := r.lastRequest(); got.Kind != "stats" {
		t.Fatalf("ledger kind %q", got.Kind)
	}
	wantCode(t, request(t, r.h, "wrong", "GET", "/admin/v1/calls/stats", "", nil), 401, "unauthorized")
	wantCode(t, request(t, r.h, r.key, "POST", "/admin/v1/calls/stats", "", nil), 405, "method_not_allowed")
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls/stats/x", "", nil), 404, "not_found")
}

func TestCallsStatsFiltersAndDimensionReachTheLedger(t *testing.T) {
	r := statsRig(t, "")
	for _, dimension := range dimensionValues {
		path := "/admin/v1/calls/stats?dimension=" + dimension + "&project=alpha&code_missing=true&segment=recovered&period=all"
		if code, _ := r.get(path); code != 200 {
			t.Fatalf("%s: %d", dimension, code)
		}
		got := r.lastRequest()
		if got.Kind != "stats" || got.Dimension != dimension || !got.UntilGiven || got.Filter.Project != "alpha" || got.Filter.CodeMissing == nil || !*got.Filter.CodeMissing {
			t.Fatalf("%s: request %+v", dimension, got)
		}
		if len(got.Filter.Segment) == 0 {
			t.Fatalf("%s: segment filter lost: %+v", dimension, got.Filter)
		}
	}
	if code, body := r.get("/admin/v1/calls/stats"); code != 200 || body["groups"] != nil {
		t.Fatalf("groups without a dimension: %d %v", code, body)
	} else if _, present := body["groups"]; present {
		t.Fatal("groups key present without a dimension")
	}
	if r.lastRequest().Dimension != "" {
		t.Fatalf("dimension %q", r.lastRequest().Dimension)
	}
}

func TestCallsStatsTotalMatchesTheSegmentsAndGroups(t *testing.T) {
	r := statsRig(t, "")
	_, body := r.get("/admin/v1/calls/stats?dimension=project")
	total := objectAt(t, body["total"])
	sum := 0.0
	for _, n := range objectAt(t, total["segments"]) {
		sum += n.(float64)
	}
	if sum != total["calls"].(float64) {
		t.Fatalf("segments %v do not sum to calls %v", sum, total["calls"])
	}
	groups := listAt(t, body["groups"])
	calls := 0.0
	for _, g := range groups {
		calls += objectAt(t, g)["calls"].(float64)
	}
	if calls != total["calls"].(float64) {
		t.Fatalf("groups hold %v calls, total %v", calls, total["calls"])
	}
	if width := body["bucket_ms"].(float64); width < 60000 {
		t.Fatalf("bucket_ms %v", width)
	}
	if _, ok := total["buckets"]; ok {
		t.Fatal("total carries buckets")
	}
	if len(listAt(t, body["buckets"])) == 0 {
		t.Fatal("overall buckets empty")
	}
}

func TestCallsStatsNullAndLiteralNoneGroupsStayApart(t *testing.T) {
	r := statsRig(t, "codes")
	_, body := r.get("/admin/v1/calls/stats?dimension=code")
	groups := listAt(t, body["groups"])
	if len(groups) != 2 || objectAt(t, groups[0])["key"] != nil || objectAt(t, groups[1])["key"] != "none" {
		t.Fatalf("groups %v", groups)
	}
	for _, g := range groups {
		if objectAt(t, g)["calls"] != float64(1) {
			t.Fatalf("group %v", g)
		}
	}
	r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if req.Kind == "stats" {
			return statsFromSummaries(codePair(), req), nil
		}
		return callsLedger(codePair())(ctx, q, req)
	}
	for _, query := range []string{"code_missing=true", "code=none"} {
		code, stats := r.get("/admin/v1/calls/stats?" + query)
		_, list := r.get("/admin/v1/calls?period=all&offset=100&" + query)
		if code != 200 || objectAt(t, stats["total"])["calls"] != float64(1) || list["total"] != float64(1) {
			t.Fatalf("%s: stats %v, list total %v", query, stats["total"], list["total"])
		}
	}
}

func TestCallsStatsWaitQuantilesAreNullWithoutSamples(t *testing.T) {
	r := statsRig(t, "")
	r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		g := quiet()
		g.Calls, g.WaitedCalls, g.WaitsPartial = 1, 1, true
		g.Waits = map[string]ledgerapi.WaitStats{"round": {Count: 3, Samples: 0, Total: 3 * time.Second, Max: 2 * time.Second}}
		return ledgerapi.Result{Overall: g, BucketWidth: time.Hour}, nil
	}
	_, body := r.get("/admin/v1/calls/stats")
	total := objectAt(t, body["total"])
	wait := objectAt(t, objectAt(t, total["waits"])["round"])
	if wait["median_ms"] != nil || wait["p95_ms"] != nil || wait["count"].(float64) != 3 || wait["total_ms"].(float64) != 3000 || wait["max_ms"].(float64) != 2000 || total["waits_partial"] != true {
		t.Fatalf("wait %v partial %v", wait, total["waits_partial"])
	}
}

func TestCallsStatsLedgerErrorsAreClassifiedByIdentity(t *testing.T) {
	wrapped := func(err error) error {
		return fmt.Errorf("outer: %w", errors.Join(io.EOF, fmt.Errorf("inner: %w", err)))
	}
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"unavailable", wrapped(ErrLedgerUnavailable), "ledger_unavailable"},
		{"not ready", wrapped(ledgerapi.ErrNotReady), "ledger_not_ready"},
		{"failed", errors.New("decode: SECRET-DETAIL"), "ledger_failed"},
		{"removed", wrapped(ledgerapi.ErrRecordRemoved), "ledger_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := statsRig(t, "")
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, tc.err
			}
			w := request(t, r.h, r.key, "GET", "/admin/v1/calls/stats", "", nil)
			wantCode(t, w, 503, tc.code)
			if strings.Contains(w.Body.String(), "SECRET-DETAIL") || strings.Contains(w.Body.String(), "outer") {
				t.Fatalf("error text reached the reply: %s", w.Body.String())
			}
			if r.count(tc.code) != 1 {
				t.Fatalf("%s counted %d times", tc.code, r.count(tc.code))
			}
			if tc.code == "ledger_failed" && !strings.Contains(r.logs.String(), "level=ERROR") {
				t.Fatalf("ledger_failed not logged: %s", r.logs)
			}
		})
	}
	r := statsRig(t, "")
	r.withoutLedger()
	wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls/stats", "", nil), 503, "ledger_unavailable")
}

func TestCallsStatsCancellationWritesNothingAndCountsNothing(t *testing.T) {
	r := statsRig(t, "")
	ctx, cancel := context.WithCancel(t.Context())
	r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		cancel()
		return ledgerapi.Result{}, fmt.Errorf("query: %w", context.Canceled)
	}
	req := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/calls/stats", nil)
	req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
	req.Header.Set("Authorization", "Bearer "+r.key)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if strings.Contains(w.Body.String(), "ledger_failed") || strings.Contains(w.Body.String(), `"total"`) {
		t.Fatalf("wrote %q", w.Body.String())
	}
	for _, event := range []string{"ledger_failed", "ledger_unavailable", "ledger_not_ready", "internal_error"} {
		if r.count(event) != 0 {
			t.Fatalf("counted %s", event)
		}
	}
}

func TestCallsStatsNeverCarriesRecordedTexts(t *testing.T) {
	marked := statsSummaries()
	for i := range marked {
		call := *marked[i].Record.Call
		call.Message, call.SentHeaders, call.UpstreamErrorBody = "FAKE-MARKER-message", map[string]string{"X-Godwit-Account": "FAKE-MARKER-header"}, true
		call.Attempts = slices.Clone(call.Attempts)
		for j := range call.Attempts {
			call.Attempts[j].Error, call.Attempts[j].RequestID = "FAKE-MARKER-error", "FAKE-MARKER-request"
		}
		marked[i].Record.Call = &call
	}
	r := statsRig(t, "")
	r.ledger = func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		return statsFromSummaries(marked, req), nil
	}
	for _, query := range []string{"", "?dimension=project", "?dimension=category", "?dimension=adapter", "?dimension=code"} {
		w := request(t, r.h, r.key, "GET", "/admin/v1/calls/stats"+query, "", nil)
		if w.Code != 200 {
			t.Fatalf("%s: status %d", query, w.Code)
		}
		for _, banned := range []string{"FAKE-MARKER", "X-Godwit", "request_id", "attempt_path"} {
			if strings.Contains(w.Body.String(), banned) {
				t.Fatalf("%s: answer carries %q: %s", query, banned, w.Body)
			}
		}
	}
	if strings.Contains(r.logs.String(), "FAKE-MARKER") {
		t.Fatal("recorded text reached the log")
	}
}

func TestCallsStatsMultiKeyGroupsCarryNoWaitsKey(t *testing.T) {
	r := statsRig(t, "")
	for _, dimension := range []string{"adapter", "category"} {
		_, body := r.get("/admin/v1/calls/stats?dimension=" + dimension)
		if _, ok := objectAt(t, body["total"])["waits"]; !ok {
			t.Fatalf("%s: total lost waits", dimension)
		}
		groups := listAt(t, body["groups"])
		if len(groups) == 0 {
			t.Fatalf("%s: no groups", dimension)
		}
		for _, g := range groups {
			group := objectAt(t, g)
			if _, ok := group["waits"]; ok || group["waits_partial"] != false {
				t.Fatalf("%s: group %v", dimension, group)
			}
		}
	}
	for _, dimension := range []string{"project", "code", "key_id", "model", "policy", "outcome"} {
		_, body := r.get("/admin/v1/calls/stats?dimension=" + dimension)
		for _, g := range listAt(t, body["groups"]) {
			if _, ok := objectAt(t, g)["waits"]; !ok {
				t.Fatalf("%s: group lost waits: %v", dimension, g)
			}
		}
	}
}

func TestCallsStatsAttemptLevelGroupsOwnTheirAttempts(t *testing.T) {
	r := statsRig(t, "")
	_, body := r.get("/admin/v1/calls/stats?dimension=category")
	byKey := map[any]map[string]any{}
	for _, g := range listAt(t, body["groups"]) {
		group := objectAt(t, g)
		byKey[group["key"]] = group
	}
	transient, dead, none := byKey["transient"], byKey["source_dead"], byKey[nil]
	if transient["calls"] != float64(1) || transient["attempts"] != float64(1) || transient["failed_attempts"] != float64(1) || transient["blocked_failures"] != float64(1) {
		t.Fatalf("transient %v", transient)
	}
	if dead["calls"] != float64(1) || dead["attempts"] != float64(2) || dead["failed_attempts"] != float64(2) || dead["blocked_failures"] != float64(0) {
		t.Fatalf("source_dead %v", dead)
	}
	if none["calls"] != float64(4) {
		t.Fatalf("null group %v", none)
	}
}

func TestCallsStatsMissingAndLiteralNoneStayApartForEveryDimension(t *testing.T) {
	r := statsRig(t, "")
	for dimension, literal := range map[string]string{"key_id": "none", "model": "none", "policy": "none", "code": "none"} {
		_, body := r.get("/admin/v1/calls/stats?dimension=" + dimension)
		var sawNull, sawLiteral bool
		for _, g := range listAt(t, body["groups"]) {
			switch objectAt(t, g)["key"] {
			case nil:
				sawNull = true
			case literal:
				sawLiteral = true
			}
		}
		if !sawNull || !sawLiteral {
			t.Fatalf("%s: null group %v, literal group %v: %v", dimension, sawNull, sawLiteral, body["groups"])
		}
	}
	_, body := r.get("/admin/v1/calls/stats?dimension=project")
	keys := map[any]bool{}
	for _, g := range listAt(t, body["groups"]) {
		keys[objectAt(t, g)["key"]] = true
	}
	if keys[nil] || !keys["none"] {
		t.Fatalf("project groups %v", keys)
	}
}

func TestCallsStatsAndListShareTheMatchedCalls(t *testing.T) {
	r := statsRig(t, "")
	r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if req.Kind == "stats" {
			return statsFromSummaries(statsSummaries(), req), nil
		}
		return callsLedger(statsSummaries())(ctx, q, req)
	}
	for _, query := range []string{"", "project=alpha", "code=none", "code_missing=true", "key_id=none", "model=none", "policy=none", "outcome=exhausted", "code=none&project=alpha"} {
		_, list := r.get("/admin/v1/calls?period=all&limit=500&" + query)
		_, stats := r.get("/admin/v1/calls/stats?period=all&" + query)
		if got := objectAt(t, stats["total"])["calls"]; got != list["total"] {
			t.Fatalf("%s: stats calls %v, list total %v", query, got, list["total"])
		}
	}
}

func TestCallsStatsUnitFollowsTheContributingCallKinds(t *testing.T) {
	row := func(kind string) ledgerapi.Summary {
		s := recoveredSummary()
		call := *s.Record.Call
		call.CallKind = kind
		s.Record.Call = &call
		return s
	}
	unitOf := func(t *testing.T, measures []ledgerapi.AdminCallKindMeasures, rows ...ledgerapi.Summary) any {
		t.Helper()
		r := statsRig(t, "")
		r.be.measures = measures
		r.ledger = func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
			return statsFromSummaries(rows, req), nil
		}
		_, body := r.get("/admin/v1/calls/stats")
		usage := objectAt(t, objectAt(t, body["total"])["usage"])
		return objectAt(t, usage["tokens"])["unit"]
	}
	chat := []ledgerapi.AdminCallKindMeasures{{CallKind: "chat", Measures: []contract.Measure{{Name: "tokens", Unit: contract.UnitToken}}}}
	other := ledgerapi.AdminCallKindMeasures{CallKind: "other", Measures: []contract.Measure{{Name: "tokens", Unit: contract.Unit("credit")}}}
	if got := unitOf(t, chat, row("chat")); got != "token" {
		t.Fatalf("declared kind: %v", got)
	}
	if got := unitOf(t, chat, row("removed")); got != nil {
		t.Fatalf("a removed kind must have no unit: %v", got)
	}
	if got := unitOf(t, append(slices.Clone(chat), other), row("chat")); got != "token" {
		t.Fatalf("an unrelated kind with the same measure changed the unit: %v", got)
	}
	if got := unitOf(t, append(slices.Clone(chat), other), row("chat"), row("other")); got != nil {
		t.Fatalf("contributions in different units: %v", got)
	}
	if got := unitOf(t, chat, row("chat"), row("removed")); got != nil {
		t.Fatalf("a removed contribution next to a declared one: %v", got)
	}
}

func TestCallsStatsWindowEdges(t *testing.T) {
	r := statsRig(t, "")
	for _, tc := range []struct {
		query string
		from  string
	}{
		{"period=all", ""},
		{"start_time=2026-01-01T00:00:00.000000001Z&end_time=2026-01-01T00:00:00.000000002Z", "2026-01-01T00:00:00.000000001Z"},
	} {
		code, body := r.get("/admin/v1/calls/stats?" + tc.query)
		if code != 200 {
			t.Fatalf("%s: %d", tc.query, code)
		}
		window := objectAt(t, body["window"])
		if tc.from != "" && window["requested_from"] != tc.from {
			t.Fatalf("%s: requested_from %v", tc.query, window["requested_from"])
		}
	}
}

func TestCallsStatsEmptyAnswerKeepsTheShape(t *testing.T) {
	r := statsRig(t, "empty")
	_, body := r.get("/admin/v1/calls/stats?dimension=project")
	total := objectAt(t, body["total"])
	if total["calls"].(float64) != 0 || total["last_call_at"] != nil || len(listAt(t, body["groups"])) != 0 || len(listAt(t, body["buckets"])) != 0 {
		t.Fatalf("empty answer %v", body)
	}
	if len(objectAt(t, total["segments"])) != 5 {
		t.Fatalf("segments %v", total["segments"])
	}
}
