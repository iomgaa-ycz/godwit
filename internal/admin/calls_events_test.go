package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func eventRig(t *testing.T) *callsRig {
	t.Helper()
	r := newCallsRig(t, callsNow)
	r.be.details = append(runningDetails(), phaseDetails()...)
	r.ledger = callsEventLedger([]ledgerapi.Summary{recoveredSummary(), firstTrySummary(), exhaustedSummary()}, fixtureEventTable())
	return r
}

func eventConfig(mut func(*ledgerapi.EventConfig)) func() ledgerapi.EventConfig {
	return func() ledgerapi.EventConfig {
		cfg := ledgerapi.DefaultEventConfig()
		mut(&cfg)
		return cfg
	}
}

func eventsText(v any) string {
	if v == nil {
		return "null"
	}
	var out []string
	for _, e := range v.([]any) {
		m := e.(map[string]any)
		id := strings.NewReplacer(eventOne, "EV1", eventTwo, "EV2").Replace(fmt.Sprint(m["id"]))
		out = append(out, id+":"+fmt.Sprint(m["impact"]))
	}
	return "[" + strings.Join(out, ",") + "]"
}

func eventRows(t *testing.T, body map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, row := range listAt(t, body["rows"]) {
		o := objectAt(t, row)
		out[fmt.Sprint(o["id"])] = eventsText(o["events"])
	}
	return out
}

