package engine

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func TestMatesFirstStable(t *testing.T) {
	candidate := func(id, model string) account.Candidate {
		return account.Candidate{Account: contract.UpstreamAccount{ID: id}, Model: model}
	}
	refused := candidate("a1", "m")
	left := []account.Candidate{candidate("b1", "f"), candidate("a2", "m"), candidate("b2", "f"), candidate("a3", "m")}
	matesFirst(left, refused)
	var ids []string
	for _, c := range left {
		ids = append(ids, c.Account.ID)
	}
	if !slices.Equal(ids, []string{"a2", "a3", "b1", "b2"}) {
		t.Fatalf("order=%v", ids)
	}
}

func TestRefusalDoesNotPunishAccountOrSpendBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, scripted(&sent, func(_ int, id string) error {
			if id == "a1" {
				return safetyRefusal("filtered")
			}
			return nil
		}))
		t.Cleanup(f.stop)
		if f.serve(true).Code != 200 {
			t.Fatal("refusal did not fail over")
		}
		sent.want(t, "a1", "a2")
		cands, back := f.acct.Candidates("m", time.Now(), nil, nil)
		st, _ := f.brk("a1")
		if len(cands) != 2 || !back.IsZero() || st.Consecutive != 0 || st.Samples != 0 || st.State != breaker.Closed {
			t.Fatalf("candidates=%d back=%v breaker=%+v", len(cands), back, st)
		}
		if f.count(SlotEngine, "", EventRetry) != 0 || f.count(SlotEngine, "", EventSafetyRefusal) != 1 || f.count(SlotEngine, "", EventFailureLimit) != 0 {
			t.Fatalf("counts=%v", f.g.Counts())
		}
		for _, m := range f.logged("INFO") {
			if m["msg"] == "an upstream safety filter refused the candidate" {
				if m["call"] == "" || m["account"] != "a1" || m["model"] != "m" || m["message"] != "filtered" || m["next_account"] != "a2" {
					t.Fatal("refusal log lost routing context")
				}
				return
			}
		}
		t.Fatal("no refusal log")
	})
}

func TestRefusalCandidatesAcrossRounds(t *testing.T) {
	for _, allLast := range []bool{false, true} {
		t.Run(map[bool]string{false: "transient still exhausts", true: "final round refusal wins"}[allLast], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sent attemptLog
				tries := 0
				f := newFx(t, accountsFor("a1", "a2"), withPolicy("online", executionOnline()), scripted(&sent, func(_ int, id string) error {
					if id == "a2" {
						return safetyRefusal("second refused")
					}
					tries++
					if allLast && tries == 3 {
						return safetyRefusal("last refused")
					}
					return fail()
				}))
				t.Cleanup(f.stop)
				rec := f.serveReq(f.policyReq("online"))
				sent.want(t, "a1", "a2", "a1", "a1")
				if allLast {
					if rec.Code != 400 || f.outcomeWritten().Message != "last refused" || f.count(SlotEngine, "", EventRoundLimit) != 0 {
						t.Fatal("round limit hid final refusal")
					}
				} else if rec.Code != 503 || f.outcomeWritten().Reason != contract.ReasonRetryExhausted || f.count(SlotEngine, "", EventRoundLimit) != 1 {
					t.Fatal("transient result was replaced by refusal")
				}
			})
		})
	}
}

func TestRefusalOtherModelOnSameAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, withPolicy("online", executionOnline()), withModels(map[string]ModelPolicy{"m": {Fallback: []string{"m2"}}}), func(f *fx) {
			f.policies["online"].(*fakePolicy).table.Fallback = policyPtr(true)
			f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				sent.add(at.Target.AccountID + "/" + at.Target.Model)
				if at.Target.Model == "m" {
					return contract.Reply{}, safetyRefusal("primary refused")
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		t.Cleanup(f.stop)
		if f.serveReq(f.policyReq("online")).Code != 200 {
			t.Fatal("fallback pair excluded")
		}
		sent.want(t, "a1/m", "a1/m2")
	})
}

func TestRefusalAllCandidatesEndImmediately(t *testing.T) {
	for _, mode := range []string{"standard", "online", "experiment"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sent attemptLog
				f := newFx(t, accountsFor("a1", "a2"), withPolicy("online", executionOnline()), withPolicy("experiment", executionExperiment()), scripted(&sent, func(_ int, id string) error { return safetyRefusal(id + " refused") }))
				t.Cleanup(f.stop)
				began := time.Now()
				if f.serveReq(f.policyReq(mode)).Code != 400 {
					t.Fatal("all refusals did not return 400")
				}
				sent.want(t, "a1", "a2")
				o := f.outcomeWritten()
				if o.Kind != contract.OutcomeRequestRejected || o.Message != "a2 refused" || o.Status != 400 || o.RetryAfter != 0 || time.Since(began) != 0 || f.count(SlotEngine, "", EventRoundWait) != 0 {
					t.Fatalf("outcome=%+v elapsed=%v", o, time.Since(began))
				}
			})
		})
	}
}

