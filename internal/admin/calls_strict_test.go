package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestCallsExplicitZeroProcessStartIsNotABareId(t *testing.T) {
	for _, path := range []string{"17@0001-01-01T00:00:00Z", "21@0001-01-01T00:00:00Z", "21@0001-01-01T00:00:00.000000000Z"} {
		r := newCallsRig(t, callsNow)
		r.be.details = runningDetails()
		r.ledger = callsLedger([]ledgerapi.Summary{recoveredSummary()})
		wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls/"+path, "", nil), 404, "call_not_found")
	}
	r := newCallsRig(t, callsNow)
	r.ledger = callsLedger([]ledgerapi.Summary{recoveredSummary()})
	request(t, r.h, r.key, "GET", "/admin/v1/calls/17@0001-01-01T00:00:00Z", "", nil)
	if got := r.lastRequest(); !got.ProcessGiven || !got.ProcessStart.IsZero() {
		t.Fatalf("the explicit qualifier was lost: %+v", got)
	}
	request(t, r.h, r.key, "GET", "/admin/v1/calls/17", "", nil)
	if got := r.lastRequest(); got.ProcessGiven {
		t.Fatalf("a bare id carried a qualifier: %+v", got)
	}
}

func TestCallsExplicitTimesAreCheckedBeforeAnyRead(t *testing.T) {
	for _, query := range []string{
		"start_time=2026-01-01T1:00:00Z",
		"start_time=2026-01-01T00:00:00,2Z",
		"start_time=2026-01-01T00:00:00%2B00:60",
		"start_time=2026-01-01T24:00:00Z",
		"end_time=2026-01-01T00:00:60Z",
		"start_time=2026-01-01T00:00:00z",
		"start_time=2026-01-01%2000:00:00Z",
		"start_time=2026-01-01T00:00:00.Z",
		"start_time=2026-01-01T00:00:00.1234567890Z",
		"period=7d&start_time=2027-01-01T00:00:00Z",
		"period=7d&start_time=2026-01-01T1:00:00Z",
		"period=7d&end_time=2026-01-01T00:00:00,2Z",
		"period=7d&start_time=2026-01-02T00:00:00Z&end_time=2026-01-01T00:00:00Z",
		"period=all&start_time=2999-01-01T00:00:00Z",
		"end_time=2025-12-20T00:00:00Z",
		"period=7d&end_time=2025-12-20T00:00:00Z",
		"period=all&end_time=2025-12-26T00:00:00Z",
		"end_time=2025-12-26T00:00:00.123456789Z",
		"period=7d&end_time=2025-12-26T00:00:00.123456789Z",
		"period=all&end_time=2025-12-26T00:00:00.123456789Z",
	} {
		r := newCallsRig(t, callsNow)
		wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls?"+query, "", nil), 400, "bad_request")
		if ledger, engine := r.calls(); ledger != 0 || engine != 0 {
			t.Fatalf("%s: %d ledger and %d in-flight reads", query, ledger, engine)
		}
	}
}

func TestCallsExplicitZeroStartIsEchoedAndClipped(t *testing.T) {
	r := newCallsRig(t, callsNow)
	r.ledger = windowLedger(callsAt(0))
	code, body := r.get("/admin/v1/calls?start_time=0001-01-01T00:00:00Z")
	w := objectAt(t, body["window"])
	if code != 200 || w["requested_from"] != "0001-01-01T00:00:00.000000000Z" || w["clipped"] != true || w["period"] != nil {
		t.Fatalf("%d %v", code, w)
	}
	code, body = r.get("/admin/v1/calls?period=all")
	w = objectAt(t, body["window"])
	if code != 200 || w["requested_from"] != nil || w["clipped"] != false {
		t.Fatalf("%d %v", code, w)
	}
}