func rowIDs(rows map[string]string) []string {
	var ids []string
	for id := range rows {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func errorCode(t *testing.T, body map[string]any) string {
	t.Helper()
	return fmt.Sprint(objectAt(t, body["error"])["code"])
}

func errorLines(r *callsRig) int { return strings.Count(r.logs.String(), "level=ERROR") }

func TestCallEventParametersAreCheckedBeforeTheLedger(t *testing.T) {
	good := []string{"event=" + eventOne, "event=" + eventAbsent, "event=none"}
	for _, impact := range []string{"absorbed", "waited", "unsaved", "other", "moved", "still_waiting"} {
		good = append(good, "event_impact="+impact)
	}
	bad := []string{
		"event=ev-rate_limited-1", "event=ev-quota-1767308400000-0123456789abcdef0123456789abcdef",
		"event=ev-rate_limited-1767308400000-0123456789ABCDEF0123456789ABCDEF", "event=NONE",
		"event=none&event_impact=waited", "event_impact=lost", "event_impact=", "event=",
		"event=" + eventOne + "&event=" + eventTwo, "event_impact=moved&event_impact=other",
	}
	rigs := map[string]func(*callsRig){
		"wired":     func(*callsRig) {},
		"no ledger": func(r *callsRig) { r.withoutLedger() },
		"no events": func(r *callsRig) { r.h.reads.Events = nil },
	}
	for _, route := range []string{"/admin/v1/calls", "/admin/v1/calls/stats"} {
		for name, prepare := range rigs {
			for _, q := range good {
				r := eventRig(t)
				prepare(r)
				code, _ := r.get(route + "?" + q)
				if name == "wired" && code != 200 || name != "wired" && code == 400 {
					t.Errorf("%s %s %s: %d", route, name, q, code)
				}
			}
			for _, q := range bad {
				r := eventRig(t)
				prepare(r)
				code, body := r.get(route + "?" + q)
				if ledger, engine := r.calls(); code != 400 || errorCode(t, body) != "bad_request" || ledger != 0 || engine != 0 {
					t.Errorf("%s %s %s: %d, %d ledger requests, %d in-flight reads", route, name, q, code, ledger, engine)
				}
			}
		}
	}
}

func TestPlainCallRequestsDoNotDerive(t *testing.T) {
	r := eventRig(t)
	configReads := 0
	r.h.reads.Events = func() ledgerapi.EventConfig { configReads++; return ledgerapi.DefaultEventConfig() }
	for _, p := range []string{"/admin/v1/calls", "/admin/v1/calls/stats"} {
		before, _ := r.calls()
		if code, body := r.get(p); code != 200 {
			t.Fatalf("%s: %d %v", p, code, body)
		}
		if after, _ := r.calls(); after-before != 1 {
			t.Errorf("%s asked the ledger %d times", p, after-before)
		}
	}
	for i, req := range r.asked {
		if req.WithEvents || req.Filter.Event != "" || req.Filter.EventImpact != "" || r.qctx[i] != (ledgerapi.QueryContext{}) {
			t.Errorf("plain request %d derived: %+v %+v", i, req, r.qctx[i])
		}
	}
	asked, _ := r.calls()
	_, body := r.get("/admin/v1/calls?segment=running")
	if after, _ := r.calls(); after != asked || configReads != 0 {
		t.Errorf("a plain running list asked the ledger %d times and read the configuration %d times", after-asked, configReads)
	}
	for id, events := range eventRows(t, body) {
		if events != "null" {
			t.Errorf("running row %s carries events %s", id, events)
		}
	}
	_, ended := r.get("/admin/v1/calls")
	for id, events := range eventRows(t, ended) {
		if events != "null" {
			t.Errorf("ended row %s carries events %s", id, events)
		}
	}
}

func TestDerivedRequestsReadTheConfigurationAndTheFlightOnce(t *testing.T) {
	for _, path := range []string{
		"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls?segment=running&event=" + eventTwo,
		"/admin/v1/calls/stats?event=" + eventOne, "/admin/v1/calls/19", "/admin/v1/calls/21",
	} {
		r := eventRig(t)
		configReads := 0
		r.h.reads.Events = func() ledgerapi.EventConfig { configReads++; return ledgerapi.DefaultEventConfig() }
		if code, body := r.get(path); code != 200 {
			t.Fatalf("%s: %d %v", path, code, body)
		}
		if _, engine := r.calls(); configReads != 1 || engine != 1 {
			t.Errorf("%s: configuration read %d times, in-flight read %d times", path, configReads, engine)
		}
		for _, q := range r.qctx {
			if q.Inflight == nil || len(q.Inflight.Calls) != len(r.be.details) || &q.Inflight.Calls[0] != &r.be.details[0] {
				t.Errorf("%s: the derivation did not get the in-flight calls that were read", path)
			}
		}
	}
	for _, path := range []string{"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls?segment=running&event=" + eventTwo, "/admin/v1/calls/stats?event=" + eventOne} {
		r := eventRig(t)
		r.h.reads.Events = eventConfig(func(c *ledgerapi.EventConfig) { c.InFlight = false })
		if code, _ := r.get(path); code != 200 {
			t.Fatalf("%s with events.running off: %d", path, code)
		}
		if _, engine := r.calls(); engine != 0 || len(r.qctx) != 1 || r.qctx[0].Inflight == nil || len(r.qctx[0].Inflight.Calls) != 0 || r.qctx[0].EventConfig == nil {
			t.Errorf("%s with events.running off: %d in-flight reads, %+v", path, engine, r.qctx)
		}
	}
	for _, path := range []string{"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls?segment=running&event=" + eventTwo, "/admin/v1/calls/stats?event=" + eventOne} {
		for name, prepare := range map[string]func(*callsRig){"no ledger": func(r *callsRig) { r.withoutLedger() }, "no events": func(r *callsRig) { r.h.reads.Events = nil }} {
			r := eventRig(t)
			prepare(r)
			if code, _ := r.get(path); code != 503 && code != 500 {
				t.Fatalf("%s %s: %d", path, name, code)
			}
			if _, engine := r.calls(); engine != 0 {
				t.Errorf("%s %s read the calls in flight", path, name)
			}
		}
	}
}

func TestEventRowsFollowTheirThreeValues(t *testing.T) {
	r := eventRig(t)
	_, filtered := r.get("/admin/v1/calls?event=" + eventOne)
	rows := eventRows(t, filtered)
	if rows["17"] != "[EV1:absorbed]" || rows["19"] != "[EV2:unsaved,EV1:unsaved]" || len(rows) != 2 {
		t.Errorf("ended rows %v", rows)
	}
	_, none := r.get("/admin/v1/calls?event=none")
	if rows := eventRows(t, none); len(rows) != 1 || rows["18"] != "[]" {
		t.Errorf("none rows %v", rows)
	}
	_, running := r.get("/admin/v1/calls?segment=running&event=" + eventOne)
	if rows := eventRows(t, running); len(rows) != 1 || rows["24"] != "[EV2:moved,EV1:still_waiting]" {
		t.Errorf("running rows %v", rows)
	}
	_, detail := r.get("/admin/v1/calls/19")
	if eventsText(detail["events"]) != "[EV2:unsaved,EV1:unsaved]" {
		t.Errorf("ended detail %v", detail["events"])
	}
	_, undetermined := r.get("/admin/v1/calls/22")
	if undetermined["events"] != nil || undetermined["detail_available"] != false {
		t.Errorf("undetermined detail %v", undetermined)
	}
	if got := callEventsOf(nil); got != nil {
		t.Errorf("no answer for the call gives %v", got)
	}
	if got := callEventsOf(&ledgerapi.CallEvents{Undetermined: true}); got != nil {
		t.Errorf("an undetermined call gives %v", got)
	}
	if got := callEventsOf(&ledgerapi.CallEvents{Events: []ledgerapi.CallEvent{}}); got == nil || len(got) != 0 {
		t.Errorf("a call in no event gives %#v", got)
	}
}

func TestCallEventsAnswersThatDoNotLineUpAreRefused(t *testing.T) {
	broken := map[string]func(*ledgerapi.Result){
		"too few":    func(res *ledgerapi.Result) { res.CallEvents = res.CallEvents[:len(res.CallEvents)-1] },
		"too many":   func(res *ledgerapi.Result) { res.CallEvents = append(res.CallEvents, res.CallEvents[0]) },
		"wrong call": func(res *ledgerapi.Result) { res.CallEvents[0].Key.CallID = "99" },
		"wrong process": func(res *ledgerapi.Result) {
			res.CallEvents[0].Key.ProcessStart = res.CallEvents[0].Key.ProcessStart.Add(time.Second)
		},
		"missing": func(res *ledgerapi.Result) { res.CallEvents = nil },
	}
	for name, mutate := range broken {
		for _, path := range []string{"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls/19"} {
			r := eventRig(t)
			base := r.ledger
			r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
				res, err := base(ctx, q, req)
				if req.WithEvents && len(res.CallEvents) > 0 {
					mutate(&res)
				}
				return res, err
			}
			code, body := r.get(path)
			if code != 503 || errorCode(t, body) != "ledger_failed" || r.count("ledger_failed") != 1 || errorLines(r) != 1 {
				t.Errorf("%s %s: %d %v", name, path, code, body)
			}
		}
	}
}

func TestRunningCallsFilterByEventBeforeTheyArePaged(t *testing.T) {
	rows := func(r *callsRig, query string) (int, map[string]string, float64) {
		code, body := r.get("/admin/v1/calls?segment=running&" + query)
		if code != 200 {
			return code, nil, 0
		}
		total, _ := body["total"].(float64)
		return code, eventRows(t, body), total
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"event=" + eventTwo, []string{"21", "24"}},
		{"event=" + eventOne, []string{"24"}},
		{"event=none", []string{"23"}},
		{"event_impact=moved", []string{"21", "24"}},
		{"event_impact=still_waiting", []string{"24"}},
		{"event_impact=absorbed", nil},
		{"event=" + eventAbsent, nil},
		{"event=" + eventTwo + "&phase=waiting", []string{"21", "24"}},
		{"event=" + eventTwo + "&phase=queued", nil},
		{"event=none&phase=queued", []string{"23"}},
		{"event=" + eventOne + "&event_impact=moved", nil},
		{"event=" + eventTwo + "&event_impact=moved", []string{"21", "24"}},
		{"event=" + eventOne + "&event_impact=still_waiting", []string{"24"}},
	} {
		r := eventRig(t)
		code, got, total := rows(r, tc.query)
		if ids := rowIDs(got); code != 200 || !slices.Equal(ids, tc.want) || int(total) != len(tc.want) {
			t.Errorf("%s: %d %v total %v, want %v", tc.query, code, ids, total, tc.want)
		}
	}
	r := eventRig(t)
	code, page, total := rows(r, "event="+eventTwo+"&limit=1&offset=1&sort_by=start&order=asc")
	if code != 200 || total != 2 || len(page) != 1 {
		t.Errorf("paged after the filter: %d %v total %v", code, page, total)
	}
	if code, page, total = rows(r, "event="+eventTwo+"&offset=5"); code != 200 || total != 2 || len(page) != 0 {
		t.Errorf("past the end: %d %v total %v", code, page, total)
	}
}

