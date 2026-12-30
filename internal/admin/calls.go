package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type callsAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	Window windowJSON `json:"window"`
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Limit  int        `json:"limit"`
	Rows   []callRow  `json:"rows"`
}

var processStartPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)

func parseCallPath(text string) (id string, start time.Time, given, ok bool) {
	id, stamp, found := strings.Cut(text, "@")
	if !callIDPattern.MatchString(id) {
		return "", time.Time{}, false, false
	}
	if !found {
		return id, time.Time{}, false, true
	}
	if !processStartPattern.MatchString(stamp) {
		return "", time.Time{}, false, false
	}
	start, err := time.Parse(time.RFC3339Nano, stamp)
	return id, start.UTC(), true, err == nil
}

func eventFiltered(f ledgerapi.Filter) bool {
	return f.Event != "" || f.EventImpact != ""
}

func callEventsMatch(item *ledgerapi.CallEvents, f ledgerapi.Filter) bool {
	switch {
	case item == nil || item.Undetermined:
		return false
	case f.Event == "none":
		return len(item.Events) == 0
	}
	return slices.ContainsFunc(item.Events, func(e ledgerapi.CallEvent) bool {
		return (f.Event == "" || e.ID == f.Event) && (f.EventImpact == "" || e.Impact == f.EventImpact)
	})
}

func callKeyOf(start time.Time, id string) ledgerapi.CallKey {
	return ledgerapi.CallKey{ProcessStart: start.UTC(), CallID: id}
}

func eventsByCall(items []ledgerapi.CallEvents) map[ledgerapi.CallKey]*ledgerapi.CallEvents {
	out := make(map[ledgerapi.CallKey]*ledgerapi.CallEvents, len(items))
	for i := range items {
		out[callKeyOf(items[i].Key.ProcessStart, items[i].Key.CallID)] = &items[i]
	}
	return out
}

func alignedEvents(res ledgerapi.Result) bool {
	if len(res.CallEvents) != len(res.Calls) {
		return false
	}
	for i, s := range res.Calls {
		if k := res.CallEvents[i].Key; k.CallID != s.Record.CallID || !k.ProcessStart.Equal(s.Record.ProcessStart) {
			return false
		}
	}
	return true
}

func (h *Handler) ledgerFail(ctx context.Context, w http.ResponseWriter, detail bool, now time.Time) func(error) {
	return func(err error) { h.ledgerError(ctx, w, err, detail, now) }
}

var errEventsOutOfStep = errors.New("ledger answered events out of step with the calls")

