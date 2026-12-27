package engine

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func unsupportedPool(f *fx) {
	withTranslated(f)
	f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"}
	f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up", Models: []string{"m"}})
}

func wantUnsupported(t *testing.T, o contract.Outcome) {
	t.Helper()
	if o.Kind != contract.OutcomeRequestRejected || o.StatusCode() != 400 || !strings.Contains(o.Message, "feature-a") || o.RetryAfter != 0 {
		t.Fatalf("unsupported outcome=%+v", o)
	}
}

func TestUnsupportedSkipsWithoutPunishingAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, unsupportedPool)
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		o := c.handle()
		c.close(o)
		if o.StatusCode() != 200 || c.sent != 1 || c.seq != 2 || c.led.counted != 0 || c.led.rows != ([5]int{}) || c.led.last != nil || len(c.led.perAccount) != 0 {
			t.Fatalf("status=%d sent=%d seq=%d ledger=%+v", o.StatusCode(), c.sent, c.seq, c.led)
		}
		cands, back := f.acct.Candidates("m", time.Now(), nil, nil)
		st, _ := f.brk("a1")
		if len(cands) != 2 || !back.IsZero() || st.Consecutive != 0 || st.Samples != 0 || st.Health != 1 || st.State != breaker.Closed {
			t.Fatalf("candidates=%d back=%v breaker=%+v", len(cands), back, st)
		}
		if f.j.count("tr.Request") != 1 || f.j.count("up2.Send") != 0 || f.j.count("up.Send") != 1 || f.count(SlotEngine, "", EventTranslatorUnsupported) != 1 || f.count(SlotEngine, "", EventRetry) != 0 {
			t.Fatalf("journal=%v counts=%v", f.j.all(), f.g.Counts())
		}
		for _, entry := range f.logged("WARN") {
			if strings.Contains(entry["msg"].(string), "translat") {
				t.Fatal("unsupported emitted a translation warning")
			}
		}
		for _, entry := range f.logged("INFO") {
			if entry["msg"] == "candidate skipped: the target protocol cannot express a feature" {
				if entry["call"] == "" || entry["account"] != "a1" || entry["model"] != "m" || entry["feature"] != "feature-a" {
					t.Fatal("unsupported log missing routing context")
				}
				return
			}
		}
		t.Fatal("no unsupported info log")
	})
}

func TestUnsupportedAllCandidates(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(map[bool]string{false: "pool", true: "direct"}[direct], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withTranslated, func(f *fx) {
					f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"}
					if direct {
						f.accounts[0].Template = true
						f.opts.AllowDirectKeys = true
						f.auth.caller = &contract.Caller{KeyID: "key-1", DirectKey: true}
					} else {
						f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
					}
				})
				t.Cleanup(f.stop)
				r := f.req(body("m", false))
				if direct {
					r = f.directReq("m", false)
				}
				rec := f.serveReq(r)
				wantUnsupported(t, f.outcomeWritten())
				if rec.Code != 400 || rec.Header().Get("Retry-After") != "" || f.j.count("up2.Send") != 0 || f.count(SlotEngine, "", EventDirectKeyTranslationFailed) != 0 {
					t.Fatalf("status=%d retry=%q counts=%v", rec.Code, rec.Header().Get("Retry-After"), f.g.Counts())
				}
				for _, entry := range f.logged("WARN") {
					if strings.Contains(entry["msg"].(string), "translat") {
						t.Fatal("unsupported emitted a translation warning")
					}
				}
			})
		})
	}
}

func TestUnsupportedMixedCooldownStillWaitsTooLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, unsupportedPool, sendErr(&contract.Failure{Category: contract.SourceDead}))
		t.Cleanup(f.stop)
		rec := f.serve(false)
		if rec.Code != 503 || rec.Header().Get("Retry-After") != "1800" || f.count(SlotEngine, "", EventRoundWaitTooLong) != 1 || f.j.count("tr.Request") != 1 {
			t.Fatalf("status=%d retry=%q counts=%v", rec.Code, rec.Header().Get("Retry-After"), f.g.Counts())
		}
	})
}

