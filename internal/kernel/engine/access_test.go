package engine

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func notRestored(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
	return contract.RestoreResult{}, nil
}

func verdictFor(project string, accounts, models []string) *contract.AuthVerdict {
	caller := &contract.Caller{KeyID: "key-1", DirectKey: true, Tags: map[string]string{}}
	if project != "" {
		caller.Tags[contract.TagProject] = project
	}
	return &contract.AuthVerdict{Caller: caller, AllowedAccounts: accounts, AllowedModels: models}
}

func withVerdict(project string, accounts, models []string) func(*fx) {
	return func(f *fx) { f.authResult = verdictFor(project, accounts, models) }
}

func poolLog(l *attemptLog, pools *[]string) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			*pools = append(*pools, call.Pool)
			return contract.Reply{Result: defaultResult()}, nil
		}
	}
}

func skippedAccounts(t *testing.T, f *fx) []string {
	t.Helper()
	var out []string
	for _, s := range endRecord(t, f).Call.Skips {
		if !slices.Contains(out, s.Account) {
			out = append(out, s.Account)
		}
	}
	slices.Sort(out)
	return out
}

func TestAccessIntersectsBothLayers(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		project, caller          []string
		unlimited                bool
		allowed, denied          []string
		projectModel, callerOnly []string
		models, refused          []string
	}{
		{name: "both unset", unlimited: true, allowed: []string{"a", "b"}, models: []string{"m", "n"}},
		{name: "only the project", project: []string{"a"}, allowed: []string{"a"}, denied: []string{"b"}, projectModel: []string{"M"}, models: []string{"m"}, refused: []string{"n"}},
		{name: "only the caller", caller: []string{"b"}, allowed: []string{"b"}, denied: []string{"a"}, callerOnly: []string{" N "}, models: []string{"n"}, refused: []string{"m"}},
		{name: "overlap", project: []string{"a", "b"}, caller: []string{"b", "c"}, allowed: []string{"b"}, denied: []string{"a", "c"}, projectModel: []string{"m", "n"}, callerOnly: []string{"N", "o"}, models: []string{"n"}, refused: []string{"m", "o"}},
		{name: "disjoint", project: []string{"a"}, caller: []string{"b"}, denied: []string{"a", "b"}, projectModel: []string{"m"}, callerOnly: []string{"n"}, refused: []string{"m", "n"}},
		{name: "empty project", project: []string{}, caller: []string{"b"}, denied: []string{"a", "b"}, projectModel: []string{}, callerOnly: []string{"n"}, refused: []string{"m", "n"}},
		{name: "empty caller", project: []string{"a"}, caller: []string{}, denied: []string{"a", "b"}, projectModel: []string{"m"}, callerOnly: []string{}, refused: []string{"m", "n"}},
		{name: "empty caller alone", caller: []string{}, denied: []string{"a", "b"}, callerOnly: []string{}, refused: []string{"m", "n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Projects: map[string]Project{"eval": {Accounts: tc.project, Models: tc.projectModel}}}
			verdict := verdictFor("eval", tc.caller, tc.callerOnly)
			a := newAccess(opts.project(verdict.Caller), hook.Verdict{AllowedAccounts: verdict.AllowedAccounts, AllowedModels: verdict.AllowedModels})
			if (a.accounts == nil) != tc.unlimited {
				t.Fatalf("account set %v, want nil %t", a.accounts, tc.unlimited)
			}
			for id, want := range wanted(tc.allowed, tc.denied) {
				if a.allowsAccount(id) != want {
					t.Errorf("account %s allowed %t, want %t", id, !want, want)
				}
			}
			for model, want := range wanted(tc.models, tc.refused) {
				if a.allowsModel(model) != want {
					t.Errorf("model %s allowed %t, want %t", model, !want, want)
				}
			}
		})
	}
}

func wanted(yes, no []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range yes {
		out[s] = true
	}
	for _, s := range no {
		out[s] = false
	}
	return out
}

func TestCallerAccountsSplitOneModel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		project  []string
		accounts []string
		tried    []string
		pool     string
	}{
		{"an unrestricted caller reaches all four", nil, nil, []string{"s1", "s2", "v1", "v2"}, ""},
		{"a restricted caller reaches its two", nil, []string{"s2", "s1"}, []string{"s1", "s2"}, "scope/11183d6d49670d87"},
		{"a one-account project binds an unrestricted caller", []string{"v2"}, nil, []string{"v2"}, "project/eval"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				var pools []string
				f := newFx(t, accountsFor("s1", "s2", "v1", "v2"), withPolicy("online", executionOnline()), withModels(map[string]ModelPolicy{"m": {Policy: "online"}}),
					withVerdict("eval", tc.accounts, nil), func(f *fx) { f.opts.Projects = map[string]Project{"eval": {Accounts: tc.project}} })
				defer f.stop()
				f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					pools = append(pools, call.Pool)
					if l.add(try.Target.AccountID) < len(tc.tried) {
						return contract.Reply{}, fail()
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
				if w := f.serve(false); w.Code != http.StatusOK {
					t.Fatalf("status %d", w.Code)
				}
				l.want(t, tc.tried...)
				if slices.ContainsFunc(pools, func(p string) bool { return p != tc.pool }) {
					t.Fatalf("pools %q, want each %q", pools, tc.pool)
				}
			})
		})
	}
}

