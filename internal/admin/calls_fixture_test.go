package admin

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

type callsBackend struct {
	*backend
	details    []ledgerapi.AdminCallDetail
	measures   []ledgerapi.AdminCallKindMeasures
	start      time.Time
	detailsErr error
	onRead     func(time.Time)
	onMeasures func()
}

func (b *callsBackend) AdminCallDetails(_ context.Context, now time.Time) ([]ledgerapi.AdminCallDetail, error) {
	if b.onRead != nil {
		b.onRead(now)
	}
	return b.details, b.detailsErr
}

func (b *callsBackend) AdminMeasures() []ledgerapi.AdminCallKindMeasures {
	if b.onMeasures != nil {
		b.onMeasures()
	}
	return b.measures
}

func (b *callsBackend) ProcessStart() time.Time { return b.start }

var (
	callsProcessStart = time.Date(2026, 1, 1, 22, 0, 0, 123456789, time.UTC)
	callsMeasures     = []ledgerapi.AdminCallKindMeasures{{CallKind: "chat", Measures: []contract.Measure{{Name: "tokens", Unit: contract.UnitToken}}}}
)

func callsAt(offset time.Duration) time.Time {
	return stateFixtureNow.Add(-time.Hour + offset)
}

func recoveredSummary() ledgerapi.Summary {
	start := callsAt(0)
	rec := contract.Record{
		Kind: contract.RecordCallEnd, At: start.Add(1830 * time.Millisecond), CallID: "17", AccountID: "a2", Outcome: contract.OutcomeSuccess, Status: 200,
		ProcessStart: callsProcessStart, Usage: contract.Usage{"tokens": {Value: 42, Source: contract.SourceMeasured}},
		Call: &contract.CallRecord{
			Start: start, Project: "alpha", KeyID: "k1", Session: "s1", Model: "m", CallKind: "chat", Protocol: "openai", Ingress: "chat",
			Policy: "standard", PolicySource: contract.PolicyFromStandard, Deadline: 90 * time.Second, DeadlineSource: contract.DeadlineFromKind,
			Stop: contract.CallStopAnswered, Message: "private text", SentHeaders: map[string]string{"X-Godwit-Account": "a2"},
			Attempts: []contract.AttemptRecord{
				{Seq: 1, Account: "a1", Adapter: "up", Model: "m", UpstreamModel: "m", Admission: contract.AdmissionImmediate, Start: start.Add(10 * time.Millisecond), Sent: true, End: contract.AttemptFailure, Status: 429, Category: contract.Transient, Next: contract.NextCandidate, Error: "rate limited", RequestID: "r1"},
				{Seq: 2, Account: "a2", Adapter: "up", Model: "m", UpstreamModel: "m", Admission: contract.AdmissionImmediate, Start: start.Add(400 * time.Millisecond), Sent: true, FirstEvent: 300 * time.Millisecond, Generation: time.Second, End: contract.AttemptSuccess, Next: contract.NextAnswered, RequestID: "r2"},
			},
			Stats: &contract.CallStats{Version: 1, FailedAttempts: 1, BlockedFailures: 1, Switches: 1, QueuedNS: int64(5 * time.Millisecond)},
		},
	}
	return ledgerapi.Summary{Record: rec, Attempts: 2, BlockedFailures: 1, Exact: true, FailedAttempts: 1, Switches: 1, QueuedNS: int64(5 * time.Millisecond)}
}

func firstTrySummary() ledgerapi.Summary {
	start := callsAt(10 * time.Minute)
	rec := contract.Record{
		Kind: contract.RecordCallEnd, At: start.Add(400 * time.Millisecond), CallID: "18", AccountID: "a1", Outcome: contract.OutcomeSuccess, Status: 200,
		ProcessStart: callsProcessStart,
		Call: &contract.CallRecord{
			Start: start, Model: "m", CallKind: "chat", Protocol: "openai", Ingress: "chat", Stream: true, Stop: contract.CallStopAnswered,
			Attempts: []contract.AttemptRecord{{Seq: 1, Account: "a1", Adapter: "up", Model: "m", Admission: contract.AdmissionImmediate, Start: start, Sent: true, End: contract.AttemptSuccess, Next: contract.NextAnswered}},
			Stats:    &contract.CallStats{Version: 1},
		},
	}
	return ledgerapi.Summary{Record: rec, Attempts: 1, Exact: true}
}

