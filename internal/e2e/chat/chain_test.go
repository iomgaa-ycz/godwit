package chat_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
)

func TestNonStreamSuccess(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, http.StatusOK, string(sample))
	})
	w := worldOn(t, u, options{})
	r := w.call(request(false, ""))
	if r.status != http.StatusOK || string(r.body) != string(sample) {
		t.Fatalf("status %d, body %q; want 200 and the upstream's body", r.status, r.body)
	}
	if u.keys[0] != upKey {
		t.Fatal("the upstream did not get the account's key as its bearer token")
	}

	wantTokens(t, w.settledOnce(), tokens{in: 17, out: 61})
	w.wantFailures()
}

func TestStreamNoUsage(t *testing.T) {
	all, usageFrame := openAIFrames(t)
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, all...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	want := strings.Replace(strings.Join(all, ""), usageFrame, "", 1)
	if r.status != http.StatusOK || string(r.body) != want {
		t.Fatalf("status %d, body\n%s\nwant\n%s", r.status, r.body, want)
	}
	if !strings.HasSuffix(string(r.body), "data: [DONE]\n\n") {
		t.Fatal("[DONE] is not last")
	}
	if !gjson.GetBytes(u.body(0), "stream_options.include_usage").Bool() {
		t.Fatalf("the upstream request did not ask for usage: %s", u.body(0))
	}

	wantTokens(t, w.settledOnce(), tokens{in: 20, out: 30, cacheRead: 100})
	w.wantFailures()
}

func TestStreamNoUsageGLMSample(t *testing.T) {
	sample := readSample(t, "glm_stream.sse")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, frames(sample)...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	if r.status != http.StatusOK || string(r.body) != string(sample) {
		t.Fatalf("status %d, body differs from the sample:\n%s", r.status, r.body)
	}

	wantTokens(t, w.settledOnce(), tokens{in: 17, out: 94})
	w.wantFailures()
}

func TestStreamWithUsage(t *testing.T) {
	all, _ := openAIFrames(t)
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, all...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	if want := strings.Join(all, ""); r.status != http.StatusOK || string(r.body) != want {
		t.Fatalf("status %d, body\n%s\nwant\n%s", r.status, r.body, want)
	}
	wantTokens(t, w.settledOnce(), tokens{in: 20, out: 30, cacheRead: 100})
	w.wantFailures()
}

const (
	body401 = `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`
	body429 = `{"error":{"message":"Rate limit reached for requests","type":"requests","code":"rate_limit_exceeded"}}`
	body400 = `{"error":{"message":"messages[0].content must be a string","type":"invalid_request_error","code":null}}`
)

func retryAfter(t *testing.T, h http.Header) int {
	t.Helper()
	ra := h.Get("Retry-After")
	if ra == "" {
		return -1
	}
	d, err := time.ParseDuration(ra + "s")
	if err != nil {
		t.Fatalf("Retry-After %q: %v", ra, err)
	}
	return int(d / time.Second)
}

func TestUpstream401(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, http.StatusUnauthorized, body401)
	})
	w := worldOn(t, u, options{})
	for i := range 2 {
		r := w.call(request(false, ""))
		if r.status != http.StatusServiceUnavailable {
			t.Fatalf("call %d: status %d, want 503", i, r.status)
		}

		if ra := retryAfter(t, r.header); ra != 1800 && ra != 1799 {
			t.Fatalf("call %d: Retry-After %d, want 1800", i, ra)
		}
	}
	if n := u.count(); n != 1 {
		t.Fatalf("the upstream got %d requests, want 1", n)
	}
	cands, soonest := w.acct.Candidates(model, time.Now(), nil, nil)
	if len(cands) != 0 {
		t.Fatalf("%d candidates, want the account cooling", len(cands))
	}
	if left := time.Until(soonest); left <= 29*time.Minute || left > 30*time.Minute {
		t.Fatalf("the account comes back in %v, want 30 minutes", left)
	}
	outs := w.outs.all()
	if len(outs) != 2 {
		t.Fatalf("%d outcomes written, want 2", len(outs))
	}
	for _, o := range outs {
		if o.Kind != contract.OutcomeExhausted || o.Reason != contract.ReasonNoSources {
			t.Fatalf("outcome %+v, want exhausted, no_sources", o)
		}
	}
	w.wantFailures(contract.OutcomeExhausted, contract.OutcomeExhausted)
}

