package engine

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func serving(model string, ids ...string) []account.Account {
	var out []account.Account
	for _, id := range ids {
		out = append(out, account.Account{ID: id, Adapter: "up", Models: []string{model}})
	}
	return out
}

func eachSide(t *testing.T, ids []string, run func(t *testing.T, listed bool, project func(*fx))) {
	for _, listed := range []bool{true, false} {
		name, tag := "the listing project", "eval"
		if !listed {
			name, tag = "another project", "other"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run(t, listed, func(f *fx) {
					withProject(tag, nil)(f)
					f.opts.Projects = map[string]Project{"eval": {Accounts: ids}}
				})
			})
		})
	}
}

func side[T any](listed bool, eval, other T) T {
	if listed {
		return eval
	}
	return other
}

func TestProjectAccountsAreTheOnlySources(t *testing.T) {
	eachSide(t, []string{"a2", "a3", "b2"}, func(t *testing.T, listed bool, project func(*fx)) {
		var l attemptLog
		var pools []string
		f := newFx(t, withPolicy("online", fallbackOnline()), withModels(map[string]ModelPolicy{"m": {Policy: "online", Fallback: []string{"b"}}}),
			func(f *fx) { f.accounts = append(serving("m", "a1", "A2", "a2", "a3"), serving("b", "b1", "b2")...) }, project)
		defer f.stop()
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			pools = append(pools, call.Pool)
			if strings.EqualFold(try.Target.AccountID[:1], "a") {
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, side(listed, []string{"a2", "a3", "b2"}, []string{"a1", "A2", "a2", "a3", "b1"})...)
		if want := side(listed, "project/eval", ""); slices.ContainsFunc(pools, func(p string) bool { return p != want }) {
			t.Fatalf("pools %q, want each %q", pools, want)
		}
	})
}

func TestProjectAccountsDecideNotFoundAndTheModelList(t *testing.T) {
	eachSide(t, []string{"a2", "t1"}, func(t *testing.T, listed bool, project func(*fx)) {
		mods := []func(*fx){func(f *fx) {
			f.accounts = append(serving("m", "a1"), serving("m2", "a2")...)
			f.accounts = append(f.accounts, account.Account{ID: "t1", Adapter: "up", Models: []string{"m3"}, Template: true})
		}, project}
		if _, code, _ := listAndCall(t, "m3", mods...); code != http.StatusServiceUnavailable {
			t.Fatalf("a model only a listed template serves answered %d, want 503", code)
		}
		listedModels, code, _ := listAndCall(t, "m", mods...)
		if want := side(listed, []string{"m2"}, []string{"m", "m2"}); !slices.Equal(listedModels, want) {
			t.Fatalf("listed %v, want %v", listedModels, want)
		}
		if want := side(listed, http.StatusNotFound, http.StatusOK); code != want {
			t.Fatalf("status %d, want %d", code, want)
		}
		f := newModelListFx(t, mods...)
		defer f.stop()
		if got, want := f.modelList(http.MethodGet, "/v1/models/m", modelListHeader()).Code, side(listed, http.StatusNotFound, http.StatusOK); got != want {
			t.Fatalf("GET /v1/models/m answered %d, want %d", got, want)
		}
	})
}

func TestProjectAccountsLeaveUpstreamKeysAndProjectsWithoutAList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var pool string
		f := newFx(t, withDirect, withProject("eval", &Project{Accounts: []string{"ghost"}}))
		defer f.stop()
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			pool = call.Pool + "@" + try.Target.AccountID
			return contract.Reply{Result: defaultResult()}, nil
		}
		if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK || pool != "@t1" {
			t.Fatalf("status %d, pool and account %q", rec.Code, pool)
		}
		lf := newModelListFx(t, withDirect, withProject("eval", &Project{Accounts: []string{"ghost"}}))
		defer lf.stop()
		header := modelListHeader(func(h http.Header) { h.Set(headerUpstreamKey, upKey) })
		if got := listedIDs(t, lf.modelList(http.MethodGet, "/v1/models", header)); !slices.Equal(got, []string{"m"}) {
			t.Fatalf("listed with an upstream key %v", got)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		var pool string
		f := newFx(t, withProject("eval", &Project{Policy: "standard"}))
		defer f.stop()
		f.ups[0].send = func(_ context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			pool = call.Pool
			return contract.Reply{Result: defaultResult()}, nil
		}
		if rec := f.serve(false); rec.Code != http.StatusOK || pool != "" {
			t.Fatalf("status %d, pool %q for a project without a list", rec.Code, pool)
		}
	})
}

