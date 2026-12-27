package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type eventsRig struct {
	*callsRig
	config  ledgerapi.EventConfig
	configs int
}

func newEventsRig(t *testing.T) *eventsRig {
	t.Helper()
	r := &eventsRig{callsRig: newCallsRig(t, stateFixtureNow), config: ledgerapi.DefaultEventConfig()}
	r.h.backend = &eventsBackend{callsBackend: r.be, evidence: eventsEvidence}
	r.h.reads.Events = func() ledgerapi.EventConfig { r.configs++; return r.config }
	r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		return eventsLedger(eventsLedgerFix{events: fixtureEvents(), config: r.config})(ctx, q, req)
	}
	return r
}

func (r *eventsRig) serve(ctx context.Context, path string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
	req.Header.Set("Authorization", "Bearer "+r.key)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func (r *eventsRig) body(path string, status int) map[string]any {
	r.t.Helper()
	w := r.serve(r.t.Context(), path)
	if w.Code != status {
		r.t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *eventsRig) failWith(err error) {
	r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		return ledgerapi.Result{}, err
	}
}

func (r *eventsRig) answer(res ledgerapi.Result) {
	r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		return res, nil
	}
}

func (r *eventsRig) logged() string { return r.logs.String() }

func TestEventListParametersMapToTheRequest(t *testing.T) {
	yes, no := true, false
	window := ledgerapi.Window{From: stateFixtureNow.Add(-7 * 24 * time.Hour), Until: stateFixtureNow}
	base := func(edit func(*ledgerapi.Request)) ledgerapi.Request {
		req := defaultEventRequest()
		req.Window = window
		if edit != nil {
			edit(&req)
		}
		return req
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name, query string
		want        ledgerapi.Request
	}{
		{"defaults", "", base(nil)},
		{"all filters", "?account=a1&model=M&project=alpha&ongoing=true&kind=quota_exhausted%2Crate_limited&sort_by=end&order=asc&offset=3&limit=500", base(func(r *ledgerapi.Request) {
			r.Filter = ledgerapi.Filter{Account: "a1", Model: "M", Project: "alpha"}
			r.Event = &ledgerapi.EventQuery{Kinds: []string{"quota_exhausted", "rate_limited"}, Ongoing: &yes}
			r.Sort, r.Desc, r.Offset, r.Limit = "end", false, 3, 500
		})},
		{"order desc", "?order=desc", base(nil)},
		{"ongoing false", "?ongoing=false", base(func(r *ledgerapi.Request) { r.Event.Ongoing = &no })},
		{"project none", "?project=none", base(func(r *ledgerapi.Request) { r.Filter.ProjectNone = true })},
		{"period all", "?period=all", base(func(r *ledgerapi.Request) { r.Window.From = time.Time{} })},
		{"period 30d", "?period=30d", base(func(r *ledgerapi.Request) { r.Window.From = stateFixtureNow.Add(-30 * 24 * time.Hour) })},
		{"explicit window", "?start_time=2026-01-01T00%3A00%3A00Z&end_time=2026-01-01T12%3A00%3A00Z", base(func(r *ledgerapi.Request) { r.Window = ledgerapi.Window{From: start, Until: end} })},
		{"five kinds with repeats", "?kind=rate_limited%2Crate_limited%2Crate_limited%2Crate_limited%2Crate_limited", base(func(r *ledgerapi.Request) {
			r.Event.Kinds = slices.Repeat([]string{"rate_limited"}, 5)
		})},
		{"all five kinds", "?kind=" + strings.Join(ledgerapi.PoolEventKinds(), "%2C"), base(func(r *ledgerapi.Request) { r.Event.Kinds = ledgerapi.PoolEventKinds() })},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newEventsRig(t)
			r.body("/admin/v1/events"+c.query, 200)
			if got := r.lastRequest(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("request %+v (event %+v), want %+v (event %+v)", got, got.Event, c.want, c.want.Event)
			}
		})
	}
}

