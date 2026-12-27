package chat_test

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

func setUpHeaders(w http.ResponseWriter, extra map[string]string) {
	for k, v := range upHeaders {
		w.Header().Set(k, v)
	}
	for k, v := range extra {
		w.Header().Set(k, v)
	}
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
	sample := readSample(t, "glm_nonstream.json")
	const lengthCut = `{"choices":[{"finish_reason":"length","index":0,"message":{"content":"","reasoning_content":"The user asked me","role":"assistant"}}],"created":1792929708,"id":"x","model":"glm-5.3-flash","object":"chat.completion","usage":{"completion_tokens":1024,"prompt_tokens":17,"total_tokens":1041}}`
	fs := glmFrames(t)
	for _, tc := range []struct {
		name   string
		stream bool
		reply  func(w http.ResponseWriter)
		status int
		kind   contract.OutcomeKind
	}{
		{"result", false, func(w http.ResponseWriter) { jsonReply(w, http.StatusOK, string(sample)) }, http.StatusOK, ""},
		{"stream", true, func(w http.ResponseWriter) { sse(w, fs...) }, http.StatusOK, ""},
		{"request rejected", false, func(w http.ResponseWriter) { jsonReply(w, http.StatusBadRequest, body400) }, http.StatusBadRequest, contract.OutcomeRequestRejected},
		{"result invalid", false, func(w http.ResponseWriter) { jsonReply(w, http.StatusOK, lengthCut) }, http.StatusUnprocessableEntity, contract.OutcomeResultInvalid},
	} {
		for _, all := range []bool{false, true} {
			name := tc.name + ", whitelist"
			if all {
				name = tc.name + ", all headers"
			}
			t.Run(name, func(t *testing.T) {
				u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
					setUpHeaders(w, nil)
					tc.reply(w)
				})
				w := worldOn(t, u, options{eng: engine.Options{ForwardAllHeaders: all}})
				r := w.call(request(tc.stream, ""))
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

func TestStreamHeadersAreTheIngresss(t *testing.T) {
	fs := glmFrames(t)
	for _, all := range []bool{false, true} {
		name := "whitelist"
		if all {
			name = "all headers"
		}
		t.Run(name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				setUpHeaders(w, map[string]string{"Cache-Control": "max-age=60"})
				sse(w, fs...)
			})
			w := worldOn(t, u, options{eng: engine.Options{ForwardAllHeaders: all}})
			r := w.call(request(true, ""))
			if r.status != http.StatusOK {
				t.Fatalf("status %d", r.status)
			}
			if got := r.header.Values("Cache-Control"); len(got) != 1 || got[0] != "no-cache" {
				t.Fatalf("Cache-Control %q, want [no-cache]", got)
			}
			if got := r.header.Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
				t.Fatalf("Content-Type %q, want the ingress's", got)
			}
			wantHeaders(t, r.header, all)
		})
	}
}

func TestExhaustedCarriesNoUpstreamHeaders(t *testing.T) {
	for _, all := range []bool{false, true} {
		name := "whitelist"
		if all {
			name = "all headers"
		}
		t.Run(name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				setUpHeaders(w, map[string]string{"Retry-After": "1"})
				jsonReply(w, http.StatusInternalServerError, body500)
			})
			w := worldOn(t, u, options{eng: engine.Options{ForwardAllHeaders: all}})
			r := w.call(request(false, ""))
			if r.status != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503; body %s", r.status, r.body)
			}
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
