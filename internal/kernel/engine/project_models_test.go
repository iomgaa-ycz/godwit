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
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

func listing(models ...string) func(*fx) {
	return withProject("eval", &Project{Models: models})
}

func TestProjectModelListRefusesOtherModels(t *testing.T) {
	long := strings.Repeat("x", 300)
	for _, tc := range []struct {
		name             string
		model, project   string
		stream, deadline bool
	}{
		{"a served model", "m2", "eval", false, false},
		{"a model nobody serves", "ghost", "eval", false, false},
		{"long names", long, strings.Repeat("p", 300), false, false},
		{"a stream with a deadline header", "m2", "eval", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withProject(tc.project, &Project{Models: []string{"m"}}))
				defer f.stop()
				r := f.req(body(tc.model, tc.stream))
				if tc.deadline {
					r.Header.Set(contract.HeaderDeadline, "30")
				}
				w := f.serveReq(r)
				o := f.outcomeWritten()
				want := `model "` + redact.Text(tc.model, 256) + `" is not allowed for project "` + tc.project + `"`
				if w.Code != http.StatusForbidden || o.Kind != contract.OutcomeRefused || o.Code != "model_not_allowed" || o.Message != want || o.Type != "" {
					t.Fatalf("status %d outcome %+v, want message %q", w.Code, o, want)
				}
				h := w.Header()
				if h.Get("X-Godwit-Call-Id") == "" || h.Get("X-Godwit-Outcome") != "refused" || !slices.Equal(h.Values("X-Godwit-Project"), []string{tc.project}) {
					t.Fatalf("headers %v", h)
				}
				for _, name := range []string{"X-Godwit-Policy", "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account", "Retry-After"} {
					if len(h.Values(name)) != 0 {
						t.Fatalf("%s written: %v", name, h)
					}
				}
				rec := endRecord(t, f)
				call := rec.Call
				deadline, source := time.Duration(0), contract.DeadlineSource("")
				if tc.deadline {
					deadline, source = 30*time.Second, contract.DeadlineFromHeader
				}
				if call.Stop != contract.CallStopRefused || call.Code != "model_not_allowed" || call.Policy != "" || call.PolicySource != "" || call.Deadline != deadline || call.DeadlineSource != source {
					t.Fatalf("record %+v", call)
				}
				if call.Model != redact.Text(tc.model, 256) || rec.Seq != 0 || len(call.Attempts) != 0 || len(call.Waits) != 0 || len(call.Skips) != 0 || f.j.count("up.Send") != 0 {
					t.Fatalf("model %q seq %d attempts %v waits %v skips %v sends %d", call.Model, rec.Seq, call.Attempts, call.Waits, call.Skips, f.j.count("up.Send"))
				}
				for key, n := range f.g.Counts() {
					if key.Slot == SlotEngine && n != 0 {
						t.Fatalf("counted %v %d times", key, n)
					}
				}
			})
		})
	}
}

func TestProjectModelListComparesModelKeys(t *testing.T) {
	for _, tc := range []struct{ listed, requested string }{{"M", "m"}, {"m", "M"}, {" m ", "m"}} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, listing(tc.listed))
			defer f.stop()
			if w := f.serveReq(f.req(body(tc.requested, false))); w.Code != http.StatusOK || f.j.count("up.Send") != 1 {
				t.Fatalf("listed %q, requested %q: status %d, sends %d", tc.listed, tc.requested, w.Code, f.j.count("up.Send"))
			}
		})
	}
}

func onlineFallbackTo(fallback []string, accounts ...account.Account) []func(*fx) {
	return []func(*fx){withPolicy("online", fallbackOnline()), func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{"m": {Policy: "online", Fallback: fallback}}
		f.accounts = accounts
	}}
}

func TestProjectModelListNeverTriesUnlistedFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project *Project
		sent    []string
		code    int
	}{
		{"fallback not listed", &Project{Models: []string{"m"}}, []string{"a1"}, http.StatusServiceUnavailable},
		{"fallback listed in another case", &Project{Models: []string{"m", "B"}}, []string{"a1", "b1"}, http.StatusOK},
		{"no list", nil, []string{"a1", "b1"}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				mods := onlineFallbackTo([]string{"b"}, account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}}, account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}})
				f := newFx(t, append(mods, withProject("eval", tc.project), scripted(&l, func(_ int, acct string) error {
					if acct == "a1" {
						return &contract.Failure{Category: contract.SourceDead}
					}
					return nil
				}))...)
				defer f.stop()
				if w := f.serve(false); w.Code != tc.code || (tc.code == http.StatusOK && w.Header().Get("X-Godwit-Model") != "b") {
					t.Fatalf("status %d model %q, want %d", w.Code, w.Header().Get("X-Godwit-Model"), tc.code)
				}
				l.want(t, tc.sent...)
			})
		})
	}
}

