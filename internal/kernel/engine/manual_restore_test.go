package engine

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

func TestManualRestoreResultsAndIsolation(t *testing.T) {
	for _, mode := range []string{"restored", "not_restored", "uncertain", "adapter_error", "panic", "discarded"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var f *fx
				p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, cause contract.RestoreCause) (contract.RestoreResult, error) {
					if cause != contract.RestoreManual {
						t.Error("wrong cause")
					}
					end, ok := ctx.Deadline()
					if !ok || time.Until(end) != 2*time.Minute {
						t.Error("wrong deadline")
					}
					switch mode {
					case "uncertain":
						return contract.RestoreResult{}, contract.ErrRestoreUncertain
					case "adapter_error":
						return contract.RestoreResult{}, errors.New("adapter rejected")
					case "panic":
						panic("manual panic")
					case "discarded":
						a := f.acct.Accounts()[0]
						a.Settings = []byte(`{"revision":2}`)
						if err := f.eng.Reload(ctx, PutAccount(a)); err != nil {
							t.Error(err)
						}
					}
					q := querySignal(12)
					return contract.RestoreResult{Restored: mode != "not_restored", Quota: &q}, nil
				}}
				f = newRestoreFx(t, p, limitedAccounts(admission.Limits{MaxConcurrency: 1, MaxRPM: 1}))
				defer f.stop()
				coolFor(t, f, "a1", time.Hour)
				before := f.eng.AccountState(time.Now())
				m := f.eng.StartManualRestorations(t.Context())
				defer func() { <-m.StopDispatch() }()
				got, err := m.Restore("a1")
				if err != nil || got.Result != mode {
					t.Fatalf("got %+v %v", got, err)
				}
				if (got.Quota != nil) != (mode == "restored") {
					t.Fatalf("quota boundary: %+v", got)
				}
				if mode == "restored" && (f.acct.Unusable("a1", 1, "m", time.Now()) != "" || quotaUsed(f, "a1") != 12) {
					t.Fatal("successful manual restoration did not clear cooldown and apply quota")
				}
				if mode != "restored" && mode != "discarded" && !reflect.DeepEqual(before, f.eng.AccountState(time.Now())) {
					t.Fatal("unsuccessful restoration changed state")
				}
				if len(f.eng.breakers.Snapshot(time.Now())) != 0 || len(f.eng.admit.Snapshot()) != 0 || len(callRecords(f.obs.records())) != 0 || len(f.eng.quotaUses.used) != 0 {
					t.Fatal("manual restore changed governance")
				}
			})
		})
	}
}

func TestManualTimeoutRetainsSnapshotAndLateSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
			<-hold
			q := querySignal(9)
			return contract.RestoreResult{Restored: true, Quota: &q}, nil
		}}
		f := newRestoreFx(t, p, func(f *fx) { f.tracked = []string{"manual-held"} })
		defer f.stop()
		coolFor(t, f, "a1", time.Hour)
		m := f.eng.StartManualRestorations(t.Context())
		defer func() { <-m.StopDispatch() }()
		result := make(chan ManualResult, 1)
		go func() {
			r, err := m.Restore("a1")
			if err != nil {
				t.Error(err)
			}
			result <- r
		}()
		synctest.Wait()
		entries := append([]pluginrt.Entry(nil), f.entries...)
		for i := range entries {
			if entries[i].ID == "manual-held" {
				entries[i].Config = []byte(`"new"`)
			}
		}
		if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, f.opts)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if r := <-result; r.Result != "timeout" {
			t.Fatalf("got %+v", r)
		}
		if _, err := m.Restore("a1"); !errors.Is(err, ErrRestoreInProgress) {
			t.Fatalf("in-progress %v", err)
		}
		if f.j.index("dispose:manual-held:ok") >= 0 {
			t.Fatal("released set before adapter returned")
		}
		close(hold)
		synctest.Wait()
		if quotaUsed(f, "a1") != 9 || f.acct.Unusable("a1", 1, "m", time.Now()) != "" || f.j.index("dispose:manual-held:ok") < 0 {
			t.Fatal("late success or reference retirement missing")
		}
	})
}

func TestManualShutdownWaitsEvenAfterTimeoutAndDropsAfterFinal(t *testing.T) {
	for _, delay := range []time.Duration{3 * time.Second, 11 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				p := &restoreProbe{restore: func(_ context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
					<-hold
					time.Sleep(delay)
					q := querySignal(3)
					return contract.RestoreResult{Restored: true, Quota: &q}, nil
				}}
				f := newRestoreFx(t, p)
				defer f.stop()
				coolFor(t, f, "a1", time.Hour)
				m := f.eng.StartManualRestorations(t.Context())
				ch := make(chan error, 1)
				go func() { _, err := m.Restore("a1"); ch <- err }()
				synctest.Wait()
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				if err := <-ch; err != nil {
					t.Fatal(err)
				}
				close(hold)
				began := time.Now()
				<-m.StopDispatch()
				if elapsed := time.Since(began); elapsed != min(delay, 10*time.Second) {
					t.Fatalf("shutdown wait %v", elapsed)
				}
				if _, err := m.Restore("a1"); !errors.Is(err, ErrRestoreUnavailable) {
					t.Fatal(err)
				}
				if err := f.saver.Final(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				want := float64(3)
				if delay > 10*time.Second {
					want = -1
				}
				if quotaUsed(f, "a1") != want {
					t.Fatal("shutdown result boundary violated")
				}
			})
		})
	}
}

