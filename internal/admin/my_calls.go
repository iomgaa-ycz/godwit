package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type myCallsAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	Window myWindow    `json:"window"`
	Total  int         `json:"total"`
	Offset int         `json:"offset"`
	Limit  int         `json:"limit"`
	Rows   []myCallRow `json:"rows"`
}

type myWindow struct {
	From          string  `json:"from"`
	To            string  `json:"to"`
	RequestedFrom *string `json:"requested_from"`
	Period        *string `json:"period"`
	Clipped       bool    `json:"clipped"`
}

func myWindowOf(w windowJSON) myWindow {
	return myWindow(w)
}

var errNotOwned = errors.New("the named entity is not the caller's own")

func (h *Handler) ownCalls(ctx context.Context, who principal, f ledgerapi.Filter, now time.Time) (ledgerapi.Filter, error) {
	f.KeyIDs = h.ownKeyIDs(who.user.ID)
	if f.KeyID != "" && !wantKeySet(f.KeyIDs, f.KeyID) {
		return f, errNotOwned
	}
	if f.Project == "" || h.mayUseProject(who, f.Project) {
		return f, nil
	}
	past := ledgerapi.Filter{Project: f.Project, KeyIDs: f.KeyIDs}
	details, err := h.backend.AdminCallDetails(ctx, now)
	if err != nil {
		return f, fmt.Errorf("in-flight calls: %w", err)
	}
	if slices.ContainsFunc(details, func(d ledgerapi.AdminCallDetail) bool { return runningMatches(d, past, "", now) }) {
		return f, nil
	}
	recorded, err := h.queryLedger(ctx, ledgerapi.Request{Kind: "calls", Filter: past, Limit: 1})
	switch {
	case errors.Is(err, ErrLedgerUnavailable):
		return f, errNotOwned
	case err != nil:
		return f, &ownLedgerError{err}
	case recorded.Total == 0:
		return f, errNotOwned
	}
	return f, nil
}

type ownLedgerError struct{ err error }

func (e *ownLedgerError) Error() string { return "own call history: " + e.err.Error() }

func (e *ownLedgerError) Unwrap() error { return e.err }

func (h *Handler) refuseOwnCalls(ctx context.Context, w http.ResponseWriter, err error, now time.Time) {
	var history *ownLedgerError
	switch {
	case errors.Is(err, errNotOwned):
		writeError(w, 404, "not_found")
	case errors.As(err, &history):
		h.ledgerError(ctx, w, history.err, false, now)
	default:
		h.inflightError(ctx, w, err)
	}
}

func (h *Handler) readMyCalls(w http.ResponseWriter, r *http.Request, args routeArgs) {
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
	filter, err := h.ownCalls(ctx, args.who, q.filter, now)
	if err != nil {
		h.refuseOwnCalls(ctx, w, err, now)
		return
	}
	q.filter = filter
	if q.running {
		h.readMyRunningCalls(ctx, w, args.who, q, now, display)
		return
	}
	result, err := h.queryLedger(ctx, ledgerapi.Request{
		Kind: "calls", Window: ledgerapi.Window{From: q.window.from, Until: q.window.until}, UntilGiven: true, Filter: q.filter,
		Sort: q.sort, Desc: q.desc, Offset: q.offset, Limit: q.limit, Measure: q.measure, Currency: display.Currency,
	})
	if err != nil {
		h.ledgerError(ctx, w, err, false, now)
		return
	}
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	scope := h.memberScope(args.who)
	answer := myCallsAnswer{SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(display), Window: myWindowOf(q.window.answer(result.Window.From, result.Window.Until, now)), Total: result.Total, Offset: q.offset, Limit: q.limit, Rows: make([]myCallRow, len(result.Calls))}
	for i, s := range result.Calls {
		answer.Rows[i] = scope.callRow(b.ended(s))
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}

func (h *Handler) readMyRunningCalls(ctx context.Context, w http.ResponseWriter, who principal, q callQuery, now time.Time, display pricingapi.Display) {
	details, err := h.backend.AdminCallDetails(ctx, now)
	if err != nil {
		h.inflightError(ctx, w, err)
		return
	}
	own := slices.DeleteFunc(slices.Clone(details), func(d ledgerapi.AdminCallDetail) bool { return !runningMatches(d, q.filter, q.phase, now) })
	sortRunning(own, q.sort, q.desc, now)
	from := min(q.offset, len(own))
	page := own[from:min(from+q.limit, len(own))]
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	scope := h.memberScope(who)
	answer := myCallsAnswer{SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(display), Window: myWindow{From: snapshotTime(now), To: snapshotTime(now)}, Total: len(own), Offset: q.offset, Limit: q.limit, Rows: make([]myCallRow, len(page))}
	for i, d := range page {
		answer.Rows[i] = scope.callRow(b.running(d))
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}

func (h *Handler) readMyCall(w http.ResponseWriter, r *http.Request, args routeArgs) {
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
	own := h.ownKeyIDs(args.who.user.ID)
	for _, d := range details {
		if d.Call.ID != id || !wantKeySet(own, d.Call.KeyID) || given && !start.Equal(h.backend.ProcessStart()) {
			continue
		}
		if b, ok := h.rowBuilder(ctx, now, display); ok {
			writeJSONUnlessCancelled(ctx, w, 200, h.memberScope(args.who).callDetail(b.runningDetail(d, nil)))
		}
		return
	}
	summary, err := h.ownFinishedCall(ctx, own, id, start, given)
	switch {
	case errors.Is(err, errNotOwned), errors.Is(err, ledgerapi.ErrRecordRemoved):
		if ctx.Err() == nil {
			writeError(w, 404, "not_found")
		}
		return
	case err != nil:
		h.ledgerError(ctx, w, err, false, now)
		return
	}
	if b, ok := h.rowBuilder(ctx, now, display); ok {
		writeJSONUnlessCancelled(ctx, w, 200, h.memberScope(args.who).callDetail(b.endedDetail(summary)))
	}
}

func (h *Handler) ownFinishedCall(ctx context.Context, own *[]string, id string, start time.Time, given bool) (ledgerapi.Summary, error) {
	found, err := h.queryLedger(ctx, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{CallID: id, KeyIDs: own}, Sort: "start", Desc: true, Limit: 500})
	if err != nil {
		return ledgerapi.Summary{}, err
	}
	i := slices.IndexFunc(found.Calls, func(s ledgerapi.Summary) bool { return !given || s.Record.ProcessStart.Equal(start) })
	if i < 0 {
		return ledgerapi.Summary{}, errNotOwned
	}
	result, err := h.queryLedger(ctx, ledgerapi.Request{Kind: "call", CallID: id, ProcessStart: found.Calls[i].Record.ProcessStart, ProcessGiven: true})
	if err != nil {
		return ledgerapi.Summary{}, err
	}
	if result.Record == nil || len(result.Calls) != 1 || result.Record.Call == nil || !wantKeySet(own, result.Record.Call.KeyID) {
		return ledgerapi.Summary{}, errNotOwned
	}
	return recordedCall(result), nil
}