func TestEventListRejectsMalformedParametersBeforeTheLedger(t *testing.T) {
	six := strings.Repeat("rate_limited%2C", 5) + "rate_limited"
	bad := []string{
		"?x=1", "?kind=", "?kind=quota", "?kind=rate_limited&kind=quota_exhausted", "?kind=" + six, "?kind=rate_limited%2C", "?kind=%2Crate_limited",
		"?kind=rate_limited%2C%2Cquota_exhausted", "?kind=rate_limited%2C%20quota_exhausted", "?kind=Rate_Limited", "?kind=rate_limited%20",
		"?ongoing=yes", "?ongoing=TRUE", "?ongoing=1", "?limit=0", "?limit=501", "?limit=%2B5", "?offset=-1", "?sort_by=duration", "?order=up",
		"?period=8d", "?period=", "?account=", "?start_time=2026-01-01", "?start_time=2026-01-02T00%3A00%3A00Z&end_time=2026-01-01T00%3A00%3A00Z",
		"?start_time=2026-01-03T00%3A00%3A00Z", "?account=%ff", "?account=%zz", "?limit=1&limit=2",
	}
	for _, query := range bad {
		t.Run(query, func(t *testing.T) {
			r := newEventsRig(t)
			wantCode(t, r.serve(t.Context(), "/admin/v1/events"+query), 400, "bad_request")
			if asked, reads := r.calls(); asked != 0 || reads != 0 {
				t.Fatalf("ledger %d reads %d", asked, reads)
			}
		})
	}
	r := newEventsRig(t)
	w := request(t, r.h, r.key, "GET", "/admin/v1/events", "x", nil)
	wantCode(t, w, 400, "bad_request")
	if w.Body.String() != `{"error":{"code":"bad_request","message":"Bad Request"}}`+"\n" {
		t.Fatalf("%q", w.Body.String())
	}
}

func TestEventKindIsCheckedBeforeTheLedgerIsAvailable(t *testing.T) {
	r := newEventsRig(t)
	r.withoutLedger()
	wantCode(t, r.serve(t.Context(), "/admin/v1/events?kind=nope"), 400, "bad_request")
	wantCode(t, r.serve(t.Context(), "/admin/v1/events?kind=rate_limited"), 503, "ledger_unavailable")
	wantCode(t, r.serve(t.Context(), "/admin/v1/events/ev-rate_limited-1"), 400, "bad_request")
	wantCode(t, r.serve(t.Context(), "/admin/v1/events/"+eventOne), 503, "ledger_unavailable")
}

func TestEventConfigIsOneSnapshotPerRequest(t *testing.T) {
	r := newEventsRig(t)
	var seen []ledgerapi.EventConfig
	r.h.reads.Events = func() ledgerapi.EventConfig {
		r.configs++
		cfg := ledgerapi.DefaultEventConfig()
		cfg.Budget.OutputBytes += r.configs
		return cfg
	}
	for _, path := range []string{"/admin/v1/events", "/admin/v1/events/" + eventOne} {
		r.configs, seen = 0, nil
		r.ledger = func(_ context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
			seen = append(seen, *q.EventConfig)
			if req.Kind == ledgerapi.KindEventImpact {
				return ledgerapi.Result{EventImpact: fixtureImpacts()[eventOne]}, nil
			}
			return ledgerapi.Result{PoolEvents: []ledgerapi.PoolEvent{}}, nil
		}
		answer := r.body(path, 200)
		budget := objectAt(t, objectAt(t, answer["events_config"])["budget"])
		if r.configs != 1 || len(seen) != 1 || budget["output_bytes"] != float64(ledgerapi.DefaultEventConfig().Budget.OutputBytes+1) || seen[0].Budget.OutputBytes != ledgerapi.DefaultEventConfig().Budget.OutputBytes+1 {
			t.Fatalf("%s: %d snapshots, derived on %+v, echoed %v", path, r.configs, seen, budget)
		}
	}
}

