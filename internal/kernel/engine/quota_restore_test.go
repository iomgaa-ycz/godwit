package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type restoreProbe struct {
	mu       sync.Mutex
	seen     []contract.UpstreamAccount
	causes   []contract.RestoreCause
	starts   []time.Time
	restore  func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error)
	interval func(contract.UpstreamAccount) time.Duration
}

type restoreUpstream struct {
	contract.Upstream
	p *restoreProbe
}

var _ contract.QuotaRestorer = (*restoreUpstream)(nil)

func (u *restoreUpstream) RestoreInterval(a contract.UpstreamAccount) time.Duration {
	if u.p.interval != nil {
		return u.p.interval(a)
	}
	return time.Minute
}

func (u *restoreUpstream) RestoreQuota(ctx context.Context, a contract.UpstreamAccount, cause contract.RestoreCause) (contract.RestoreResult, error) {
	u.p.mu.Lock()
	u.p.seen = append(u.p.seen, a)
	u.p.causes = append(u.p.causes, cause)
	u.p.starts = append(u.p.starts, time.Now())
	u.p.mu.Unlock()
	if u.p.restore != nil {
		return u.p.restore(ctx, a, cause)
	}
	q := querySignal(5)
	return contract.RestoreResult{Restored: true, Quota: &q}, nil
}

func newRestoreFx(t *testing.T, p *restoreProbe, mods ...func(*fx)) *fx {
	t.Helper()
	mods = append(mods, func(f *fx) {
		f.upstreamWrap = func(up contract.Upstream) contract.Upstream { return &restoreUpstream{Upstream: up, p: p} }
	})
	return newFx(t, mods...)
}

func wantRestores(t *testing.T, p *restoreProbe, ids ...string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	var got []string
	for _, a := range p.seen {
		got = append(got, a.ID)
	}
	if !reflect.DeepEqual(got, ids) {
		t.Fatalf("restore order %v, want %v", got, ids)
	}
}

func TestRestoreContractValues(t *testing.T) {
	if contract.RestoreNoCandidate != 1 || contract.RestoreScheduled != 2 {
		t.Fatal("restoration causes must start at one")
	}
}

func TestRestoreFirstViewSkipsLongWaitAndHasNoAttemptSideEffects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{}
		f := newRestoreFx(t, p, func(f *fx) {
			f.opts.Proxy = "http://default-proxy.test:80"
			f.accounts[0].Credential = contract.NewCredential([]byte(poolKey))
			f.accounts[0].Settings = []byte(`{"revision":1}`)
		})
		t.Cleanup(f.stop)
		coolFor(t, f, "a1", 7*24*time.Hour)
		c := refusalRun(t, f, false)
		began := time.Now()
		o := c.handle()
		c.close(o)
		if o.StatusCode() != 200 || time.Since(began) != 0 || c.led.rounds != 1 || c.led.counted != 0 || c.led.rows != ([5]int{}) || c.led.last != nil || c.seq != 1 {
			t.Fatalf("restoration waited or charged an attempt: outcome=%+v ledger=%+v seq=%d", o, c.led, c.seq)
		}
		wantRestores(t, p, "a1")
		if p.causes[0] != contract.RestoreNoCandidate || p.seen[0].Proxy != f.opts.Proxy || p.seen[0].Settings.(parsedSettings).raw != string(f.accounts[0].Settings) || string(p.seen[0].Credential.Reveal()) != poolKey {
			t.Fatal("restoration received a different account view")
		}
		if quotaUsed(f, "a1") != 5 || f.count(SlotEngine, "", EventRoundWait) != 0 || f.count(SlotEngine, "", EventQuotaRestoreSucceeded) != 1 {
			t.Fatal("restored reading missing or restoration waited")
		}
		if st, _ := f.brk("a1"); st.Samples != 1 || st.Failures != 0 {
			t.Fatalf("restore contributed health samples: %+v", st)
		}
		synctest.Wait()
		if got := len(recordsOf(f.obs.records(), contract.RecordAttempt)); got != 1 {
			t.Fatalf("restore generated attempt record: %d", got)
		}
		for _, log := range f.logged("INFO") {
			if log["msg"] == "quota restored" && log["call"] == c.id && log["account"] == "a1" && log["adapter"] == "up" && log["cause"] == float64(contract.RestoreNoCandidate) {
				return
			}
		}
		t.Fatal("restoration success log lacks context")
	})
}