func holdUnsupportedSlot(t *testing.T, f *fx, id string, lim admission.Limits, d time.Duration) {
	t.Helper()
	p, err := f.eng.admit.Admit(t.Context(), id, lim)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Withdraw)
	time.AfterFunc(d, p.Withdraw)
}

func TestUnsupportedInSecondRoundKeepsEarlierSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := admission.Limits{MaxConcurrency: 1, QueueWait: 100 * time.Millisecond}
		f := newFx(t, unsupportedPool, withPolicy("wait", contract.PolicyTable{OnFull: policyPtr(contract.FullWait)}), sendErr(&contract.Failure{Category: contract.SourceDead}), func(f *fx) {
			f.accounts[0].Limits = lim
			f.accounts[1].Limits = admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}
		})
		t.Cleanup(f.stop)
		holdUnsupportedSlot(t, f, "a1", lim, 500*time.Millisecond)
		holdUnsupportedSlot(t, f, "a2", f.accounts[1].Limits, 200*time.Millisecond)
		c := refusalRun(t, f, false)
		c.r = f.policyReq("wait")
		o := c.handle()
		c.close(o)
		if o.StatusCode() != 503 || o.RetryAfter <= 29*time.Minute || c.sent != 1 || c.led.rounds != 2 || f.j.count("tr.Request") != 1 || f.count(SlotEngine, "", EventRoundWaitTooLong) != 1 {
			t.Fatalf("outcome=%+v sent=%d rounds=%d journal=%v", o, c.sent, c.led.rounds, f.j.all())
		}
	})
}

func TestUnsupportedZeroSendsWaitsForRecoveringCandidate(t *testing.T) {
	for _, cooling := range []bool{true, false} {
		t.Run(map[bool]string{true: "cooldown", false: "capacity"}[cooling], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lim := admission.Limits{MaxConcurrency: 1, QueueWait: 100 * time.Millisecond}
				f := newFx(t, unsupportedPool, withPolicy("wait", contract.PolicyTable{OnFull: policyPtr(contract.FullWait)}), func(f *fx) { f.accounts[1].Limits = lim })
				t.Cleanup(f.stop)
				if cooling {
					coolFor(t, f, "a2", 2*time.Second)
				} else {
					holdUnsupportedSlot(t, f, "a2", lim, 500*time.Millisecond)
				}
				began := time.Now()
				if rec := f.serveReq(f.policyReq("wait")); rec.Code != 200 {
					t.Fatalf("status=%d", rec.Code)
				}
				if time.Since(began) < 500*time.Millisecond || f.j.count("tr.Request") != 1 || f.j.count("up.Send") != 1 || f.count(SlotEngine, "", EventRoundWait) != 1 {
					t.Fatalf("elapsed=%v journal=%v counts=%v", time.Since(began), f.j.all(), f.g.Counts())
				}
			})
		})
	}
}

func TestUnsupportedOnlyCandidateWaitsBeforeTranslation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := admission.Limits{MaxConcurrency: 1, QueueWait: 100 * time.Millisecond}
		f := newFx(t, withTranslated, withPolicy("wait", contract.PolicyTable{OnFull: policyPtr(contract.FullWait)}), func(f *fx) {
			f.accounts[0].Limits = lim
			f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"}
		})
		t.Cleanup(f.stop)
		holdUnsupportedSlot(t, f, "a1", lim, 500*time.Millisecond)
		c := refusalRun(t, f, false)
		c.r = f.policyReq("wait")
		o := c.handle()
		c.close(o)
		wantUnsupported(t, o)
		if c.sent != 0 || c.seq != 1 || c.led.rounds != 2 || f.j.count("tr.Request") != 1 {
			t.Fatalf("sent=%d seq=%d rounds=%d journal=%v", c.sent, c.seq, c.led.rounds, f.j.all())
		}
	})
}