func TestCallerAccountsNeverSpillWhileOthersAreIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{restore: notRestored}
		f := newRestoreFx(t, p, accountsFor("s1", "s2", "v1", "v2"), cooldownLimit(time.Second), withVerdict("", []string{"s1", "s2"}, nil))
		defer f.stop()
		coolFor(t, f, "s1", 30*time.Second)
		coolFor(t, f, "s2", 40*time.Second)
		f.openBreaker("v1")
		w := f.serve(false)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "30" || f.j.count("up.Send") != 0 {
			t.Fatalf("status %d, Retry-After %q, %d sends", w.Code, w.Header().Get("Retry-After"), f.j.count("up.Send"))
		}
		wantRestores(t, p, "s1", "s2")
		if got := skippedAccounts(t, f); !slices.Equal(got, []string{"s1", "s2"}) {
			t.Fatalf("skipped %v", got)
		}
	})
}

func TestCallerAccountsStallOnTheirOwnSuccess(t *testing.T) {
	for _, restricted := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			var accounts []string
			if restricted {
				accounts = []string{"s1"}
			}
			f := newFx(t, accountsFor("s1"), cooldownLimit(5*time.Second), withVerdict("", accounts, nil),
				scripted(&l, func(int, string) error { return pushedFor(5 * time.Second) }))
			defer f.stop()
			done := make(chan struct{})
			go func() {
				defer close(done)
				for range 40 {
					f.eng.progress.mark(modelkey.Key("m"), "v1", "up", time.Now())
					time.Sleep(10 * time.Second)
				}
			}()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "390")
			start := time.Now()
			f.serveReq(r)
			elapsed := time.Since(start)
			<-done
			if stalled := f.count(SlotEngine, "", EventStalled) == 1; stalled != restricted || (elapsed < 310*time.Second) != restricted {
				t.Fatalf("restricted %t: stalled %t after %v", restricted, stalled, elapsed)
			}
		})
	}
}

func TestCallerScopeDecidesTheRefusalOrder(t *testing.T) {
	for _, tc := range []struct {
		name             string
		accounts, models []string
		model            string
		status           int
		code, message    string
	}{
		{"nothing set", nil, nil, "m", http.StatusOK, "", ""},
		{"no model at all", nil, []string{}, "m", http.StatusForbidden, "model_not_allowed", `model "m" is not allowed`},
		{"neither models nor accounts", []string{}, []string{}, "m", http.StatusForbidden, "model_not_allowed", `model "m" is not allowed`},
		{"an unserved model outside the list", nil, []string{"m"}, "ghost", http.StatusForbidden, "model_not_allowed", `model "ghost" is not allowed`},
		{"another model", nil, []string{"m2"}, "m", http.StatusForbidden, "model_not_allowed", `model "m" is not allowed`},
		{"the same model in another spelling", nil, []string{" M "}, "m", http.StatusOK, "", ""},
		{"no account at all", []string{}, nil, "m", http.StatusNotFound, "model_not_found", `model "m" is not served by this gateway`},
		{"an account that serves something else", []string{"a2"}, []string{"m"}, "m", http.StatusNotFound, "model_not_found", `model "m" is not served by this gateway`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withCache(defaultResult()), withVerdict("eval", tc.accounts, tc.models), func(f *fx) {
					f.accounts = append(serving("m", "a1"), serving("m2", "a2")...)
				})
				defer f.stop()
				w := f.serveReq(f.req(body(tc.model, false)))
				if w.Code != tc.status {
					t.Fatalf("status %d %s, want %d", w.Code, w.Body, tc.status)
				}
				hit := endRecord(t, f).Call.CacheHit
				if hit != (tc.status == http.StatusOK) {
					t.Fatalf("cache hit %t with status %d", hit, w.Code)
				}
				if tc.status != http.StatusOK {
					if o := f.outcomeWritten(); o.Code != tc.code || o.Message != tc.message {
						t.Fatalf("outcome %+v", o)
					}
				}
			})
		})
	}
}

func TestCallerModelsCannotBeBypassedByFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accounts []account.Account
		models   []string
		status   int
		sent     []string
		listed   bool
		asked    []string
		skipped  []string
	}{
		{"the primary is cooling", append(serving("m", "a1"), serving("b", "b1")...), []string{"m"}, http.StatusServiceUnavailable, nil, true, []string{"a1"}, []string{"a1"}},
		{"nobody serves the primary", serving("b", "b1"), []string{"m"}, http.StatusNotFound, nil, false, nil, nil},
		{"the fallback is allowed", append(serving("m", "a1"), serving("b", "b1")...), []string{"m", "B"}, http.StatusServiceUnavailable, nil, true, []string{"a1", "b1"}, []string{"a1", "b1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{restore: notRestored}
				mods := append(onlineFallbackTo([]string{"b"}, tc.accounts...), cooldownLimit(time.Second), withVerdict("", nil, tc.models))
				f := newRestoreFx(t, p, mods...)
				defer f.stop()
				for _, a := range tc.accounts {
					failWithModel(t, f, a.ID, a.Models[0], contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(time.Hour)})
				}
				w := f.serve(false)
				if w.Code != tc.status || f.j.count("up.Send") != 0 {
					t.Fatalf("status %d, %d sends", w.Code, f.j.count("up.Send"))
				}
				wantRestores(t, p, tc.asked...)
				if got := skippedAccounts(t, f); !slices.Equal(got, tc.skipped) {
					t.Fatalf("skipped %v, want %v", got, tc.skipped)
				}
				lf := newModelListFx(t, mods...)
				defer lf.stop()
				if got := listedIDs(t, lf.modelList(http.MethodGet, "/v1/models", modelListHeader())); slices.Contains(got, "m") != tc.listed {
					t.Fatalf("listed %v", got)
				}
			})
		})
	}
}

func failWithModel(t *testing.T, f *fx, id, model string, cool contract.Cooldown) {
	t.Helper()
	for _, q := range f.acct.QuotaAccounts() {
		if q.Account.ID == id {
			if err := f.acct.Fail(id, q.Generation, model, &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &cool}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestModelListFollowsTheCallerScope(t *testing.T) {
	for _, tc := range []struct {
		name             string
		project          Project
		accounts, models []string
		want             []string
	}{
		{"nothing set", Project{}, nil, nil, []string{"alias", "both", "std", "vip"}},
		{"accounts only", Project{}, []string{"s1"}, nil, []string{"alias", "both", "std"}},
		{"other accounts leave the fallback unserved", Project{}, []string{"v1"}, nil, []string{"both", "vip"}},
		{"project and caller accounts", Project{Accounts: []string{"v1"}}, []string{"s1"}, nil, nil},
		{"empty accounts", Project{}, []string{}, nil, nil},
		{"models only", Project{}, nil, []string{"BOTH", "vip"}, []string{"both", "vip"}},
		{"project and caller models", Project{Models: []string{"both", "std"}}, nil, []string{"both", "vip"}, []string{"both"}},
		{"empty models", Project{}, nil, []string{}, nil},
		{"a fallback-only model without its fallback", Project{}, nil, []string{"alias"}, nil},
		{"a fallback-only model with its fallback", Project{}, []string{"s1"}, []string{"alias", "std"}, []string{"alias", "std"}},
		{"a fallback without the model itself", Project{}, nil, []string{"std"}, []string{"std"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newModelListFx(t, withPolicy("online", fallbackOnline()), withVerdict("eval", tc.accounts, tc.models), func(f *fx) {
					f.opts.Models = map[string]ModelPolicy{"alias": {Policy: "online", Fallback: []string{"std"}}}
					f.opts.Projects = map[string]Project{"eval": tc.project}
					f.accounts = []account.Account{{ID: "s1", Adapter: "up", Models: []string{"both", "std"}}, {ID: "v1", Adapter: "up", Models: []string{"both", "vip"}}}
				})
				defer f.stop()
				if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", modelListHeader())); !slices.Equal(got, tc.want) {
					t.Fatalf("listed %v, want %v", got, tc.want)
				}
				for _, model := range []string{"alias", "both", "std", "vip"} {
					code := http.StatusNotFound
					if slices.Contains(tc.want, model) {
						code = http.StatusOK
					}
					if got := f.modelList(http.MethodGet, "/v1/models/"+model, modelListHeader()); got.Code != code {
						t.Fatalf("GET /v1/models/%s answered %d %s, want %d", model, got.Code, got.Body, code)
					}
				}
			})
		})
	}
}

