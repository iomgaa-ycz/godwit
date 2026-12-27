package engine

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func withModels(models map[string]ModelPolicy) func(*fx) {
	return func(f *fx) { f.opts.Models = models }
}

func TestModelsStrategyAtStart(t *testing.T) {
	for _, c := range []struct {
		name       string
		strategies []string
		models     map[string]ModelPolicy
		want       []string
	}{
		{"a registered strategy", []string{"s1"}, map[string]ModelPolicy{"m": {Strategy: "s1"}}, nil},
		{"no strategy, only an affinity", nil, map[string]ModelPolicy{"m": {Affinity: AffinityOff}}, nil},
		{"a strategy no plugin registers", []string{"s1"}, map[string]ModelPolicy{"m": {Strategy: "s1"}, "m2": {Strategy: "s2"}}, []string{`model "m2"`, `strategy "s2"`, "no enabled plugin registers"}},
		{"no strategy plugin at all", nil, map[string]ModelPolicy{"m": {Strategy: "s1"}}, []string{`model "m"`, `strategy "s1"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withStrategies(c.strategies...), withModels(c.models), func(f *fx) { f.expectNewErr = true })
				defer f.stop()
				if len(c.want) == 0 {
					if f.newErr != nil {
						t.Fatalf("New: %v", f.newErr)
					}
					if got := f.eng.opts.Load().Models; !reflect.DeepEqual(got, c.models) {
						t.Errorf("models in force %+v, want %+v", got, c.models)
					}
					return
				}
				if f.newErr == nil {
					t.Fatal("New succeeded, want it refused")
				}
				for _, w := range c.want {
					if !strings.Contains(f.newErr.Error(), w) {
						t.Errorf("the error lacks %q: %v", w, f.newErr)
					}
				}
			})
		})
	}
}

func TestReloadTakesModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withStrategies("s1"))
		defer f.stop()
		opts := f.opts
		opts.Models = map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}
		if err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, opts)); err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if got := f.eng.opts.Load().Models; !reflect.DeepEqual(got, opts.Models) {
			t.Errorf("models in force %+v, want %+v", got, opts.Models)
		}
	})
}

const unservedModelMessage = "no account serves"

func unservedModelWarnings(f *fx) []map[string]any {
	f.t.Helper()
	var out []map[string]any
	for _, m := range f.logged("WARN") {
		if msg, _ := m["msg"].(string); strings.Contains(msg, unservedModelMessage) {
			out = append(out, m)
		}
	}
	return out
}

func TestModelsWithoutAccountWarnAtStart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accounts []account.Account
		model    string
		warn     bool
	}{
		{
			name:     "a misspelled model",
			accounts: []account.Account{{ID: "a1", Adapter: "up", Models: []string{"example-model"}}},
			model:    "example-modle",
			warn:     true,
		},
		{
			name:  "a served model",
			model: "m",
		},
		{
			name: "the caller name of an aliased model",
			accounts: []account.Account{{
				ID: "a1", Adapter: "up", Models: []string{"m"},
				UpstreamNames: map[string]string{"m": "upstream-m"},
			}},
			model: "m",
		},
		{
			name: "the upstream name is not a served caller name",
			accounts: []account.Account{{
				ID: "a1", Adapter: "up", Models: []string{"m"},
				UpstreamNames: map[string]string{"m": "upstream-m"},
			}},
			model: "upstream-m",
			warn:  true,
		},
		{
			name:     "a model served by a template account",
			accounts: []account.Account{{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true}},
			model:    "m",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withModels(map[string]ModelPolicy{tc.model: {}}), func(f *fx) {
					if tc.accounts != nil {
						f.accounts = tc.accounts
					}
				})
				defer f.stop()
				warnings := unservedModelWarnings(f)
				if !tc.warn {
					if len(warnings) != 0 {
						t.Fatalf("unserved-model warnings %+v, want none", warnings)
					}
					return
				}
				if len(warnings) != 1 || warnings[0]["model"] != tc.model {
					t.Fatalf("unserved-model warnings %+v, want one naming %q", warnings, tc.model)
				}
			})
		})
	}
}

func TestModelsWithoutAccountWarnOnReload(t *testing.T) {
	for _, tc := range []struct {
		name   string
		models map[string]ModelPolicy
		change func(*fx) Change
		model  string
		after  []Change
	}{
		{
			name: "a misspelled models entry",
			change: func(f *fx) Change {
				opts := f.opts
				opts.Models = map[string]ModelPolicy{"example-modle": {}}
				return ReplaceConfig(f.entries, opts)
			},
			model: "example-modle",
			after: []Change{PutAccount(account.Account{ID: "a2", Adapter: "up", Models: []string{"example-modle"}})},
		},
		{
			name:   "an account edit leaves the model unserved",
			models: map[string]ModelPolicy{"m": {}},
			change: func(*fx) Change {
				return PutAccount(account.Account{ID: "a1", Adapter: "up", Models: []string{"other"}})
			},
			model: "m",
			after: []Change{PutAccount(account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}})},
		},
		{
			name:   "removing the last serving account",
			models: map[string]ModelPolicy{"m": {}},
			change: func(*fx) Change {
				return PutAccount(account.Account{ID: "a2", Adapter: "up", Models: []string{"other"}})
			},
			after: []Change{RemoveAccount("a1")},
			model: "m",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withModels(tc.models))
				defer f.stop()
				if err := f.eng.Reload(context.Background(), tc.change(f)); err != nil {
					t.Fatal(err)
				}
				for _, c := range tc.after {
					if err := f.eng.Reload(context.Background(), c); err != nil {
						t.Fatal(err)
					}
				}
				warnings := unservedModelWarnings(f)
				if len(warnings) != 1 || warnings[0]["model"] != tc.model {
					t.Fatalf("unserved-model warnings %+v, want one naming %q", warnings, tc.model)
				}
			})
		})
	}
}

func TestModelsWithoutAccountDoNotWarnOnFailedReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}))
		defer f.stop()
		before := *f.eng.opts.Load()
		opts := f.opts
		opts.Models = map[string]ModelPolicy{
			"m":              {Strategy: "s2"},
			"unserved-model": {},
		}
		err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, opts))
		if err == nil {
			t.Fatal("Reload succeeded, want it refused")
		}
		for _, want := range []string{"step 2", `model "m"`, `strategy "s2"`, "no enabled plugin registers"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the error lacks %q: %v", want, err)
			}
		}
		if got := *f.eng.opts.Load(); !reflect.DeepEqual(got, before) {
			t.Errorf("options in force %+v, want unchanged %+v", got, before)
		}
		if warnings := unservedModelWarnings(f); len(warnings) != 0 {
			t.Errorf("unserved-model warnings %+v after refused Reload, want none", warnings)
		}
	})
}

func TestReloadWeightAndPriorityKeepTheBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"))
		defer f.stop()
		f.openBreaker("a1")
		pushback := &contract.Failure{Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests}
		if err := f.acct.Fail("a1", 1, "m", pushback, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		changed := account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}, Weight: 7, Priority: 3}
		if err := f.eng.Reload(context.Background(), PutAccount(changed)); err != nil {
			t.Fatal(err)
		}
		if st, ok := f.brk("a1"); !ok || st.State != breaker.Open || st.Generation != 1 {
			t.Fatalf("breaker of a1: %+v, want it kept, open, generation 1", st)
		}
		if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 || cands[0].Account.ID != "a2" {
			t.Fatalf("candidates %+v, want a1 still cooling", cands)
		}

		cands, _ := f.acct.Candidates("m", time.Now().Add(time.Minute), nil, nil)
		if len(cands) != 2 || cands[0].Generation != 1 || cands[0].Info.Weight != 7 || cands[0].Priority != 3 {
			t.Fatalf("candidates %+v, want a1 at generation 1 with weight 7 and priority 3", cands)
		}
	})
}
