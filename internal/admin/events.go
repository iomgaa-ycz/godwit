package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var errEventOutputBytes = errors.New("event answer exceeds output_bytes")

type eventSpanView struct {
	Account   string  `json:"account"`
	Channel   string  `json:"channel"`
	StartedAt string  `json:"started_at"`
	EndedAt   *string `json:"ended_at"`
}

type eventView struct {
	ID            string          `json:"id"`
	Kind          string          `json:"kind"`
	StartedAt     string          `json:"started_at"`
	EndedAt       *string         `json:"ended_at"`
	Accounts      []string        `json:"accounts"`
	Models        []string        `json:"models"`
	AccountSpans  []eventSpanView `json:"account_spans"`
	Policies      []string        `json:"policies"`
	Projects      []string        `json:"projects"`
	AffectedCalls int             `json:"affected_calls"`
	Recovery      string          `json:"recovery"`
	RecoversAt    *string         `json:"recovers_at"`
}

type eventImpactView struct {
	Project string            `json:"project"`
	Impact  string            `json:"impact"`
	Code    *string           `json:"code"`
	Policy  string            `json:"policy"`
	Calls   int               `json:"calls"`
	Filter  map[string]string `json:"filter"`
}

type eventTotals struct {
	Absorbed      int `json:"absorbed"`
	Waited        int `json:"waited"`
	Unsaved       int `json:"unsaved"`
	Other         int `json:"other"`
	Moved         int `json:"moved"`
	StillWaiting  int `json:"still_waiting"`
	AffectedCalls int `json:"affected_calls"`
}

type eventHeader struct {
	SnapshotAt   string     `json:"snapshot_at"`
	Window       windowJSON `json:"window"`
	Partial      bool       `json:"partial"`
	EventsConfig eventsView `json:"events_config"`
}

type eventsAnswer struct {
	eventHeader
	Total  int         `json:"total"`
	Offset int         `json:"offset"`
	Limit  int         `json:"limit"`
	Events []eventView `json:"events"`
}

type eventDetail struct {
	eventHeader
	Event   eventView         `json:"event"`
	Impacts []eventImpactView `json:"impacts"`
	Totals  eventTotals       `json:"totals"`
}

func eventToView(e ledgerapi.PoolEvent) eventView {
	spans := make([]eventSpanView, len(e.AccountSpans))
	for i, s := range e.AccountSpans {
		spans[i] = eventSpanView{Account: s.Account, Channel: s.Channel, StartedAt: millisTime(s.Start), EndedAt: recordTime(s.End)}
	}
	return eventView{
		ID: e.ID, Kind: e.Kind, StartedAt: millisTime(e.Start), EndedAt: recordTime(e.End),
		Accounts: nonNilStrings(e.Accounts), Models: nonNilStrings(e.Models), AccountSpans: spans,
		Policies: nonNilStrings(e.Policies), Projects: nonNilStrings(e.Projects),
		AffectedCalls: e.AffectedCalls, Recovery: e.Recovery, RecoversAt: recordTime(e.RecoversAt),
	}
}

func eventImpactToView(id string, g ledgerapi.ImpactGroup) eventImpactView {
	filter := map[string]string{"event": id, "event_impact": g.Impact, "project": g.Project, "policy": g.Policy}
	if g.Impact == ledgerapi.ImpactMoved || g.Impact == ledgerapi.ImpactStillWaiting {
		filter["segment"] = "running"
	} else {
		filter["period"] = "all"
	}
	if g.Impact == ledgerapi.ImpactUnsaved {
		if g.Code != "" {
			filter["code"] = g.Code
		} else {
			filter["code_missing"] = "true"
		}
	}
	return eventImpactView{Project: g.Project, Impact: g.Impact, Code: textOrNull(g.Code), Policy: g.Policy, Calls: g.Calls, Filter: filter}
}

func eventTotalsOf(i *ledgerapi.EventImpact) eventTotals {
	return eventTotals{
		Absorbed: i.Finished[ledgerapi.ImpactAbsorbed], Waited: i.Finished[ledgerapi.ImpactWaited],
		Unsaved: i.Finished[ledgerapi.ImpactUnsaved], Other: i.Finished[ledgerapi.ImpactOther],
		Moved: i.Running[ledgerapi.ImpactMoved], StillWaiting: i.Running[ledgerapi.ImpactStillWaiting],
		AffectedCalls: i.Event.AffectedCalls,
	}
}

func (h *Handler) eventError(ctx context.Context, w http.ResponseWriter, err error, now time.Time) {
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, ledgerapi.ErrEventNotFound):
		writeError(w, 404, "event_not_found")
	case errors.Is(err, ledgerapi.ErrBadKind), errors.Is(err, ledgerapi.ErrBadEventID):
		writeError(w, 400, "bad_request")
	default:
		h.ledgerError(ctx, w, err, false, now)
	}
}

