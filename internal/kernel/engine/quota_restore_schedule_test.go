package engine

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

type restoreQueryUpstream struct {
	*restoreUpstream
	query *queryUpstream
}

func (u *restoreQueryUpstream) QueryQuota(ctx context.Context, a contract.UpstreamAccount) (contract.QuotaSignal, error) {
	return u.query.QueryQuota(ctx, a)
}

func (u *restoreQueryUpstream) QuotaInterval(a contract.UpstreamAccount) time.Duration {
	return u.query.QuotaInterval(a)
}

func TestScheduledRestoreStartupGenerationIntervalAndTableOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{restore: func(_ context.Context, _ contract.UpstreamAccount, cause contract.RestoreCause) (contract.RestoreResult, error) {
			if cause != contract.RestoreScheduled {
				t.Error("incorrect background cause")
			}
			time.Sleep(5 * time.Second)
			return contract.RestoreResult{}, nil
		}}
		f := newRestoreFx(t, p, accountsFor("a1", "a2"))
		defer f.stop()
		q := f.eng.StartQuotaRestorations(t.Context())
		defer q.Stop()
		synctest.Wait()
		time.Sleep(2*time.Minute + 59*time.Second)
		synctest.Wait()
		wantRestores(t, p)
		time.Sleep(time.Second)
		synctest.Wait()
		wantRestores(t, p, "a1")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		wantRestores(t, p, "a1", "a2")
		time.Sleep(59 * time.Second)
		synctest.Wait()
		wantRestores(t, p, "a1", "a2")
		time.Sleep(time.Second)
		synctest.Wait()
		wantRestores(t, p, "a1", "a2", "a1")

		a := f.acct.Accounts()[1]
		a.Settings = []byte(`{"revision":2}`)
		if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		wantRestores(t, p, "a1", "a2", "a1", "a2")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if f.j.count("up.Send") != 0 {
			t.Fatal("background restoration required account use")
		}
	})
}

func TestScheduledRestoreGenerationBeforeStartupDoesNotAdvanceFirstDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{}
		f := newRestoreFx(t, p)
		defer f.stop()
		q := f.eng.StartQuotaRestorations(t.Context())
		defer q.Stop()
		time.Sleep(time.Minute)
		a := f.acct.Accounts()[0]
		a.Settings = []byte(`{"revision":2}`)
		if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(119 * time.Second)
		synctest.Wait()
		wantRestores(t, p)
		time.Sleep(time.Second)
		synctest.Wait()
		wantRestores(t, p, "a1")
	})
}

