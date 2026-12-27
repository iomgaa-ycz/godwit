package engine

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

func TestRestoreDirectEndPathsTakePrecedence(t *testing.T) {
	for _, mode := range []string{"stopped initially", "stalled initially", "round limit initially", "admission full", "all skipped", "missing translator", "unsupported", "refused", "round limit after send", "stalled after send", "stopped after send"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{}
				mods := []func(*fx){accountsFor("a1", "a2")}
				switch mode {
				case "admission full":
					mods = []func(*fx){limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}, admission.Limits{})}
				case "missing translator":
					mods = []func(*fx){withTranslated, func(f *fx) { f.translator = nil; a := f.accounts[0]; a.ID = "a2"; f.accounts = append(f.accounts, a) }}
				case "unsupported":
					mods = []func(*fx){withTranslated, func(f *fx) { f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"} }}
				case "refused":
					mods = []func(*fx){sendErr(&contract.Failure{Category: contract.RequestRejected, Status: 400, Refused: true})}
				case "round limit after send":
					mods = append(mods, withPolicy("one", contract.PolicyTable{MaxRounds: policyPtr(contract.Limit(1))}), withModels(map[string]ModelPolicy{"m": {Policy: "one"}}), sendErr(&contract.Failure{Category: contract.Transient, Pushback: true}))
				}
				f := newRestoreFx(t, p, mods...)
				t.Cleanup(f.stop)
				if mode != "unsupported" && mode != "refused" {
					coolFor(t, f, "a2", time.Hour)
				}
				if mode == "admission full" {
					permit, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
					if err != nil {
						t.Fatal(err)
					}
					defer permit.Withdraw()
				}
				if mode == "all skipped" {
					f.panicAt("up.Protocol")
				}
				if mode == "stalled after send" || mode == "stopped after send" {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						if mode == "stalled after send" {
							time.Sleep(301 * time.Second)
						} else {
							<-ctx.Done()
						}
						return contract.Reply{}, pushedFor(time.Hour)
					}
				}
				c := refusalRun(t, f, false)
				if mode == "stopped after send" {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					c.r = c.r.WithContext(ctx)
					timer := time.AfterFunc(time.Second, cancel)
					defer timer.Stop()
				}
				if mode == "stopped initially" || mode == "stalled initially" || mode == "round limit initially" {
					coolFor(t, f, "a1", time.Hour)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					c.scope = hook.NewCallScope(ctx, time.Time{})
					defer c.scope.End()
					c.model = "m"
					c.own.policy = mergePolicy(contract.PolicyTable{}, f.kind.Defaults())
					c.led.start = time.Now()
					switch mode {
					case "stopped initially":
						cancel()
						synctest.Wait()
					case "stalled initially":
						c.led.start = time.Now().Add(-301 * time.Second)
					case "round limit initially":
						c.led.rounds = 1
						c.own.policy.MaxRounds = 1
					}
					c.rounds(nil, nil, false)
				} else {
					o := c.handle()
					c.close(o)
				}
				wantRestores(t, p)
				if mode == "round limit after send" && f.count(SlotEngine, "", EventRoundLimit) != 1 {
					t.Fatal("round limit path not exercised")
				}
				if mode == "stalled after send" && f.count(SlotEngine, "", EventStalled) != 1 {
					t.Fatal("stall path not exercised")
				}
				if mode == "admission full" && f.count(SlotEngine, "", EventAdmissionExhausted) != 1 {
					t.Fatal("admission path not exercised")
				}
			})
		})
	}
}