func TestEventsConfigEqualsTheConfigRouteBytes(t *testing.T) {
	h, key := gatewayFixture(t, "gateway_config")
	cfg := ledgerapi.EventConfig{
		SlowFirstToken: ledgerapi.SlowFirstTokenConfig{Threshold: 90 * time.Second}, MergeGap: 0,
		Budget: ledgerapi.EventBudget{Records: 11, Fragments: 12, Associations: 13, Summaries: 14, Inflight: 15, DetailItems: 16, Edges: 17, Hits: 18, Groups: 19, OutputBytes: 1 << 20},
	}
	h.reads.Events = func() ledgerapi.EventConfig { return cfg }
	h.setCalls(CallsConfig{Location: time.UTC, Ledger: func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		return ledgerapi.Result{Window: ledgerapi.Window{From: stateFixtureNow, Until: stateFixtureNow}, PoolEvents: []ledgerapi.PoolEvent{}}, nil
	}})
	var config, events struct {
		Events json.RawMessage `json:"events"`
		Config json.RawMessage `json:"events_config"`
	}
	if err := json.Unmarshal(request(t, h, key, "GET", "/admin/v1/config", "", nil).Body.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(request(t, h, key, "GET", "/admin/v1/events", "", nil).Body.Bytes(), &events); err != nil {
		t.Fatal(err)
	}
	if len(config.Events) == 0 || !bytes.Equal(config.Events, events.Config) {
		t.Fatalf("config %s events %s", config.Events, events.Config)
	}
}

func TestEventQueryContextCarriesTheHostState(t *testing.T) {
	r := newEventsRig(t)
	r.be.details = runningDetails()
	answer := r.body("/admin/v1/events", 200)
	q := r.qctx[0]
	if !q.Now.Equal(stateFixtureNow) || snapshotTime(q.Now) != answer["snapshot_at"] || objectAt(t, answer["window"])["to"] != answer["snapshot_at"] {
		t.Fatalf("now %v answer %v", q.Now, answer["snapshot_at"])
	}
	if q.Inflight == nil || !reflect.DeepEqual(q.Inflight.Calls, runningDetails()) || !q.ProcessStart.Equal(callsProcessStart) || q.Evidence != eventsEvidence || q.EventConfig == nil {
		t.Fatalf("query context %+v", q)
	}
}

func TestEventsTakeOneInstantPerRequest(t *testing.T) {
	for _, path := range []string{"/admin/v1/events", "/admin/v1/events/" + eventOne} {
		r := newEventsRig(t)
		r.answer(ledgerapi.Result{PoolEvents: []ledgerapi.PoolEvent{}, EventImpact: fixtureImpacts()[eventOne], Window: ledgerapi.Window{From: stateFixtureNow, Until: stateFixtureNow}})
		reads := 0
		r.h.now = func() time.Time {
			reads++
			return stateFixtureNow.Add(time.Duration(reads) * time.Second)
		}
		answer := r.body(path, 200)
		if snapshotTime(r.qctx[0].Now) != answer["snapshot_at"] {
			t.Fatalf("%s: %d clock reads, derived at %v, answered at %v", path, reads, r.qctx[0].Now, answer["snapshot_at"])
		}
	}
}

func TestEventDetailWithoutAnImpactIsALedgerFailure(t *testing.T) {
	r := newEventsRig(t)
	r.answer(ledgerapi.Result{Window: ledgerapi.Window{From: stateFixtureNow, Until: stateFixtureNow}})
	w := r.serve(t.Context(), "/admin/v1/events/"+eventOne)
	wantCode(t, w, 503, "ledger_failed")
	if r.count("ledger_failed") != 1 || r.count("internal_error") != 0 || !strings.Contains(r.logged(), "management ledger query failed") || strings.Contains(w.Body.String(), "impacts") {
		t.Fatalf("counts %d/%d, log %q, body %s", r.count("ledger_failed"), r.count("internal_error"), r.logged(), w.Body.String())
	}
}