func TestRunningEventKeysSurviveMonotonicClocksAndOtherZones(t *testing.T) {
	r := newCallsRig(t, callsNow)
	mono, east := runningDetails()[0], runningDetails()[0]
	mono.Call.ID, mono.Call.ProcessStart = "31", time.Now()
	east.Call.ID, east.Call.ProcessStart = "32", time.Now().In(time.FixedZone("east", 8*3600))
	if !strings.Contains(mono.Call.ProcessStart.String(), "m=") {
		t.Fatal("the process start carries no monotonic reading")
	}
	r.be.details = []ledgerapi.AdminCallDetail{mono, east}
	r.ledger = callsEventLedger(nil, callEventTable{events: map[string][]ledgerapi.CallEvent{
		"31": {{ID: eventOne, Impact: ledgerapi.ImpactMoved}}, "32": {{ID: eventOne, Impact: ledgerapi.ImpactMoved}},
	}})
	code, body := r.get("/admin/v1/calls?segment=running&event=" + eventOne)
	if got := eventRows(t, body); code != 200 || got["31"] != "[EV1:moved]" || got["32"] != "[EV1:moved]" || len(got) != 2 {
		t.Errorf("running list %d %v", code, got)
	}
	for _, id := range []string{"31", "32"} {
		if code, body = r.get("/admin/v1/calls/" + id); code != 200 || eventsText(body["events"]) != "[EV1:moved]" {
			t.Errorf("running detail %s: %d %v", id, code, body["events"])
		}
	}
}