func TestProjectAccountsHideUnlistedAccountsFromTheLoop(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	full := serving("m", "a2", "a1", "a3")
	full[0].Limits = one
	for _, tc := range []struct {
		name        string
		accounts    []account.Account
		ids         []string
		prep        func(t *testing.T, f *fx)
		eval, other []string
	}{
		{"a half-open breaker is not probed", serving("m", "a1", "a2"), []string{"a2"}, func(_ *testing.T, f *fx) {
			f.openBreaker("a1")
			time.Sleep(time.Minute)
		}, []string{"a2"}, []string{"a1"}},
		{"a full account gives way to a listed account", full, []string{"a2", "a3"}, func(t *testing.T, f *fx) {
			if _, err := f.eng.admit.Admit(context.Background(), "a2", one); err != nil {
				t.Fatal(err)
			}
		}, []string{"a3"}, []string{"a1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachSide(t, tc.ids, func(t *testing.T, listed bool, project func(*fx)) {
				var l attemptLog
				f := newFx(t, func(f *fx) { f.accounts = slices.Clone(tc.accounts) }, scripted(&l, func(int, string) error { return nil }), project)
				defer f.stop()
				tc.prep(t, f)
				if rec := f.serve(false); rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				l.want(t, side(listed, tc.eval, tc.other)...)
			})
		})
	}
}

func TestProjectAccountsKeepTheSessionRecordOfAnUnlistedAccount(t *testing.T) {
	eachSide(t, []string{"a2"}, func(t *testing.T, listed bool, project func(*fx)) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), noRetries, withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
			scripted(&l, func(_ int, acct string) error {
				if acct == "a2" {
					return &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest}
				}
				return nil
			}), project)
		defer f.stop()
		now := time.Now()
		f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "a1", Model: "m", At: now}, now)
		f.serveIn("S", 2, false, false)
		l.want(t, side(listed, []string{"a2"}, []string{"a1"})...)
		if rs := f.sessions(); len(rs) != 1 || rs[0].AccountID != "a1" {
			t.Fatalf("session records %+v, want the one of a1", rs)
		}
		event := side(listed, EventAffinitySkipped, EventAffinityKept)
		if n := f.count(SlotEngine, "", event); n != 1 {
			t.Fatalf("%s counted %d times, want 1", event, n)
		}
	})
}

func failWith(t *testing.T, f *fx, id string, cool contract.Cooldown) {
	t.Helper()
	for _, q := range f.acct.QuotaAccounts() {
		if q.Account.ID == id {
			if err := f.acct.Fail(id, q.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &cool}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestProjectAccountsDecideSkipsAndRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name    string
		forever bool
		eval    string
	}{
		{"the listed account comes back in 30 seconds", false, "30"},
		{"the listed account never comes back", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachSide(t, []string{"a2"}, func(t *testing.T, listed bool, project func(*fx)) {
				f := newFx(t, accountsFor("a1", "a2", "a3"), cooldownLimit(time.Second), project)
				defer f.stop()
				f.openBreaker("a1")
				cool := contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(30 * time.Second)}
				if tc.forever {
					cool = contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}
				}
				failWith(t, f, "a2", cool)
				coolFor(t, f, "a3", 10*time.Second)
				rec := f.serve(false)
				var skipped []string
				for _, s := range endRecord(t, f).Call.Skips {
					if !slices.Contains(skipped, s.Account) {
						skipped = append(skipped, s.Account)
					}
				}
				slices.Sort(skipped)
				if want := side(listed, []string{"a2"}, []string{"a1", "a2", "a3"}); !slices.Equal(skipped, want) {
					t.Fatalf("skipped %v, want %v", skipped, want)
				}
				if got, want := rec.Header().Get("Retry-After"), side(listed, tc.eval, "10"); rec.Code != http.StatusServiceUnavailable || got != want {
					t.Fatalf("status %d, Retry-After %q, want 503 and %q", rec.Code, got, want)
				}
			})
		})
	}
}

