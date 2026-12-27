package engine

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const notServed = `model "unserved" is not served by this gateway`

func TestUnknownModelIsRefusedWith404(t *testing.T) {
	for _, c := range []struct {
		name string
		mods []func(*fx)
	}{
		{"an account serves another model", []func(*fx){accountsFor("a1")}},
		{"the table is empty", []func(*fx){func(f *fx) { f.accounts = nil }}},
		{"only a template serves another model", []func(*fx){func(f *fx) {
			f.accounts = []account.Account{{ID: "t", Adapter: "up", Models: []string{"m"}, Template: true}}
		}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, c.mods...)
				defer f.stop()
				rec := f.serveReq(f.req(body("unserved", false)))
				if rec.Code != http.StatusNotFound {
					t.Fatalf("status %d, want 404", rec.Code)
				}
				o := f.outcomeWritten()
				if o.Kind != contract.OutcomeRefused || o.StatusCode() != http.StatusNotFound || o.Code != "model_not_found" || o.Message != notServed || o.Type != "" {
					t.Fatalf("outcome %+v, want refused 404 model_not_found with no type", o)
				}
				h := rec.Result().Header
				if h.Get("X-Godwit-Outcome") != "refused" || h.Get("X-Godwit-Call-Id") == "" {
					t.Fatalf("headers %v, want the call id and the refused outcome", h)
				}
				for _, name := range []string{"Retry-After", "X-Godwit-Policy", "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account"} {
					if h.Get(name) != "" {
						t.Errorf("%s is %q, want none", name, h.Get(name))
					}
				}
				if n := f.count(SlotEngine, "", EventModelNotFound); n != 1 {
					t.Fatalf("model_not_found counted %d times, want 1", n)
				}
			})
		})
	}
}

func TestUnknownModelCallRecordCounterAndLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1"))
		defer f.stop()
		f.serveReq(f.req(body("unserved", false)))
		end := endRecord(t, f)
		c := end.Call
		if end.Outcome != contract.OutcomeRefused || end.Status != http.StatusNotFound || end.Seq != 0 {
			t.Fatalf("record outcome %s status %d seq %d", end.Outcome, end.Status, end.Seq)
		}
		if c.Stop != contract.CallStopRefused || c.Code != "model_not_found" || c.Reason != "" {
			t.Fatalf("stop %q code %q reason %q", c.Stop, c.Code, c.Reason)
		}
		if !strings.Contains(c.Message, "is not served by this gateway") {
			t.Fatalf("message %q", c.Message)
		}
		if c.Model != "unserved" || c.Policy != "" || string(c.PolicySource) != "" {
			t.Fatalf("model %q policy %q source %q", c.Model, c.Policy, c.PolicySource)
		}
		if len(c.Attempts) != 0 || len(c.Waits) != 0 || len(c.Skips) != 0 {
			t.Fatalf("attempts %d waits %d skips %d, want none", len(c.Attempts), len(c.Waits), len(c.Skips))
		}
		if len(c.SentHeaders) != 2 || c.SentHeaders["X-Godwit-Outcome"] != "refused" || c.SentHeaders["X-Godwit-Call-Id"] == "" {
			t.Fatalf("sent headers %v, want the call id and the outcome alone", c.SentHeaders)
		}
		var logged bool
		for _, m := range f.logged("INFO") {
			if m["model"] == "unserved" && m["call"] != nil {
				logged = true
			}
		}
		if !logged {
			t.Fatalf("no info log with the call and the model:\n%s", f.logs.String())
		}
	})
}

func TestAuthenticationAndDecodingComeBeforeTheUnknownModel(t *testing.T) {
	for _, c := range []struct {
		name   string
		mods   []func(*fx)
		edit   func(*http.Request)
		status int
	}{
		{"no key", nil, func(r *http.Request) { r.Header.Del("X-Key") }, http.StatusUnauthorized},
		{
			"a key that may not bring its own",
			[]func(*fx){withDirect, func(f *fx) { f.auth.caller = &contract.Caller{KeyID: "key-1"} }},
			func(r *http.Request) { r.Header.Set(headerUpstreamKey, upKey) }, http.StatusForbidden,
		},
		{"a body that does not decode", []func(*fx){func(f *fx) {
			f.in.decodeErr = &contract.Reject{Status: http.StatusBadRequest, Message: "bad"}
		}}, nil, http.StatusBadRequest},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, c.mods...)
				defer f.stop()
				r := f.req(body("unserved", false))
				if c.edit != nil {
					c.edit(r)
				}
				if rec := f.serveReq(r); rec.Code != c.status {
					t.Fatalf("status %d, want %d", rec.Code, c.status)
				}
				if n := f.count(SlotEngine, "", EventModelNotFound); n != 0 {
					t.Fatalf("model_not_found counted %d times, want 0", n)
				}
			})
		})
	}
}