func TestRunningCallsWithEventsOffAskTheLedgerOnceAndReadNothing(t *testing.T) {
	r := eventRig(t)
	r.h.reads.Events = eventConfig(func(c *ledgerapi.EventConfig) { c.InFlight = false })
	code, body := r.get("/admin/v1/calls?segment=running&event=" + eventTwo)
	if ledger, engine := r.calls(); code != 200 || body["total"] != float64(0) || ledger != 1 || engine != 0 {
		t.Fatalf("%d %v, %d ledger requests, %d in-flight reads", code, body["total"], ledger, engine)
	}
	if code, body = r.get("/admin/v1/calls?segment=running"); code != 200 || body["total"] != float64(4) {
		t.Errorf("a plain running list with events.running off: %d %v", code, body["total"])
	}
	r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
		return ledgerapi.Result{}, ledgerapi.ErrNotReady
	}
	if code, body = r.get("/admin/v1/calls?segment=running&event=" + eventTwo); code != 503 || errorCode(t, body) != "ledger_not_ready" {
		t.Errorf("events.running off still honours the ledger state: %d %v", code, body)
	}
}

func TestRunningCallEventsFailureStates(t *testing.T) {
	fails := func(err error) func(*callsRig) {
		return func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, err
			}
		}
	}
	for _, tc := range []struct {
		name string
		set  func(*callsRig)
		list int
		code string
	}{
		{"unavailable", fails(fmt.Errorf("wrapped: %w", ErrLedgerUnavailable)), 503, "ledger_unavailable"},
		{"not ready", fails(ledgerapi.ErrNotReady), 503, "ledger_not_ready"},
		{"failed", fails(errors.New("ledger: event derivation exceeds a budget: hits")), 503, "ledger_failed"},
		{"no ledger", func(r *callsRig) { r.withoutLedger() }, 503, "ledger_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := eventRig(t)
			tc.set(r)
			if code, body := r.get("/admin/v1/calls?segment=running&event=" + eventTwo); code != tc.list || errorCode(t, body) != tc.code {
				t.Errorf("list: %d %v", code, body)
			}
			code, body := r.get("/admin/v1/calls/21")
			wantDetail := 200
			if tc.name == "failed" {
				wantDetail = 503
			}
			if code != wantDetail || wantDetail == 200 && body["events"] != nil || wantDetail == 503 && errorCode(t, body) != "ledger_failed" {
				t.Errorf("detail: %d %v", code, body)
			}
		})
	}
	r := eventRig(t)
	r.h.reads.Events = nil
	if code, body := r.get("/admin/v1/calls/21"); code != 500 || errorCode(t, body) != "internal_error" {
		t.Errorf("a wired ledger without the events configuration: %d %v", code, body)
	}
	r = eventRig(t)
	r.h.reads.Events = eventConfig(func(c *ledgerapi.EventConfig) { c.InFlight = false })
	asked, _ := r.calls()
	if code, body := r.get("/admin/v1/calls/21"); code != 200 || body["events"] != nil {
		t.Errorf("events.running off: %d %v", code, body["events"])
	}
	if after, engine := r.calls(); after != asked || engine != 1 {
		t.Errorf("events.running off asked the ledger %d times", after-asked)
	}
	for _, id := range []string{"21", "23"} {
		_, body := eventRig(t).get("/admin/v1/calls/" + id)
		if want := map[string]string{"21": "[EV2:moved]", "23": "[]"}[id]; eventsText(body["events"]) != want {
			t.Errorf("detail %s: %v", id, body["events"])
		}
	}
}

