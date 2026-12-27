package systemone_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

var upHeaders = map[string]string{
	"X-Request-Id":                   "req-up-1",
	"x-typesafe-request-id":          "ts-up-1",
	"Retry-After":                    "3",
	"x-ratelimit-remaining-requests": "99",
	"Set-Cookie":                     "sid=up-1; Path=/",
	"Server":                         "fake-upstream/1",
	"X-Godwit-Call-Id":               "forged",
	"X-Godwit-Policy":                "forged",
	"X-Godwit-Model":                 "forged",
	"X-Godwit-Upstream-Model":        "forged",
	"X-Godwit-Account":               "forged",
	"X-Godwit-Outcome":               "forged",
	"X-Godwit-Trace-Request-Id":      "forged",
}

func withUpHeaders(t *testing.T, status int, body []byte) *upstream {
	t.Helper()
	return newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		for k, v := range upHeaders {
			w.Header().Set(k, v)
		}
		jsonReply(w, status, body)
	})
}

func wantHeaders(t *testing.T, h http.Header, all bool) {
	t.Helper()
	for name, want := range map[string]string{
		"X-Request-Id": "req-up-1", "X-Typesafe-Request-Id": "ts-up-1", "Retry-After": "3",
	} {
		if got := h.Values(name); len(got) != 1 || got[0] != want {
			t.Errorf("%s is %q, want [%q]", name, got, want)
		}
	}
	rate := h.Values("X-Ratelimit-Remaining-Requests")
	switch {
	case all && (len(rate) != 1 || rate[0] != "99"):
		t.Errorf("X-Ratelimit-Remaining-Requests is %q, want [99] with every header forwarded", rate)
	case !all && len(rate) != 0:
		t.Errorf("X-Ratelimit-Remaining-Requests is %q, want none by default", rate)
	}
	for _, name := range []string{"Set-Cookie", "Server"} {
		if got := h.Values(name); len(got) != 0 {
			t.Errorf("%s is %q, want none", name, got)
		}
	}
}

func TestResponseHeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   func(*testing.T) []byte
		kind   contract.OutcomeKind
	}{
		{"result", http.StatusOK, okReply, ""},
		{"request rejected", http.StatusBadRequest, reply400, contract.OutcomeRequestRejected},
	} {
		for _, all := range []bool{false, true} {
			name := tc.name + ", whitelist"
			if all {
				name = tc.name + ", all headers"
			}
			t.Run(name, func(t *testing.T) {
				u := withUpHeaders(t, tc.status, tc.body(t))
				w := worldOnWith(t, u, options{eng: engine.Options{ForwardAllHeaders: all}})
				r := w.call(okRequest(t))
				if r.status != tc.status {
					t.Fatalf("status %d, want %d; body %s", r.status, tc.status, r.body)
				}
				wantHeaders(t, r.header, all)
				if r.header.Get("X-Godwit-Call-Id") == "" || r.header.Get("X-Godwit-Policy") != "standard" || r.header.Get("X-Godwit-Model") != model || r.header.Get("X-Godwit-Upstream-Model") != model {
					t.Fatal("identity headers", r.header)
				}
				if r.header.Get("X-Godwit-Account") != "" || r.header.Get("X-Godwit-Outcome") != string(tc.kind) || r.header.Get("X-Godwit-Trace-Request-Id") != "" {
					t.Fatal("forged identity escaped", r.header)
				}
				if tc.kind == "" {
					w.wantFailures()
				} else {
					w.wantFailures(tc.kind)
				}
			})
		}
	}
}

func TestExhaustedCarriesNoUpstreamHeaders(t *testing.T) {
	for _, all := range []bool{false, true} {
		name := "whitelist"
		if all {
			name = "all headers"
		}
		t.Run(name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
				for k, v := range upHeaders {
					w.Header().Set(k, v)
				}
				w.Header().Set("Retry-After", "1")
				jsonReply(w, http.StatusInternalServerError, []byte(body500))
			})
			w := worldOnWith(t, u, options{eng: engine.Options{ForwardAllHeaders: all}})
			r := w.call(okRequest(t))
			wantError(t, r, http.StatusServiceUnavailable, "api_error")
			for _, name := range []string{"X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account", "X-Godwit-Trace-Request-Id"} {
				if r.header.Get(name) != "" {
					t.Fatal(r.header)
				}
			}
			if r.header.Get("X-Godwit-Outcome") != "exhausted" || r.header.Get("X-Godwit-Call-Id") == "" {
				t.Fatal(r.header)
			}
			for name := range upHeaders {
				if strings.HasPrefix(name, "X-Godwit-") {
					continue
				}
				if got := r.header.Values(name); len(got) != 0 {
					t.Errorf("%s is %q, want none: the upstream's headers do not go with an exhausted call", name, got)
				}
			}
			w.wantFailures(contract.OutcomeExhausted)
		})
	}
}