func TestAnUnknownModelIsRefusedBeforeThePolicyIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1"))
		defer f.stop()
		r := f.req(body("unserved", true))
		r.Header.Set(contract.HeaderPolicy, "missing")
		if rec := f.serveReq(r); rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404", rec.Code)
		}
		if n := f.count(SlotEngine, "", EventPolicyRejected); n != 0 {
			t.Fatalf("the policy was rejected %d times, want 0", n)
		}
	})
}

func TestAModelWithSourcesThatCannotServeNowStays503(t *testing.T) {
	for _, c := range []struct {
		name string
		mods []func(*fx)
		cool bool
	}{
		{"every account is cooling", []func(*fx){accountsFor("a1")}, true},
		{"only the fallback model has sources and the mode does not use fallback", []func(*fx){
			withModels(map[string]ModelPolicy{"m": {Fallback: []string{"b"}}}),
			func(f *fx) { f.accounts = []account.Account{{ID: "a", Adapter: "up", Models: []string{"b"}}} },
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, c.mods...)
				defer f.stop()
				if c.cool {
					coolFor(t, f, "a1", time.Hour)
				}
				rec := f.serveReq(f.req(body("m", false)))
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status %d, want 503", rec.Code)
				}
				if n := f.count(SlotEngine, "", EventModelNotFound); n != 0 {
					t.Fatalf("model_not_found counted %d times, want 0", n)
				}
			})
		})
	}
}

func TestADirectKeyCallWithAnOrdinaryAccountAndNoTemplateStays400(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte(poolKey))}}
			f.opts.AllowDirectKeys = true
			f.auth.caller = &contract.Caller{KeyID: "key-1", DirectKey: true}
		})
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set(headerUpstreamKey, upKey)
		if rec := f.serveReq(r); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", rec.Code)
		}
		if o := f.outcomeWritten(); o.Code != "direct_key_no_template" {
			t.Fatalf("code %q, want direct_key_no_template", o.Code)
		}
		if n := f.count(SlotEngine, "", EventModelNotFound); n != 0 {
			t.Fatalf("model_not_found counted %d times, want 0", n)
		}
	})
}

func TestAnUnknownModelTouchesNeitherMeterNorCacheNorStream(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1"), withMeter("meter"), withCache(defaultResult()))
				defer f.stop()
				rec := f.serveReq(f.req(body("unserved", stream)))
				if rec.Code != http.StatusNotFound {
					t.Fatalf("status %d, want 404", rec.Code)
				}
				if !strings.HasPrefix(rec.Body.String(), "rebuilt:/model_not_found//") {
					t.Fatalf("body %q, want the whole rebuilt error", rec.Body.String())
				}
				for _, point := range []string{"meter.Reserve", "meter.Record", "meter.Settle", "kind.CacheKey", "up.Send"} {
					if n := f.j.count(point); n != 0 {
						t.Errorf("%s ran %d times, want 0", point, n)
					}
				}
				if _, _, _, _, started := f.in.written(); started != 0 {
					t.Errorf("a stream was opened %d times, want 0", started)
				}
			})
		})
	}
}

func TestUnknownModelRecordKeepsTheStreamFlagOfTheRequest(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1"))
				defer f.stop()
				f.serveReq(f.req(body("unserved", stream)))
				if end := endRecord(t, f); end.Call.Stream != stream {
					t.Fatalf("CallRecord.Stream is %t, want %t", end.Call.Stream, stream)
				}
			})
		})
	}
}

func TestUnknownModelMessageIsRegularisedAndTruncated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1"))
		defer f.stop()
		long := strings.Repeat("x", 300)
		raw := `{"model":"bad` + "\xff" + long + `","stream":false}`
		rec := f.serveReq(f.req(raw))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404", rec.Code)
		}
		want := "model \"bad\uFFFD" + strings.Repeat("x", 252) + "\u2026\" is not served by this gateway"
		if o := f.outcomeWritten(); o.Message != want {
			t.Fatalf("message %q, want %q", o.Message, want)
		}
	})
}