func coolFor(t *testing.T, f *fx, id string, d time.Duration) {
	t.Helper()
	cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
	for _, cand := range cands {
		if cand.Account.ID == id {
			failure := &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(d)}}
			if err := f.acct.Fail(id, cand.Generation, "m", failure, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("cooldown target missing")
}

func TestRefusalWaitsOnlyForUnrefusedCandidates(t *testing.T) {
	for _, rejectedCooled := range []bool{false, true} {
		t.Run(map[bool]string{false: "wait for usable candidate", true: "ignore rejected cooldown"}[rejectedCooled], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sent attemptLog
				f := newFx(t, accountsFor("a1", "a2"), withPolicy("online", executionOnline()), func(f *fx) {
					f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						sent.add(at.Target.AccountID)
						if at.Target.AccountID == "a1" {
							return contract.Reply{}, safetyRefusal("first refused")
						}
						if rejectedCooled {
							coolFor(t, f, "a1", time.Minute)
							return contract.Reply{}, safetyRefusal("second refused")
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
				})
				t.Cleanup(f.stop)
				if !rejectedCooled {
					coolFor(t, f, "a2", 5*time.Second)
				}
				began := time.Now()
				rec := f.serveReq(f.policyReq("online"))
				sent.want(t, "a1", "a2")
				wantStatus, wantTime := 200, 5*time.Second
				if rejectedCooled {
					wantStatus, wantTime = 400, 0
				}
				if rec.Code != wantStatus || time.Since(began) < wantTime || time.Since(began) >= wantTime+1250*time.Millisecond || rejectedCooled && time.Since(began) != 0 {
					t.Fatalf("status=%d elapsed=%v", rec.Code, time.Since(began))
				}
			})
		})
	}
}

func TestRefusalDirectKeyEndsInOneRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, withDirect, scripted(&sent, func(int, string) error { return safetyRefusal("template refused") }))
		t.Cleanup(f.stop)
		began := time.Now()
		if f.serveReq(f.directReq("m", false)).Code != 400 || time.Since(began) != 0 {
			t.Fatal("template refusal waited")
		}
		sent.want(t, "t1")
		if f.count(SlotEngine, "", EventRoundWait) != 0 || len(recordsOf(f.records(), contract.RecordAttempt)) != 1 {
			t.Fatal("template refusal started another round")
		}
	})
}

func TestRefusalOldCompletionEntryExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var old contract.SubAttempter
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				sent.add(at.Target.AccountID)
				if at.Target.AccountID == "a2" {
					_, err := old.SubAttempt(ctx, reqIR{Model: "m"})
					var internal *contract.InternalError
					if !errors.As(err, &internal) {
						t.Fatal("old entry was accepted")
					}
				}
				res := defaultResult()
				res.Payload = at.Target.AccountID
				return contract.Reply{Result: res}, nil
			}
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				if ans.Result.Payload == "a1" {
					old = sub
					return ans, safetyRefusal("first refused")
				}
				return ans, nil
			}
		})
		t.Cleanup(f.stop)
		if f.serve(false).Code != 200 {
			t.Fatal("winner failed")
		}
		sent.want(t, "a1", "a2")
		if f.j.count("ingress.Encode") != 0 {
			t.Fatal("expired entry encoded a request")
		}
	})
}

func TestRefusalFromSubAttemptDoesNotRejectTopCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
			for i := range f.accounts {
				f.accounts[i].Limits.MaxConcurrency = 1
			}
			f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				sent.add(at.Target.AccountID)
				if at.Sub {
					return contract.Reply{}, safetyRefusal("sub refused")
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
			f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
				return ans, err //nolint:wrapcheck
			}
		})
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		if got := c.handle(); got.StatusCode() != 400 {
			t.Fatal("sub refusal did not reject request")
		}
		sent.want(t, "a1", "a1")
		if len(c.excluded) != 0 || f.count(SlotEngine, "", EventSafetyRefusal) != 1 || c.led.counted != 0 || c.led.rows != ([5]int{}) {
			t.Fatalf("rejected=%d budget=%d counts=%v", len(c.excluded), c.led.counted, f.g.Counts())
		}
		c.close(contract.Outcome{Kind: contract.OutcomeRequestRejected})
	})
}