func TestRestoreAfterRoundAndOnlyOnceAcrossCallAndSubattempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts attemptLog
		p := &restoreProbe{}
		f := newRestoreFx(t, p, scripted(&attempts, func(int, string) error { return pushedFor(time.Hour) }))
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		o := c.handle()
		c.close(o)
		wantRestores(t, p, "a1")
		if c.led.rounds != 2 || c.seq != 2 || c.led.rows[0] != 2 || len(attempts.sent()) != 2 || f.count(SlotEngine, "", EventRoundWait) != 0 {
			t.Fatalf("restoration did not retry exactly once: %+v", c.led)
		}

		if c.restoreQuota(c.view(time.Now())) {
			t.Fatal("a later subattempt repeated restoration")
		}
		wantRestores(t, p, "a1")
	})
}

func TestRestoreExclusions(t *testing.T) {
	for _, mode := range []string{"candidate", "model cooldown", "credential lock", "breaker", "probe", "cooling probe", "model cooling probe", "locked probe", "direct", "no interface", "excluded", "fallback disabled"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{}
				f := newRestoreFx(t, p, accountsFor("a1", "a2"))
				t.Cleanup(f.stop)
				c := refusalRun(t, f, false)
				c.model = "m"
				c.scope = hook.NewCallScope(t.Context(), time.Time{})
				t.Cleanup(c.scope.End)
				c.own.policy = mergePolicy(contract.PolicyTable{}, f.kind.Defaults())
				coolFor(t, f, "a2", time.Hour)
				v := f.acct.QuotaAccounts()[0]
				switch mode {
				case "candidate":
				case "model cooldown":

					if err := f.eng.Reload(t.Context(), RemoveAccount("a2")); err != nil {
						t.Fatal(err)
					}
					if err := f.acct.Fail("a1", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour)}}, false, time.Now()); err != nil {
						t.Fatal(err)
					}
				case "credential lock":
					if err := f.eng.Reload(t.Context(), RemoveAccount("a2")); err != nil {
						t.Fatal(err)
					}
					if err := f.acct.Fail("a1", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, time.Now()); err != nil {
						t.Fatal(err)
					}
				case "breaker":
					if err := f.eng.Reload(t.Context(), RemoveAccount("a2")); err != nil {
						t.Fatal(err)
					}
					f.openBreaker("a1")
				case "probe", "cooling probe", "model cooling probe", "locked probe":
					f.openBreaker("a1")
					time.Sleep(time.Minute)
					tk, _ := f.eng.breakers.Enter("a1", v.Generation, time.Now(), "other-call")
					if tk == nil {
						t.Fatal("probe not acquired")
					}
					if mode == "cooling probe" {
						coolFor(t, f, "a1", time.Hour)
					}
					if mode == "model cooling probe" || mode == "locked probe" {
						cool := contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour)}
						if mode == "locked probe" {
							cool = contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}
						}
						if err := f.acct.Fail("a1", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &cool}, false, time.Now()); err != nil {
							t.Fatal(err)
						}
					}
				case "direct":
					c.upstreamKey = contract.NewCredential([]byte(upKey))
				case "no interface":
					plain := newFx(t)
					t.Cleanup(plain.stop)
					coolFor(t, plain, "a1", time.Hour)
					c = refusalRun(t, plain, false)
					c.model = "m"
					c.modelKey = modelkey.Key("m")
					c.scope = hook.NewCallScope(t.Context(), time.Time{})
					t.Cleanup(c.scope.End)
				case "excluded":
					coolFor(t, f, "a1", time.Hour)
					for _, id := range []string{"a1", "a2"} {
						c.excluded[account.ExcludedKey(id, "m")] = struct{}{}
					}
				case "fallback disabled":
					c.model = "unserved"
					c.modelKey = modelkey.Key("unserved")
					c.opts.Models = map[string]ModelPolicy{"unserved": {Fallback: []string{"m"}}}
				}
				if c.restoreQuota(c.view(time.Now())) {
					t.Fatal("excluded restoration ran")
				}
				wantRestores(t, p)
			})
		})
	}
}