func TestEventsWithoutRunningNeverReadTheKernel(t *testing.T) {
	for _, path := range []string{"/admin/v1/events", "/admin/v1/events/" + eventOne} {
		r := newEventsRig(t)
		r.config.InFlight = false
		r.be.details = runningDetails()
		r.body(path, 200)
		if _, reads := r.calls(); reads != 0 || r.qctx[0].Inflight == nil || len(r.qctx[0].Inflight.Calls) != 0 || r.qctx[0].EventConfig.InFlight {
			t.Fatalf("%s: reads %d context %+v", path, reads, r.qctx[0])
		}
		r.withoutLedger()
		wantCode(t, r.serve(t.Context(), path), 503, "ledger_unavailable")
		if _, reads := r.calls(); reads != 0 {
			t.Fatalf("%s: in-flight read without a ledger", path)
		}
	}
	r := newEventsRig(t)
	r.withoutLedger()
	wantCode(t, r.serve(t.Context(), "/admin/v1/events"), 503, "ledger_unavailable")
	if _, reads := r.calls(); reads != 0 {
		t.Fatal("in-flight read before the ledger check")
	}
}

func TestEventListWindowComesFromTheLedger(t *testing.T) {
	ago := func(d time.Duration) time.Time { return stateFixtureNow.Add(-d) }
	cases := []struct {
		name, query string
		res         ledgerapi.Window
		clipped     bool
		from, to    string
		requested   any
		period      any
	}{
		{"pushed default", "", ledgerapi.Window{From: ago(48 * time.Hour), Until: stateFixtureNow}, true, snapshotTime(ago(48 * time.Hour)), snapshotTime(stateFixtureNow), nil, nil},
		{"unclipped although later than the request", "", ledgerapi.Window{From: ago(48 * time.Hour), Until: stateFixtureNow}, false, snapshotTime(ago(48 * time.Hour)), snapshotTime(stateFixtureNow), nil, nil},
		{"pushed explicit start", "?start_time=2026-01-01T00%3A00%3A00Z", ledgerapi.Window{From: ago(6 * time.Hour), Until: stateFixtureNow}, true, snapshotTime(ago(6 * time.Hour)), snapshotTime(stateFixtureNow), snapshotTime(ago(24 * time.Hour)), nil},
		{"window before the floor", "?start_time=2026-01-01T00%3A00%3A00Z&end_time=2026-01-01T06%3A00%3A00Z", ledgerapi.Window{From: ago(12 * time.Hour), Until: ago(18 * time.Hour)}, true, snapshotTime(ago(12 * time.Hour)), snapshotTime(ago(18 * time.Hour)), snapshotTime(ago(24 * time.Hour)), nil},
		{"all with a floor", "?period=all", ledgerapi.Window{From: ago(30 * time.Hour), Until: stateFixtureNow}, true, snapshotTime(ago(30 * time.Hour)), snapshotTime(stateFixtureNow), nil, "all"},
		{"all without events", "?period=all", ledgerapi.Window{From: stateFixtureNow, Until: stateFixtureNow}, false, snapshotTime(stateFixtureNow), snapshotTime(stateFixtureNow), nil, "all"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newEventsRig(t)
			r.answer(ledgerapi.Result{Window: c.res, Clipped: c.clipped, PoolEvents: []ledgerapi.PoolEvent{}})
			w := objectAt(t, r.body("/admin/v1/events"+c.query, 200)["window"])
			if w["from"] != c.from || w["to"] != c.to || w["requested_from"] != c.requested || w["period"] != c.period || w["clipped"] != c.clipped {
				t.Fatalf("window %v", w)
			}
		})
	}
}

