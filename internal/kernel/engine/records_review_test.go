package engine

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestSubAttemptRetryNextRecords(t *testing.T) {
	for _, sameRound := range []bool{false, true} {
		t.Run(map[bool]string{false: "next round", true: "next candidate"}[sameRound], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var sent attemptLog
				mods := []func(*fx){reask, scripted(&sent, func(n int, _ string) error {
					if n == 2 {
						return fail()
					}
					return nil
				})}
				if sameRound {
					mods = append(mods, accountsFor("a1", "a2"))
				}
				f := newFx(t, mods...)
				f.serve(false)
				r := endRecord(t, f).Call
				next := contract.NextRound
				if sameRound {
					next = contract.NextCandidate
				}
				if len(r.Attempts) != 3 || r.Attempts[0].Next != contract.NextSubAttempt || r.Attempts[1].Next != next || r.Attempts[2].Next != contract.NextAnswered {
					t.Fatalf("next steps %+v", r.Attempts)
				}
			})
		})
	}
}

func TestAdmissionWaitRetentionUsesChronologicalOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 70 * time.Second}
		f := newFx(t, limitedAccounts(lim))
		c := refusalRun(t, f, false)
		c.model = "m"
		c.scope = hook.NewCallScope(t.Context(), time.Time{})
		defer c.scope.End()
		c.own.protocol = protoIn
		c.own.policy = mergePolicy(contract.PolicyTable{}, f.kind.Defaults())
		c.led.start = time.Now()
		var expected []contract.WaitRecord
		for range 31 {
			start := time.Now()
			time.Sleep(time.Millisecond)
			c.recordWait(contract.WaitRound, "", 0, start)
			expected = append(expected, contract.WaitRecord{Stage: contract.WaitRound, Start: start, Duration: time.Millisecond})
		}
		permit, err := f.eng.admit.Admit(t.Context(), "a1", lim)
		if err != nil {
			t.Fatal(err)
		}
		candidates, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		attempt, ok := c.newAttempt(candidates[0])
		if !ok {
			t.Fatal("candidate")
		}
		start := time.Now()
		go func() { time.Sleep(2 * time.Second); permit.Release() }()
		if _, result, _ := c.admitAttempt(attempt, candidates[:1], 0, nil, map[string]struct{}{}, false); result != admitSend {
			t.Fatal("not admitted")
		}
		defer attempt.permit.Release()
		attempt.flushAdmission(1)
		expected = append(expected,
			contract.WaitRecord{Stage: contract.WaitAdmission, Account: "a1", Seq: 1, Start: start, Duration: 2 * time.Second},
			contract.WaitRecord{Stage: contract.WaitRPM, Account: "a1", Seq: 1, Start: start.Add(2 * time.Second), Duration: 59 * time.Second})
		for range 67 {
			start := time.Now()
			time.Sleep(time.Millisecond)
			c.recordWait(contract.WaitRound, "", 0, start)
			expected = append(expected, contract.WaitRecord{Stage: contract.WaitRound, Start: start, Duration: time.Millisecond})
		}
		want := append(append([]contract.WaitRecord(nil), expected[:32]...), expected[68:]...)
		if !reflect.DeepEqual(c.trace.record.Waits, want) || c.trace.record.OmittedWaits != 36 || attempt.admission != contract.AdmissionQueued {
			t.Fatalf("retained waits %+v, omitted %d", c.trace.record.Waits, c.trace.record.OmittedWaits)
		}
	})
}

func TestNoObserverDoesNotAssembleStateChanges(t *testing.T) {
	t.Run("cooldowns reload restore and clear", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, noRetries, sendErr(&contract.Failure{Category: contract.SourceDead}), func(f *fx) { f.noObserver = true })
			f.serve(false)
			if f.acct.Unusable("a1", 1, "m", time.Now()) != "cooling" {
				t.Fatal("cooldown behavior changed")
			}
			f.eng.RestoredRecords()
			if _, _, err := f.eng.ClearCooldown("a1"); err != nil {
				t.Fatal(err)
			}
			if err := f.acct.Fail("a1", 1, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: time.Now().Add(time.Hour), Reason: "model_unserved"}}, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.eng.ClearCooldown("a1"); err != nil {
				t.Fatal(err)
			}
			a := f.acct.Accounts()[0]
			a.Settings = []byte(`{"revision":2}`)
			if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
				t.Fatal(err)
			}
			if err := f.eng.Reload(t.Context(), PutAccount(account.Account{ID: "a2", Adapter: "up", Models: []string{"m"}})); err != nil {
				t.Fatal(err)
			}
			if err := f.eng.Reload(t.Context(), RemoveAccount("a2")); err != nil {
				t.Fatal(err)
			}
			if f.eng.recordOrder.Load() != 0 {
				t.Fatalf("assembled %d changes without observers", f.eng.recordOrder.Load())
			}
		})
	})
	t.Run("breaker changes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, noRetries, sendErr(fail()), func(f *fx) { f.noObserver = true })
			for range breaker.DefaultThreshold {
				f.serve(false)
			}
			if states := f.eng.breakers.Snapshot(time.Now()); len(states) != 1 || states[0].State != breaker.Open {
				t.Fatalf("breaker behavior %+v", states)
			}
			time.Sleep(time.Minute)
			f.serve(false)
			if f.eng.recordOrder.Load() != 0 {
				t.Fatalf("assembled %d breaker changes", f.eng.recordOrder.Load())
			}
		})
	})
}

func TestCallChangeTargetUsesPinnedSetAfterReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, observed := range []bool{false, true} {
			f := newFx(t)
			if !observed {
				f.dropPlugin("obs")
			}
			set, release := f.rt.Acquire()
			target := f.eng.changeTarget(set, contract.CauseAttempt, "pinned-call", 1)
			if (target.Receive != nil) != observed {
				t.Fatal("target did not use call snapshot")
			}
			if observed {
				f.dropPlugin("obs")
			} else if err := f.rt.Reconcile(f.entries); err != nil {
				t.Fatal(err)
			}
			if _, err := f.acct.FailChanges("a1", 1, "m", &contract.Failure{Category: contract.SourceDead}, false, time.Now(), &target); err != nil {
				t.Fatal(err)
			}
			release()
			f.stop()
			if got := len(recordsOf(f.obs.records(), contract.RecordAccountChange)); (got == 1) != observed {
				t.Fatalf("pinned records %d observed %v", got, observed)
			}
		}
	})
}

func BenchmarkFailureWithoutObserver(b *testing.B) {
	table, err := account.New([]account.Account{{ID: "a", Adapter: "adapter", Models: []string{"m"}}})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	failure := &contract.Failure{Category: contract.SourceDead}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := table.Fail("a", 1, "m", failure, false, now); err != nil {
			b.Fatal(err)
		}
		if err := table.ClearAccountCooldown("a", 1); err != nil {
			b.Fatal(err)
		}
	}
}
