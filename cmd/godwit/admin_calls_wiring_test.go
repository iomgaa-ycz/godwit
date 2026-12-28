package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestRunAnswersCallsThroughTheRealMissingLedgerClosure(t *testing.T) {
	s := serveAdmin(t, "")
	for _, path := range []string{"/admin/v1/calls", "/admin/v1/calls/1", "/admin/v1/calls/1@2026-01-01T00:00:00Z"} {
		a := s.fetch(t, "GET", path, s.bearer)
		if a.status != 503 || !strings.Contains(a.body, `"ledger_unavailable"`) {
			t.Fatalf("%s: %d %s", path, a.status, a.body)
		}
	}
	a := s.fetch(t, "GET", "/admin/v1/calls?segment=running", s.bearer)
	if a.status != 200 || !strings.Contains(a.body, `"rows":[]`) {
		t.Fatalf("running without a ledger: %d %s", a.status, a.body)
	}
}

func TestWrappedHostClosureErrorStillAnswersUnavailable(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	m := contract.Manifest{ID: "host-no-ledger", Slots: []string{}, Apply: func(contract.Ctx) error { return nil }}
	rt, err := pluginrt.New([]contract.Manifest{m}, g, log, ledgerapi.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	query, calls := ledgerQuery(rt), 0
	wrapped := func(ctx context.Context, qctx ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		calls++
		result, err := query(ctx, qctx, req)
		return result, fmt.Errorf("outer: %w", err)
	}
	st := store.OpenMemory()
	key := issueAdminToken(t, st)
	h := admin.New(st, false, nil, nil, nil, g, log, admin.CallsConfig{Ledger: wrapped})
	t.Cleanup(h.Close)
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/calls", nil)
	req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
	req.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 503 || !strings.Contains(w.Body.String(), `"ledger_unavailable"`) || calls != 1 {
		t.Fatalf("%d %s after %d closure calls", w.Code, w.Body, calls)
	}
}