func TestRestoreFallbackTableOrderAndStopsAtFirstRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{restore: func(_ context.Context, a contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
			return contract.RestoreResult{Restored: a.ID == "a2"}, nil
		}}
		f := newRestoreFx(t, p, accountsFor("a1", "a2", "a3"), withPolicy("fallback", contract.PolicyTable{Fallback: policyPtr(true)}), withModels(map[string]ModelPolicy{"m": {Policy: "fallback", Fallback: []string{"backup"}}}), func(f *fx) {
			f.accounts[0].Models = []string{"backup"}
			f.accounts[2].Models = []string{"backup"}
		})
		defer f.stop()
		for _, v := range f.acct.QuotaAccounts() {
			if err := f.acct.Fail(v.Account.ID, v.Generation, "", &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(time.Hour)}}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if rec := f.serve(false); rec.Code != 200 {
			t.Fatalf("restored fallback call: %d", rec.Code)
		}
		wantRestores(t, p, "a1", "a2")
		if f.j.count("up.Send") != 1 {
			t.Fatal("restoration did not stop at the first restored account")
		}
	})
}

func TestRestoreFalseErrorPanicTimeoutPreserveStateAndRemainObservable(t *testing.T) {
	for _, mode := range []string{"false", "error", "panic", "timeout", "late success"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
					end, ok := ctx.Deadline()
					if !ok || time.Until(end) != 20*time.Second {
						t.Error("inquiry lacks twenty-second deadline")
					}
					q := querySignal(2)
					switch mode {
					case "error":
						return contract.RestoreResult{}, errors.New("restore rejected")
					case "panic":
						panic("restore panic")
					case "timeout", "late success":
						<-ctx.Done()
						if mode == "late success" {
							return contract.RestoreResult{Restored: true, Quota: &q}, nil
						}
						return contract.RestoreResult{}, ctx.Err()
					default:
						return contract.RestoreResult{Quota: &q}, nil
					}
				}}
				f := newRestoreFx(t, p)
				defer f.stop()
				coolFor(t, f, "a1", time.Hour)
				v := f.acct.QuotaAccounts()[0]
				if err := f.acct.Quota("a1", v.Generation, querySignal(50)); err != nil {
					t.Fatal(err)
				}
				before := f.eng.AccountState(time.Now())
				f.serve(false)
				wantRestores(t, p, "a1")
				if !reflect.DeepEqual(before, f.eng.AccountState(time.Now())) {
					t.Fatal("unsuccessful restore changed state")
				}
				wantFailures := uint64(1)
				if mode == "false" {
					wantFailures = 0
				}
				if f.count(SlotEngine, "", EventQuotaRestoreFailed) != wantFailures {
					t.Fatalf("wrong failure count: %s", f.logs.String())
				}
				if mode != "false" && !strings.Contains(f.logs.String(), `"level":"WARN","msg":"quota restoration failed"`) {
					t.Fatal("failure lacks warning")
				}
			})
		})
	}
}