func TestUpstream429TwoAccounts(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.Header.Get("Authorization") == "Bearer "+upKey+"-a1" {
			jsonReply(w, http.StatusTooManyRequests, body429)
			return
		}
		jsonReply(w, http.StatusOK, string(sample))
	})
	w := worldOn(t, u, options{accounts: []account.Account{
		account1("a1", u.base(), upKey+"-a1"),
		account1("a2", u.base(), upKey+"-a2"),
	}})
	r := w.call(request(false, ""))
	if r.status != http.StatusOK || string(r.body) != string(sample) {
		t.Fatalf("first call: status %d, body %q; want 200 and a2's answer", r.status, r.body)
	}
	r = w.call(request(false, ""))
	if r.status != http.StatusOK || string(r.body) != string(sample) {
		t.Fatalf("second call: status %d, body %q", r.status, r.body)
	}
	if want := []string{upKey + "-a1", upKey + "-a2", upKey + "-a2"}; !slices.Equal(u.keys, want) {
		t.Fatalf("the upstream was asked with the keys %q, want %q", u.keys, want)
	}
	w.wantFailures()
}

func TestUpstream429OneAccount(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, http.StatusTooManyRequests, body429)
	})
	w := worldOn(t, u, options{})
	r := w.call(request(false, ""))
	if ra := retryAfter(t, r.header); r.status != http.StatusServiceUnavailable || (ra != 60 && ra != 59) {
		t.Fatalf("status %d, Retry-After %d; want 503 and 60", r.status, ra)
	}
	w.wantFailures(contract.OutcomeExhausted)
}

func TestUpstream400(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, http.StatusBadRequest, body400)
	})
	w := worldOn(t, u, options{})
	r := w.call(request(false, ""))
	if r.status != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", r.status)
	}
	if msg := gjson.GetBytes(r.body, "error.message").String(); msg != "messages[0].content must be a string" {
		t.Fatalf("error.message %q in %s", msg, r.body)
	}
	w.wantFailures(contract.OutcomeRequestRejected)
}

func TestStreamIncomplete(t *testing.T) {
	fs := glmFrames(t)
	sent := append(fs[:3:3],
		`data: {"id":"x","created":1792929702,"object":"chat.completion.chunk","model":"glm-5.3-flash","choices":[{"index":0,"finish_reason":"length","delta":{"role":"assistant","content":""}}],"usage":{"prompt_tokens":17,"completion_tokens":1024,"total_tokens":1041}}`+"\n\n",
		"data: [DONE]\n\n")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	if r.status != http.StatusOK {
		t.Fatalf("status %d, want 200", r.status)
	}
	if strings.Contains(string(r.body), "[DONE]") {
		t.Fatalf("the caller got [DONE]:\n%s", r.body)
	}
	out := frames(r.body)
	if len(out) == 0 || !strings.HasPrefix(out[len(out)-1], `data: {"error":`) {
		t.Fatalf("the reply does not end in an error frame:\n%s", r.body)
	}
	w.wantFailures(contract.OutcomeResultInvalid)

	wantTokens(t, w.settledOnce(), tokens{in: 17, out: 1024})
}

func TestNonStreamIncomplete(t *testing.T) {
	body := `{"choices":[{"finish_reason":"length","index":0,"message":{"content":"","reasoning_content":"The user asked me","role":"assistant"}}],"created":1792929708,"id":"x","model":"glm-5.3-flash","object":"chat.completion","usage":{"completion_tokens":1024,"prompt_tokens":17,"total_tokens":1041}}`
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { jsonReply(w, http.StatusOK, body) })
	w := worldOn(t, u, options{})
	r := w.call(request(false, ""))
	if r.status != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422; body %s", r.status, r.body)
	}
	w.wantFailures(contract.OutcomeResultInvalid)
}

func TestNoAuth(t *testing.T) {
	for _, tc := range []struct {
		name string
		o    options
	}{
		{"no auth plugin", options{noAuth: true}},
		{"static-keys with no key", options{authCfg: `{"keys":[]}`, wantFail: []string{statickeys.ID}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &world{t: t, logs: &logBuf{}, m: &meter{}, obs: &observer{}}
			tc.o.accounts = []account.Account{account1("a1", "http://127.0.0.1:1/v1", upKey)}
			err := w.plugins(tc.o)
			defer func() {
				if err := w.rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			if err == nil || !strings.Contains(err.Error(), "no auth plugin") {
				t.Fatalf("engine.New: %v; want it to refuse with no auth plugin", err)
			}
		})
	}
}