func TestCallsCancellationDuringTheMeasureReadWritesNothing(t *testing.T) {
	for _, tc := range []struct {
		path    string
		running bool
	}{
		{"/admin/v1/calls", false},
		{"/admin/v1/calls?segment=running", true},
		{"/admin/v1/calls/17", false},
		{"/admin/v1/calls/21", true},
	} {
		r := newCallsRig(t, callsNow)
		r.ledger = callsLedger([]ledgerapi.Summary{recoveredSummary()})
		if tc.running {
			r.be.details = runningDetails()
		}
		ctx, cancel := context.WithCancel(t.Context())
		r.be.onMeasures = cancel
		req := httptest.NewRequestWithContext(ctx, "GET", tc.path, nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		req.Header.Set("Authorization", "Bearer "+r.key)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		if w.Body.Len() != 0 {
			t.Fatalf("%s: wrote %d bytes after the cancellation: %s", tc.path, w.Body.Len(), w.Body)
		}
	}
}

func TestCallsUnrepresentableInstantsAreRejectedBeforeTheLedger(t *testing.T) {
	for _, query := range []string{
		"start_time=0000-01-01T00:00:00%2B00:01",
		"start_time=0000-01-01T00:00:00%2B23:59&end_time=0001-01-01T00:00:00Z",
		"period=0000-01-01..0000-01-02",
		"period=9999-12-31..9999-12-31",
	} {
		r := newCallsRig(t, callsNow)
		r.h.calls.Location = time.FixedZone("x", 8*3600)
		r.ledger = func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
			if _, err := json.Marshal(req); err != nil {
				return ledgerapi.Result{}, fmt.Errorf("marshal: %w", err)
			}
			return ledgerapi.Result{}, nil
		}
		wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls?"+query, "", nil), 400, "bad_request")
		if ledger, engine := r.calls(); ledger != 0 || engine != 0 {
			t.Fatalf("%s: %d ledger and %d in-flight reads", query, ledger, engine)
		}
	}
}

func TestCallsEmptyCoverageKeepsTheRequestedEnd(t *testing.T) {
	r := newCallsRig(t, callsNow)
	r.ledger = windowLedger(time.Time{})
	code, body := r.get("/admin/v1/calls?start_time=0001-01-01T00:00:00Z&end_time=2020-01-01T00:00:00Z")
	w := objectAt(t, body["window"])
	if code != 200 || w["from"] != "2020-01-01T00:00:00.000000000Z" || w["to"] != w["from"] {
		t.Fatalf("%d %v", code, w)
	}
}

func TestHTTPStatusesOutsideTheRangeProjectToNull(t *testing.T) {
	for n, want := range map[int]bool{0: false, 99: false, 100: true, 429: true, 599: true, 600: false, 999: false} {
		if got := intOrNull(n) != nil; got != want {
			t.Errorf("status %d: present %v want %v", n, got, want)
		}
	}
}

func TestCallsZeroEndIsCarriedAsAGivenEnd(t *testing.T) {
	for _, end := range []string{"0001-01-01T00:00:00Z", "0001-01-01T01:00:00%2B01:00"} {
		r := newCallsRig(t, callsNow)
		r.ledger = windowLedger(time.Time{})
		code, body := r.get("/admin/v1/calls?start_time=0000-12-31T00:00:00Z&end_time=" + end)
		w := objectAt(t, body["window"])
		if code != 200 || w["to"] != "0001-01-01T00:00:00.000000000Z" || len(listAt(t, body["rows"])) != 0 {
			t.Fatalf("%s: %d %v", end, code, body)
		}
		if got := r.lastRequest(); !got.UntilGiven || !got.Window.Until.IsZero() {
			t.Fatalf("%s: the zero end was lost: %+v", end, got)
		}
	}
}

func TestCallsCancelledRequestsNeverCountAReadFailure(t *testing.T) {
	for _, path := range []string{"/admin/v1/calls", "/admin/v1/calls?segment=running&event=" + eventOne, "/admin/v1/calls/21", "/admin/v1/calls/17"} {
		for _, cancelled := range []bool{true, false} {
			r := newCallsRig(t, callsNow)
			r.be.details = runningDetails()
			ctx, cancel := context.WithCancel(t.Context())
			r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
				if cancelled {
					cancel()
				}
				return ledgerapi.Result{}, errors.New("ledger read failed")
			}
			req := httptest.NewRequestWithContext(ctx, "GET", path, nil)
			req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
			req.Header.Set("Authorization", "Bearer "+r.key)
			w := httptest.NewRecorder()
			r.h.ServeHTTP(w, req)
			cancel()
			failures, logged := r.count("ledger_failed"), r.logs.Len() != 0
			if cancelled && (w.Body.Len() != 0 || failures != 0 || logged) {
				t.Fatalf("%s: cancelled request wrote %q, counted %d, logged %v", path, w.Body, failures, logged)
			}
			if !cancelled && (w.Code != 503 || failures != 1 || !logged) {
				t.Fatalf("%s: real read error answered %d, counted %d, logged %v", path, w.Code, failures, logged)
			}
		}
	}
}

func TestCallsCancelledDetailMissWritesNoNotFound(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		r := newCallsRig(t, callsNow)
		ctx, cancel := context.WithCancel(t.Context())
		r.ledger = func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
			if cancelled {
				cancel()
			}
			return ledgerapi.Result{}, nil
		}
		req := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/calls/17", nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		req.Header.Set("Authorization", "Bearer "+r.key)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		cancel()
		if cancelled && w.Body.Len() != 0 || !cancelled && w.Code != 404 {
			t.Fatalf("cancelled=%v: answered %d %q", cancelled, w.Code, w.Body)
		}
	}
}