func TestProjectModelListKeepsTheConfiguredFallbackOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		mods := onlineFallbackTo([]string{"b", "c"}, account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}}, account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}}, account.Account{ID: "c1", Adapter: "up", Models: []string{"c"}})
		f := newFx(t, append(mods, listing("m", "c", "b"), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return &contract.Failure{Category: contract.SourceDead}
			}
			return nil
		}))...)
		defer f.stop()
		if w := f.serveReq(f.req(body("M", false))); w.Code != http.StatusOK {
			t.Fatalf("status %d", w.Code)
		}
		l.want(t, "a1", "b1")
	})
}

func TestProjectModelListLeavesNoSkipForUnlistedFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project *Project
		skipped bool
	}{
		{"fallback not listed", &Project{Models: []string{"m"}}, false},
		{"no list", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := onlineFallbackTo([]string{"b"}, account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}}, account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}})
				f := newFx(t, append(mods, withProject("eval", tc.project))...)
				defer f.stop()
				cands, _ := f.acct.Candidates("b", time.Now(), nil, nil)
				for _, c := range cands {
					if err := f.acct.Fail(c.Account.ID, c.Generation, "b", &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(time.Hour)}}, false, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				if w := f.serve(false); w.Code != http.StatusOK {
					t.Fatalf("status %d", w.Code)
				}
				skipped := slices.ContainsFunc(endRecord(t, f).Call.Skips, func(s contract.SkipRecord) bool { return s.Account == "b1" })
				if skipped != tc.skipped {
					t.Fatalf("skips %+v", endRecord(t, f).Call.Skips)
				}
			})
		})
	}
}

func TestProjectModelListNotFoundLooksAtListedNamesOnly(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project *Project
		code    int
	}{
		{"only an unlisted fallback is served", &Project{Models: []string{"m"}}, http.StatusNotFound},
		{"the fallback is listed", &Project{Models: []string{"m", "b"}}, http.StatusOK},
		{"no list", nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := onlineFallbackTo([]string{"b"}, account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}})
				f := newFx(t, append(mods, withProject("eval", tc.project))...)
				defer f.stop()
				w := f.serve(false)
				if w.Code != tc.code || (tc.code == http.StatusNotFound && f.outcomeWritten().Code != "model_not_found") {
					t.Fatalf("status %d %s, want %d", w.Code, w.Body.String(), tc.code)
				}
			})
		})
	}
}

func TestProjectModelListRestoresOnlyListedModels(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback bool
		project  *Project
		asked    string
	}{
		{"fallback not listed", true, &Project{Models: []string{"m"}}, "a1"},
		{"no list", true, nil, "b1"},
		{"fallback switched off", false, nil, "a1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{}
				f := newRestoreFx(t, p, withPolicy("fallback", contract.PolicyTable{Fallback: policyPtr(tc.fallback)}), withModels(map[string]ModelPolicy{"m": {Policy: "fallback", Fallback: []string{"backup"}}}), func(f *fx) {
					f.accounts = []account.Account{{ID: "b1", Adapter: "up", Models: []string{"backup"}}, {ID: "a1", Adapter: "up", Models: []string{"m"}}}
				}, withProject("eval", tc.project))
				defer f.stop()
				for _, v := range f.acct.QuotaAccounts() {
					if err := f.acct.Fail(v.Account.ID, v.Generation, "", &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(time.Hour)}}, false, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				if w := f.serve(false); w.Code != http.StatusOK {
					t.Fatalf("status %d", w.Code)
				}
				wantRestores(t, p, tc.asked)
				if cands, _ := f.acct.Candidates("backup", time.Now(), nil, nil); tc.asked == "a1" && len(cands) != 0 {
					t.Fatalf("the unlisted fallback account was restored: %+v", cands)
				}
			})
		})
	}
}

func TestModelListKeepsOnlyListedModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newModelListFx(t, withCaller("eval"), func(f *fx) {
			f.opts.Projects = map[string]Project{"eval": {Models: []string{"M", "ghost"}}}
		})
		defer f.stop()
		w := f.modelList(http.MethodGet, "/v1/models", modelListHeader(func(h http.Header) { h.Set(contract.HeaderProject, "eval") }))
		if got := listedIDs(t, w); !slices.Equal(got, []string{"m"}) || len(w.Header().Values("X-Godwit-Project")) != 0 {
			t.Fatalf("listed %v, headers %v", got, w.Header())
		}
		for model, code := range map[string]int{"m2": http.StatusNotFound, "M": http.StatusOK, "ghost": http.StatusNotFound} {
			if got := f.modelList(http.MethodGet, "/v1/models/"+model, modelListHeader()).Code; got != code {
				t.Fatalf("GET /v1/models/%s answered %d, want %d", model, got, code)
			}
		}
		if n := len(recordsOf(f.records(), contract.RecordCallEnd)); n != 0 {
			t.Fatalf("%d call records", n)
		}
	})
}

func TestModelListFallbackOnlyModelsUseListedFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project *Project
		listed  bool
		code    int
	}{
		{"listed fallback unserved, unlisted fallback served", &Project{Models: []string{"m", "f1"}}, false, http.StatusNotFound},
		{"served fallback listed", &Project{Models: []string{"m", "f2"}}, true, http.StatusOK},
		{"the model itself not listed", &Project{Models: []string{"f2"}}, false, http.StatusForbidden},
		{"no list", &Project{}, true, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				listed, code, answer := listAndCall(t, "M", withPolicy("fb-on", fallbackOnline()), withCaller("eval"), func(f *fx) {
					f.opts.Models = map[string]ModelPolicy{"M": {Policy: "fb-on", Fallback: []string{"F1", "F2"}}}
					f.opts.Projects = map[string]Project{"eval": *tc.project}
					f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"F2"}}}
				})
				if slices.Contains(listed, "M") != tc.listed || code != tc.code {
					t.Fatalf("listed %v, call %d %s", listed, code, answer)
				}
			})
		})
	}
}

func TestModelListMatchesCallsForAListedProject(t *testing.T) {
	mods := []func(*fx){withPolicy("fb-on", fallbackOnline()), withPolicy("fb-off", executionOnline()), withCaller("eval"), func(f *fx) {
		f.opts.Models = map[string]ModelPolicy{
			"A": {Policy: "fb-on", Fallback: []string{"B"}},
			"C": {Policies: []string{"standard"}},
			"D": {Policy: "fb-off", Fallback: []string{"B"}},
			"F": {Policy: "fb-off", Fallback: []string{"E"}},
			"G": {Policy: "fb-on", Fallback: []string{"E"}},
		}
		f.opts.Projects = map[string]Project{"eval": {Models: []string{"A", "C", "D", "E", "F", "G"}}}
		f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"B", "C", "E"}}}
	}}
	failures := map[string]int{"model_not_allowed": http.StatusForbidden, "policy_not_allowed": http.StatusBadRequest, "model_not_found": http.StatusNotFound}
	var listed []string
	synctest.Test(t, func(t *testing.T) {
		lf := newModelListFx(t, mods...)
		defer lf.stop()
		listed = listedIDs(t, lf.modelList(http.MethodGet, "/v1/models", modelListHeader()))
	})
	if !slices.Equal(listed, []string{"C", "E", "G"}) {
		t.Fatalf("listed %v", listed)
	}
	for _, model := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		t.Run(model, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, mods...)
				defer f.stop()
				w := f.serveReq(f.req(body(model, false)))
				if slices.Contains(listed, model) {
					if w.Code != http.StatusOK {
						t.Fatalf("listed, call %d", w.Code)
					}
					return
				}
				o, stop := f.outcomeWritten(), endRecord(t, f).Call.Stop
				if failures[o.Code] != w.Code && (w.Code != http.StatusServiceUnavailable || o.Reason != contract.ReasonNoSources || stop != contract.CallStopNoCandidates) {
					t.Fatalf("not listed, call %d %+v stop %q", w.Code, o, stop)
				}
			})
		})
	}
}

func TestModelListWithAnUpstreamKeyKeepsOnlyListedModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newModelListFx(t, func(f *fx) {
			f.opts.AllowDirectKeys = true
			f.opts.Projects = map[string]Project{"eval": {Models: []string{"TZ"}}}
			f.accounts = []account.Account{{ID: "t1", Adapter: "up", Models: []string{"tk", "tz"}, Template: true}, {ID: "a1", Adapter: "up", Models: []string{"m"}}}
			f.auth.caller = &contract.Caller{KeyID: "k", DirectKey: true}
		}, withCaller("eval"))
		defer f.stop()
		header := modelListHeader(func(h http.Header) { h.Set(headerUpstreamKey, "up-test-key") })
		if got := listedIDs(t, f.modelList(http.MethodGet, "/v1/models", header)); !slices.Equal(got, []string{"tz"}) {
			t.Fatalf("listed %v", got)
		}
	})
}

func TestProjectModelListAppliesToUpstreamKeysAndTheCache(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mods   []func(*fx)
		direct bool
	}{
		{"upstream key", []func(*fx){withDirect}, true},
		{"cache hit", []func(*fx){withCache(defaultResult())}, false},
	} {
		for _, listed := range []string{"m", "m2"} {
			t.Run(tc.name+"/"+listed, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, append(slices.Clone(tc.mods), listing(listed))...)
					defer f.stop()
					r := f.req(body("m", false))
					if tc.direct {
						r = f.directReq("m", false)
					}
					w := f.serveReq(r)
					call := endRecord(t, f).Call
					if listed == "m2" && (w.Code != http.StatusForbidden || call.Code != "model_not_allowed" || call.CacheHit || f.j.count("up.Send") != 0) {
						t.Fatalf("status %d record %+v sends %d", w.Code, call, f.j.count("up.Send"))
					}
					if listed == "m" && (w.Code != http.StatusOK || call.CacheHit == tc.direct) {
						t.Fatalf("status %d cache hit %t", w.Code, call.CacheHit)
					}
				})
			})
		}
	}
}

