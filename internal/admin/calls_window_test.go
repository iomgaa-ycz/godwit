package admin

import (
	"context"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func windowLedger(earliest time.Time, summaries ...ledgerapi.Summary) func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
	return func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		from := req.Window.From
		if from.IsZero() || from.Before(earliest) {
			from = earliest
		}
		var matched []ledgerapi.Summary
		for _, s := range summaries {
			if !s.Record.At.Before(from) && s.Record.At.Before(req.Window.Until) {
				matched = append(matched, s)
			}
		}
		return ledgerapi.Result{Window: ledgerapi.Window{From: from, Until: req.Window.Until}, Calls: matched, Total: len(matched)}, nil
	}
}

func TestCallsTimeWindows(t *testing.T) {
	now := callsNow
	day := 24 * time.Hour
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	text := func(v time.Time) string { return v.UTC().Format("2006-01-02T15:04:05.000000000Z") }
	earliest := at("2025-12-01T10:00:00.5Z")
	for _, tc := range []struct {
		name, query string
		zone        *time.Location
		earliest    time.Time
		from, to    time.Time
		requested   time.Time
		period      string
		clipped     bool
	}{
		{name: "default seven days", from: now.Add(-7 * day), to: now, earliest: earliest},
		{name: "default clipped by the coverage", from: at("2026-01-01T12:00:00Z"), to: now, earliest: at("2026-01-01T12:00:00Z"), clipped: true},
		{name: "7d", query: "period=7d", from: now.Add(-7 * day), to: now, requested: now.Add(-7 * day), period: "7d", earliest: earliest},
		{name: "30d", query: "period=30d", from: now.Add(-30 * day), to: now, requested: now.Add(-30 * day), period: "30d", earliest: earliest},
		{name: "today in the injected zone", query: "period=today", zone: time.FixedZone("x", 8*3600), from: at("2026-01-01T16:00:00Z"), to: now, requested: at("2026-01-01T16:00:00Z"), period: "today", earliest: earliest},
		{name: "all with an index", query: "period=all", from: earliest, to: now, period: "all", earliest: earliest},
		{name: "all with an empty index", query: "period=all", from: now, to: now, period: "all"},
		{name: "last", query: "period=last:90m", from: now.Add(-90 * time.Minute), to: now, requested: now.Add(-90 * time.Minute), period: "last:90m", earliest: earliest},
		{name: "dates", query: "period=2026-01-01..2026-01-01", from: at("2026-01-01T00:00:00Z"), to: at("2026-01-02T00:00:00Z"), requested: at("2026-01-01T00:00:00Z"), period: "2026-01-01..2026-01-01", earliest: earliest},
		{name: "start only", query: "start_time=2026-01-01T00:00:00Z", from: at("2026-01-01T00:00:00Z"), to: now, requested: at("2026-01-01T00:00:00Z"), earliest: earliest},
		{name: "end only", query: "end_time=2026-01-01T12:00:00Z", from: now.Add(-7 * day), to: at("2026-01-01T12:00:00Z"), requested: now.Add(-7 * day), earliest: earliest},
		{name: "both", query: "start_time=2026-01-01T00:00:00Z&end_time=2026-01-01T12:00:00Z", from: at("2026-01-01T00:00:00Z"), to: at("2026-01-01T12:00:00Z"), requested: at("2026-01-01T00:00:00Z"), earliest: earliest},
		{name: "period wins", query: "period=7d&start_time=2026-01-01T00:00:00Z&end_time=2026-01-01T12:00:00Z", from: now.Add(-7 * day), to: now, requested: now.Add(-7 * day), period: "7d", earliest: earliest},
		{name: "end after the answer instant", query: "end_time=2026-02-01T00:00:00Z", from: now.Add(-7 * day), to: now, requested: now.Add(-7 * day), earliest: earliest},
		{name: "partly before the coverage", query: "start_time=2025-11-01T00:00:00Z", from: earliest, to: now, requested: at("2025-11-01T00:00:00Z"), earliest: earliest, clipped: true},
		{name: "entirely before the coverage", query: "start_time=2025-11-01T00:00:00Z&end_time=2025-11-02T00:00:00Z", from: earliest, to: at("2025-11-02T00:00:00Z"), requested: at("2025-11-01T00:00:00Z"), earliest: earliest, clipped: true},
		{name: "end only before the coverage", query: "end_time=2026-01-01T00:00:00.123100Z", from: at("2026-01-01T00:00:00.123900Z"), to: at("2026-01-01T00:00:00.123100Z"), requested: now.Add(-7 * day), earliest: at("2026-01-01T00:00:00.123900Z"), clipped: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCallsRig(t, now)
			if tc.zone != nil {
				r.h.calls.Location = tc.zone
			}
			r.ledger = windowLedger(tc.earliest)
			path := "/admin/v1/calls"
			if tc.query != "" {
				path += "?" + tc.query
			}
			code, body := r.get(path)
			if code != 200 {
				t.Fatalf("%d %v", code, body)
			}
			w := objectAt(t, body["window"])
			if w["from"] != text(tc.from) || w["to"] != text(tc.to) || w["clipped"] != tc.clipped {
				t.Fatalf("window %v want from %s to %s clipped %v", w, text(tc.from), text(tc.to), tc.clipped)
			}
			if (tc.requested.IsZero() && w["requested_from"] != nil) || (!tc.requested.IsZero() && w["requested_from"] != text(tc.requested)) {
				t.Fatalf("requested_from %v want %v", w["requested_from"], tc.requested)
			}
			if (tc.period == "" && w["period"] != nil) || (tc.period != "" && w["period"] != tc.period) {
				t.Fatalf("period %v want %q", w["period"], tc.period)
			}
			if tc.from.After(tc.to) && len(listAt(t, body["rows"])) != 0 {
				t.Fatal("inverted window returned rows")
			}
			if body["total"] != float64(0) && tc.from.After(tc.to) {
				t.Fatal("inverted window has a total")
			}
		})
	}
}

