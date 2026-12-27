package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func fallbackOnline() contract.PolicyTable {
	p := executionOnline()
	p.Fallback = policyPtr(true)
	return p
}

func fallbackModels(f *fx) {
	f.opts.Models = map[string]ModelPolicy{"m": {Policy: "online", Fallback: []string{"b"}}, "b": {Fallback: []string{"c"}}}
}

func fallbackAccounts(f *fx) {
	f.accounts = []account.Account{
		{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte(poolKey))},
		{ID: "a2", Adapter: "up", Models: []string{"m"}},
		{ID: "b1", Adapter: "up", Models: []string{"b"}, UpstreamNames: map[string]string{"b": "up-b"}},
		{ID: "c1", Adapter: "up", Models: []string{"c"}},
	}
}

func TestFallbackSameRoundAndNonrecursive(t *testing.T) {
	for _, succeeds := range []bool{true, false} {
		t.Run(fmt.Sprint(succeeds), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, fallbackAccounts)
				defer f.stop()
				const reply = "answer from up-b"
				f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					l.add(try.Target.AccountID)
					if call.Model != "m" {
						t.Errorf("call model %q, want m", call.Model)
					}
					if try.Target.AccountID == "b1" {
						if try.Target.Model != "up-b" {
							t.Errorf("target model %q", try.Target.Model)
						}
						if succeeds {
							r := defaultResult()
							r.Raw = []byte(reply)
							return contract.Reply{Result: r}, nil
						}
					}
					return contract.Reply{}, fail()
				}
				start := time.Now()
				rec := f.serve(false)
				if succeeds {
					l.want(t, "a1", "a2", "b1")
					if rec.Code != 200 || rec.Body.String() != reply || time.Since(start) != 0 {
						t.Fatalf("status %d, body %q, elapsed %v", rec.Code, rec.Body.String(), time.Since(start))
					}
					wantPolicyLog(t, f, "an attempt uses a fallback model", "online")
					if f.count(SlotEngine, "", "fallback_attempt") != 1 || !strings.Contains(f.logs.String(), `"model":"b"`) || !strings.Contains(f.logs.String(), `"policy":"online"`) {
						t.Fatal("fallback event or policy/model log missing")
					}
				} else {
					l.want(t, "a1", "a2", "b1", "a1", "a2", "b1", "a1", "a2", "b1")
					if rec.Code != 503 {
						t.Fatalf("status %d", rec.Code)
					}
				}
			})
		})
	}
}

func TestFallbackModelCooldownIsIsolatedBothWays(t *testing.T) {
	for _, cooled := range []string{"m", "b"} {
		t.Run(cooled, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, func(f *fx) {
					f.accounts = []account.Account{{ID: "x", Adapter: "up", Models: []string{"m", "b"}, UpstreamNames: map[string]string{"m": "up-m", "b": "up-b"}}}
				})
				defer f.stop()
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					l.add(try.Target.Model)
					if try.Target.Model == "up-"+cooled {
						return contract.Reply{}, &contract.Failure{Category: contract.SourceDead, Status: 404, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: try.Target.Model, Until: time.Now().Add(time.Hour)}}
					}

					if cooled == "b" && len(l.sent()) == 1 {
						return contract.Reply{}, fail()
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
				if rec := f.serve(false); rec.Code != 200 {
					t.Fatalf("status %d", rec.Code)
				}
				if cooled == "m" {
					l.want(t, "up-m", "up-b")
				} else {
					l.want(t, "up-m", "up-b", "up-m")
				}
				other := "m"
				if cooled == "m" {
					other = "b"
				}
				if got, _ := f.acct.Candidates(cooled, time.Now(), nil, nil); len(got) != 0 {
					t.Fatalf("cooled %s still has candidates", cooled)
				}
				if got, _ := f.acct.Candidates(other, time.Now(), nil, nil); len(got) != 1 {
					t.Fatalf("other %s has %d candidates", other, len(got))
				}
				if n := f.count(SlotEngine, "", EventAccountFail); n != 0 {
					t.Fatalf("failure writes refused %d times", n)
				}
			})
		})
	}
}

