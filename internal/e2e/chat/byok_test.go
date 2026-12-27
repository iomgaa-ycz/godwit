package chat_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
)

func byokHeaders() map[string]string {
	return map[string]string{
		contract.HeaderKey:       byokKey,
		contract.HeaderDirectKey: "true",
		"Authorization":          "Bearer " + userKey,
	}
}

func with(h map[string]string, name, value string) map[string]string {
	out := maps.Clone(h)
	out[name] = value
	return out
}

func without(h map[string]string, name string) map[string]string {
	out := maps.Clone(h)
	delete(out, name)
	return out
}

func byokWorld(t *testing.T, pool, tpl *upstream, mod func(*options)) *world {
	t.Helper()
	o := options{
		accounts: []account.Account{account1("a1", pool.base(), upKey), templateAccount(templateID, tpl.base())},
		authCfg:  byokAuthConfig,
		eng:      engine.Options{AllowDirectKeys: true},
	}
	if mod != nil {
		mod(&o)
	}
	return newWorld(t, o)
}

func (w *world) logsHold(text string) bool {
	w.finish()
	w.obs.mu.Lock()
	recs := fmt.Sprintf("%+v", w.obs.recs)
	w.obs.mu.Unlock()
	return strings.Contains(w.logs.String(), text) || strings.Contains(w.wrote.String(), text) || strings.Contains(recs, text)
}

func TestDirectKeyRefusals(t *testing.T) {
	otherModel := strings.Replace(request(false, ""), model, "other-model", 1)
	servesBoth := func(o *options) {
		pool := o.accounts[0]
		pool.Models = []string{model, "other-model"}
		o.accounts[0] = pool
	}

	codes := map[string]string{
		"the global switch is off":             "direct_key_disabled",
		"the caller's key has no direct_key":   "direct_key_not_allowed",
		"no template account serves the model": "direct_key_no_template",
	}
	for _, tc := range []struct {
		name   string
		mod    func(*options)
		hdr    map[string]string
		body   string
		status int
	}{
		{"the flag is yes", nil, with(byokHeaders(), contract.HeaderDirectKey, "yes"), request(false, ""), http.StatusBadRequest},
		{"the flag is True", nil, with(byokHeaders(), contract.HeaderDirectKey, "True"), request(false, ""), http.StatusBadRequest},
		{"the flag is empty", nil, with(byokHeaders(), contract.HeaderDirectKey, ""), request(false, ""), http.StatusBadRequest},
		{
			"the flag, and none of the three key headers", nil,
			map[string]string{contract.HeaderKey: byokKey, contract.HeaderDirectKey: "true"},
			request(false, ""), http.StatusBadRequest,
		},
		{
			"the flag and an upstream key, and no Godwit key", nil,
			without(byokHeaders(), contract.HeaderKey), request(false, ""), http.StatusUnauthorized,
		},
		{
			"the Godwit key is not known", nil,
			with(byokHeaders(), contract.HeaderKey, "tok-not-configured"), request(false, ""), http.StatusUnauthorized,
		},
		{"the global switch is off", func(o *options) { o.eng.AllowDirectKeys = false }, byokHeaders(), request(false, ""), http.StatusForbidden},
		{
			"the caller's key has no direct_key", nil,
			with(byokHeaders(), contract.HeaderKey, plainKey), request(false, ""), http.StatusForbidden,
		},
		{"no template account serves the model", servesBoth, byokHeaders(), otherModel, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, tpl := neverCalled(t, "the pool"), neverCalled(t, "the template account")
			w := byokWorld(t, pool, tpl, tc.mod)
			r := w.callHeaders(tc.body, tc.hdr)
			if r.status != tc.status {
				t.Fatalf("status %d, want %d; body %s", r.status, tc.status, r.body)
			}
			if want, code := codes[tc.name], gjson.GetBytes(r.body, "error.code").String(); want != "" && code != want {
				t.Fatalf("error.code %q, want %q; body %s", code, want, r.body)
			}
			if pool.count() != 0 || tpl.count() != 0 {
				t.Fatalf("the upstreams got %d and %d requests, want none", pool.count(), tpl.count())
			}
			w.wantFailures(contract.OutcomeRefused)
			if m := w.m.snapshot(); len(m.journal) != 0 {
				t.Fatalf("meter journal %v, want none: a refused call reserves nothing", m.journal)
			}
			if w.logsHold(userKey) {
				t.Fatal("the upstream key is in the logs, the bytes written or the records")
			}
		})
	}
}