func TestCallsSubMillisecondWindowKeepsNanosecondEnds(t *testing.T) {
	s := recoveredSummary()
	s.Record.At = time.Date(2026, 1, 1, 0, 0, 0, 123500000, time.UTC)
	r := newCallsRig(t, callsNow)
	r.ledger = windowLedger(time.Time{}, s)
	code, body := r.get("/admin/v1/calls?start_time=2026-01-01T00:00:00.123100Z&end_time=2026-01-01T00:00:00.123900Z")
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	w := objectAt(t, body["window"])
	if w["from"] != "2026-01-01T00:00:00.123100000Z" || w["to"] != "2026-01-01T00:00:00.123900000Z" || w["clipped"] != false {
		t.Fatalf("window %v", w)
	}
	if got := r.lastRequest().Window; got.From.Nanosecond() != 123100000 || got.Until.Nanosecond() != 123900000 {
		t.Fatalf("request window truncated: %+v", got)
	}
	if len(listAt(t, body["rows"])) != 1 || body["total"] != float64(1) {
		t.Fatalf("rows %v", body["rows"])
	}
}

func TestCallsFutureStartAndRunningWindow(t *testing.T) {
	r := newCallsRig(t, callsNow)
	r.be.details = runningDetails()
	for _, query := range []string{"start_time=2026-02-01T00:00:00Z", "period=2027-01-01..2027-01-02"} {
		wantCode(t, request(t, r.h, r.key, "GET", "/admin/v1/calls?"+query, "", nil), 400, "bad_request")
	}
	code, body := r.get("/admin/v1/calls?segment=running")
	w := objectAt(t, body["window"])
	if code != 200 || w["from"] != "2026-01-02T00:00:00.123456789Z" || w["to"] != w["from"] || w["period"] != nil || w["requested_from"] != nil || w["clipped"] != false {
		t.Fatalf("running window %d %v", code, w)
	}
}