func TestEventDetailWindowRunsFromTheEventStart(t *testing.T) {
	r := newEventsRig(t)
	impact := fixtureImpacts()[eventOne]
	impact.Event.Start = time.Date(2026, 1, 1, 23, 0, 0, 123456789, time.UTC)
	r.answer(ledgerapi.Result{EventImpact: impact, Window: ledgerapi.Window{From: impact.Event.Start, Until: stateFixtureNow}, Clipped: true})
	answer := r.body("/admin/v1/events/"+eventOne, 200)
	window := objectAt(t, answer["window"])
	want := map[string]any{"from": "2026-01-01T23:00:00.123456789Z", "to": snapshotTime(stateFixtureNow), "requested_from": nil, "period": nil, "clipped": true}
	if !reflect.DeepEqual(window, want) || objectAt(t, answer["event"])["started_at"] != "2026-01-01T23:00:00.123Z" {
		t.Fatalf("window %v event %v", window, answer["event"])
	}
}

func TestEventObjectsUseRecordTimes(t *testing.T) {
	r := newEventsRig(t)
	start := time.Date(2026, 1, 1, 23, 0, 0, 123999999, time.UTC)
	r.answer(ledgerapi.Result{Window: ledgerapi.Window{From: start, Until: stateFixtureNow}, Total: 1, PoolEvents: []ledgerapi.PoolEvent{{
		ID: eventOne, Kind: ledgerapi.PoolEventRateLimit, Start: start, Recovery: ledgerapi.RecoveryOpen, RecoversAt: start.Add(time.Hour),
		AccountSpans: []ledgerapi.AccountSpan{{Account: "b", Channel: ledgerapi.ChannelBreaker, Start: start}, {Account: "a", Channel: ledgerapi.ChannelCredential, Start: start, End: start.Add(time.Second)}},
	}}})
	events := listAt(t, r.body("/admin/v1/events", 200)["events"])
	event := objectAt(t, events[0])
	spans := listAt(t, event["account_spans"])
	if event["started_at"] != "2026-01-01T23:00:00.123Z" || event["ended_at"] != nil || event["recovers_at"] != "2026-01-02T00:00:00.123Z" {
		t.Fatalf("%v", event)
	}
	for _, key := range []string{"accounts", "models", "policies", "projects"} {
		if got := listAt(t, event[key]); len(got) != 0 {
			t.Fatalf("%s %v", key, got)
		}
	}
	first, second := objectAt(t, spans[0]), objectAt(t, spans[1])
	if first["account"] != "b" || first["ended_at"] != nil || second["account"] != "a" || second["ended_at"] != "2026-01-01T23:00:01.123Z" || second["started_at"] != "2026-01-01T23:00:00.123Z" {
		t.Fatalf("spans %v", spans)
	}
}