func TestCallerScopeWithAnUpstreamKey(t *testing.T) {
	for _, tc := range []struct {
		name   string
		models []string
		status int
	}{
		{"models unset", nil, http.StatusOK},
		{"the model is allowed", []string{"M"}, http.StatusOK},
		{"another model", []string{"m2"}, http.StatusForbidden},
		{"no model", []string{}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				var pools []string
				f := newFx(t, withDirect, poolLog(&l, &pools), withVerdict("", []string{}, tc.models))
				defer f.stop()
				w := f.serveReq(f.directReq("m", false))
				if w.Code != tc.status {
					t.Fatalf("status %d %s, want %d", w.Code, w.Body, tc.status)
				}
				if tc.status == http.StatusOK {
					l.want(t, "t1")
					if pools[0] != "" {
						t.Fatalf("pool %q", pools[0])
					}
				} else if o := f.outcomeWritten(); o.Code != "model_not_allowed" || o.Message != `model "m" is not allowed` {
					t.Fatalf("outcome %+v", o)
				}
				lf := newModelListFx(t, withDirect, withVerdict("", []string{}, tc.models))
				defer lf.stop()
				header := modelListHeader(func(h http.Header) { h.Set(headerUpstreamKey, upKey) })
				if got := listedIDs(t, lf.modelList(http.MethodGet, "/v1/models", header)); slices.Contains(got, "m") != (tc.status == http.StatusOK) {
					t.Fatalf("listed %v", got)
				}
			})
		})
	}
}

func TestCallerScopeNamesThePool(t *testing.T) {
	const s1, both = "scope/e8bc163c82eee18733288c7d4ac636db3a6deb013ef2d37b68322be20edc45cc", "scope/11183d6d49670d87"
	for _, tc := range []struct {
		name     string
		project  []string
		accounts []string
		far      bool
		want     string
	}{
		{"unset", nil, nil, false, ""},
		{"unset in a project over two protocols", []string{"s1"}, nil, true, "project/eval protocol/" + protoIn},
		{"order and repeats do not matter", nil, []string{"s2", "s1", "s2"}, false, both},
		{"all three parts", []string{"s1", "s2", "v1"}, []string{"s2", "s1", "ghost"}, true, "project/eval protocol/" + protoIn + " " + both},
		{"unreached accounts still count", nil, []string{"s1", "s2"}, true, "protocol/" + protoIn + " " + both},
		{"the intersection is what counts", []string{"s1"}, []string{"s1", "s2"}, false, "project/eval " + s1[:len("scope/")+16]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				var pools []string
				mods := []func(*fx){accountsFor("s1", "s2"), poolLog(&l, &pools), withVerdict("eval", tc.accounts, nil), func(f *fx) {
					f.opts.Projects = map[string]Project{"eval": {Accounts: tc.project}}
				}}
				if tc.far {
					mods = append(mods, farAccounts("m", "z1"))
				}
				f := newFx(t, mods...)
				defer f.stop()
				if w := f.serve(false); w.Code != http.StatusOK || !slices.Equal(pools, []string{tc.want}) {
					t.Fatalf("status %d, pools %q, want %q", w.Code, pools, tc.want)
				}
			})
		})
	}
}

func TestCallerScopeIsFixedForTheCallInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var pools []string
		release := make(chan struct{})
		f := newFx(t, accountsFor("s1", "s2", "v1"), withPolicy("online", executionOnline()), withModels(map[string]ModelPolicy{"m": {Policy: "online"}}), withVerdict("", []string{"s1", "s2"}, []string{"m"}))
		defer f.stop()
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			pools = append(pools, call.Pool)
			if l.add(try.Target.AccountID) == 1 {
				<-release
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		first := f.authResult
		done := make(chan int)
		go func() { done <- f.serve(false).Code }()
		synctest.Wait()
		first.AllowedAccounts[0], first.AllowedAccounts[1], first.AllowedModels[0] = "v1", "v1", "other"
		retagged := f.accounts[1]
		retagged.SourceTags = []string{"moved"}
		if err := f.eng.Reload(t.Context(), PutAccount(retagged)); err != nil {
			t.Fatal(err)
		}
		f.authResult = verdictFor("", []string{"v1"}, nil)
		close(release)
		if code := <-done; code != http.StatusOK {
			t.Fatalf("the call in flight answered %d", code)
		}
		l.want(t, "s1", "s2")
		if pools[0] != pools[1] || !strings.HasPrefix(pools[0], "scope/") {
			t.Fatalf("pools %q", pools)
		}
		if code := f.serve(false).Code; code != http.StatusOK {
			t.Fatalf("the next call answered %d", code)
		}
		l.want(t, "s1", "s2", "v1")
	})
}
