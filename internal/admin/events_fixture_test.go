package admin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	eventOne    = "ev-rate_limited-1767308400000-0123456789abcdef0123456789abcdef"
	eventTwo    = "ev-quota_exhausted-1767310200000-fedcba9876543210fedcba9876543210"
	eventThree  = "ev-slow_first_token-1767304800000-00112233445566778899aabbccddeeff"
	eventAbsent = "ev-rate_limited-1767308400000-ffffffffffffffffffffffffffffffff"
)

var eventsEvidence = ledgerapi.HostEvidence{ObserverRecordsDropped: true, RecordDropped: 3, RecordStopDropped: 1}

func eventAt(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.UTC) }

func fixtureEvents() []ledgerapi.PoolEvent {
	return []ledgerapi.PoolEvent{
		{
			ID: eventTwo, Kind: ledgerapi.PoolEventQuota, Start: eventAt(23, 30), Accounts: []string{"a3"}, Models: []string{"m"},
			AccountSpans:  []ledgerapi.AccountSpan{{Account: "a3", Channel: ledgerapi.ChannelCooldown, Start: eventAt(23, 30)}},
			AffectedCalls: 2, Recovery: ledgerapi.RecoveryOpen, RecoversAt: time.Date(2026, 1, 2, 0, 30, 0, 0, time.UTC),
		},
		{
			ID: eventOne, Kind: ledgerapi.PoolEventRateLimit, Start: eventAt(23, 0), End: eventAt(23, 10), Accounts: []string{"a1", "a2"}, Models: []string{"m"},
			Policies: []string{"standard"}, Projects: []string{"alpha"},
			AccountSpans: []ledgerapi.AccountSpan{
				{Account: "a1", Channel: ledgerapi.ChannelCooldown, Start: eventAt(23, 0), End: eventAt(23, 5)},
				{Account: "a2", Channel: ledgerapi.ChannelCooldown, Start: eventAt(23, 5), End: eventAt(23, 10)},
			},
			AffectedCalls: 5, Recovery: ledgerapi.RecoveryOver,
		},
		{
			ID: eventThree, Kind: ledgerapi.PoolEventSlow, Start: eventAt(22, 0), End: eventAt(22, 5), Accounts: []string{"a1"}, Models: []string{"m"},
			AffectedCalls: 1, Recovery: ledgerapi.RecoveryOver,
		},
	}
}

func fixtureImpacts() map[string]*ledgerapi.EventImpact {
	events := fixtureEvents()
	return map[string]*ledgerapi.EventImpact{
		eventOne: {
			Event: events[1],
			Groups: []ledgerapi.ImpactGroup{
				{Project: "alpha", Impact: ledgerapi.ImpactAbsorbed, Policy: "standard", Calls: 2},
				{Project: "alpha", Impact: ledgerapi.ImpactUnsaved, Code: "quota_error", Policy: "standard", Calls: 1},
				{Project: "alpha", Impact: ledgerapi.ImpactUnsaved, Policy: "standard", Calls: 1},
				{Project: "none", Impact: ledgerapi.ImpactWaited, Policy: "standard", Calls: 1},
			},
			Finished: map[string]int{ledgerapi.ImpactAbsorbed: 2, ledgerapi.ImpactWaited: 1, ledgerapi.ImpactUnsaved: 2, ledgerapi.ImpactOther: 0},
			Running:  map[string]int{ledgerapi.ImpactMoved: 0, ledgerapi.ImpactStillWaiting: 0},
		},
		eventTwo: {
			Event: events[0],
			Groups: []ledgerapi.ImpactGroup{
				{Project: "alpha", Impact: ledgerapi.ImpactMoved, Policy: "standard", Calls: 1},
				{Project: "alpha", Impact: ledgerapi.ImpactStillWaiting, Policy: "standard", Calls: 1},
			},
			Finished: map[string]int{ledgerapi.ImpactAbsorbed: 0, ledgerapi.ImpactWaited: 0, ledgerapi.ImpactUnsaved: 0, ledgerapi.ImpactOther: 0},
			Running:  map[string]int{ledgerapi.ImpactMoved: 1, ledgerapi.ImpactStillWaiting: 1},
		},
	}
}

func defaultEventRequest() ledgerapi.Request {
	return ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Sort: "start", Desc: true, Limit: 100, Event: &ledgerapi.EventQuery{}}
}

type eventsLedgerFix struct {
	events  []ledgerapi.PoolEvent
	floor   time.Time
	partial bool
	want    *ledgerapi.Request
	config  ledgerapi.EventConfig
}

func (f eventsLedgerFix) check(q ledgerapi.QueryContext, req ledgerapi.Request) error {
	if !q.Now.Equal(stateFixtureNow) || q.Inflight == nil || q.EventConfig == nil || !q.ProcessStart.Equal(callsProcessStart) || q.Evidence != eventsEvidence {
		return fmt.Errorf("query context %+v", q)
	}
	if !reflect.DeepEqual(*q.EventConfig, f.config) {
		return errors.New("event config differs from the answer's")
	}
	if !f.config.InFlight && len(q.Inflight.Calls) != 0 {
		return errors.New("in-flight calls read although events.running is false")
	}
	if req.Kind == ledgerapi.KindEventImpact {
		if req.Event == nil || !reflect.DeepEqual(req, ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: req.Event.ID}}) {
			return fmt.Errorf("request %+v", req)
		}
		return nil
	}
	if f.want == nil {
		return nil
	}
	got := req
	got.Window = ledgerapi.Window{}
	if !reflect.DeepEqual(got, *f.want) {
		return fmt.Errorf("request %+v, want %+v", got, *f.want)
	}
	return nil
}