func TestEventImpactGroupsFiltersAndTotals(t *testing.T) {
	r := newEventsRig(t)
	event := fixtureEvents()[1]
	groups := []ledgerapi.ImpactGroup{
		{Project: "alpha", Impact: ledgerapi.ImpactAbsorbed, Policy: "p", Calls: 1},
		{Project: "alpha", Impact: ledgerapi.ImpactWaited, Code: "c1", Policy: "p", Calls: 2},
		{Project: "alpha", Impact: ledgerapi.ImpactUnsaved, Code: "c2", Policy: "p", Calls: 3},
		{Project: "none", Impact: ledgerapi.ImpactUnsaved, Policy: "p", Calls: 4},
		{Project: "alpha", Impact: ledgerapi.ImpactOther, Policy: "q", Calls: 5},
		{Project: "beta", Impact: ledgerapi.ImpactMoved, Policy: "p", Calls: 6},
		{Project: "alpha", Impact: ledgerapi.ImpactStillWaiting, Policy: "p", Calls: 7},
	}
	finished := map[string]int{ledgerapi.ImpactAbsorbed: 1, ledgerapi.ImpactWaited: 2, ledgerapi.ImpactUnsaved: 3, ledgerapi.ImpactOther: 4}
	running := map[string]int{ledgerapi.ImpactMoved: 5, ledgerapi.ImpactStillWaiting: 6}
	event.AffectedCalls = 7
	r.answer(ledgerapi.Result{EventImpact: &ledgerapi.EventImpact{Event: event, Groups: groups, Finished: finished, Running: running}, Window: ledgerapi.Window{From: event.Start, Until: stateFixtureNow}})
	answer := r.body("/admin/v1/events/"+eventOne, 200)
	wantTotals := map[string]any{"absorbed": 1.0, "waited": 2.0, "unsaved": 3.0, "other": 4.0, "moved": 5.0, "still_waiting": 6.0, "affected_calls": 7.0}
	if !reflect.DeepEqual(objectAt(t, answer["totals"]), wantTotals) {
		t.Fatalf("totals %v", answer["totals"])
	}
	filter := func(impact, project, policy string, extra map[string]any) map[string]any {
		out := map[string]any{"event": eventOne, "event_impact": impact, "project": project, "policy": policy}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	want := []struct {
		code   any
		filter map[string]any
	}{
		{nil, filter("absorbed", "alpha", "p", map[string]any{"period": "all"})},
		{"c1", filter("waited", "alpha", "p", map[string]any{"period": "all"})},
		{"c2", filter("unsaved", "alpha", "p", map[string]any{"period": "all", "code": "c2"})},
		{nil, filter("unsaved", "none", "p", map[string]any{"period": "all", "code_missing": "true"})},
		{nil, filter("other", "alpha", "q", map[string]any{"period": "all"})},
		{nil, filter("moved", "beta", "p", map[string]any{"segment": "running"})},
		{nil, filter("still_waiting", "alpha", "p", map[string]any{"segment": "running"})},
	}
	impacts := listAt(t, answer["impacts"])
	if len(impacts) != len(want) {
		t.Fatalf("%d impact groups", len(impacts))
	}
	for i, w := range want {
		g := objectAt(t, impacts[i])
		if g["code"] != w.code || g["calls"] != float64(groups[i].Calls) || g["impact"] != groups[i].Impact || g["project"] != groups[i].Project || !reflect.DeepEqual(g["filter"], w.filter) {
			t.Fatalf("group %d: %v", i, g)
		}
	}
}

func TestEventErrorMapping(t *testing.T) {
	wrap := func(err error) error { return fmt.Errorf("query ledger: %w", err) }
	cases := []struct {
		name   string
		path   string
		err    error
		status int
		code   string
		failed uint64
	}{
		{"detail not found", "/admin/v1/events/" + eventOne, wrap(ledgerapi.ErrEventNotFound), 404, "event_not_found", 0},
		{"bad kind", "/admin/v1/events", wrap(ledgerapi.ErrBadKind), 400, "bad_request", 0},
		{"bad event id", "/admin/v1/events/" + eventOne, wrap(ledgerapi.ErrBadEventID), 400, "bad_request", 0},
		{"not ready", "/admin/v1/events", wrap(ledgerapi.ErrNotReady), 503, "ledger_not_ready", 0},
		{"unavailable", "/admin/v1/events", ErrLedgerUnavailable, 503, "ledger_unavailable", 0},
		{"unavailable wrapped", "/admin/v1/events/" + eventOne, wrap(ErrLedgerUnavailable), 503, "ledger_unavailable", 0},
		{"budget", "/admin/v1/events", errors.New("query ledger: ledger: event derivation exceeds a budget: records"), 503, "ledger_failed", 1},
		{"removed call is not a call", "/admin/v1/events/" + eventOne, wrap(ledgerapi.ErrRecordRemoved), 503, "ledger_failed", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newEventsRig(t)
			r.failWith(c.err)
			w := r.serve(t.Context(), c.path)
			wantCode(t, w, c.status, c.code)
			if got := r.count("ledger_failed"); got != c.failed || c.failed != 0 != strings.Contains(r.logged(), "management ledger query failed") {
				t.Fatalf("ledger_failed %d, log %q", got, r.logged())
			}
			if strings.Contains(w.Body.String(), "budget") {
				t.Fatalf("the answer carries the error text: %s", w.Body.String())
			}
		})
	}
}

