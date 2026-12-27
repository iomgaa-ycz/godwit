package engine

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

func TestOpenStreamFailureBeforeHeadersWritesWholeOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.in.openErr = errors.New("cannot open")
			f.in.openBefore = func(w http.ResponseWriter) { w.Header().Set("Content-Type", "text/event-stream") }
			f.in.own = map[string]string{"Content-Type": "application/json"}
		})
		defer f.stop()
		rec := f.serve(true)
		wantHeaders(t, rec.Result().Header, map[string]string{"X-Godwit-Outcome": "internal_error"}, "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account")
		if rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", rec.Header().Get("Content-Type"))
		}
		if rec.Code != http.StatusInternalServerError || !strings.HasPrefix(rec.Body.String(), "rebuilt:") {
			t.Fatalf("response = %d %q, want 500 and whole error", rec.Code, rec.Body.String())
		}
	})
}

func TestOpenStreamFailureAfterHeadersWritesNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.in.openErr = errors.New("cannot open")
			f.in.openBefore = func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
			}
		})
		defer f.stop()
		rec := f.serve(true)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("response = %d %v %q", rec.Code, rec.Header(), rec.Body.String())
		}
		if f.j.count("ingress.WriteOutcome") != 0 || f.j.count("ingress.Fail") != 0 {
			t.Fatalf("wrote after opening failed: %v", f.j.all())
		}
	})
}