func TestProjectModelListPolicyConflictRefusesTheLoad(t *testing.T) {
	const want = `projects.eval: policy "pp" is not allowed for model "Lumo"`
	conflict := map[string]Project{"eval": {Policy: "pp", Models: []string{"m", "Lumo"}}}
	models := map[string]ModelPolicy{"lumo": {Policies: []string{"standard"}}}
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), func(f *fx) {
			f.opts.Models, f.opts.Projects, f.expectNewErr = models, conflict, true
		})
		if f.newErr == nil || f.newErr.Error() != want {
			t.Fatalf("New returned %v", f.newErr)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), func(f *fx) {
			f.opts.Models, f.opts.Projects = models, map[string]Project{"eval": {Policy: "pp", Models: []string{"m"}}}
		}, withCaller("eval"))
		defer f.stop()
		if hits := warnings(f, "project default policy is not allowed for some models"); len(hits) != 0 {
			t.Fatalf("a listed project was warned about: %v", hits)
		}
		next := f.opts
		next.Projects = conflict
		err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, next))
		if err == nil || err.Error() != "engine: reload step 2 (check the projects): "+want {
			t.Fatalf("Reload returned %v", err)
		}
		if w := f.serveReq(f.req(body("lumo", false))); w.Code != http.StatusForbidden {
			t.Fatalf("after the refused reload the call answered %d", w.Code)
		}
	})
}

func TestProjectModelListWarnings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.opts.Models = map[string]ModelPolicy{"m": {Fallback: []string{"b", "M2", "c", "d"}}}
			f.opts.Projects = map[string]Project{"eval": {Models: []string{"M", "ghost", "m2"}}, "ops": {Policy: "standard"}, "alpha": {Models: []string{"ghost2"}}}
			f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up", Models: []string{"d"}})
		})
		defer f.stop()
		for round := 1; round <= 2; round++ {
			unserved := warnings(f, "project model list names a model no account serves")
			left := warnings(f, "project model list leaves out a fallback model")
			if len(unserved) != 2*round || unserved[0]["project"] != "alpha" || unserved[0]["model"] != "ghost2" || unserved[1]["project"] != "eval" || unserved[1]["model"] != "ghost" {
				t.Fatalf("round %d: %v", round, unserved)
			}
			if len(left) != 3*round || left[0]["project"] != "eval" || left[0]["model"] != "M" || left[0]["fallback"] != "b" || left[1]["model"] != "M" || left[1]["fallback"] != "c" || left[2]["fallback"] != "d" {
				t.Fatalf("round %d: %v", round, left)
			}
			if got := f.count(SlotEngine, "", EventFallbackUnserved); got != uint64(2*round) {
				t.Fatalf("round %d: fallback_unserved counted %d", round, got)
			}
			if round == 1 {
				if err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, f.opts)); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, listing("ghost"))
		defer f.stop()
		if hits := warnings(f, "project model list names a model no account serves"); len(hits) != 1 || hits[0]["model"] != "ghost" {
			t.Fatalf("without a models section: %v", hits)
		}
	})
}

func TestAdminProjectModelsAreCopies(t *testing.T) {
	f := newFx(t, func(f *fx) {
		f.opts.Projects = map[string]Project{"eval": {Models: []string{"m2", "M"}, Accounts: []string{"b-2", "ghost"}}, "ops": {Policy: "standard"}}
	})
	defer f.stop()
	view := f.eng.AdminView()
	defer view.Release()
	live := f.eng.opts.Load().Projects
	delete(live, "ops")
	live["new"] = Project{Policy: "standard"}
	live["eval"].Models[0] = "changed"
	live["eval"].Accounts[0] = "changed"
	check := func(got []AdminProject) {
		t.Helper()
		if len(got) != 2 || got[0].Name != "eval" || !slices.Equal(got[0].Models, []string{"m2", "M"}) || got[1].Name != "ops" || got[1].Models != nil ||
			!slices.Equal(got[0].Accounts, []string{"b-2", "ghost"}) || got[1].Accounts != nil {
			t.Fatalf("projects %+v", got)
		}
	}
	first := view.Projects()
	check(first)
	first[0].Models[1] = "x"
	first[0].Accounts[1] = "x"
	check(view.Projects())
}