func (h *Handler) readCalls(w http.ResponseWriter, r *http.Request, args routeArgs) {
	now, ctx := h.now(), r.Context()
	q, ok := parseCallQuery(args.query, now, h.location())
	if !ok {
		writeError(w, 400, "bad_request")
		return
	}
	display, ok := h.displayFor(w, q.filter, q.sort, now)
	if !ok {
		return
	}
	if q.running {
		h.readRunningCalls(w, r, q, now, display)
		return
	}
	req := ledgerapi.Request{
		Kind: "calls", Window: ledgerapi.Window{From: q.window.from, Until: q.window.until}, UntilGiven: true, Filter: q.filter,
		Sort: q.sort, Desc: q.desc, Offset: q.offset, Limit: q.limit, Measure: q.measure, Currency: display.Currency,
	}
	derived := eventFiltered(q.filter)
	var result ledgerapi.Result
	var cfg ledgerapi.EventConfig
	if derived {
		req.WithEvents = true
		if result, cfg, ok = h.derive(ctx, w, now, h.liveCalls(ctx, now), req, h.ledgerFail(ctx, w, false, now)); !ok {
			return
		}
		if !alignedEvents(result) {
			h.ledgerError(ctx, w, errEventsOutOfStep, false, now)
			return
		}
	} else {
		var err error
		if result, err = h.queryLedger(ctx, req); err != nil {
			h.ledgerError(ctx, w, err, false, now)
			return
		}
	}
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	answer := callsAnswer{SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(display), Window: q.window.answer(result.Window.From, result.Window.Until, now), Total: result.Total, Offset: q.offset, Limit: q.limit, Rows: make([]callRow, len(result.Calls))}
	for i, s := range result.Calls {
		answer.Rows[i] = b.ended(s)
		if derived {
			answer.Rows[i].Events = callEventsOf(&result.CallEvents[i])
		}
	}
	if derived {
		h.writeDerived(ctx, w, cfg, now, answer)
		return
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}

func (h *Handler) readRunningCalls(w http.ResponseWriter, r *http.Request, q callQuery, now time.Time, display pricingapi.Display) {
	ctx := r.Context()
	var details []ledgerapi.AdminCallDetail
	load := func() ([]ledgerapi.AdminCallDetail, error) {
		var err error
		if details, err = h.backend.AdminCallDetails(ctx, now); err != nil {
			return nil, fmt.Errorf("in-flight calls: %w", err)
		}
		return details, nil
	}
	derived := eventFiltered(q.filter)
	var cfg ledgerapi.EventConfig
	var events map[ledgerapi.CallKey]*ledgerapi.CallEvents
	if derived {
		res, c, ok := h.derive(ctx, w, now, load, ledgerapi.Request{Kind: ledgerapi.KindCallEvents, Event: &ledgerapi.EventQuery{}}, h.ledgerFail(ctx, w, false, now))
		if !ok {
			return
		}
		cfg, events = c, eventsByCall(res.CallEvents)
	} else if _, err := load(); err != nil {
		h.inflightError(ctx, w, err)
		return
	}
	matched := details[:0:0]
	for _, d := range details {
		if runningMatches(d, q.filter, q.phase, now) && (!derived || callEventsMatch(events[callKeyOf(d.Call.ProcessStart, d.Call.ID)], q.filter)) {
			matched = append(matched, d)
		}
	}
	sortRunning(matched, q.sort, q.desc, now)
	from := min(q.offset, len(matched))
	page := matched[from:min(from+q.limit, len(matched))]
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	answer := callsAnswer{SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(display), Window: windowJSON{From: snapshotTime(now), To: snapshotTime(now)}, Total: len(matched), Offset: q.offset, Limit: q.limit, Rows: make([]callRow, len(page))}
	for i, d := range page {
		answer.Rows[i] = b.running(d)
		if derived {
			answer.Rows[i].Events = callEventsOf(events[callKeyOf(d.Call.ProcessStart, d.Call.ID)])
		}
	}
	if derived {
		h.writeDerived(ctx, w, cfg, now, answer)
		return
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}

func (h *Handler) readCall(w http.ResponseWriter, r *http.Request, args routeArgs) {
	now, ctx := h.now(), r.Context()
	id, start, given, ok := parseCallPath(args.Path("id"))
	if !ok {
		writeError(w, 400, "bad_request")
		return
	}
	display := h.display(now)
	details, err := h.backend.AdminCallDetails(ctx, now)
	if err != nil {
		h.inflightError(ctx, w, err)
		return
	}
	have := func() ([]ledgerapi.AdminCallDetail, error) { return details, nil }
	for _, d := range details {
		if d.Call.ID != id || given && !start.Equal(h.backend.ProcessStart()) {
			continue
		}
		h.readRunningCall(ctx, w, now, display, d, have)
		return
	}
	result, cfg, ok := h.derive(ctx, w, now, have, ledgerapi.Request{Kind: "call", CallID: id, ProcessStart: start, ProcessGiven: given, WithEvents: true}, h.ledgerFail(ctx, w, true, now))
	if !ok {
		return
	}
	if result.Record == nil {
		if ctx.Err() == nil {
			writeError(w, 404, "call_not_found")
		}
		return
	}
	if len(result.Calls) != 1 {
		h.ledgerError(ctx, w, errors.New("ledger answered a call without its summary"), true, now)
		return
	}
	if !alignedEvents(result) {
		h.ledgerError(ctx, w, errEventsOutOfStep, true, now)
		return
	}
	if b, ok := h.rowBuilder(ctx, now, display); ok {
		detail := b.endedDetail(recordedCall(result))
		detail.Events = callEventsOf(&result.CallEvents[0])
		h.writeDerived(ctx, w, cfg, now, detail)
	}
}

func (h *Handler) readRunningCall(ctx context.Context, w http.ResponseWriter, now time.Time, display pricingapi.Display, d ledgerapi.AdminCallDetail, have func() ([]ledgerapi.AdminCallDetail, error)) {
	var events []callEvent
	var cfg ledgerapi.EventConfig
	derived := false
	if h.calls.Ledger != nil {
		qctx, ok := h.eventContext(ctx, w, now, have)
		if !ok {
			return
		}
		if cfg = *qctx.EventConfig; cfg.InFlight {
			res, err := h.calls.Ledger(ctx, qctx, ledgerapi.Request{Kind: ledgerapi.KindCallEvents, Event: &ledgerapi.EventQuery{}})
			switch {
			case err == nil:
				derived = true
				events = callEventsOf(eventsByCall(res.CallEvents)[callKeyOf(d.Call.ProcessStart, d.Call.ID)])
			case errors.Is(err, ErrLedgerUnavailable), errors.Is(err, ledgerapi.ErrNotReady):
			default:
				h.ledgerError(ctx, w, err, true, now)
				return
			}
		}
	}
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	if derived {
		h.writeDerived(ctx, w, cfg, now, b.runningDetail(d, events))
		return
	}
	writeJSONUnlessCancelled(ctx, w, 200, b.runningDetail(d, events))
}

func recordedCall(res ledgerapi.Result) ledgerapi.Summary {
	out := res.Calls[0]
	out.Record = *res.Record
	if res.Cost != nil {
		out.Cost = res.Cost
	}
	return out
}

func (h *Handler) rowBuilder(ctx context.Context, now time.Time, display pricingapi.Display) (rowBuilder, bool) {
	if ctx.Err() != nil {
		return rowBuilder{}, false
	}
	b := newRowBuilder(now, h.backend.AdminMeasures())
	b.display = display
	return b, ctx.Err() == nil
}