func TestProjectAccountsDecideQuotaRestoration(t *testing.T) {
	for _, tc := range []struct {
		name        string
		prep        func(t *testing.T, f *fx)
		eval, other []string
	}{
		{"only an unlisted account could be restored", func(t *testing.T, f *fx) {
			coolFor(t, f, "a1", time.Hour)
			failWith(t, f, "a2", contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour)})
		}, nil, []string{"a1"}},
		{"an unlisted probe does not hold back the question", func(t *testing.T, f *fx) {
			f.openBreaker("a1")
			time.Sleep(time.Minute)
			if tk, _ := f.eng.breakers.Enter("a1", 1, time.Now(), "other-call"); tk == nil {
				t.Fatal("probe not taken")
			}
			coolFor(t, f, "a2", time.Hour)
		}, []string{"a2"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachSide(t, []string{"a2"}, func(t *testing.T, listed bool, project func(*fx)) {
				p := &restoreProbe{}
				f := newRestoreFx(t, p, accountsFor("a1", "a2"), project)
				defer f.stop()
				tc.prep(t, f)
				f.serve(false)
				wantRestores(t, p, side(listed, tc.eval, tc.other)...)
				if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); listed && tc.eval == nil && len(cands) != 0 {
					t.Fatalf("a cooldown was cleared: %v", cands)
				}
			})
		})
	}
}

func TestProjectAccountsStallOnTheirOwnSuccess(t *testing.T) {
	for _, list := range [][]string{{"a1"}, nil, {"a1", "t1"}} {
		t.Run(strings.Join(list, ","), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withDirect, cooldownLimit(5*time.Second), withProject("eval", &Project{Accounts: list, Policy: "standard"}), scripted(&l, func(_ int, acct string) error {
					if acct == "a1" {
						return pushedFor(5 * time.Second)
					}
					return nil
				}))
				defer f.stop()
				var wg sync.WaitGroup
				f.directCalls(&wg, "m", 0, 90*time.Second, 720*time.Second)
				r := f.req(body("m", false))
				r.Header.Set(contract.HeaderDeadline, "702")
				start := time.Now()
				f.serveReq(r)
				elapsed := time.Since(start)
				wg.Wait()
				if len(list) == 1 {
					if elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
						t.Fatalf("the call ended after %v, want just past 300 seconds", elapsed)
					}
					f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
					return
				}
				if elapsed < 700*time.Second || f.count(SlotEngine, "", EventStalled) != 0 {
					t.Fatalf("the call ended after %v with %d stalls, want the deadline and none", elapsed, f.count(SlotEngine, "", EventStalled))
				}
			})
		})
	}
}