func TestEventDetailIDGrammar(t *testing.T) {
	hex := strings.Repeat("0123456789abcdef", 2)
	accepted := map[string]string{
		"valid":              eventOne,
		"percent equivalent": "%65v-rate_limited-1767308400000-" + hex,
	}
	for name, id := range accepted {
		t.Run(name, func(t *testing.T) {
			r := newEventsRig(t)
			r.body("/admin/v1/events/"+id, 200)
		})
	}
	rejected := map[string]string{
		"missing part":  "ev-rate_limited-1767308400000",
		"short digits":  "ev-rate_limited-176730840000-" + hex,
		"long digits":   "ev-rate_limited-17673084000000-" + hex,
		"short hex":     "ev-rate_limited-1767308400000-" + hex[:31],
		"long hex":      "ev-rate_limited-1767308400000-" + hex + "0",
		"upper hex":     "ev-rate_limited-1767308400000-" + strings.ToUpper(hex),
		"unknown kind":  "ev-quota-1767308400000-" + hex,
		"upper kind":    "ev-Rate_limited-1767308400000-" + hex,
		"wrong prefix":  "xx-rate_limited-1767308400000-" + hex,
		"empty segment": "",
	}
	for name, id := range rejected {
		t.Run(name, func(t *testing.T) {
			r := newEventsRig(t)
			r.withoutLedger()
			status, code := 400, "bad_request"
			if id == "" {
				status, code = 404, "not_found"
			}
			wantCode(t, r.serve(t.Context(), "/admin/v1/events/"+id), status, code)
		})
	}
	r := newEventsRig(t)
	wantCode(t, r.serve(t.Context(), "/admin/v1/events/ev-a%2Fb"), 404, "not_found")
	for _, query := range []string{"?x=1", "?period=all", "?x=1&x=2", "?limit=1"} {
		wantCode(t, r.serve(t.Context(), "/admin/v1/events/"+eventOne+query), 400, "bad_request")
	}
	if asked, _ := r.calls(); asked != 0 {
		t.Fatalf("%d ledger queries for rejected requests", asked)
	}
}

func TestEventOutputBytesBoundary(t *testing.T) {
	serve := func(limit int) (*eventsRig, *httptest.ResponseRecorder) {
		r := newEventsRig(t)
		r.config.Budget.OutputBytes = limit
		return r, r.serve(t.Context(), "/admin/v1/events")
	}
	_, probe := serve(9999)
	size := probe.Body.Len() - 1
	if size < 1001 || size > 9999 {
		t.Fatalf("the probe answer has %d bytes", size)
	}
	for _, limit := range []int{size, size + 1} {
		if _, w := serve(limit); w.Code != 200 || w.Body.Len() != size+1 {
			t.Fatalf("limit %d: %d, %d bytes", limit, w.Code, w.Body.Len())
		}
	}
	r, w := serve(size - 1)
	wantCode(t, w, 503, "ledger_failed")
	if r.count("ledger_failed") != 1 || !strings.Contains(r.logged(), fmt.Sprint(size)) || !strings.Contains(r.logged(), fmt.Sprint(size-1)) {
		t.Fatalf("count %d log %q", r.count("ledger_failed"), r.logged())
	}
}