func TestFallbackRanksEachModelSeparately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, withStrategies("ordered", "reverse"), func(f *fx) {
			f.opts.Models["m"] = ModelPolicy{Policy: "online", Fallback: []string{"b"}, Strategy: "ordered"}
			f.opts.Models["b"] = ModelPolicy{Strategy: "reverse"}
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}},
				{ID: "a2", Adapter: "up", Models: []string{"m"}},
				{ID: "b1", Adapter: "up", Models: []string{"b"}, Priority: 100},
				{ID: "b2", Adapter: "up", Models: []string{"b"}, Priority: 100},
			}
			f.strategyOf("ordered").order = func(cs []contract.Candidate) ([]int, error) {
				for _, c := range cs {
					if c.Model != "m" {
						t.Errorf("primary candidate model %q", c.Model)
					}
				}
				return []int{0, 1}, nil
			}
			f.strategyOf("reverse").order = func(cs []contract.Candidate) ([]int, error) {
				for _, c := range cs {
					if c.Model != "b" {
						t.Errorf("fallback candidate model %q", c.Model)
					}
				}
				return reversed(cs)
			}
		}, scripted(&l, func(_ int, id string) error {
			if id == "b1" {
				return nil
			}
			return fail()
		}))
		defer f.stop()
		if rec := f.serve(false); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2", "b2", "b1")
		for _, name := range []string{"ordered", "reverse"} {
			asked, models := f.strategyOf(name).seen()
			if len(asked) != 1 || !slices.Equal(models, []string{"m"}) {
				t.Fatalf("%s asked %v, models %v", name, asked, models)
			}
		}
	})
}

func TestFallbackSuccessDoesNotKeepPrimaryAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), withPolicy("experiment", executionExperiment()), fallbackModels, fallbackAccounts, scripted(&l, func(_ int, id string) error {
			if id == "b1" {
				return nil
			}
			return fail()
		}))
		defer f.stop()
		start := time.Now()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- f.serveReq(f.policyReq("experiment")) }()
		synctest.Wait()
		for range 3 {
			time.Sleep(9 * time.Minute)
			if rec := f.serve(false); rec.Code != 200 {
				t.Fatalf("online status %d", rec.Code)
			}
		}
		if _, ok := f.eng.progress.since(modelkey.Key("m"), nil, time.Now()); ok {
			t.Fatal("fallback success recorded progress on primary")
		}
		if _, ok := f.eng.progress.since(modelkey.Key("b"), nil, time.Now()); !ok {
			t.Fatal("fallback progress missing")
		}
		rec := <-done
		if rec.Code != 503 || time.Since(start) != 30*time.Minute+50*time.Millisecond || f.outcomeWritten().Kind != contract.OutcomeStalled {
			t.Fatalf("status %d elapsed %v outcome %+v", rec.Code, time.Since(start), f.outcomeWritten())
		}
	})
}

func TestFallbackSessionMatchesModelAndUsesItsStrategy(t *testing.T) {
	for _, tc := range []struct {
		name         string
		modelPresent bool
		strategy     string
		used         float64
		want         string
	}{
		{"same model", true, "ordered", 0, "up-b"},
		{"account only", false, "ordered", 0, "up-m"},
		{"matched ordered", true, "ordered", 99, "up-b"},
		{"matched other", true, "reverse", 99, "up-m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, withStrategies("ordered", "reverse"), func(f *fx) {
					f.opts.Models["m"] = ModelPolicy{Policy: "online", Fallback: []string{"b"}, Affinity: AffinitySession, Strategy: "reverse"}
					f.opts.Models["b"] = ModelPolicy{Strategy: tc.strategy, Affinity: AffinityOff}
					ms := []string{"m"}
					if tc.modelPresent {
						ms = append(ms, "b")
					}
					f.accounts = []account.Account{{ID: "x", Adapter: "up", Models: ms, UpstreamNames: map[string]string{"m": "up-m"}}}
					if tc.modelPresent {
						f.accounts[0].UpstreamNames["b"] = "up-b"
					}
				})
				defer f.stop()
				now := time.Now()
				f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "x", Model: "b", At: now}, now)
				f.useQuota("x", tc.used)
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					l.add(try.Target.Model)
					return contract.Reply{Result: defaultResult()}, nil
				}
				if rec := f.serveIn("S", 2, false, false); rec.Code != 200 {
					t.Fatalf("status %d", rec.Code)
				}
				l.want(t, tc.want)
				records := f.sessions()
				wantModel := "m"
				if tc.want == "up-b" {
					wantModel = "b"
				}
				if len(records) != 1 || records[0].Model != wantModel || records[0].Session != sessionKey("m", "S") {
					t.Fatalf("records %+v", records)
				}
			})
		})
	}
}