func TestProjectAccountsWarnAboutUnknownIDs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withProject("eval", &Project{Accounts: []string{"spare", "a1", "ghost"}}), func(f *fx) {
			f.opts.Projects["alpha"] = Project{Accounts: []string{"gone", "spare"}}
		}, scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		seen := 0
		want := func(step string, pairs ...string) {
			t.Helper()
			hits := warnings(f, "project account list names an account that does not exist")
			var got []string
			for _, h := range hits[seen:] {
				got = append(got, fmt.Sprint(h["level"], " ", h["project"], "/", h["account"]))
			}
			if seen = len(hits); !slices.Equal(got, pairs) {
				t.Fatalf("warnings %s: %q, want %q", step, got, pairs)
			}
		}
		reload := func(c Change) {
			t.Helper()
			if err := f.eng.Reload(context.Background(), c); err != nil {
				t.Fatal(err)
			}
		}
		want("at start", "WARN alpha/gone", "WARN alpha/spare", "WARN eval/spare", "WARN eval/ghost")
		reload(PutAccount(account.Account{ID: "ghost", Adapter: "up", Models: []string{"m"}}))
		want("after ghost was added", "WARN alpha/gone", "WARN alpha/spare", "WARN eval/spare")
		reload(RemoveAccount("a1"))
		want("after a1 was removed", "WARN alpha/gone", "WARN alpha/spare", "WARN eval/spare", "WARN eval/a1")
		reload(PutAccount(f.accounts[0]))
		want("after a1 came back", "WARN alpha/gone", "WARN alpha/spare", "WARN eval/spare")
		opts := cloneOptions(*f.eng.opts.Load())
		eval := opts.Projects["eval"]
		eval.Accounts = append(eval.Accounts, "newcomer")
		opts.Projects["eval"] = eval
		reload(ReplaceConfig(f.entries, opts))
		want("after the configuration named a new ID", "WARN alpha/gone", "WARN alpha/spare", "WARN eval/spare", "WARN eval/newcomer")
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "ghost")
	})
}

func TestProjectAccountsBelongOnlyToTheProjectThatWritesThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var pools []string
		f := newFx(t, accountsFor("a1", "a2", "a3", "a4"), func(f *fx) {
			f.opts.Projects = map[string]Project{"eval": {Accounts: []string{"a2", "a3"}}, "ops": {Accounts: []string{"a3", "a4"}}, "free": {Policy: "standard"}}
		})
		defer f.stop()
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			pools = append(pools, call.Pool)
			return contract.Reply{Result: defaultResult()}, nil
		}
		for _, project := range []string{"eval", "ops", "free", "eval", "free", "ops"} {
			f.auth.caller = &contract.Caller{KeyID: "key-1", Tags: map[string]string{contract.TagProject: project}}
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("%s answered %d", project, rec.Code)
			}
		}
		l.want(t, "a2", "a3", "a1", "a2", "a1", "a3")
		if want := []string{"project/eval", "project/ops", "", "project/eval", "", "project/ops"}; !slices.Equal(pools, want) {
			t.Fatalf("pools %q, want %q", pools, want)
		}
	})
}

func TestProgressTakesTheLatestSuccessOfTheListedAccounts(t *testing.T) {
	var p progress
	start := time.Unix(1000, 0)
	p.mark("m", "a1", "up", start)
	p.mark("m", "a2", "up", start.Add(time.Hour))
	p.mark("m", "a3", "up", start.Add(2*time.Hour))
	p.mark("other", "a1", "up", start.Add(10*time.Hour))
	now := start.Add(3 * time.Hour)
	for _, tc := range []struct {
		name  string
		allow map[string]struct{}
		idle  time.Duration
		ok    bool
	}{
		{"every account", nil, time.Hour, true},
		{"the older two", map[string]struct{}{"a1": {}, "a2": {}}, 2 * time.Hour, true},
		{"one account", map[string]struct{}{"a1": {}}, 3 * time.Hour, true},
		{"no success among the listed", map[string]struct{}{"a4": {}}, 0, false},
	} {
		if idle, ok := p.since("m", scopeOf(tc.allow), now); idle != tc.idle || ok != tc.ok {
			t.Fatalf("%s: idle %v and ok %v, want %v and %v", tc.name, idle, ok, tc.idle, tc.ok)
		}
	}
}

func scopeOf(allow map[string]struct{}) *account.Scope {
	if allow == nil {
		return nil
	}
	return &account.Scope{IDs: allow}
}
