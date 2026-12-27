package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var ErrLedgerUnavailable = errors.New("ledger query service is unavailable")

type LedgerQuery func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error)

type CallsConfig struct {
	Ledger   LedgerQuery
	Location *time.Location
}

type Option interface{ apply(*Handler) }

func (c WriteConfig) apply(h *Handler) { h.writes = c }

func (c CallsConfig) apply(h *Handler) {
	if c.Location == nil {
		c.Location = time.Local
	}
	h.calls = c
}

func (h *Handler) queryLedger(ctx context.Context, req ledgerapi.Request) (ledgerapi.Result, error) {
	if h.calls.Ledger == nil {
		return ledgerapi.Result{}, ErrLedgerUnavailable
	}
	return h.calls.Ledger(ctx, ledgerapi.QueryContext{}, req)
}

func (h *Handler) ledgerError(ctx context.Context, w http.ResponseWriter, err error, detail bool, now time.Time) {
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, ErrLedgerUnavailable):
		h.quiet("ledger_unavailable", now)
		writeError(w, 503, "ledger_unavailable")
	case errors.Is(err, ledgerapi.ErrNotReady):
		h.quiet("ledger_not_ready", now)
		writeError(w, 503, "ledger_not_ready")
	case detail && errors.Is(err, ledgerapi.ErrRecordRemoved):
		writeError(w, 404, "call_not_found")
	default:
		h.count("ledger_failed")
		h.log.Error("management ledger query failed", "error", err)
		writeError(w, 503, "ledger_failed")
	}
}

func (h *Handler) inflightError(ctx context.Context, w http.ResponseWriter, err error) {
	if ctx.Err() != nil {
		return
	}
	h.count("internal_error")
	h.log.Error("management in-flight read failed", "error", err)
	writeError(w, 500, "internal_error")
}