func (f eventsLedgerFix) list(req ledgerapi.Request) ledgerapi.Result {
	unbounded := req.Window.From.IsZero()
	from, until := req.Window.From, req.Window.Until
	if until.Before(from) {
		until = from
	}
	clipped := !f.floor.IsZero() && (unbounded || f.floor.After(from))
	if !unbounded && f.floor.After(from) {
		from = f.floor
	}
	out := ledgerapi.Result{Window: ledgerapi.Window{From: from, Until: until}, Partial: f.partial, Clipped: clipped, PoolEvents: []ledgerapi.PoolEvent{}}
	earliest := stateFixtureNow
	for _, e := range f.events {
		if e.Start.Before(earliest) {
			earliest = e.Start
		}
		end := e.End
		if end.IsZero() {
			end = stateFixtureNow
		}
		if (unbounded || e.Start.Before(out.Window.Until) && end.After(out.Window.From)) && eventMatches(e, req) {
			out.PoolEvents = append(out.PoolEvents, e)
		}
	}
	slices.SortStableFunc(out.PoolEvents, func(a, b ledgerapi.PoolEvent) int {
		c := eventSortTime(a, req.Sort).Compare(eventSortTime(b, req.Sort))
		if req.Desc {
			return -c
		}
		return c
	})
	if unbounded {
		out.Window.From = earliest
	}
	out.Total = len(out.PoolEvents)
	out.PoolEvents = out.PoolEvents[min(req.Offset, out.Total):min(req.Offset+req.Limit, out.Total)]
	return out
}

func eventSortTime(e ledgerapi.PoolEvent, sort string) time.Time {
	if sort != "end" {
		return e.Start
	}
	if e.End.IsZero() {
		return stateFixtureNow
	}
	return e.End
}

func eventMatches(e ledgerapi.PoolEvent, req ledgerapi.Request) bool {
	f := req.Filter
	switch {
	case req.Event != nil && len(req.Event.Kinds) != 0 && !slices.Contains(req.Event.Kinds, e.Kind):
		return false
	case f.Account != "" && !slices.Contains(e.Accounts, f.Account):
		return false
	case f.Model != "" && !slices.Contains(e.Models, f.Model):
		return false
	case f.Project != "" && !slices.Contains(e.Projects, f.Project):
		return false
	case req.Event != nil && req.Event.Ongoing != nil && *req.Event.Ongoing != e.End.IsZero():
		return false
	case f.ProjectNone:
		impact := fixtureImpacts()[e.ID]
		return impact != nil && slices.ContainsFunc(impact.Groups, func(g ledgerapi.ImpactGroup) bool { return g.Project == "none" })
	}
	return true
}

func eventsLedger(f eventsLedgerFix) LedgerQuery {
	impacts := fixtureImpacts()
	return func(_ context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if err := f.check(q, req); err != nil {
			return ledgerapi.Result{}, err
		}
		if req.Kind == ledgerapi.KindEventImpact {
			impact, ok := impacts[req.Event.ID]
			if !ok {
				return ledgerapi.Result{}, fmt.Errorf("query ledger: %w", ledgerapi.ErrEventNotFound)
			}
			return ledgerapi.Result{EventImpact: impact, Window: ledgerapi.Window{From: impact.Event.Start, Until: stateFixtureNow}, Partial: f.partial, Clipped: !f.floor.IsZero() && f.floor.After(impact.Event.Start)}, nil
		}
		return f.list(req), nil
	}
}

func eventsFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	if suffix, ok := strings.CutPrefix(name, "events_"); ok && (suffix == "unavailable" || suffix == "not_ready" || suffix == "failed") {
		h, key := callsFixture(t, "calls_"+suffix)
		h.reads.Events = func() ledgerapi.EventConfig { return ledgerapi.DefaultEventConfig() }
		return h, key
	}
	h, key, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	cb := &callsBackend{backend: b, measures: callsMeasures, start: callsProcessStart}
	f := eventsLedgerFix{events: fixtureEvents(), config: ledgerapi.DefaultEventConfig()}
	switch name {
	case "events_list":
		f.want = ptr(defaultEventRequest())
	case "events_empty":
		f.events = nil
	case "events_filtered":
		ended := false
		want := ledgerapi.Request{
			Kind: ledgerapi.KindPoolEvents, Filter: ledgerapi.Filter{Account: "a1", Model: "m"}, Sort: "end", Offset: 1, Limit: 1,
			Event: &ledgerapi.EventQuery{Kinds: []string{"rate_limited", "slow_first_token"}, Ongoing: &ended},
		}
		f.want = &want
	case "events_project_none":
		want := defaultEventRequest()
		want.Filter.ProjectNone = true
		f.want = &want
	case "events_project_name":
		want := defaultEventRequest()
		want.Filter.Project = "alpha"
		f.want = &want
	case "events_kind_repeated":
		want := defaultEventRequest()
		want.Event.Kinds = []string{"rate_limited", "rate_limited"}
		f.want = &want
	case "events_partial":
		f.partial, f.floor = true, eventAt(12, 0)
	case "events_running_off":
		f.config.InFlight = false
		cb.detailsErr = errors.New("fixture in-flight read must not happen")
		f.want = ptr(defaultEventRequest())
	case "events_output_bytes":
		f.config.Budget.OutputBytes = 1
	case "events_inflight_failed":
		cb.detailsErr = errors.New("fixture in-flight failure")
	case "events_detail":
	default:
		t.Fatalf("unknown events fixture %q", name)
	}
	h.backend = &eventsBackend{callsBackend: cb, evidence: eventsEvidence}
	h.setCalls(CallsConfig{Location: time.UTC, Ledger: eventsLedger(f)})
	h.reads.Events = func() ledgerapi.EventConfig { return f.config }
	return h, key
}