func TestFallbackAdmissionOnlyGivesWayWithinModel(t *testing.T) {
	for _, bothFull := range []bool{false, true} {
		t.Run(fmt.Sprint(bothFull), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				hold1, hold2 := make(chan struct{}), make(chan struct{})
				var release1, release2 sync.Once
				f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, limitedAccounts(admission.Limits{MaxConcurrency: 1}, admission.Limits{MaxConcurrency: 1}), func(f *fx) {
					f.accounts = append(f.accounts, account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}, Limits: admission.Limits{MaxConcurrency: 1}})
				}, scripted(&l, func(_ int, id string) error {
					switch {
					case id == "a1":
						<-hold1
					case bothFull && id == "a2":
						<-hold2
					}
					return nil
				}))
				defer f.stop()
				defer release2.Do(func() { close(hold2) })
				defer release1.Do(func() { close(hold1) })
				var holders sync.WaitGroup
				f.callFor(&holders, "oa1")
				synctest.Wait()
				if bothFull {
					f.callFor(&holders, "oa2")
					synctest.Wait()
				}
				done := make(chan *httptest.ResponseRecorder, 1)
				go func() { done <- f.serve(false) }()
				synctest.Wait()
				if bothFull {
					if f.eng.admit.Waiting("a1") != 1 || f.eng.admit.Waiting("a2") != 1 {
						t.Fatalf("waiting %d on a1 and %d on a2, want the call on both", f.eng.admit.Waiting("a1"), f.eng.admit.Waiting("a2"))
					}
					select {
					case r := <-done:
						t.Fatalf("queued call ended %d", r.Code)
					default:
					}
					release1.Do(func() { close(hold1) })
					if rec := <-done; rec.Code != 200 {
						t.Fatalf("status %d", rec.Code)
					}
					l.want(t, "a1", "a2", "a1")
				} else {
					if rec := <-done; rec.Code != 200 {
						t.Fatalf("status %d", rec.Code)
					}
					l.want(t, "a1", "a2")
				}
				release1.Do(func() { close(hold1) })
				release2.Do(func() { close(hold2) })
				holders.Wait()
			})
		})
	}
}

func TestFallbackDisabledForStandardExperimentAndDirectKeys(t *testing.T) {
	for _, mode := range []string{"standard", "experiment", "online-direct"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("online", fallbackOnline()), withPolicy("experiment", executionExperiment()), fallbackModels, fallbackAccounts, func(f *fx) {
					if mode == "online-direct" {
						withDirect(f)
						f.accounts = append(f.accounts, account.Account{ID: "tb", Adapter: "up", Models: []string{"b"}, Template: true})
					}
				}, scripted(&l, func(int, string) error { return &contract.Failure{Category: contract.SourceDead, Status: 401} }))
				defer f.stop()
				r := f.policyReq(mode)
				if mode == "online-direct" {
					r = f.directReq("m", false)
					r.Header.Set(contract.HeaderPolicy, "online")
				}
				rec := f.serveReq(r)
				for _, id := range l.sent() {
					if id == "b1" || id == "tb" || id == "c1" {
						t.Fatalf("fallback sent: %v", l.sent())
					}
				}
				if mode == "online-direct" {
					l.want(t, "t1")
					if rec.Code != 401 {
						t.Fatalf("direct status %d, want 401", rec.Code)
					}
				} else {

					if mode == "experiment" {
						l.want(t, "a1", "a2", "a1", "a2")
					} else {
						l.want(t, "a1", "a2")
					}
					if rec.Code != 503 {
						t.Fatalf("status %d, want 503", rec.Code)
					}
				}
				if f.count(SlotEngine, "", "fallback_attempt") != 0 {
					t.Fatal("disabled fallback counted")
				}
			})
		})
	}
}