func exhaustedSummary() ledgerapi.Summary {
	start := callsAt(20 * time.Minute)
	rec := contract.Record{
		Kind: contract.RecordCallEnd, At: start.Add(2 * time.Second), CallID: "19", Outcome: contract.OutcomeExhausted, Status: 503,
		ProcessStart: callsProcessStart,
		Call: &contract.CallRecord{
			Start: start, Project: "beta", Model: "m", CallKind: "chat", Protocol: "openai", Ingress: "chat", Reason: contract.ReasonRetryExhausted, Code: "upstream_unavailable",
			Message: "all sources failed", RetryAfter: 1500 * time.Millisecond, Stop: contract.CallStopRetryBudget,
			Attempts: []contract.AttemptRecord{
				{Seq: 1, Account: "a1", Adapter: "up", Model: "m", Admission: contract.AdmissionImmediate, Start: start, Sent: true, End: contract.AttemptFailure, Status: 503, Category: contract.SourceDead, Next: contract.NextRound},
				{Seq: 2, Round: 1, Account: "a1", Adapter: "up", Model: "m", Admission: contract.AdmissionImmediate, Start: start.Add(time.Second), Sent: true, End: contract.AttemptFailure, Status: 503, Category: contract.SourceDead, Next: contract.NextEnded},
			},
			Waits: []contract.WaitRecord{{Stage: contract.WaitRound, Account: "a1", Seq: 1, Start: start.Add(100 * time.Millisecond), Duration: 800 * time.Millisecond}},
			Skips: []contract.SkipRecord{{Round: 1, Account: "a2", Model: "m", Reason: contract.SkipCooling, Cause: "rate_limit", Until: start.Add(time.Minute)}},
			Stats: &contract.CallStats{Version: 1, FailedAttempts: 2, WaitedNS: int64(800 * time.Millisecond)},
		},
	}
	return ledgerapi.Summary{Record: rec, Attempts: 2, Exact: true, FailedAttempts: 2, WaitedNS: int64(800 * time.Millisecond)}
}

func withCall(id string, offset time.Duration, edit func(*contract.CallRecord)) ledgerapi.Summary {
	s := firstTrySummary()
	call := *s.Record.Call
	call.Start = callsAt(offset)
	edit(&call)
	s.Record.CallID, s.Record.At, s.Record.Call = id, call.Start.Add(400*time.Millisecond), &call
	return s
}

func historic(s ledgerapi.Summary) ledgerapi.Summary {
	s.Exact = false
	return s
}

func deadlineEdges() []ledgerapi.Summary {
	var out []ledgerapi.Summary
	for i, d := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 0} {
		out = append(out, withCall(strconv.Itoa(31+i), time.Duration(30+i)*time.Minute, func(c *contract.CallRecord) { c.Deadline = d }))
	}
	return out
}

func detailExtras() []ledgerapi.Summary {
	return []ledgerapi.Summary{
		withCall("34", 40*time.Minute, func(c *contract.CallRecord) { c.RetryAfter, c.Keepalives = 500*time.Millisecond, 3 }),
		historic(withCall("35", 41*time.Minute, func(c *contract.CallRecord) { c.Stats = nil })),
		withCall("36", 42*time.Minute, func(c *contract.CallRecord) {
			c.OmittedAttempts, c.OmittedWaits, c.OmittedSkips = 2, 1, 1
			c.Summaries = &contract.CallSummaries{
				Version: 1,
				Attempts: contract.AttemptSummary{
					Buckets:  []contract.AttemptBucket{{Account: "a1", Adapter: "up", Model: "m", Category: contract.Transient, Admission: contract.AdmissionImmediate, End: contract.AttemptFailure, Marks: 1, Status: 429, Count: 2, FirstSeq: 2, LastSeq: 3, FirstAt: c.Start, LastAt: c.Start.Add(time.Second), Truncated: true}},
					Overflow: contract.AttemptOverflow{Count: 1, Failed: 1, FirstAt: c.Start, LastAt: c.Start.Add(time.Second)},
					Triggers: []contract.TriggerRef{{Seq: 2, Account: "a1", Model: "m", Start: c.Start}},
					Slowest:  []contract.SlowCandidate{{Seq: 3, Account: "a1", Model: "m", Start: c.Start, FirstEventNS: 7, End: contract.AttemptFailure}},
				},
				Skips: contract.SkipSummary{Buckets: []contract.SkipBucket{{Round: 1, Account: "a2", Reason: contract.SkipCooling, Cause: "rate_limit", Count: 2, UntilMin: c.Start, UntilMax: c.Start.Add(time.Minute)}}, Overflow: contract.SkipOverflow{Count: 1}},
				Waits: contract.WaitSummary{Buckets: []contract.WaitBucket{{Stage: contract.WaitRound, Account: "a1", Count: 2, TotalNS: 9, MaxNS: 5, FirstAt: c.Start, LastAt: c.Start.Add(time.Second)}}},
			}
		}),
	}
}

