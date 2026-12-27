package engine

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const callerModel = "MegaModel-M3.1-Flash"

func TestEveryCallerSpellingReachesTheAccountsOwnSpelling(t *testing.T) {
	for _, asked := range []string{callerModel, "megamodel-m3.1-flash", " MEGAMODEL-M3.1-FLASH ", "MEGAMODEL-m3.1-FLASH"} {
		t.Run(asked, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, func(f *fx) {
					f.accounts = []account.Account{{ID: "a", Adapter: "up", Models: []string{callerModel}}}
				}, withModels(map[string]ModelPolicy{callerModel: {}}), scripted(&l, func(int, string) error { return nil }))
				defer f.stop()
				rec := f.serveReq(f.req(body(asked, false)))
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d, want 200", rec.Code)
				}
				l.want(t, "a")
				if got := f.targets(); len(got) != 1 || got[0].Model != callerModel {
					t.Fatalf("upstream model %+v, want the account's own spelling %q", got, callerModel)
				}
				h := rec.Result().Header
				if h.Get("X-Godwit-Model") != asked {
					t.Errorf("X-Godwit-Model is %q, want the caller's text %q", h.Get("X-Godwit-Model"), asked)
				}
				if h.Get("X-Godwit-Upstream-Model") != callerModel {
					t.Errorf("X-Godwit-Upstream-Model is %q, want %q", h.Get("X-Godwit-Upstream-Model"), callerModel)
				}
				_, _, calls := f.ups[0].sent()
				if len(calls) != 1 || calls[0].Model != asked {
					t.Fatalf("Call.Model is %+v, want the caller's text %q", calls, asked)
				}
				if end := endRecord(t, f); end.Call.Model != asked {
					t.Fatalf("CallRecord.Model is %q, want the caller's text %q", end.Call.Model, asked)
				}
			})
		})
	}
}

func TestTwoAccountsWithDifferentSpellingsShareOneModelAndSendTheirOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a", Adapter: "up", Models: []string{callerModel}},
				{ID: "b", Adapter: "up", Models: []string{"megamodel-m3.1-flash"}},
			}
		}, withModels(map[string]ModelPolicy{callerModel: {}}), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		rec := f.serveReq(f.req(body(" MEGAMODEL-M3.1-FLASH ", false)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		l.want(t, "a", "b")
		got := f.targets()
		if len(got) != 2 || got[0].Model != callerModel || got[1].Model != "megamodel-m3.1-flash" {
			t.Fatalf("upstream models %+v, want each account's own spelling", got)
		}
		if h := rec.Result().Header; h.Get("X-Godwit-Model") != " MEGAMODEL-M3.1-FLASH " || h.Get("X-Godwit-Upstream-Model") != "megamodel-m3.1-flash" {
			t.Fatalf("model headers %q and %q", h.Get("X-Godwit-Model"), h.Get("X-Godwit-Upstream-Model"))
		}
	})
}

func TestSessionStickinessIsSharedByEveryCallerSpelling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
			scripted(&l, func(n int, _ string) error {
				if n == 1 {
					return fail()
				}
				return nil
			}))
		defer f.stop()
		if rec := f.serveReq(f.req(sessionBody("m", "S", 1, false, false))); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		got := f.sessions()
		if len(got) != 1 || got[0].Session != sessionKey("m", "S") || got[0].AccountID != "b" {
			t.Fatalf("records %+v, want one under the model key on b", got)
		}
		if rec := f.serveReq(f.req(sessionBody("M", "S", 2, false, false))); rec.Code != http.StatusOK {
			t.Fatalf("second status %d, want 200", rec.Code)
		}
		if asked := l.sent(); len(asked) != 3 || asked[2] != "b" {
			t.Fatalf("asked %v, want the second call to stay on b", asked)
		}
		if recs := f.sessions(); len(recs) != 1 || recs[0].Session != sessionKey("m", "S") {
			t.Fatalf("records %+v, want one session", recs)
		}
	})
}

func TestFallbackAttemptCountsAnotherModelKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), withModels(map[string]ModelPolicy{"m": {Fallback: []string{"b"}}}), func(f *fx) {
			f.accounts = []account.Account{{ID: "a", Adapter: "up", Models: []string{"b"}}}
		}, scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		r := f.req(body("M", false))
		r.Header.Set(contract.HeaderPolicy, "online")
		rec := f.serveReq(r)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		if n := f.count(SlotEngine, "", EventFallbackAttempt); n != 1 {
			t.Fatalf("fallback_attempt counted %d times, want 1", n)
		}
		if h := rec.Result().Header; h.Get("X-Godwit-Model") != "b" || h.Get("X-Godwit-Upstream-Model") != "b" {
			t.Fatalf("model headers %q and %q, want the fallback item's spelling", h.Get("X-Godwit-Model"), h.Get("X-Godwit-Upstream-Model"))
		}
	})
}

func TestFallbackListsAreCheckedByModelKeyAtStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		model    string
		fallback []string
	}{
		{"self fallback by case", "m", []string{"M"}},
		{"self fallback by surrounding space", "m", []string{" m "}},
		{"self fallback by kelvin sign", "k", []string{"\u212a"}},
		{"self fallback by long s", "s", []string{"\u017f"}},
		{"repeated fallback by case", "m", []string{"b", "B"}},
		{"blank fallback item", "m", []string{"  "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withPolicy("p", contract.PolicyTable{}), withModels(map[string]ModelPolicy{tc.model: {Fallback: tc.fallback}}), func(f *fx) { f.expectNewErr = true })
				if f.newErr == nil || !strings.Contains(f.newErr.Error(), "empty, duplicate or self fallback") {
					t.Fatalf("New error %v, want the fallback refused by model key", f.newErr)
				}
			})
		})
	}
}

func TestReloadRefusesFallbackListsEqualByModelKeyAndKeepsTheOptionsInForce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("p", contract.PolicyTable{}), withModels(map[string]ModelPolicy{"m": {Fallback: []string{"b"}}}))
		defer f.stop()
		before := f.eng.opts.Load().Models
		for _, tc := range []struct {
			model    string
			fallback []string
		}{
			{"m", []string{"M"}},
			{"m", []string{" m "}},
			{"k", []string{"\u212a"}},
			{"s", []string{"\u017f"}},
			{"m", []string{"b", "B"}},
			{"m", []string{"  "}},
		} {
			opts := *f.eng.opts.Load()
			opts.Models = map[string]ModelPolicy{tc.model: {Fallback: tc.fallback}}
			err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, opts))
			if err == nil || !strings.Contains(err.Error(), "empty, duplicate or self fallback") {
				t.Fatalf("Reload of %q with fallback %q: %v, want the fallback refused by model key", tc.model, tc.fallback, err)
			}
			if got := f.eng.opts.Load().Models; !reflect.DeepEqual(got, before) {
				t.Fatalf("models in force %+v, want the previous %+v", got, before)
			}
		}
	})
}

func TestReloadRejectsDuplicateModelNamesAndKeepsAccountsAndOptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		beforeAccounts, beforeOptions := f.acct.Accounts(), f.eng.opts.Load().Models
		bad := beforeAccounts[0]
		bad.Models = []string{"m", "M"}
		if err := f.eng.Reload(t.Context(), PutAccount(bad)); err == nil {
			t.Fatal("reload accepted duplicate caller names")
		}
		opts := *f.eng.opts.Load()
		opts.Models = map[string]ModelPolicy{"m": {}, "M": {}}
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err == nil {
			t.Fatal("reload accepted duplicate configuration keys")
		}
		if !reflect.DeepEqual(f.acct.Accounts(), beforeAccounts) || !reflect.DeepEqual(f.eng.opts.Load().Models, beforeOptions) {
			t.Fatal("rejected reload changed accounts or options")
		}
		if rec := f.serveReq(f.req(body("M", false))); rec.Code != http.StatusOK {
			t.Fatalf("previous account no longer serves calls: %d", rec.Code)
		}
	})
}

func TestModelPolicyIsFoundByModelKeyForEveryCallerSpelling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinityOff}}),
			scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		for _, asked := range []string{"m", "M", " m "} {
			if rec := f.serveReq(f.req(sessionBody(asked, "S", 1, false, false))); rec.Code != http.StatusOK {
				t.Fatalf("%q: status %d, want 200", asked, rec.Code)
			}
		}
		if n := f.count(SlotEngine, "", EventAffinitySkipped); n != 3 {
			t.Fatalf("affinity was skipped %d times, want 3: the configured model's policy was not found by model key", n)
		}
		if recs := f.sessions(); len(recs) != 0 {
			t.Fatalf("records %+v, want none: affinity is off", recs)
		}
	})
}