func TestScheduledRestoreDisabledTemplatesAndMissingInterface(t *testing.T) {
	for _, interval := range []time.Duration{0, -time.Minute} {
		t.Run(interval.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{interval: func(contract.UpstreamAccount) time.Duration { return interval }}
				f := newRestoreFx(t, p, func(f *fx) {
					a := f.accounts[0]
					a.ID, a.Template = "template", true
					f.accounts = append(f.accounts, a)
				})
				defer f.stop()
				q := f.eng.StartQuotaRestorations(t.Context())
				defer q.Stop()
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				wantRestores(t, p)
				if f.count(SlotEngine, "", EventQuotaRestoreDisabled) != 1 {
					t.Fatal("disabled repeated or template visited")
				}
				a := f.acct.Accounts()[0]
				a.Settings = []byte(`{"revision":2}`)
				if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if f.count(SlotEngine, "", EventQuotaRestoreDisabled) != 2 {
					t.Fatal("new generation not diagnosed")
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		q := f.eng.StartQuotaRestorations(t.Context())
		defer q.Stop()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if f.count(SlotEngine, "", EventQuotaRestoreFailed) != 0 || f.count(SlotEngine, "", EventQuotaRestoreDisabled) != 0 {
			t.Fatal("non-restorer visited")
		}
	})
}

func TestScheduledRestoreFailurePreservesQuotaAndEndTime(t *testing.T) {
	for _, mode := range []string{"error", "panic", "invalid", "interval panic", "false"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
					time.Sleep(5 * time.Second)
					q := querySignal(3)
					switch mode {
					case "error":
						return contract.RestoreResult{}, errors.New("restore rejected")
					case "panic":
						panic("restore panic")
					case "invalid":
						q.Windows = append(q.Windows, q.Windows[0])
					}
					return contract.RestoreResult{Restored: mode != "false", Quota: &q}, nil
				}}
				if mode == "interval panic" {
					p.interval = func(contract.UpstreamAccount) time.Duration { panic("interval panic") }
				}
				f := newRestoreFx(t, p)
				defer f.stop()
				v := f.acct.QuotaAccounts()[0]
				if err := f.acct.Quota("a1", v.Generation, querySignal(50)); err != nil {
					t.Fatal(err)
				}
				q := f.eng.StartQuotaRestorations(t.Context())
				defer q.Stop()
				time.Sleep(185 * time.Second)
				synctest.Wait()
				wantFailures := uint64(1)
				if mode == "false" {
					wantFailures = 0
				}
				if quotaUsed(f, "a1") != 50 || f.count(SlotEngine, "", EventQuotaRestoreFailed) != wantFailures {
					t.Fatalf("failure state/count: %s", f.logs.String())
				}
				if mode != "false" && !strings.Contains(f.logs.String(), `"level":"WARN","msg":"quota restoration failed"`) {
					t.Fatal("failure not warned")
				}
				if mode == "interval panic" {
					wantRestores(t, p)
					return
				}
				time.Sleep(59 * time.Second)
				synctest.Wait()
				wantRestores(t, p, "a1")
				time.Sleep(time.Second)
				synctest.Wait()
				wantRestores(t, p, "a1", "a1")
				time.Sleep(5 * time.Second)
				synctest.Wait()
			})
		})
	}
}

func TestScheduledRestoreTimeoutKeepsSerialOrderAndSnapshotUntilReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		n := 0
		p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
			end, _ := ctx.Deadline()
			if time.Until(end) != 2*time.Minute {
				t.Error("background deadline is not two minutes")
			}
			n++
			if n == 1 {
				<-hold
			}
			q := querySignal(8)
			return contract.RestoreResult{Restored: true, Quota: &q}, nil
		}}
		f := newRestoreFx(t, p, accountsFor("a1", "a2"), func(f *fx) { f.tracked = []string{"held-restore-set"} })
		defer f.stop()
		q := f.eng.StartQuotaRestorations(t.Context())
		defer func() { release(); q.Stop() }()
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		wantRestores(t, p, "a1")
		entries := append([]pluginrt.Entry(nil), f.entries...)
		for i := range entries {
			if entries[i].ID == "held-restore-set" {
				entries[i].Config = []byte(`"new"`)
			}
		}
		if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, f.opts)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if f.count(SlotEngine, "", EventQuotaRestoreFailed) != 1 || quotaUsed(f, "a1") != -1 {
			t.Fatal("two-minute timeout not observed")
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		wantRestores(t, p, "a1")
		if f.j.index("dispose:held-restore-set:ok") >= 0 {
			t.Fatal("abandoned restore released its snapshot")
		}
		release()
		synctest.Wait()
		wantRestores(t, p, "a1", "a2", "a1")
		if f.count(SlotEngine, "", EventQuotaRestoreDiscarded) != 1 || quotaUsed(f, "a2") != 8 || f.j.index("dispose:held-restore-set:ok") < 0 {
			t.Fatal("late restore not discarded or snapshot not released")
		}
	})
}