func phaseDetails() []ledgerapi.AdminCallDetail {
	queued := ledgerapi.AdminCall{ID: "23", ProcessStart: callsProcessStart, Start: stateFixtureNow.Add(-time.Second), CallKind: "chat", Protocol: "openai", Ingress: "chat", Model: "m", Phase: ledgerapi.PhaseQueued, Stage: contract.WaitAdmission, PhaseStart: stateFixtureNow.Add(-100 * time.Millisecond), Stats: &contract.CallStats{Version: 1}}
	waiting := queued
	waiting.ID, waiting.Phase, waiting.Stage = "24", ledgerapi.PhaseWaiting, contract.WaitRound
	return []ledgerapi.AdminCallDetail{{Call: queued, Detail: true}, {Call: waiting, Detail: true}}
}

func runningDetails() []ledgerapi.AdminCallDetail {
	waiting := ledgerapi.AdminCall{
		ID: "21", ProcessStart: callsProcessStart, Start: stateFixtureNow.Add(-30 * time.Second), Ingress: "chat", CallKind: "chat", Project: "alpha", KeyID: "k1", Protocol: "openai",
		Model: "m", Policy: "standard", PolicySource: contract.PolicyFromStandard, Deadline: 90 * time.Second, DeadlineSource: contract.DeadlineFromKind,
		Phase: ledgerapi.PhaseWaiting, Stage: contract.WaitRound, PhaseStart: stateFixtureNow.Add(-5 * time.Second), NextAttemptAt: stateFixtureNow.Add(3 * time.Second),
		Attempts: 1, Stats: &contract.CallStats{Version: 1, FailedAttempts: 1},
		LastFailure: &ledgerapi.AdminLastFailure{Account: "a1", Model: "m", Status: 429, Category: contract.Transient, At: stateFixtureNow.Add(-6 * time.Second)},
	}
	attempting := ledgerapi.AdminCall{
		ID: "22", ProcessStart: callsProcessStart, Start: stateFixtureNow.Add(-2 * time.Second), Ingress: "chat", CallKind: "chat", Stream: true, Protocol: "openai", Model: "m", ServedModel: "m",
		Account: "a2", Phase: ledgerapi.PhaseAttempting, Attempts: 1, Stats: &contract.CallStats{Version: 1}, Usage: contract.Usage{"tokens": {Value: 7, Source: contract.SourceEstimated}},
	}
	return []ledgerapi.AdminCallDetail{
		{Call: waiting, Detail: true, Attempts: []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Adapter: "up", Model: "m", UpstreamModel: "m", Admission: contract.AdmissionImmediate, Start: stateFixtureNow.Add(-25 * time.Second), Sent: true, End: contract.AttemptFailure, Status: 429, Category: contract.Transient}}, Waits: []ledgerapi.AdminWait{{Stage: contract.WaitRound, Account: "a1", Start: stateFixtureNow.Add(-5 * time.Second)}}},
		{Call: attempting, Detail: false},
	}
}

type callEventTable struct {
	events       map[string][]ledgerapi.CallEvent
	undetermined map[string]bool
}

func (t callEventTable) of(start time.Time, id string, detail bool) ledgerapi.CallEvents {
	item := ledgerapi.CallEvents{Key: ledgerapi.CallKey{ProcessStart: start.UTC(), CallID: id}}
	if !detail || t.undetermined[id] {
		item.Undetermined = true
		return item
	}
	item.Events = append([]ledgerapi.CallEvent{}, t.events[id]...)
	return item
}

