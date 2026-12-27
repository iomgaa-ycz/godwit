package systemone_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/typesafesystemone"
)

func TestSuccess(t *testing.T) {
	sent := okReply(t)
	u := replying(t, http.StatusOK, sent)
	w := worldOn(t, u)
	body := okRequest(t)
	r := w.call(body)
	if r.status != http.StatusOK || !bytes.Equal(r.body, okReply(t)) {
		t.Fatalf("status %d, body %q; want 200 and the upstream's body", r.status, r.body)
	}
	if ct := r.header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type %q, want application/json", ct)
	}
	if u.count() != 1 {
		t.Fatalf("the upstream got %d requests, want 1", u.count())
	}
	if got, key := u.got(0); !bytes.Equal(got, body) || key != upKey {
		t.Fatalf("the upstream's body equal to the caller's: %t, key the account's: %t", bytes.Equal(got, body), key == upKey)
	}

	wantTokens(t, w.settledOnce(), tokens{in: 292, out: 20})
	w.wantFailures()
}

func TestUnknownKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
	}{
		{"unknown key", "sk-not-configured"},
		{"no key", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := replying(t, http.StatusOK, okReply(t))
			w := worldOn(t, u)
			r := w.send(req{body: okRequest(t), key: tc.key})
			wantError(t, r, http.StatusUnauthorized, "api_error")
			if u.count() != 0 {
				t.Fatalf("the upstream got %d requests, want 0", u.count())
			}
			w.wantFailures(contract.OutcomeRefused)
			if m := w.m.snapshot(); len(m.journal) != 0 {
				t.Fatalf("meter journal %v, want none", m.journal)
			}
		})
	}
}

func TestMalformedRequest(t *testing.T) {
	over := bytes.Repeat([]byte("a"), 16<<20+1)
	deep := append([]byte(`{"model":"jev-latest","state":`), bytes.Repeat([]byte("["), 7<<20)...)
	for _, tc := range []struct {
		name   string
		body   []byte
		status int
	}{
		{"not JSON", []byte(`this is not json`), http.StatusBadRequest},
		{"no model", []byte(`{"state":{"message":"hi"},"questions":{}}`), http.StatusBadRequest},
		{"over 16 MiB", over, http.StatusRequestEntityTooLarge},
		{"nested millions deep", deep, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := replying(t, http.StatusOK, okReply(t))
			w := worldOn(t, u)
			r := w.call(tc.body)
			wantError(t, r, tc.status, "invalid_request_error")
			if u.count() != 0 {
				t.Fatalf("the upstream got %d requests, want 0", u.count())
			}
			w.wantFailures(contract.OutcomeRefused)
		})
	}
}

func TestNestingLimitIsTheStandardLibrarys(t *testing.T) {
	for depth, status := range map[int]int{9999: http.StatusOK, 10000: http.StatusBadRequest} {
		u := replying(t, http.StatusOK, okReply(t))
		w := worldOn(t, u)
		body := append(append([]byte(`{"model":"jev-latest","state":`), bytes.Repeat([]byte("["), depth)...), append(bytes.Repeat([]byte("]"), depth), '}')...)
		if r := w.call(body); r.status != status {
			t.Fatalf("%d balanced arrays inside the request object: status %d, want %d", depth, r.status, status)
		}
	}
}

func TestUpstream400(t *testing.T) {
	u := replying(t, http.StatusBadRequest, reply400(t))
	w := worldOn(t, u)
	for i := range 2 {
		r := w.call(okRequest(t))
		if r.status != http.StatusBadRequest || !bytes.Equal(r.body, reply400(t)) {
			t.Fatalf("call %d: status %d, body %s; want 400 and the upstream's body", i+1, r.status, r.body)
		}
		if ct := r.header.Get("Content-Type"); ct != "application/json" {
			t.Fatalf("call %d: Content-Type %q, want application/json", i+1, ct)
		}
		if u.count() != i+1 {
			t.Fatalf("after call %d the upstream got %d requests", i+1, u.count())
		}
	}
	outs := w.outs.all()
	if len(outs) != 2 {
		t.Fatalf("%d outcomes written, want 2", len(outs))
	}
	for _, o := range outs {
		if o.Kind != contract.OutcomeRequestRejected || o.Message != "Noul question must have criteria or instructions: positive" ||
			o.Protocol != typesafesystemone.Protocol || !bytes.Equal(o.Raw, reply400(t)) {
			t.Fatalf("outcome %+v, want request_rejected with the detail string as message and the upstream's body as Raw", o)
		}
	}
	w.wantFailures(contract.OutcomeRequestRejected, contract.OutcomeRequestRejected)
}