func TestRefusalWholeOtherCompletionFailureNeverRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), scripted(&sent, func(int, string) error { return nil }), func(f *fx) {
			f.kind.complete = func(_ context.Context, _ *contract.Call, a contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				return a, &contract.Failure{Category: contract.Transient, EmptyReply: true, Message: "empty completion"}
			}
		})
		t.Cleanup(f.stop)
		if f.serve(false).Code != 503 {
			t.Fatal("completion failure changed outcome")
		}
		sent.want(t, "a1")
		if f.j.count("kind.Complete") != 1 || f.count(SlotEngine, "", EventRetry) != 0 {
			t.Fatal("completion failure retried or judged twice")
		}
	})
}

func TestRefusalAfterKeepaliveOrRelease(t *testing.T) {
	for _, released := range []bool{false, true} {
		t.Run(map[bool]string{false: "keepalive", true: "released thinking"}[released], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sent attemptLog
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
					f.ups[0].thinking = func() (bool, error) { return released, nil }
					f.kind.gapTimeout = time.Minute
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						sent.add(at.Target.AccountID)
						if released {
							return contract.Reply{Stream: timed(ctx, []contract.Event{thought("visible"), endEv()})}, nil
						}
						return contract.Reply{Stream: timed(ctx, []contract.Event{errEv(safetyRefusal(at.Target.AccountID + " refused"))}, 20*time.Second)}, nil
					}
					f.kind.complete = func(_ context.Context, _ *contract.Call, a contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
						return a, safetyRefusal("released refused")
					}
				})
				t.Cleanup(f.stop)
				if f.serve(true).Code != 200 || len(f.in.streamErrs) != 1 || f.in.streamErrs[0].Kind != contract.OutcomeRequestRejected || f.in.streamErrs[0].Status != 400 {
					t.Fatal("refusal did not become stream error")
				}
				if released {
					sent.want(t, "a1")
					if len(f.in.events) != 1 || f.count(SlotEngine, "", EventSafetyRefusal) != 1 {
						t.Fatal("released refusal switched or counted twice")
					}
				} else {
					sent.want(t, "a1", "a2")
					if f.j.count("ingress.KeepAlive") == 0 || f.count(SlotEngine, "", EventSafetyRefusal) != 2 {
						t.Fatal("keepalive prevented failover")
					}
				}
			})
		})
	}
}

func TestRefusalBypassesBudgetRowsAndDemotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2", "a3", "a4"), scripted(&sent, func(_ int, id string) error {
			if id != "a4" {
				time.Sleep(time.Second)
				return safetyRefusal("refused")
			}
			return nil
		}))
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		if c.handle().Kind != contract.OutcomeSuccess {
			t.Fatal("refusals spent retry budget")
		}
		sent.want(t, "a1", "a2", "a3", "a4")
		if c.led.counted != 0 || c.led.nonPushback != 0 || c.led.rows != ([5]int{}) || len(c.led.perAccount) != 0 || c.led.rounds != 1 || c.led.productive != 3*time.Second {
			t.Fatalf("ledger=%+v", c.led)
		}
		c.close(contract.Outcome{Kind: contract.OutcomeSuccess})
	})
}

func TestLastCandidateThinkingAndCapability(t *testing.T) {
	for _, single := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ids := []string{"a1", "a2"}
			if single {
				ids = []string{"a2"}
			}
			var sent attemptLog
			f := newFx(t, accountsFor(ids...), streamDefaults, func(f *fx) {
				f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
					sent.add(at.Target.AccountID)
					if at.Target.AccountID == "a1" {
						return contract.Reply{Stream: timed(ctx, []contract.Event{thought("held"), errEv(safetyRefusal("refused"))})}, nil
					}
					return contract.Reply{Stream: timed(ctx, []contract.Event{thought("shown"), content("answer"), endEv()}, 0, time.Second, 0)}, nil
				}
				f.in.eventErr = func(ev contract.Event) error {
					if ev.Class == contract.EventThinking && (len(sent.sent()) != len(ids) || f.j.count("kind.Complete") != 0) {
						t.Error("thinking released for a nonfinal candidate")
					}
					return nil
				}
			})
			t.Cleanup(f.stop)
			if f.serve(true).Code != 200 {
				t.Fatal("last candidate failed")
			}
			if len(f.in.events) != 3 || f.in.events[0].Class != contract.EventThinking || f.j.count("up.ReleaseThinking") != len(ids) {
				t.Fatal("last candidate thinking held or capability skipped")
			}
		})
	}
}

func TestRefusalRecordsOnlyWinningSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}), scripted(&sent, func(_ int, id string) error {
			if id == "a1" {
				return safetyRefusal("refused")
			}
			return nil
		}))
		t.Cleanup(f.stop)
		if f.serveIn("fixture-session", 1, false, false).Code != 200 {
			t.Fatal("session call failed")
		}
		if rs := f.sessions(); len(rs) != 1 || rs[0].AccountID != "a2" || f.count(SlotEngine, "", EventAffinityRecorded) != 1 {
			t.Fatal("refusal recorded a session")
		}
	})
}

func refusalRun(t *testing.T, f *fx, stream bool) *run {
	t.Helper()
	set, release := f.rt.Acquire()
	t.Cleanup(release)
	in, ok := set.Ingress(contract.Route{Method: "POST", Path: callPath})
	if !ok {
		t.Fatal("missing ingress")
	}
	c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", stream)))
	c.id = "fixture-call"
	c.started = time.Now()
	return c
}

func TestRefusalViewExcludesBreakerAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"))
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		c.model = "m"
		c.modelKey = modelkey.Key("m")
		c.excluded[account.ExcludedKey("a1", "m")] = struct{}{}
		cand, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		for range 5 {
			tk, _ := f.eng.breakers.Enter("a1", cand[0].Generation, time.Now(), "fixture-probe")
			if tk == nil {
				t.Fatal("breaker opened before failure threshold")
			}
			f.eng.breakers.Write(tk, time.Now(), breaker.Failure, 5)
		}
		v := c.poolView(time.Now())
		if len(v.cands) != 1 || v.cands[0].Account.ID != "a2" || !v.back.IsZero() || v.shut {
			t.Fatal("rejected breaker leaked into view")
		}
		coolFor(t, f, "a1", time.Minute)
		v = c.poolView(time.Now())
		if len(v.cands) != 1 || !v.back.IsZero() || c.retryAfter(nil) != 0 {
			t.Fatal("rejected cooldown leaked into view")
		}
		c.excluded[account.ExcludedKey("a2", "m")] = struct{}{}
		if v = c.poolView(time.Now()); len(v.cands) != 0 || !v.back.IsZero() || v.shut {
			t.Fatal("all rejected view has recovery")
		}
	})
}

func TestRefusalMatesFirstIsUsedByRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		table := executionOnline()
		table.Fallback = policyPtr(true)
		f := newFx(t, withPolicy("online", table), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession, Fallback: []string{"f"}}}), func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}},
				{ID: "a2", Adapter: "up", Models: []string{"m"}},
				{ID: "b1", Adapter: "up", Models: []string{"f"}},
				{ID: "b2", Adapter: "up", Models: []string{"f"}},
			}
			scripted(&sent, func(_ int, id string) error {
				if id == "b1" {
					return safetyRefusal("refused")
				}
				return nil
			})(f)
		})
		t.Cleanup(f.stop)
		now := time.Now()
		f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "b1", Model: "f", At: now}, now)
		r := f.req(sessionBody("m", "S", 1, false, false))
		r.Header.Set(contract.HeaderPolicy, "online")
		if f.serveReq(r).Code != 200 {
			t.Fatal("mate did not answer")
		}

		sent.want(t, "b1", "b2")
	})
}

func TestRefusalFirstCandidateNeverReturnsInLaterRounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, accountsFor("a1", "a2"), withPolicy("online", executionOnline()), scripted(&sent, func(n int, id string) error {
			if id == "a1" {
				return safetyRefusal("refused")
			}
			if n == 2 {
				return fail()
			}
			return nil
		}))
		t.Cleanup(f.stop)
		if f.serveReq(f.policyReq("online")).Code != 200 {
			t.Fatal("later round failed")
		}
		sent.want(t, "a1", "a2", "a2")
	})
}

func TestLastCandidateIgnoresSkippedAndRejected(t *testing.T) {
	f := newFx(t)
	t.Cleanup(f.stop)
	c := refusalRun(t, f, true)
	left := []account.Candidate{
		{Account: contract.UpstreamAccount{ID: "skip", Adapter: "omitted"}, Model: "m"},
		{Account: contract.UpstreamAccount{ID: "a1", Adapter: "up"}, Model: "m"},
	}
	c.excluded[account.ExcludedKey("a1", "m")] = struct{}{}
	if c.nextCandidate(left, map[string]struct{}{"omitted": {}}) != "" {
		t.Fatal("excluded candidates prevented final thinking release")
	}
	left = append(left, account.Candidate{Account: contract.UpstreamAccount{ID: "a2", Adapter: "up"}, Model: "m"})
	if c.nextCandidate(left, map[string]struct{}{"omitted": {}}) != "a2" {
		t.Fatal("usable candidate was skipped")
	}
}