func TestRestoreCancellationAndCallDeadline(t *testing.T) {
	for _, mode := range []string{"caller", "call deadline"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				type key struct{}
				ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, "inherited"))
				defer cancel()
				p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
					if ctx.Value(key{}) != "inherited" {
						t.Error("inquiry context did not derive from call")
					}
					<-ctx.Done()
					return contract.RestoreResult{}, ctx.Err()
				}}
				f := newRestoreFx(t, p, func(f *fx) {
					if mode == "call deadline" {
						f.kind.deadline = 3 * time.Second
					}
				})
				defer f.stop()
				coolFor(t, f, "a1", time.Hour)
				if mode == "caller" {
					timer := time.AfterFunc(3*time.Second, cancel)
					defer timer.Stop()
				}
				began := time.Now()
				f.serveReq(f.req(body("m", false)).WithContext(ctx))
				if time.Since(began) != 3*time.Second || f.j.count("up.Send") != 0 || f.count(SlotEngine, "", EventQuotaRestoreFailed) != 1 {
					t.Fatal("cancellation did not stop the inquiry with its call")
				}
				wantRestores(t, p, "a1")
			})
		})
	}
}

func TestRestoreElapsedTimeConsumesStallWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
			time.Sleep(4 * time.Second)
			return contract.RestoreResult{Restored: true}, nil
		}}
		f := newRestoreFx(t, p, withPolicy("short", contract.PolicyTable{StallWindow: policyPtr(3 * time.Second)}), withModels(map[string]ModelPolicy{"m": {Policy: "short"}}))
		t.Cleanup(f.stop)
		coolFor(t, f, "a1", time.Hour)
		c := refusalRun(t, f, false)
		o := c.handle()
		c.close(o)
		if o.Kind != contract.OutcomeStalled || c.led.rounds != 0 || c.led.counted != 0 || c.led.last != nil || c.seq != 0 {
			t.Fatalf("restore time ignored or charged as attempt: %+v %+v", o, c.led)
		}
	})
}

func TestRestoreStaleGenerationAndQuotaValidation(t *testing.T) {
	for _, mode := range []string{"changed", "removed", "invalid", "older"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var f *fx
				p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
					q := querySignal(4)
					switch mode {
					case "changed":
						a := f.acct.Accounts()[0]
						a.Settings = []byte(`{"revision":2}`)
						if err := f.eng.Reload(ctx, PutAccount(a)); err != nil {
							t.Fatal(err)
						}
					case "removed":
						if err := f.eng.Reload(ctx, RemoveAccount("a1")); err != nil {
							t.Fatal(err)
						}
					case "invalid":
						q.Windows = append(q.Windows, q.Windows[0])
					case "older":
						q.ObservedAt = time.Now().Add(-time.Hour)
					}
					return contract.RestoreResult{Restored: true, Quota: &q}, nil
				}}
				f = newRestoreFx(t, p, func(f *fx) {
					a := f.accounts[0]
					a.ID, a.Models = "unrelated", []string{"other"}
					f.accounts = append(f.accounts, a)
				})
				t.Cleanup(f.stop)
				coolFor(t, f, "a1", time.Hour)
				v := f.acct.QuotaAccounts()[0]
				if err := f.acct.Quota("a1", v.Generation, querySignal(50)); err != nil {
					t.Fatal(err)
				}
				c := refusalRun(t, f, false)
				c.model = "m"
				c.scope = hook.NewCallScope(t.Context(), time.Time{})
				t.Cleanup(c.scope.End)
				applied := c.restoreQuota(c.view(time.Now()))
				if mode == "changed" || mode == "removed" {
					if applied || f.count(SlotEngine, "", EventQuotaRestoreDiscarded) != 1 {
						t.Fatal("stale restoration applied or not counted")
					}
					if mode == "changed" && (quotaUsed(f, "a1") != 50 || f.acct.Unusable("a1", f.acct.QuotaAccounts()[0].Generation, "m", time.Now()) != "cooling") {
						t.Fatal("stale restoration changed cooldown or quota")
					}
				} else if !applied || quotaUsed(f, "a1") != 50 {
					t.Fatal("quota validation/order not applied independently of restored cooldown")
				}
			})
		})
	}
}