func TestUpstream422NamedLikeAnUnservedModel(t *testing.T) {
	body := []byte(`{"detail":[{"type":"model_attributes_type","loc":["body","questions","is_invalid_claim","noul","criteria"],"msg":"Input should be a valid dictionary or object to extract fields from","input":"is it positive"}]}`)
	u := replying(t, http.StatusUnprocessableEntity, body)
	w := worldOn(t, u)
	for i := range 2 {
		r := w.call(okRequest(t))
		if r.status != http.StatusUnprocessableEntity || !bytes.Equal(r.body, body) {
			t.Fatalf("call %d: status %d, body %s; want 422 and the upstream's body", i+1, r.status, r.body)
		}
		if ra, ok := r.header["Retry-After"]; ok {
			t.Fatalf("call %d: Retry-After %q, want none: nothing is cooling", i+1, ra)
		}
		if u.count() != i+1 {
			t.Fatalf("after call %d the upstream got %d requests", i+1, u.count())
		}
	}
	outs := w.outs.all()
	if len(outs) != 2 {
		t.Fatalf("%d outcomes written, want 2", len(outs))
	}
	for i, o := range outs {
		const want = "questions.is_invalid_claim.noul.criteria: Input should be a valid dictionary or object to extract fields from"
		if o.Message != want {
			t.Fatalf("outcome %d: message %q, want %q", i+1, o.Message, want)
		}
	}
	w.wantFailures(contract.OutcomeRequestRejected, contract.OutcomeRequestRejected)
}

func TestUpstream401(t *testing.T) {
	u := replying(t, http.StatusUnauthorized, []byte(`{"detail":"Invalid API key"}`))
	w := worldOn(t, u)
	for i := range 2 {
		r := w.call(okRequest(t))
		wantError(t, r, http.StatusServiceUnavailable, "api_error")

		ra := r.header.Get("Retry-After")
		if ra != "1800" && (i == 0 || ra != "1799") {
			t.Fatalf("call %d: Retry-After %q, want 1800", i+1, ra)
		}
	}
	if u.count() != 1 {
		t.Fatalf("the upstream got %d requests, want 1", u.count())
	}
	w.wantFailures(contract.OutcomeExhausted, contract.OutcomeExhausted)
}

func TestRateLimitedAccountSkipped(t *testing.T) {
	const keyA1, keyA2 = "sk-upstream-a1", "sk-upstream-a2"
	sent := okReply(t)
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, key string) {
		if key == keyA1 {

			jsonReply(w, http.StatusTooManyRequests, []byte(`{"detail":"Too Many Requests"}`))
			return
		}
		jsonReply(w, http.StatusOK, sent)
	})
	w := newWorld(t, []account.Account{account1("a1", u.base(), keyA1), account1("a2", u.base(), keyA2)})
	for i := range 2 {
		r := w.call(okRequest(t))
		if r.status != http.StatusOK || !bytes.Equal(r.body, okReply(t)) {
			t.Fatalf("call %d: status %d, body %s; want 200 and the upstream's body", i+1, r.status, r.body)
		}
	}
	if u.countKey(keyA1) != 1 || u.countKey(keyA2) != 2 {
		t.Fatalf("a1 asked %d times, a2 %d; want 1 and 2", u.countKey(keyA1), u.countKey(keyA2))
	}
	w.wantFailures()
}

func TestCompletionCheckFails(t *testing.T) {
	u := replying(t, http.StatusOK, []byte(shortReply))
	w := worldOn(t, u)
	r := w.call([]byte(twoQuestions))
	msg := wantError(t, r, http.StatusUnprocessableEntity, "api_error")
	if msg != `typesafe returned no answer for question "negative"` {
		t.Fatalf("detail.message %q", msg)
	}
	w.wantFailures(contract.OutcomeResultInvalid)

	wantTokens(t, w.settledOnce(), tokens{in: 300, out: 20})
}

func TestDeadline(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
			jsonReply(w, http.StatusOK, okReply(t))
		}
	})
	w := worldOn(t, u)
	start := time.Now()
	r := w.send(req{body: okRequest(t), key: callerKey, header: map[string]string{contract.HeaderDeadline: "0.2"}})
	took := time.Since(start)
	wantError(t, r, http.StatusGatewayTimeout, "request_timed_out")
	if !strings.Contains(string(r.body), `"code":"deadline_exceeded"`) || !strings.Contains(string(r.body), `"message":"call deadline exceeded"`) || r.header.Get("X-Godwit-Outcome") != "deadline_exceeded" {
		t.Fatal(r.header, string(r.body))
	}
	if took > 5*time.Second {
		t.Fatalf("the call took %v; the 0.2-second deadline was not kept", took)
	}
	w.wantFailures(contract.OutcomeDeadline)
	w.refundedOnce()
}
