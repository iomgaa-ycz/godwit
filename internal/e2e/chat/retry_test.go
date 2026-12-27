package chat_test

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestRetryAfterAnUpstream503(t *testing.T) {
	t.Run("a whole answer", func(t *testing.T) {
		sample := readSample(t, "glm_nonstream.json")
		var u *upstream
		u = newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			if u.count() == 1 {
				jsonReply(w, http.StatusServiceUnavailable, body500)
				return
			}
			jsonReply(w, http.StatusOK, string(sample))
		})
		w := worldOn(t, u, options{})
		r := w.call(request(false, ""))
		if r.status != http.StatusOK || string(r.body) != string(sample) {
			t.Fatalf("status %d, body %q; want 200 and the upstream's answer", r.status, r.body)
		}
		if n := u.count(); n != 2 {
			t.Fatalf("the upstream got %d requests, want 2", n)
		}
		w.settledOnce()
		if n := len(w.m.snapshot().recorded); n != 1 {
			t.Fatalf("the meter was given usage %d times, want 1", n)
		}
		w.wantFailures()
	})

	t.Run("a stream", func(t *testing.T) {
		sample := readSample(t, "glm_stream.sse")
		var u *upstream
		u = newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			if u.count() == 1 {
				jsonReply(w, http.StatusServiceUnavailable, body500)
				return
			}
			sse(w, frames(sample)...)
		})
		w := worldOn(t, u, options{})
		r := w.call(request(true, ""))
		if r.status != http.StatusOK || string(r.body) != string(sample) {
			t.Fatalf("status %d, body differs from the sample:\n%s", r.status, r.body)
		}
		if n := u.count(); n != 2 {
			t.Fatalf("the upstream got %d requests, want 2", n)
		}

		wantTokens(t, w.settledOnce(), tokens{in: 17, out: 94})
		if n := len(w.m.snapshot().recorded); n != 1 {
			t.Fatalf("the meter was given usage %d times, want 1", n)
		}
		w.wantFailures()
	})
}

func TestNoRetryOnceTheStreamWentOut(t *testing.T) {
	fs := glmFrames(t)
	sent := []string{fs[0], fs[len(fs)-3], `data: {"error":{"message":"x","type":"server_error","code":"E9"}}` + "\n\n"}
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	if r.status != http.StatusOK {
		t.Fatalf("status %d, want 200: the head went out before the error", r.status)
	}
	if n := u.count(); n != 1 {
		t.Fatalf("the upstream got %d requests, want 1", n)
	}
	outs := w.outs.all()
	if len(outs) != 1 || outs[0].Kind != contract.OutcomeExhausted || outs[0].Reason != contract.ReasonNoSources {
		t.Fatalf("outcomes %+v, want one exhausted, no_sources (the budget was not spent)", outs)
	}
	w.wantFailures(contract.OutcomeExhausted)
}