func (h *Handler) eventContext(ctx context.Context, w http.ResponseWriter, now time.Time, load func() ([]ledgerapi.AdminCallDetail, error)) (ledgerapi.QueryContext, bool) {
	if h.reads.Events == nil {
		h.unreadable(w)
		return ledgerapi.QueryContext{}, false
	}
	cfg := h.reads.Events()
	if h.calls.Ledger == nil {
		h.ledgerError(ctx, w, ErrLedgerUnavailable, false, now)
		return ledgerapi.QueryContext{}, false
	}
	inflight := &ledgerapi.InflightSnapshot{Calls: []ledgerapi.AdminCallDetail{}}
	if cfg.InFlight {
		details, err := load()
		if err != nil {
			h.inflightError(ctx, w, err)
			return ledgerapi.QueryContext{}, false
		}
		inflight.Calls = details
	}
	return ledgerapi.QueryContext{Now: now, Inflight: inflight, EventConfig: &cfg, ProcessStart: h.backend.ProcessStart(), Evidence: h.backend.HostEvidence()}, true
}

func (h *Handler) derive(ctx context.Context, w http.ResponseWriter, now time.Time, load func() ([]ledgerapi.AdminCallDetail, error), req ledgerapi.Request, onError func(error)) (ledgerapi.Result, ledgerapi.EventConfig, bool) {
	qctx, ok := h.eventContext(ctx, w, now, load)
	if !ok {
		return ledgerapi.Result{}, ledgerapi.EventConfig{}, false
	}
	res, err := h.calls.Ledger(ctx, qctx, req)
	if err != nil {
		onError(err)
		return res, *qctx.EventConfig, false
	}
	return res, *qctx.EventConfig, true
}

func (h *Handler) liveCalls(ctx context.Context, now time.Time) func() ([]ledgerapi.AdminCallDetail, error) {
	return func() ([]ledgerapi.AdminCallDetail, error) { return h.backend.AdminCallDetails(ctx, now) }
}

func (h *Handler) queryEvents(ctx context.Context, w http.ResponseWriter, now time.Time, req ledgerapi.Request) (ledgerapi.Result, ledgerapi.EventConfig, bool) {
	return h.derive(ctx, w, now, h.liveCalls(ctx, now), req, func(err error) { h.eventError(ctx, w, err, now) })
}

func (h *Handler) writeDerived(ctx context.Context, w http.ResponseWriter, cfg ledgerapi.EventConfig, now time.Time, answer any) {
	b, err := json.Marshal(answer)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		writeJSON(w, 200, answer)
		return
	}
	if len(b) > cfg.Budget.OutputBytes {
		h.ledgerError(ctx, w, fmt.Errorf("%w: %d bytes, limit %d", errEventOutputBytes, len(b), cfg.Budget.OutputBytes), false, now)
		return
	}
	if err := sendBody(w, 200, "application/json", append(b, '\n')); err != nil {
		h.log.Debug("management response write failed")
	}
}

func (h *Handler) readEvents(w http.ResponseWriter, r *http.Request, args routeArgs) {
	now, ctx := h.now(), r.Context()
	q, ok := parseEventQuery(args.query, now, h.location())
	if !ok {
		writeError(w, 400, "bad_request")
		return
	}
	res, cfg, ok := h.queryEvents(ctx, w, now, q.request)
	if !ok {
		return
	}
	window := q.window.answer(res.Window.From, res.Window.Until, now)
	window.Clipped = res.Clipped
	answer := eventsAnswer{
		eventHeader: eventHeader{SnapshotAt: snapshotTime(now), Window: window, Partial: res.Partial, EventsConfig: eventsJSON(cfg)},
		Total:       res.Total, Offset: q.offset, Limit: q.limit, Events: make([]eventView, len(res.PoolEvents)),
	}
	for i, e := range res.PoolEvents {
		answer.Events[i] = eventToView(e)
	}
	h.writeDerived(ctx, w, cfg, now, answer)
}

func (h *Handler) readEvent(w http.ResponseWriter, r *http.Request, args routeArgs) {
	now, ctx := h.now(), r.Context()
	id := args.Path("id")
	if !validEventID(id) {
		writeError(w, 400, "bad_request")
		return
	}
	res, cfg, ok := h.queryEvents(ctx, w, now, ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: id}})
	if !ok {
		return
	}
	if res.EventImpact == nil {
		h.ledgerError(ctx, w, errors.New("ledger returned no event impact"), false, now)
		return
	}
	impact := res.EventImpact
	answer := eventDetail{
		eventHeader: eventHeader{
			SnapshotAt: snapshotTime(now), Partial: res.Partial, EventsConfig: eventsJSON(cfg),
			Window: windowJSON{From: snapshotTime(res.Window.From), To: snapshotTime(res.Window.Until), Clipped: res.Clipped},
		},
		Event: eventToView(impact.Event), Impacts: make([]eventImpactView, len(impact.Groups)), Totals: eventTotalsOf(impact),
	}
	for i, g := range impact.Groups {
		answer.Impacts[i] = eventImpactToView(id, g)
	}
	h.writeDerived(ctx, w, cfg, now, answer)
}