func TestRestoreBeforeWaitEndPathsAndFalseRetainsNormalWait(t *testing.T) {
	for _, mode := range []string{"normal wait", "wait too long", "skip end false", "skip end restored", "no timed recovery"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
					return contract.RestoreResult{Restored: mode == "skip end restored"}, nil
				}}
				f := newRestoreFx(t, p, cooldownLimit(5*time.Second))
				t.Cleanup(f.stop)
				d := time.Hour
				if mode == "normal wait" {
					d = 5 * time.Second
				}
				if mode == "skip end false" || mode == "skip end restored" {
					n := 0
					f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						n++
						if n == 1 {
							coolFor(t, f, "a1", time.Second)
							return contract.Reply{}, &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true}
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
				} else {
					coolFor(t, f, "a1", d)
				}
				if mode == "no timed recovery" {
					v := f.acct.QuotaAccounts()[0]
					if err := f.acct.Fail("a1", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				start := time.Now()
				rec := f.serve(false)
				wantRestores(t, p, "a1")
				if mode == "normal wait" {
					if rec.Code != 200 || time.Since(start) != 5*time.Second || f.count(SlotEngine, "", EventRoundWait) != 1 {
						t.Fatal("false result changed ordinary waiting")
					}
				} else if mode == "skip end restored" {
					if rec.Code != 200 || time.Since(start) != 0 || f.count(SlotEngine, "", EventRoundWait) != 0 {
						t.Fatal("restoration did not precede SkipAdapter end")
					}
				} else if rec.Code != 503 || time.Since(start) != 0 {
					t.Fatalf("expected immediate normal end after inquiry, got %d after %v", rec.Code, time.Since(start))
				}
			})
		})
	}
}

func TestRestoreSuccessPreservesBreakerModelAndCredentialLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{}
		f := newRestoreFx(t, p, func(f *fx) { f.accounts[0].Credential = contract.NewCredential([]byte(poolKey)) })
		t.Cleanup(f.stop)
		f.openBreaker("a1")
		coolFor(t, f, "a1", time.Hour)
		v := f.acct.QuotaAccounts()[0]
		for _, cooldown := range []contract.Cooldown{{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour)}, {Scope: contract.CooldownUntilCredentialChange}} {
			if err := f.acct.Fail("a1", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &cooldown}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		before, _ := f.brk("a1")
		c := refusalRun(t, f, false)
		c.model = "m"
		c.scope = hook.NewCallScope(t.Context(), time.Time{})
		defer c.scope.End()
		if !c.restoreQuota(c.view(time.Now())) {
			t.Fatal("account-level cooldown was not restored")
		}
		after, _ := f.brk("a1")
		if !reflect.DeepEqual(before, after) || f.acct.Unusable("a1", v.Generation, "m", time.Now()) != "locked" {
			t.Fatal("restoration changed breaker or credential lock")
		}
		state := f.eng.AccountState(time.Now())
		if len(state.Cooldowns) != 2 {
			t.Fatalf("model/credential cooldowns not preserved: %+v", state.Cooldowns)
		}
	})
}

func TestRestoreUsesFixedPluginAndOptionsAfterReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{}
		f := newRestoreFx(t, p, func(f *fx) { f.opts.Proxy = "http://old-proxy.test:80" })
		t.Cleanup(f.stop)
		c := refusalRun(t, f, false)
		c.model = "m"
		c.scope = hook.NewCallScope(t.Context(), time.Time{})
		defer c.scope.End()
		entries := append([]pluginrt.Entry(nil), f.entries...)
		f.upVariants = map[string]*fakeUpstream{"v2": {f: f, name: "up", proto: protoIn, parse: func(raw json.RawMessage) (any, error) { return parsedSettings{raw: "new plugin:" + string(raw)}, nil }}}
		for i := range entries {
			if entries[i].ID == "up-up" {
				entries[i].Config = []byte(`"v2"`)
			}
		}
		opts := f.opts
		opts.Proxy = "http://new-proxy.test:80"
		if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, opts)); err != nil {
			t.Fatal(err)
		}
		coolFor(t, f, "a1", time.Hour)
		if !c.restoreQuota(c.view(time.Now())) {
			t.Fatal("restoration failed")
		}
		wantRestores(t, p, "a1")
		if p.seen[0].Proxy != f.opts.Proxy || p.seen[0].Settings.(parsedSettings).raw != "" {
			t.Fatal("foreground restoration did not use fixed plugins/options")
		}
	})
}