func TestScheduledRestoreWaitingAccountsTakeReloadedView(t *testing.T) {
	for _, change := range []string{"update", "remove", "template"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				release := sync.OnceFunc(func() { close(hold) })
				n := 0
				p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
					n++
					if n == 1 {
						<-hold
					}
					return contract.RestoreResult{}, nil
				}}
				f := newRestoreFx(t, p, accountsFor("a1", "a2"))
				defer f.stop()
				q := f.eng.StartQuotaRestorations(t.Context())
				defer func() { release(); q.Stop() }()
				time.Sleep(3 * time.Minute)
				synctest.Wait()
				a := f.acct.Accounts()[1]
				op := RemoveAccount(a.ID)
				if change != "remove" {
					a.Template = change == "template"
					a.Credential = contract.Credential{}
					if !a.Template {
						a.Credential = contract.NewCredential([]byte("new-local-restore-key"))
					}
					a.Settings = []byte(`{"revision":2}`)
					op = PutAccount(a)
				}
				if err := f.eng.Reload(t.Context(), op); err != nil {
					t.Fatal(err)
				}
				opts := f.opts
				opts.Proxy = "http://new-proxy.test:80"
				entries := append([]pluginrt.Entry(nil), f.entries...)
				f.upVariants = map[string]*fakeUpstream{"v2": {f: f, name: "up", proto: protoIn, parse: func(raw json.RawMessage) (any, error) { return parsedSettings{raw: "new plugin:" + string(raw)}, nil }}}
				for i := range entries {
					if entries[i].ID == "up-up" {
						entries[i].Config = []byte(`"v2"`)
					}
				}
				if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, opts)); err != nil {
					t.Fatal(err)
				}
				release()
				synctest.Wait()
				if change == "update" {
					wantRestores(t, p, "a1", "a2")
					seen := p.seen[1]
					if seen.Proxy != opts.Proxy || seen.Settings.(parsedSettings).raw != "new plugin:"+string(a.Settings) || string(seen.Credential.Reveal()) != "new-local-restore-key" {
						t.Fatal("waiting inquiry used old account/plugin/options")
					}
				} else {
					wantRestores(t, p, "a1")
				}
			})
		})
	}
}

func TestScheduledRestoreStaleGenerationDiscardsAndNewGenerationIsImmediatelyDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		n := 0
		p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
			n++
			if n == 1 {
				<-hold
			}
			q := querySignal(7)
			return contract.RestoreResult{Restored: true, Quota: &q}, nil
		}}
		f := newRestoreFx(t, p)
		defer f.stop()
		q := f.eng.StartQuotaRestorations(t.Context())
		defer q.Stop()
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		a := f.acct.Accounts()[0]
		a.Credential = contract.NewCredential([]byte("new-generation-key"))
		if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
			t.Fatal(err)
		}
		close(hold)
		synctest.Wait()
		wantRestores(t, p, "a1", "a1")
		if f.count(SlotEngine, "", EventQuotaRestoreDiscarded) != 1 || quotaUsed(f, "a1") != 7 {
			t.Fatal("old generation not rejected or new generation delayed")
		}
	})
}

func TestScheduledRestoreIndependentFromQuotaQueriesAndWithoutGovernanceEffects(t *testing.T) {
	for _, slow := range []string{"query", "restore"} {
		t.Run(slow, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				release := sync.OnceFunc(func() { close(hold) })
				p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
					if slow == "restore" {
						<-hold
					}
					return contract.RestoreResult{}, errors.New("restore failure")
				}}
				qp := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
					if slow == "query" {
						<-hold
					}
					return querySignal(30), nil
				}}
				f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1, MaxRPM: 1}), func(f *fx) {
					f.upstreamWrap = func(up contract.Upstream) contract.Upstream {
						return &restoreQueryUpstream{restoreUpstream: &restoreUpstream{Upstream: up, p: p}, query: &queryUpstream{Upstream: up, p: qp}}
					}
				})
				defer f.stop()
				permit, err := f.eng.admit.Admit(t.Context(), "a1", f.accounts[0].Limits)
				if err != nil {
					t.Fatal(err)
				}
				defer permit.Withdraw()
				v := f.acct.QuotaAccounts()[0]

				f.eng.noteQuotaSend("a1", v.Generation)
				queries := f.eng.StartQuotaQueries(t.Context())
				restores := f.eng.StartQuotaRestorations(t.Context())
				defer func() { release(); queries.Stop(); restores.Stop() }()
				synctest.Wait()
				time.Sleep(3 * time.Minute)
				synctest.Wait()
				wantQueries(t, qp, "a1")
				wantRestores(t, p, "a1")
				if f.eng.admit.Busy("a1") != 1 || f.eng.admit.Waiting("a1") != 0 {
					t.Fatal("background restore entered admission")
				}
				if st, _ := f.brk("a1"); st.Samples != 0 || st.Failures != 0 {
					t.Fatal("background restore changed health")
				}
				if c, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(c) != 1 {
					t.Fatal("background restore cooled account")
				}
				if len(f.obs.records()) != 0 {
					t.Fatal("background restore emitted records")
				}
				f.obs.mu.Lock()
				events := len(f.obs.evs)
				f.obs.mu.Unlock()
				if events != 0 {
					t.Fatal("background restore emitted events")
				}
				release()
				synctest.Wait()
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				wantQueries(t, qp, "a1")
				if f.eng.quotaUses.used["a1"].seq != 1 {
					t.Fatal("restoration counted as quota-query use")
				}
			})
		})
	}
}