func TestEndedCallDetailDerivesItsEvents(t *testing.T) {
	r := eventRig(t)
	if code, body := r.get("/admin/v1/calls/19"); code != 200 || eventsText(body["events"]) != "[EV2:unsaved,EV1:unsaved]" {
		t.Fatalf("%d %v", code, body["events"])
	}
	req, q := r.lastRequest(), r.qctx[len(r.qctx)-1]
	if req.Kind != "call" || !req.WithEvents || req.CallID != "19" || q.EventConfig == nil || q.Inflight == nil || len(q.Inflight.Calls) != len(r.be.details) || !q.Now.Equal(callsNow) || !q.ProcessStart.Equal(callsProcessStart) || q.Evidence != r.be.HostEvidence() {
		t.Errorf("request %+v, context %+v", req, q)
	}
	for _, tc := range []struct {
		name   string
		answer func(*callsRig)
		code   int
		reason string
	}{
		{"not found", func(r *callsRig) { r.ledger = callsEventLedger(nil, callEventTable{}) }, 404, "call_not_found"},
		{"removed", func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, ledgerapi.ErrRecordRemoved
			}
		}, 404, "call_not_found"},
		{"summary missing", func(r *callsRig) {
			base := r.ledger
			r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
				res, err := base(ctx, q, req)
				res.Calls = nil
				return res, err
			}
		}, 503, "ledger_failed"},
		{"no ledger", func(r *callsRig) { r.withoutLedger() }, 503, "ledger_unavailable"},
		{"not ready", func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, ledgerapi.ErrNotReady
			}
		}, 503, "ledger_not_ready"},
	} {
		r := eventRig(t)
		tc.answer(r)
		if code, body := r.get("/admin/v1/calls/19"); code != tc.code || errorCode(t, body) != tc.reason {
			t.Errorf("%s: %d %v", tc.name, code, body)
		}
	}
	r = eventRig(t)
	r.h.reads.Events = nil
	if code, body := r.get("/admin/v1/calls/19"); code != 500 || errorCode(t, body) != "internal_error" {
		t.Errorf("without the events configuration: %d %v", code, body)
	}
	r = eventRig(t)
	r.ledger = callsEventLedger([]ledgerapi.Summary{firstTrySummary()}, callEventTable{undetermined: map[string]bool{"18": true}})
	base := r.ledger
	r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		res, err := base(ctx, q, req)
		for i := range res.CallEvents {
			res.CallEvents[i].Events, res.CallEvents[i].Undetermined = nil, true
		}
		return res, err
	}
	if code, body := r.get("/admin/v1/calls/18"); code != 200 || body["events"] != nil {
		t.Errorf("a call recorded without a failure mode: %d %v", code, body["events"])
	}
}

func TestCallEventErrorsAreCountedOnceAndNeverLeak(t *testing.T) {
	for _, reason := range []string{"ledger: event derivation exceeds a budget: hits", "ledger: event record decode failed", "ledger: unsupported event filter"} {
		for _, path := range []string{"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls?segment=running&event=" + eventOne, "/admin/v1/calls/stats?event=none", "/admin/v1/calls/19", "/admin/v1/calls/21"} {
			r := eventRig(t)
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, errors.New(reason)
			}
			code, body := r.get(path)
			if code != 503 || errorCode(t, body) != "ledger_failed" || r.count("ledger_failed") != 1 || errorLines(r) != 1 || fmt.Sprint(body) != "map[error:map[code:ledger_failed message:Service Unavailable]]" {
				t.Errorf("%s %q: %d %v counted %d, %d error lines", path, reason, code, body, r.count("ledger_failed"), errorLines(r))
			}
		}
	}
}