func TestEventOutputBytesUsesTheDerivationSnapshot(t *testing.T) {
	r := newEventsRig(t)
	r.h.reads.Events = func() ledgerapi.EventConfig {
		r.configs++
		cfg := ledgerapi.DefaultEventConfig()
		if r.configs > 1 {
			cfg.Budget.OutputBytes = 1
		}
		return cfg
	}
	if w := r.serve(t.Context(), "/admin/v1/events"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestEventCancellationWritesNothing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*eventsRig, context.CancelFunc)
	}{
		{"reading in-flight calls", func(r *eventsRig, cancel context.CancelFunc) {
			r.be.onRead = func(time.Time) { cancel() }
			r.be.detailsErr = context.Canceled
		}},
		{"deriving", func(r *eventsRig, cancel context.CancelFunc) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				cancel()
				return ledgerapi.Result{}, fmt.Errorf("query ledger: %w", context.Canceled)
			}
		}},
		{"before writing", func(r *eventsRig, cancel context.CancelFunc) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				cancel()
				return ledgerapi.Result{Window: ledgerapi.Window{From: stateFixtureNow, Until: stateFixtureNow}, PoolEvents: []ledgerapi.PoolEvent{}}, nil
			}
		}},
	}
	for _, c := range cases {
		for _, path := range []string{"/admin/v1/events", "/admin/v1/events/" + eventOne} {
			t.Run(c.name+path, func(t *testing.T) {
				r := newEventsRig(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c.setup(r, cancel)
				if path != "/admin/v1/events" && c.name == "before writing" {
					r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
						cancel()
						return ledgerapi.Result{EventImpact: fixtureImpacts()[eventOne]}, nil
					}
				}
				req := httptest.NewRequestWithContext(ctx, "GET", path, nil)
				req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
				req.Header.Set("Authorization", "Bearer "+r.key)
				w := &headerWitness{ResponseRecorder: httptest.NewRecorder()}
				r.h.ServeHTTP(w, req)
				if w.headers != 0 || w.Body.Len() != 0 || r.count("ledger_failed") != 0 || r.count("internal_error") != 0 || strings.Contains(r.logged(), "level=ERROR") {
					t.Fatalf("headers %d body %q counts %d/%d log %q", w.headers, w.Body.String(), r.count("ledger_failed"), r.count("internal_error"), r.logged())
				}
			})
		}
	}
}

func TestEventsBackendFailuresAreInternalErrors(t *testing.T) {
	r := newEventsRig(t)
	r.be.detailsErr = errors.New("fixture in-flight failure")
	wantCode(t, r.serve(t.Context(), "/admin/v1/events"), 500, "internal_error")
	r = newEventsRig(t)
	r.h.reads.Events = nil
	wantCode(t, r.serve(t.Context(), "/admin/v1/events/"+eventOne), 500, "internal_error")
	if asked, reads := r.calls(); asked != 0 || reads != 0 {
		t.Fatalf("ledger %d reads %d", asked, reads)
	}
	if !strings.Contains(r.logged(), "management read dependencies are not configured") || strings.Contains(r.logged(), "handler panicked") {
		t.Fatalf("log %q", r.logged())
	}
}

func TestEventNotFoundIsInThe404ComponentEnum(t *testing.T) {
	reasons, err := admincontract.ErrorReasons()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(reasons[404], "event_not_found") || !slices.Contains(reasons[404], "call_not_found") {
		t.Fatalf("404 reasons %v", reasons[404])
	}
}

func TestEventsServeConcurrentRequests(t *testing.T) {
	r := newEventsRig(t)
	r.h.reads.Events = func() ledgerapi.EventConfig { return r.config }
	done := make(chan int, 8)
	for range 8 {
		go func() {
			req := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/events", nil)
			req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
			req.Header.Set("Authorization", "Bearer "+r.key)
			w := httptest.NewRecorder()
			r.h.ServeHTTP(w, req)
			done <- w.Code
		}()
	}
	for range 8 {
		if code := <-done; code != 200 {
			t.Fatalf("status %d", code)
		}
	}
}