func TestUnsupportedExcludedAcrossSeveralRounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tries := 0
		f := newFx(t, unsupportedPool, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				tries++
				if tries < 3 {
					return contract.Reply{}, fail()
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		t.Cleanup(f.stop)
		if rec := f.serve(false); rec.Code != 200 || f.j.count("tr.Request") != 1 || tries != 3 {
			t.Fatalf("status=%d translations=%d sends=%d", rec.Code, f.j.count("tr.Request"), tries)
		}
	})
}

func TestUnsupportedReturnsSlotAndMinuteReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}
			f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"}
		})
		t.Cleanup(f.stop)
		f.serve(false)
		wantUnsupported(t, f.outcomeWritten())
		f.translator.reqErr = nil
		start := time.Now()
		if rec := f.serve(false); rec.Code != 200 || time.Since(start) != 0 || f.j.count("up2.Send") != 1 {
			t.Fatalf("status=%d elapsed=%v sends=%d", rec.Code, time.Since(start), f.j.count("up2.Send"))
		}
	})
}

func TestUnsupportedReturnsHalfOpenProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) { f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"} })
		t.Cleanup(f.stop)
		f.openBreaker("a1")
		time.Sleep(time.Minute)
		before, _ := f.brk("a1")
		f.serve(false)
		wantUnsupported(t, f.outcomeWritten())
		after, _ := f.brk("a1")
		if after.State != breaker.Open || after.Until.After(time.Now()) || after.ReopenStreak != before.ReopenStreak || after.Samples != before.Samples || after.Health != before.Health {
			t.Fatalf("before=%+v after=%+v", before, after)
		}
		f.translator.reqErr = nil
		if rec := f.serve(false); rec.Code != 200 {
			t.Fatal("probe was not available for the next call")
		}
	})
}

func TestUnsupportedAfterSentAccountRemovedStaysExhausted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, unsupportedPool, func(f *fx) {
			f.accounts[1].Priority = 1
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				if err := f.eng.Reload(ctx, RemoveAccount("a2")); err != nil {
					t.Fatal(err)
				}
				return contract.Reply{}, fail()
			}
		})
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		o := c.handle()
		c.close(o)
		if o.StatusCode() != 503 || o.Reason != contract.ReasonNoSources || c.sent != 1 || f.j.count("tr.Request") != 1 || f.count(SlotEngine, "", EventAccountGone) != 1 {
			t.Fatalf("outcome=%+v sent=%d journal=%v counts=%v", o, c.sent, f.j.all(), f.g.Counts())
		}
	})
}

func TestUnsupportedWithSafetyRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, unsupportedPool, sendErr(safetyRefusal("filtered")))
		t.Cleanup(f.stop)
		rec := f.serve(false)
		o := f.outcomeWritten()
		if rec.Code != 400 || o.Message != "filtered" || rec.Header().Get("Retry-After") != "" || f.count(SlotEngine, "", EventSafetyRefusal) != 1 || f.count(SlotEngine, "", EventTranslatorUnsupported) != 1 {
			t.Fatalf("status=%d outcome=%+v counts=%v", rec.Code, o, f.g.Counts())
		}
	})
}

func TestAnUnreachableAccountDoesNotChangeTheUnsupportedOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, unsupportedPool, func(f *fx) { f.ups[0].proto = "unregistered-protocol" })
		t.Cleanup(f.stop)
		rec := f.serve(false)
		wantUnsupported(t, f.outcomeWritten())
		if rec.Code != 400 || f.count(SlotEngine, "", EventTranslatorMissing) != 0 || f.count(SlotEngine, "", EventTranslatorUnsupported) != 1 {
			t.Fatalf("status=%d counts=%v", rec.Code, f.g.Counts())
		}
	})
}