func TestDirectKeySuccess(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	all, _ := openAIFrames(t)
	for _, tc := range []struct {
		name   string
		stream bool
		hdr    map[string]string
		tokens tokens
	}{
		{"result, key in Authorization", false, byokHeaders(), tokens{in: 17, out: 61}},
		{"result, key in x-api-key", false, with(without(byokHeaders(), "Authorization"), "x-api-key", userKey), tokens{in: 17, out: 61}},

		{
			"result, Basic in Authorization, the key in x-api-key", false,
			with(with(byokHeaders(), "Authorization", "Basic dXNlcjpwYXNz"), "x-api-key", userKey),
			tokens{in: 17, out: 61},
		},
		{
			"result, the Godwit key repeated in Authorization", false,
			with(with(byokHeaders(), "Authorization", "Bearer "+byokKey), "x-api-key", userKey),
			tokens{in: 17, out: 61},
		},
		{"stream", true, byokHeaders(), tokens{in: 20, out: 30, cacheRead: 100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := neverCalled(t, "the pool")
			tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				if tc.stream {
					sse(w, all...)
					return
				}
				jsonReply(w, http.StatusOK, string(sample))
			})
			w := byokWorld(t, pool, tpl, nil)

			extra := ""
			if tc.stream {
				extra = `,"stream_options":{"include_usage":true}`
			}
			r := w.callHeaders(request(tc.stream, extra), tc.hdr)
			want := string(sample)
			if tc.stream {
				want = strings.Join(all, "")
			}
			if r.status != http.StatusOK || string(r.body) != want {
				t.Fatalf("status %d, body\n%s\nwant 200 and the upstream's body", r.status, r.body)
			}

			if tpl.count() != 1 || pool.count() != 0 {
				t.Fatalf("the template account's upstream got %d requests and the pool's %d, want 1 and 0", tpl.count(), pool.count())
			}
			if got := tpl.key(0); got != userKey {
				t.Fatalf("the upstream's bearer token is not the caller's own key")
			}

			for _, name := range []string{contract.HeaderKey, contract.HeaderDirectKey, "X-Api-Key"} {
				if v := tpl.head(0).Values(name); len(v) != 0 {
					t.Errorf("the upstream got the caller's header %s", name)
				}
			}

			wantTokens(t, w.settledOnce(), tc.tokens)
			m := w.m.snapshot()
			if len(m.calls) != 1 {
				t.Fatalf("Reserve was given %d calls, want 1", len(m.calls))
			}
			if c := m.calls[0]; !c.DirectKey || c.Caller.KeyID != "user-a" || c.Caller.Tags["team"] != "red" {
				t.Fatalf("Reserve was given DirectKey %t for caller %+v, want a marked call of user-a", c.DirectKey, c.Caller)
			}
			var attempts []contract.Record
			for _, rec := range w.records() {
				if rec.Kind == contract.RecordAttempt {
					attempts = append(attempts, rec)
				}
			}
			if len(attempts) != 1 || !attempts[0].DirectKey || attempts[0].AccountID != templateID {
				t.Fatalf("attempt records %+v, want one marked DirectKey for account %s", attempts, templateID)
			}
			w.wantFailures()
			if n := w.count(engine.SlotEngine, "", engine.EventAccountFail) + w.count(engine.SlotEngine, "", engine.EventAccountQuota); n != 0 {
				t.Fatalf("the engine told the account table about a template account %d times", n)
			}
			if w.logsHold(userKey) {
				t.Fatal("the upstream key is in the logs, the bytes written or the records")
			}
		})
	}
}