func TestCancelledEventRequestsWriteNothingAndCountNothing(t *testing.T) {
	paths := []string{
		"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls?segment=running&event=" + eventTwo,
		"/admin/v1/calls/stats?event=" + eventOne, "/admin/v1/calls/19", "/admin/v1/calls/21",
	}
	for _, path := range paths {
		for _, moment := range []string{"reading the calls in flight", "deriving", "after deriving"} {
			r := eventRig(t)
			ctx, cancel := context.WithCancel(t.Context())
			switch moment {
			case "reading the calls in flight":
				r.be.onRead = func(time.Time) { cancel() }
			case "deriving":
				r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
					cancel()
					return ledgerapi.Result{}, context.Canceled
				}
			default:
				base := r.ledger
				r.ledger = func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
					res, err := base(ctx, q, req)
					cancel()
					return res, err
				}
			}
			req := httptest.NewRequestWithContext(ctx, "GET", path, nil)
			req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
			req.Header.Set("Authorization", "Bearer "+r.key)
			w := &headerWitness{ResponseRecorder: httptest.NewRecorder()}
			r.h.ServeHTTP(w, req)
			cancel()
			if w.headers != 0 || w.Body.Len() != 0 || r.count("ledger_failed") != 0 || r.count("internal_error") != 0 || errorLines(r) != 0 {
				t.Errorf("%s cancelled while %s: %d headers, %d body bytes, %d ledger_failed, %d internal_error, %d error lines", path, moment, w.headers, w.Body.Len(), r.count("ledger_failed"), r.count("internal_error"), errorLines(r))
			}
		}
	}
}

func TestDerivedAnswersAreHeldToOutputBytes(t *testing.T) {
	derived := []string{
		"/admin/v1/calls?event=" + eventOne, "/admin/v1/calls?segment=running&event=" + eventTwo,
		"/admin/v1/calls/stats?event=" + eventOne, "/admin/v1/calls/19", "/admin/v1/calls/21",
	}
	plain := []string{"/admin/v1/calls", "/admin/v1/calls?segment=running", "/admin/v1/calls/stats"}
	size := func(path string, limit int) (*callsRig, int, int) {
		r := eventRig(t)
		if limit > 0 {
			r.h.reads.Events = eventConfig(func(c *ledgerapi.EventConfig) { c.Budget.OutputBytes = limit })
		}
		w := request(t, r.h, r.key, "GET", path, "", nil)
		return r, w.Code, w.Body.Len() - 1
	}
	for _, path := range derived {
		_, code, n := size(path, 0)
		if code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		if r, code, _ := size(path, n); code != 200 || r.count("ledger_failed") != 0 {
			t.Errorf("%s at exactly %d bytes: %d", path, n, code)
		}
		if r, code, _ := size(path, n-1); code != 503 || r.count("ledger_failed") != 1 || errorLines(r) != 1 {
			t.Errorf("%s one byte over: %d, counted %d, %d error lines", path, code, r.count("ledger_failed"), errorLines(r))
		}
	}
	for _, path := range plain {
		if r, code, _ := size(path, 1); code != 200 || r.count("ledger_failed") != 0 {
			t.Errorf("%s is held to output_bytes: %d", path, code)
		}
	}
	for name, set := range map[string]func(*callsRig){
		"no ledger": func(r *callsRig) { r.withoutLedger() },
		"running off": func(r *callsRig) {
			r.h.reads.Events = eventConfig(func(c *ledgerapi.EventConfig) { c.InFlight, c.Budget.OutputBytes = false, 1 })
		},
		"unavailable": func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, ErrLedgerUnavailable
			}
		},
		"not ready": func(r *callsRig) {
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				return ledgerapi.Result{}, ledgerapi.ErrNotReady
			}
		},
	} {
		r := eventRig(t)
		r.h.reads.Events = eventConfig(func(c *ledgerapi.EventConfig) { c.Budget.OutputBytes = 1 })
		set(r)
		if code, body := r.get("/admin/v1/calls/21"); code != 200 || body["events"] != nil || r.count("ledger_failed") != 0 {
			t.Errorf("in-flight detail, %s: %d %v", name, code, body["events"])
		}
	}
}