func (t callEventTable) holds(s ledgerapi.Summary, f ledgerapi.Filter) bool {
	item := t.of(s.Record.ProcessStart, s.Record.CallID, true)
	if item.Undetermined {
		return false
	}
	if f.Event == "none" {
		return len(item.Events) == 0
	}
	for _, e := range item.Events {
		if (f.Event == "" || e.ID == f.Event) && (f.EventImpact == "" || e.Impact == f.EventImpact) {
			return true
		}
	}
	return false
}

func (t callEventTable) rows(req ledgerapi.Request, res ledgerapi.Result) ledgerapi.Result {
	if !req.WithEvents {
		return res
	}
	res.CallEvents = make([]ledgerapi.CallEvents, len(res.Calls))
	for i, s := range res.Calls {
		res.CallEvents[i] = t.of(s.Record.ProcessStart, s.Record.CallID, true)
	}
	return res
}

func callsLedger(summaries []ledgerapi.Summary) LedgerQuery {
	return callsEventLedger(summaries, callEventTable{})
}

func callsEventLedger(summaries []ledgerapi.Summary, table callEventTable) LedgerQuery {
	return func(_ context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if !req.WithEvents && (req.Filter.Event != "" || req.Filter.EventImpact != "") {
			return ledgerapi.Result{}, errors.New("fixture ledger: event filter without derivation")
		}
		switch req.Kind {
		case "status":
			return ledgerapi.Result{Status: ledgerapi.Status{Ready: true}}, nil
		case ledgerapi.KindCallEvents:
			if q.Inflight == nil {
				return ledgerapi.Result{}, errors.New("fixture ledger: no in-flight snapshot")
			}
			var out ledgerapi.Result
			for _, d := range q.Inflight.Calls {
				out.CallEvents = append(out.CallEvents, table.of(d.Call.ProcessStart, d.Call.ID, d.Detail))
			}
			return out, nil
		case "call":
			for _, s := range summaries {
				if s.Record.CallID == req.CallID && ((!req.ProcessGiven && req.ProcessStart.IsZero()) || req.ProcessStart.Equal(s.Record.ProcessStart)) {
					rec := s.Record
					return table.rows(req, ledgerapi.Result{Record: &rec, Calls: []ledgerapi.Summary{s}}), nil
				}
			}
			return ledgerapi.Result{}, nil
		}
		var matched []ledgerapi.Summary
		for _, s := range summaries {
			if fixtureMatch(s, req.Filter) && fixtureCostMatch(s, req) && (!req.WithEvents || table.holds(s, req.Filter)) {
				matched = append(matched, s)
			}
		}
		if req.Kind == "stats" {
			return statsFromSummaries(matched, ledgerapi.Request{Window: req.Window, Dimension: req.Dimension, Currency: req.Currency}), nil
		}
		fixtureCostSort(matched, req)
		from := min(req.Offset, len(matched))
		page := matched[from:min(from+req.Limit, len(matched))]
		return table.rows(req, ledgerapi.Result{Window: ledgerapi.Window{From: req.Window.From, Until: req.Window.Until}, Calls: page, Total: len(matched)}), nil
	}
}

func withRowEvents(req ledgerapi.Request, res ledgerapi.Result) ledgerapi.Result {
	return callEventTable{}.rows(req, res)
}

func fixtureEventTable() callEventTable {
	return callEventTable{
		events: map[string][]ledgerapi.CallEvent{
			"17": {{ID: eventOne, Impact: ledgerapi.ImpactAbsorbed}},
			"19": {{ID: eventTwo, Impact: ledgerapi.ImpactUnsaved}, {ID: eventOne, Impact: ledgerapi.ImpactUnsaved}},
			"21": {{ID: eventTwo, Impact: ledgerapi.ImpactMoved}},
			"24": {{ID: eventTwo, Impact: ledgerapi.ImpactMoved}, {ID: eventOne, Impact: ledgerapi.ImpactStillWaiting}},
		},
		undetermined: map[string]bool{"22": true},
	}
}