func TestDirectKeyFailures(t *testing.T) {
	t.Run("the upstream refuses the key: 401 and its body go back", func(t *testing.T) {
		pool := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			jsonReply(w, http.StatusOK, string(readSample(t, "glm_nonstream.json")))
		})
		tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			jsonReply(w, http.StatusUnauthorized, body401)
		})
		w := byokWorld(t, pool, tpl, nil)
		for i := range 2 {
			r := w.callHeaders(request(false, ""), byokHeaders())
			if r.status != http.StatusUnauthorized || string(r.body) != body401 {
				t.Fatalf("call %d: status %d, body %s; want 401 and the upstream's body", i+1, r.status, r.body)
			}
		}

		if tpl.count() != 2 || pool.count() != 0 {
			t.Fatalf("the template account's upstream got %d requests and the pool's %d, want 2 and 0", tpl.count(), pool.count())
		}
		if n := w.count(engine.SlotEngine, "", engine.EventAccountFail); n != 0 {
			t.Fatalf("account_fail_error counted %d times, want 0", n)
		}
		if cands, soonest := w.acct.Candidates(model, time.Now(), nil, nil); len(cands) != 1 || cands[0].Account.ID != "a1" || !soonest.IsZero() {
			t.Fatalf("pool candidates now: %+v, soonest %v; want a1 usable and nothing cooling", cands, soonest)
		}
		if ts := w.acct.Templates(model); len(ts) != 1 || ts[0].Account.ID != templateID {
			t.Fatalf("templates now: %+v", ts)
		}

		if r := w.callHeaders(request(false, ""), map[string]string{contract.HeaderKey: byokKey}); r.status != http.StatusOK || pool.count() != 1 {
			t.Fatalf("ordinary call: status %d, the pool got %d requests; want 200 and 1", r.status, pool.count())
		}
		outs := w.outs.all()
		if len(outs) != 2 || outs[0].Kind != contract.OutcomeRequestRejected || outs[0].Code != "invalid_api_key" {
			t.Fatalf("outcomes %+v, want two request_rejected carrying the upstream's code", outs)
		}
		w.wantFailures(contract.OutcomeRequestRejected, contract.OutcomeRequestRejected)
	})

	t.Run("the upstream refuses the key before a stream: 401 and its body go back whole", func(t *testing.T) {
		pool := neverCalled(t, "the pool")
		tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			jsonReply(w, http.StatusUnauthorized, body401)
		})
		w := byokWorld(t, pool, tpl, nil)
		r := w.callHeaders(request(true, ""), byokHeaders())
		if r.status != http.StatusUnauthorized || string(r.body) != body401 {
			t.Fatalf("status %d, body %s; want 401 and the upstream's body", r.status, r.body)
		}
		if tpl.count() != 1 || pool.count() != 0 {
			t.Fatalf("the template account's upstream got %d requests and the pool's %d, want 1 and 0", tpl.count(), pool.count())
		}
		w.wantFailures(contract.OutcomeRequestRejected)
	})

	t.Run("the upstream limits the key: 503 with its Retry-After", func(t *testing.T) {
		pool := neverCalled(t, "the pool")
		tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.Header().Set("Retry-After", "1")
			jsonReply(w, http.StatusTooManyRequests, body429)
		})
		w := byokWorld(t, pool, tpl, nil)
		r := w.callHeaders(request(false, ""), byokHeaders())
		if r.status != http.StatusServiceUnavailable || retryAfter(t, r.header) != 1 {
			t.Fatalf("status %d, Retry-After %q; want 503 and 1", r.status, r.header.Get("Retry-After"))
		}
		if tpl.count() != 3 || pool.count() != 0 {
			t.Fatalf("the template account's upstream got %d requests and the pool's %d, want 3 and 0", tpl.count(), pool.count())
		}
		if n := w.count(engine.SlotEngine, "", engine.EventAccountFail); n != 0 {
			t.Fatalf("account_fail_error counted %d times, want 0", n)
		}
		outs := w.outs.all()
		if len(outs) != 1 || outs[0].Kind != contract.OutcomeExhausted || outs[0].Reason != contract.ReasonRetryExhausted || outs[0].RetryAfter != time.Second {
			t.Fatalf("outcomes %+v, want one exhausted, retry_exhausted, with Retry-After 1s", outs)
		}
		w.wantFailures(contract.OutcomeExhausted)
	})

	t.Run("the upstream does not serve the model to this key: 404 and its body go back", func(t *testing.T) {
		const notFound = `{"error":{"message":"The model ` + "`glm-5.3-flash`" + ` does not exist or you do not have access to it","type":"invalid_request_error","code":"model_not_found"}}`
		pool := neverCalled(t, "the pool")
		tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			jsonReply(w, http.StatusNotFound, notFound)
		})
		w := byokWorld(t, pool, tpl, nil)
		r := w.callHeaders(request(false, ""), byokHeaders())
		if r.status != http.StatusNotFound || string(r.body) != notFound {
			t.Fatalf("status %d, body %s; want 404 and the upstream's body", r.status, r.body)
		}
		if tpl.count() != 1 || pool.count() != 0 {
			t.Fatalf("the template account's upstream got %d requests and the pool's %d, want 1 and 0", tpl.count(), pool.count())
		}
		if n := w.count(engine.SlotEngine, "", engine.EventAccountFail); n != 0 {
			t.Fatalf("account_fail_error counted %d times, want 0", n)
		}
		if refused, only := w.count(engine.SlotEngine, "", engine.EventDirectKeyModelRefused), w.count(engine.SlotEngine, "", engine.EventDirectKeyTranslationFailed); refused != 1 || only != 0 {
			t.Fatalf("direct_key_model_refused counted %d times and direct_key_translation_failed %d, want 1 and 0", refused, only)
		}
		var infos int
		for _, l := range w.logLines() {
			switch msg, _ := l["msg"].(string); {
			case l["level"] == "WARN" || l["level"] == "ERROR":
				t.Errorf("a %v line in the log: %v", l["level"], l)
			case strings.Contains(msg, "refused the model for the caller's own key"):
				infos++
				if l["level"] != "INFO" || l["account"] != templateID {
					t.Errorf("the line is %v, want an info line naming account %s", l, templateID)
				}
			}
		}
		if infos != 1 {
			t.Fatalf("%d info lines about the refused model, want 1", infos)
		}
		outs := w.outs.all()
		if len(outs) != 1 || outs[0].Kind != contract.OutcomeRequestRejected || outs[0].Status != http.StatusNotFound ||
			string(outs[0].Raw) != notFound || outs[0].Code != "model_not_found" {
			t.Fatalf("outcomes %+v, want one request_rejected 404 with the upstream's body as Raw", outs)
		}
		w.wantFailures(contract.OutcomeRequestRejected)
	})
}