func TestFallbackInFlightKeepsModelSnapshotAfterReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, fallbackAccounts)
		defer f.stop()
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			n := l.add(try.Target.AccountID)
			if n == 1 {
				opts := *f.eng.opts.Load()
				opts.Models = map[string]ModelPolicy{"m": {Policy: "online", Fallback: []string{"c"}}}
				if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, opts)); err != nil {
					return contract.Reply{}, fmt.Errorf("reload: %w", err)
				}
			}
			if try.Target.AccountID == "a1" || try.Target.AccountID == "a2" || n == 3 {
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		for range 2 {
			if rec := f.serve(false); rec.Code != 200 {
				t.Fatalf("status %d", rec.Code)
			}
		}
		l.want(t, "a1", "a2", "b1", "a1", "a2", "b1", "a1", "a2", "c1")
	})
}

func TestFallbackEarliestRecoveryAcrossModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, fallbackAccounts, scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		now := time.Now()
		for _, item := range []struct {
			id, model string
			after     time.Duration
		}{{"a1", "m", time.Minute}, {"a2", "m", time.Minute}, {"b1", "up-b", 3 * time.Second}} {
			failure := &contract.Failure{Category: contract.SourceDead, Status: 404, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: item.model, Until: now.Add(item.after)}}
			model := item.model
			if model == "up-b" {
				model = "b"
			}
			if err := f.acct.Fail(item.id, 1, model, failure, false, now); err != nil {
				t.Fatal(err)
			}
		}
		if rec := f.serve(false); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "b1")
		if d := time.Since(now); d < 3*time.Second || d >= 3750*time.Millisecond {
			t.Fatalf("wait %v", d)
		}
	})
}

func TestFallbackQueuedAttemptRechecksActualModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		var release sync.Once
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, func(f *fx) {
			f.accounts = []account.Account{{ID: "x", Adapter: "up", Models: []string{"b"}, UpstreamNames: map[string]string{"b": "up-b"}, Limits: admission.Limits{MaxConcurrency: 1}}}
		}, scripted(&l, func(n int, _ string) error {
			if n == 1 {
				<-hold
				return &contract.Failure{Category: contract.SourceDead, Status: 404, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "up-b", Until: time.Now().Add(time.Minute)}}
			}
			return nil
		}))
		defer f.stop()
		defer release.Do(func() { close(hold) })
		var wg sync.WaitGroup
		f.callFor(&wg, "b")
		synctest.Wait()
		var rec *httptest.ResponseRecorder
		wg.Go(func() { rec = f.serve(false) })
		synctest.Wait()
		if f.eng.admit.Waiting("x") != 1 {
			t.Fatal("fallback did not queue")
		}
		release.Do(func() { close(hold) })
		wg.Wait()
		l.want(t, "x")
		if rec.Code != 503 {
			t.Fatalf("status %d", rec.Code)
		}
		f.wantUnusable("model cooling")
	})
}

func TestFallbackTranslationFailureCoolsActualModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, withTranslated, func(f *fx) {
			f.accounts[0].Models = []string{"b"}
			f.translator.reqErr = errors.New("cannot translate request")
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != 503 {
			t.Fatalf("status %d", rec.Code)
		}
		if cands, back := f.acct.Candidates("b", time.Now(), nil, nil); len(cands) != 0 || back.IsZero() {
			t.Fatalf("fallback candidates %d, recovery %v", len(cands), back)
		}
		if f.count(SlotEngine, "", EventAccountFail) != 0 || f.j.count("tr.Request") != 1 || f.j.count("up2.Send") != 0 {
			t.Fatalf("failure writes or translation/send counts: %v, %v", f.g.Counts(), f.j.all())
		}
	})
}

func TestACallerGoneWhileAFallbackMateCannotBeBuiltEndsAsGoneNotAsFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m", "b"}, Limits: lim},
				{ID: "b1", Adapter: "up2", Models: []string{"b"}, Priority: 10},
			}
		})
		defer f.stop()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		f.ups[1].onProtocol = func() {
			if time.Since(start) >= time.Second {
				cancel()
				time.Sleep(time.Millisecond)
				panic("protocol failed")
			}
		}
		defer hold(t, f, lim, "a1")[0].Release()
		f.serveReq(f.policyReq("online").WithContext(ctx))
		if end := lastCallEnd(t, f); end.Stop != contract.CallStopCallerGone || len(skipsOf(end, contract.SkipAdapterSkipped)) != 0 {
			t.Fatalf("stop %s with skips %+v, want caller_gone and no adapter_skipped after the caller left", end.Stop, end.Skips)
		}
	})
}