func TestScheduledRestoreShutdownBeforeFinalSaveAndDiscardsLateReturn(t *testing.T) {
	for _, mode := range []string{"success", "late before final", "late after final", "abandoned"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				release := sync.OnceFunc(func() { close(hold) })
				cancelled := make(chan struct{})
				p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
					<-ctx.Done()
					close(cancelled)
					if mode == "success" {
						time.Sleep(3 * time.Second)
					} else {
						<-hold
					}
					q := querySignal(4)
					return contract.RestoreResult{Restored: true, Quota: &q}, nil
				}}
				store := &fakeStore{}
				f := newRestoreFx(t, p, func(f *fx) {
					f.stores = map[string]*fakeStore{"v1": store}
					f.storeCfg = "v1"
					f.opts.AllowMemoryOnlyState = false
				})
				defer f.stop()
				coolFor(t, f, "a1", time.Hour)
				q := f.eng.StartQuotaRestorations(t.Context())
				time.Sleep(3 * time.Minute)
				synctest.Wait()
				if mode == "abandoned" {
					time.Sleep(2 * time.Minute)
					synctest.Wait()
				}
				began := time.Now()
				q.Stop()
				elapsed := time.Since(began)
				want := 10 * time.Second
				if mode == "success" {
					want = 3 * time.Second
				}
				if mode == "abandoned" {
					want = 0
				}
				if elapsed != want {
					t.Fatalf("shutdown waited %v, want %v", elapsed, want)
				}
				select {
				case <-cancelled:
				default:
					t.Fatal("shutdown did not cancel context")
				}
				if mode == "late before final" {
					release()
					synctest.Wait()
				}
				if err := f.saver.Final(); err != nil {
					t.Fatal(err)
				}
				release()
				synctest.Wait()
				wantRestores(t, p, "a1")
				last := store.saved(store.saveCount() - 1)
				if mode == "success" {
					if quotaUsed(f, "a1") != 4 || len(last.Quotas) != 1 || len(last.Cooldowns) != 0 {
						t.Fatal("successful shutdown restore missing from final state")
					}
				} else {
					if quotaUsed(f, "a1") != -1 || len(last.Quotas) != 0 || len(last.Cooldowns) != 1 || f.count(SlotEngine, "", EventQuotaRestoreDiscarded) != 1 {
						t.Fatal("late restoration changed final state")
					}
					if mode != "abandoned" && f.count(SlotEngine, "", EventQuotaRestoreStopTimeout) != 1 {
						t.Fatal("shutdown timeout not counted")
					}
				}
				before := f.eng.AccountState(time.Now())
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				wantRestores(t, p, "a1")
				if !reflect.DeepEqual(before, f.eng.AccountState(time.Now())) {
					t.Fatal("scheduler mutated state after stop")
				}
			})
		})
	}
}