func TestManualStoppingWakesWaiterAndDisconnectDoesNotCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		started := make(chan struct{})
		p := &restoreProbe{restore: func(ctx context.Context, _ contract.UpstreamAccount, _ contract.RestoreCause) (contract.RestoreResult, error) {
			close(started)
			<-ctx.Done()
			return contract.RestoreResult{}, ctx.Err()
		}}
		f := newRestoreFx(t, p)
		defer f.stop()
		m := f.eng.StartManualRestorations(ctx)
		ch := make(chan error, 1)
		go func() { _, err := m.Restore("a1"); ch <- err }()
		<-started
		cancel()
		synctest.Wait()
		select {
		case err := <-ch:
			t.Fatal("parent disconnection canceled manual restoration", err)
		default:
		}
		done := m.StopDispatch()
		if err := <-ch; !errors.Is(err, ErrRestoreUnavailable) {
			t.Fatalf("waiter %v", err)
		}
		<-done
	})
}

func TestManualPreconditionsAndClearCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			a := f.accounts[0]
			a.ID = "template"
			a.Template = true
			a.Credential = contract.Credential{}
			f.accounts = append(f.accounts, a)
		})
		defer f.stop()
		m := f.eng.StartManualRestorations(t.Context())
		defer func() { <-m.StopDispatch() }()
		for _, tc := range []struct {
			id  string
			err error
		}{{"missing", account.ErrUnknownAccount}, {"template", account.ErrTemplateAccount}, {"a1", ErrRestoreUnsupported}} {
			if _, err := m.Restore(tc.id); !errors.Is(err, tc.err) {
				t.Fatalf("%s %v", tc.id, err)
			}
		}
		coolFor(t, f, "a1", time.Hour)
		r, b, err := f.eng.ClearCooldown("a1")
		if err != nil || r.Until.IsZero() || r.Models != 0 || b != nil {
			t.Fatalf("clear: %+v %+v %v", r, b, err)
		}
		r, _, err = f.eng.ClearCooldown("a1")
		if err != nil || !r.Until.IsZero() {
			t.Fatal("no-op clear failed")
		}
	})
}

func TestManualReparsesSettingsAndSuppressesAdapterOnParseFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &restoreProbe{}
		f := newRestoreFx(t, p)
		defer f.stop()
		f.ups[0].parseErr = errors.New("settings rejected by held adapter")
		m := f.eng.StartManualRestorations(t.Context())
		defer func() { <-m.StopDispatch() }()
		got, err := m.Restore("a1")
		if err != nil || got.Result != "adapter_error" {
			t.Fatal(got, err)
		}
		wantRestores(t, p)
	})
}

func TestManagementBreakerGenerationAndClearPreserveBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		f.openBreaker("a1")
		coolFor(t, f, "a1", time.Hour)
		before := f.eng.breakers.Snapshot(time.Now())
		_, remaining, err := f.eng.ClearCooldown("a1")
		if err != nil || remaining == nil || remaining.State != breaker.Open || !reflect.DeepEqual(before, f.eng.breakers.Snapshot(time.Now())) {
			t.Fatal("manual clear changed breaker", err)
		}
		a := f.acct.Accounts()[0]
		a.Settings = []byte(`{"revision":2}`)
		if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
			t.Fatal(err)
		}
		if views := f.eng.AdminAccounts(time.Now()); len(views) != 1 || views[0].Breaker != nil {
			t.Fatal("stale breaker exposed for new generation")
		}
	})
}

func TestManualRestoreQuotaOnlyReturnsThisAcceptedReading(t *testing.T) {
	for _, mode := range []string{"invalid", "older", "partial", "missing"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
					q := querySignal(12)
					switch mode {
					case "invalid":
						q.Windows[0].Used = -1
					case "older":
						q.ObservedAt = time.Now().Add(-time.Second)
					case "partial":
						q.Complete = false
					case "missing":
						return contract.RestoreResult{Restored: true}, nil
					}
					return contract.RestoreResult{Restored: true, Quota: &q}, nil
				}}
				f := newRestoreFx(t, p)
				defer f.stop()
				old := querySignal(80)
				old.Balances = []contract.QuotaBalance{{Currency: "CNY", Total: "1.2300", Granted: "0", ToppedUp: "1.2300"}}
				old.Windows = append(old.Windows, contract.QuotaWindow{Name: "other", Used: 30})
				if err := f.acct.Quota("a1", 1, old); err != nil {
					t.Fatal(err)
				}
				coolFor(t, f, "a1", time.Hour)
				m := f.eng.StartManualRestorations(t.Context())
				defer func() { <-m.StopDispatch() }()
				got, err := m.Restore("a1")
				if err != nil || got.Result != "restored" {
					t.Fatal(got, err)
				}
				if mode != "partial" {
					if got.Quota != nil {
						t.Fatal("old quota returned", got.Quota)
					}
				} else {
					if got.Quota == nil || len(got.Quota.Windows) != 2 || got.Quota.Windows[0].Used != 12 || !reflect.DeepEqual(got.Quota.Balances, old.Balances) {
						t.Fatal(got)
					}
				}
				if f.acct.Unusable("a1", 1, "m", time.Now()) != "" {
					t.Fatal("restoration did not clear cooldown")
				}
			})
		})
	}
}