type foreignProtocol struct{ contract.Upstream }

const foreignName = "e2e-foreign"

func (foreignProtocol) Protocol() string { return foreignName }

type cannotExpress struct{}

func (cannotExpress) Request(context.Context, *contract.Call, *contract.Attempt, []byte) ([]byte, error) {
	return nil, errors.New("e2e: this request cannot be expressed in " + foreignName)
}

func (cannotExpress) Response(context.Context, *contract.Call, *contract.Attempt) (contract.ResponseTranslator, error) {
	return nil, errors.New("e2e: no response is ever translated")
}

func TestDirectKeyTranslationFailureIsTheDeployers(t *testing.T) {
	pool, tpl := neverCalled(t, "the pool"), neverCalled(t, "the template account")
	w := byokWorld(t, pool, tpl, func(o *options) {
		o.wrapUp = func(up contract.Upstream) contract.Upstream { return foreignProtocol{up} }
		o.extra = []contract.Manifest{{ID: "e2e-translator", Slots: []string{"translator"}, Apply: func(c contract.Ctx) error {
			_, err := c.Registry().Translator(openaichat.Protocol, foreignName, cannotExpress{})
			return err //nolint:wrapcheck
		}}}
	})
	r := w.callHeaders(request(false, ""), byokHeaders())
	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503; body %s", r.status, r.body)
	}
	if tpl.count() != 0 || pool.count() != 0 {
		t.Fatalf("the upstreams got %d and %d requests, want none: the request was not translated", tpl.count(), pool.count())
	}
	if only, refused := w.count(engine.SlotEngine, "", engine.EventDirectKeyTranslationFailed), w.count(engine.SlotEngine, "", engine.EventDirectKeyModelRefused); only != 1 || refused != 0 {
		t.Fatalf("direct_key_translation_failed counted %d times and direct_key_model_refused %d, want 1 and 0", only, refused)
	}
	var warns int
	for _, l := range w.logLines() {
		if l["level"] == "WARN" && l["account"] == templateID && strings.Contains(fmt.Sprint(l["msg"]), "cannot be translated") {
			warns++
		}
	}
	if warns != 1 {
		t.Fatalf("%d warnings name the template account for the translation, want 1; logs:\n%s", warns, w.logs.String())
	}
	if n := w.count(engine.SlotEngine, "", engine.EventAccountFail); n != 0 {
		t.Fatalf("account_fail_error counted %d times, want 0", n)
	}
	outs := w.outs.all()
	if len(outs) != 1 || outs[0].Kind != contract.OutcomeExhausted || len(outs[0].Raw) != 0 {
		t.Fatalf("outcomes %+v, want one exhausted with no upstream body", outs)
	}
	w.wantFailures(contract.OutcomeExhausted)
}