func TestRestoreBypassesAdmissionRPMHealthAndObservers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
			return contract.RestoreResult{}, errors.New("restore failed")
		}}
		f := newRestoreFx(t, p, limitedAccounts(admission.Limits{MaxConcurrency: 1, MaxRPM: 1}))
		t.Cleanup(f.stop)
		v := f.acct.QuotaAccounts()[0]
		permit, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
		if err != nil {
			t.Fatal(err)
		}
		defer permit.Release()
		coolFor(t, f, "a1", time.Hour)
		before := f.eng.AccountState(time.Now())
		c := refusalRun(t, f, false)
		c.model = "m"
		c.scope = hook.NewCallScope(t.Context(), time.Time{})
		t.Cleanup(c.scope.End)
		if c.restoreQuota(c.view(time.Now())) {
			t.Fatal("failure restored")
		}
		wantRestores(t, p, "a1")
		if f.eng.admit.Busy("a1") != 1 || f.eng.admit.Waiting("a1") != 0 {
			t.Fatal("restore entered admission")
		}
		if st, _ := f.brk("a1"); st.Samples != 0 || st.Failures != 0 || st.State != breaker.Closed {
			t.Fatalf("restore changed breaker: %+v", st)
		}
		if !reflect.DeepEqual(before, f.eng.AccountState(time.Now())) || len(callRecords(f.obs.records())) != 0 {
			t.Fatal("restore changed account or emitted records")
		}
		f.obs.mu.Lock()
		events := len(f.obs.evs)
		f.obs.mu.Unlock()
		if events != 0 {
			t.Fatal("restore emitted events")
		}
		f.eng.quotaUses.mu.Lock()
		used := f.eng.quotaUses.used[v.Account.ID]
		f.eng.quotaUses.mu.Unlock()
		if used.seq != 0 {
			t.Fatal("restore counted as quota-query account use")
		}
	})
}

func TestRestoreEachAccountGetsIndependentTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{restore: func(ctx context.Context, a contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) != 20*time.Second {
				t.Error("each account must get twenty seconds")
			}
			if a.ID == "a1" {
				<-ctx.Done()
				return contract.RestoreResult{}, ctx.Err()
			}
			return contract.RestoreResult{Restored: true}, nil
		}}
		f := newRestoreFx(t, p, accountsFor("a1", "a2"))
		defer f.stop()
		coolFor(t, f, "a1", time.Hour)
		coolFor(t, f, "a2", time.Hour)
		began := time.Now()
		rec := f.serve(false)
		wantRestores(t, p, "a1", "a2")
		if rec.Code != 200 || time.Since(began) != 20*time.Second || f.count(SlotEngine, "", EventQuotaRestoreFailed) != 1 || f.count(SlotEngine, "", EventRoundWait) != 0 {
			t.Fatal("timed-out account prevented restoration of the next account")
		}
	})
}

func TestRestorationPreservesBalanceSnapshots(t *testing.T) {
	for _, cause := range []contract.RestoreCause{contract.RestoreNoCandidate, contract.RestoreScheduled} {
		t.Run(fmt.Sprint(cause), func(t *testing.T) {
			f := newRestoreFx(t, &restoreProbe{})
			defer f.stop()
			old := querySignal(100)
			old.Balances = []contract.QuotaBalance{{Currency: "USD", Total: "01.2300", Granted: "0", ToppedUp: "1.2300"}}
			if err := f.acct.Quota("a1", 1, old); err != nil {
				t.Fatal(err)
			}
			coolFor(t, f, "a1", time.Hour)
			q := querySignal(0)
			q.Complete = false
			accepted, reading := f.eng.applyRestorationReading(f.acct.QuotaAccounts()[0], contract.RestoreResult{Restored: true, Quota: &q}, cause, "")
			if !accepted || reading == nil || !reflect.DeepEqual(reading.Balances, old.Balances) || !reflect.DeepEqual(f.eng.AccountState(time.Now()).Quotas[0].Balances, old.Balances) {
				t.Fatal("restoration lost balance", reading)
			}
		})
	}
}