func checkedEventLedger(summaries []ledgerapi.Summary, table callEventTable, config func() ledgerapi.EventConfig, details []ledgerapi.AdminCallDetail) LedgerQuery {
	inner := callsEventLedger(summaries, table)
	return func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		derived := req.Kind == ledgerapi.KindCallEvents || req.WithEvents
		switch {
		case !derived && q.Bypass():
			return ledgerapi.Result{}, errors.New("fixture ledger: a plain request carried a query context")
		case !derived:
			return inner(ctx, q, req)
		case q.EventConfig == nil || !reflect.DeepEqual(*q.EventConfig, config()):
			return ledgerapi.Result{}, errors.New("fixture ledger: the event configuration is not the one in force")
		case q.Inflight == nil || !q.Now.Equal(stateFixtureNow) || !q.ProcessStart.Equal(callsProcessStart):
			return ledgerapi.Result{}, errors.New("fixture ledger: incomplete query context")
		case q.EventConfig.InFlight && !reflect.DeepEqual(q.Inflight.Calls, details) || !q.EventConfig.InFlight && len(q.Inflight.Calls) != 0:
			return ledgerapi.Result{}, errors.New("fixture ledger: the in-flight snapshot is not the one the backend holds")
		case req.WithEvents && req.Kind != "call" && req.Filter.Event == "" && req.Filter.EventImpact == "":
			return ledgerapi.Result{}, errors.New("fixture ledger: events derived without an event condition")
		}
		return inner(ctx, q, req)
	}
}

func callsFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	h, key, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	cb := &callsBackend{backend: b, measures: callsMeasures, start: callsProcessStart}
	cfg := CallsConfig{Location: time.UTC}
	all := []ledgerapi.Summary{recoveredSummary(), firstTrySummary(), exhaustedSummary()}
	switch strings.TrimPrefix(name, "calls_") {
	case "ended", "detail_ended":
		cfg.Ledger = callsLedger(all)
	case "empty", "detail_not_found":
		cfg.Ledger = callsLedger(nil)
	case "running", "detail_running":
		cb.details = runningDetails()
		cfg.Ledger = callsLedger(nil)
	case "sources":
		cfg.Ledger = sourcesLedger(append(all, projectSummaries()...))
	case "deadline_edges":
		cfg.Ledger = callsLedger(deadlineEdges())
	case "detail_extra":
		cfg.Ledger = callsLedger(append(all, detailExtras()...))
	case "detail_phases":
		cb.details = phaseDetails()
		cfg.Ledger = callsLedger(nil)
	case "running_exempt":
		cb.details = runningDetails()
	case "events", "events_running_off", "events_unwired":
		cb.details = append(runningDetails(), phaseDetails()...)
		config := ledgerapi.DefaultEventConfig
		if name == "calls_events_running_off" {
			config = func() ledgerapi.EventConfig {
				off := ledgerapi.DefaultEventConfig()
				off.InFlight = false
				return off
			}
		}
		cfg.Ledger = checkedEventLedger(all, fixtureEventTable(), config, cb.details)
		h.reads.Events = config
		if name == "calls_events_unwired" {
			h.reads.Events = nil
		}
	case "stats":
		cfg.Ledger = statsLedger("")
	case "stats_codes":
		cfg.Ledger = statsLedger("codes")
	case "stats_empty":
		cfg.Ledger = statsLedger("empty")
	case "stats_while_full":
		cfg.Ledger = whileFullLedger()
	case "project_stage":
		cb.details = projectStageDetails()
		cfg.Ledger = callsLedger(projectStageSummaries())
	case "pricing", "pricing_display_off":
		cb.details = runningDetails()
		cfg.Ledger = callsLedger(costedSummaries(t, nil, "k1"))
		display := configDisplay
		if name == "calls_pricing_display_off" {
			display = pricingapi.Display{Currency: "USD"}
		}
		pricedBy(&pricingtest.FakeTable{Snapshot: pricingapi.State{Display: display}}).apply(h)
	case "unavailable":
	case "not_ready":
		cfg.Ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
			return ledgerapi.Result{}, ledgerapi.ErrNotReady
		}
	case "failed":
		cfg.Ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
			return ledgerapi.Result{}, errors.New("fixture ledger failure")
		}
	default:
		t.Fatalf("unknown calls fixture %q", name)
	}
	h.backend = cb
	if h.reads.Events == nil && !strings.HasSuffix(name, "_unwired") {
		h.reads.Events = ledgerapi.DefaultEventConfig
	}
	h.setCalls(cfg)
	return h, key
}