func TestDirectKeyFlagWithoutKeyFromTheIngress(t *testing.T) {
	pool, tpl := neverCalled(t, "the pool"), neverCalled(t, "the template account")
	w := byokWorld(t, pool, tpl, func(o *options) { o.ingressDropsUpstreamKey = true })
	r := w.callHeaders(request(false, ""), byokHeaders())
	if r.status != http.StatusBadRequest || gjson.GetBytes(r.body, "error.code").String() != "direct_key_missing" {
		t.Fatalf("status %d, body %s; want 400 with the code direct_key_missing", r.status, r.body)
	}
	if pool.count() != 0 || tpl.count() != 0 {
		t.Fatalf("the upstreams got %d and %d requests, want none", pool.count(), tpl.count())
	}
	if n := w.count(engine.SlotEngine, "", engine.EventDirectKeyFlagWithoutKey); n != 1 {
		t.Fatalf("direct_key_flag_without_key counted %d times, want 1", n)
	}
	w.wantFailures(contract.OutcomeRefused)
	if m := w.m.snapshot(); len(m.journal) != 0 {
		t.Fatalf("meter journal %v, want none", m.journal)
	}
}

func TestOrdinaryCallNeverUsesATemplateAccount(t *testing.T) {
	tpl := neverCalled(t, "the template account")
	w := newWorld(t, options{
		accounts: []account.Account{templateAccount(templateID, tpl.base())},
		authCfg:  byokAuthConfig,
		eng:      engine.Options{AllowDirectKeys: true},
	})
	r := w.callHeaders(request(false, ""), map[string]string{contract.HeaderKey: byokKey})
	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503; body %s", r.status, r.body)
	}
	outs := w.outs.all()
	if len(outs) != 1 || outs[0].Kind != contract.OutcomeExhausted || outs[0].Reason != contract.ReasonNoSources {
		t.Fatalf("outcomes %+v, want one exhausted with no_sources", outs)
	}
	w.wantFailures(contract.OutcomeExhausted)
}

func TestDirectKeyIsNotInTheLogs(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	pool := neverCalled(t, "the pool")
	refuse := make(chan bool, 1)
	tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("X-Request-Id", "req-"+userKey)
		select {
		case <-refuse:
			jsonReply(w, http.StatusUnauthorized,
				`{"error":{"message":"Incorrect API key provided: `+userKey+`","type":"invalid_request_error","code":"invalid_api_key"}}`)
		default:
			jsonReply(w, http.StatusOK, string(sample))
		}
	})
	w := byokWorld(t, pool, tpl, nil)

	ok := w.callHeaders(request(false, ""), byokHeaders())
	refuse <- true
	refused := w.callHeaders(request(false, ""), byokHeaders())
	if ok.status != http.StatusOK || refused.status != http.StatusUnauthorized {
		t.Fatalf("statuses %d and %d, want 200 and 401; bodies %s and %s", ok.status, refused.status, ok.body, refused.body)
	}
	const want = `{"error":{"message":"Incorrect API key provided: [key redacted]","type":"invalid_request_error","code":"invalid_api_key"}}`
	if string(refused.body) != want {
		t.Fatalf("the refusal's body is %s, want %s", refused.body, want)
	}
	for _, r := range []reply{ok, refused} {
		if v := fmt.Sprint(r.header); strings.Contains(v, userKey) {
			t.Fatalf("the upstream key is in the headers the caller got: %v", r.header)
		}

		if got := r.header.Get("X-Request-Id"); got != "req-[key redacted]" {
			t.Fatalf("X-Request-Id is %q, want req-[key redacted]", got)
		}
	}
	if w.logs.String() == "" {
		t.Fatal("no log lines at all: the check would prove nothing")
	}
	if w.logsHold(userKey) {
		t.Fatal("the upstream key is in the logs, the bytes written or the records")
	}
}
