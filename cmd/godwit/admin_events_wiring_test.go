package main

import (
	"strings"
	"testing"
)

func TestRunAnswersEventsThroughTheRealMissingLedgerClosure(t *testing.T) {
	s := serveAdmin(t, "")
	hex := strings.Repeat("0123456789abcdef", 2)
	for _, path := range []string{"/admin/v1/events", "/admin/v1/events?period=all&kind=rate_limited", "/admin/v1/events/ev-rate_limited-1767308400000-" + hex} {
		a := s.fetch(t, "GET", path, s.bearer)
		if a.status != 503 || !strings.Contains(a.body, `"ledger_unavailable"`) {
			t.Fatalf("%s: %d %s", path, a.status, a.body)
		}
	}
	for _, path := range []string{"/admin/v1/events?kind=nope", "/admin/v1/events/ev-rate_limited-1"} {
		a := s.fetch(t, "GET", path, s.bearer)
		if a.status != 400 || !strings.Contains(a.body, `"bad_request"`) {
			t.Fatalf("%s: %d %s", path, a.status, a.body)
		}
	}
}
