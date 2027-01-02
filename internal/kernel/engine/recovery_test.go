package engine

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func answered(l *attemptLog) func(*fx) {
	return scripted(l, func(int, string) error { return nil })
}

func (f *fx) openEnds(since time.Time) map[string]time.Duration {
	ends := map[string]time.Duration{}
	for _, st := range f.eng.breakers.Snapshot(time.Now()) {
		if st.State == breaker.Open {
			ends[st.ID] = st.Until.Sub(since)
		}
	}
	return ends
}

func TestProbesAdvanceOnlyWhenTheViewHoldsNoCandidate(t *testing.T) {
	type ends = map[string]time.Duration
	open := func(ids ...string) func(*testing.T, *fx) {
		return func(_ *testing.T, f *fx) {
			for _, id := range ids {
				f.openBreaker(id)
			}
		}
	}
	for _, tc := range []struct {
		name     string
		policy   string
		project  []string
		prepare  func(*testing.T, *fx)
		sent     string
		retry    time.Duration
		ends     ends
		advances uint64
	}{
		{"a sibling is free", "standard", nil, open("a1"), "a2", 0, ends{"a1": time.Minute}, 0},
		{"the fallback is free and allowed", "online", nil, open("a1", "a2"), "b1", 0, ends{"a1": time.Minute, "a2": time.Minute}, 0},
		{"the fallback is free and not allowed", "standard", nil, open("a1", "a2"), "a1", 0, ends{"a2": quickProbe}, 2},
		{"the fallback is open too", "online", nil, open("a1", "a2", "b1"), "", quickProbe, ends{"a1": quickProbe, "a2": quickProbe, "b1": quickProbe}, 3},
		{"the free sibling is outside the project", "standard", []string{"a1"}, open("a1"), "a1", 0, ends{}, 1},
		{"the sibling cools down", "standard", nil, func(t *testing.T, f *fx) {
			coolFor(t, f, "a2", time.Hour)
			f.openBreaker("a1")
		}, "a1", 0, ends{}, 1},
		{"every account cools down", "standard", nil, func(t *testing.T, f *fx) {
			coolFor(t, f, "a1", time.Hour)
			coolFor(t, f, "a2", time.Hour)
		}, "", time.Hour, ends{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("online", fallbackOnline()), withProject("team", nil), answered(&l), func(f *fx) {
					f.accounts = append(serving("m", "a1", "a2"), serving("b", "b1")...)
					f.opts.Models = map[string]ModelPolicy{"m": {Fallback: []string{"b"}}}
					f.opts.Projects = map[string]Project{"team": {Accounts: tc.project}}
				})
				defer f.stop()
				start := time.Now()
				tc.prepare(t, f)
				cooling, _ := f.eng.AdminAccount("a2", start)
				r := f.req(body("m", false))
				if tc.policy != "standard" {
					r.Header.Set(contract.HeaderPolicy, tc.policy)
				}
				rec := f.serveReq(r)
				took, got := time.Since(start), f.openEnds(start)
				if tc.sent == "" {
					l.want(t)
					if took != 0 || rec.Code != http.StatusServiceUnavailable || f.outcomeWritten().RetryAfter != tc.retry {
						t.Fatalf("status %d after %v, %+v; want an immediate 503 with Retry-After %v", rec.Code, took, f.outcomeWritten(), tc.retry)
					}
				} else {
					l.want(t, tc.sent)
					if waits := tc.advances > 0; rec.Code != http.StatusOK || waits != (took >= quickProbe) || took > quickProbe+cooldownJitterCap {
						t.Fatalf("status %d after %v, want 200, after the wait for the probe: %t", rec.Code, took, waits)
					}
				}
				if n := f.count(SlotEngine, "", breaker.EventProbeAdvanced); n != tc.advances || !maps.Equal(got, tc.ends) {
					t.Fatalf("%d advances and the openings end at %v; want %d and %v", n, got, tc.advances, tc.ends)
				}
				if after, _ := f.eng.AdminAccount("a2", start); !after.CooldownUntil.Equal(cooling.CooldownUntil) {
					t.Fatalf("the cooldown of a2 moved from %v to %v", cooling.CooldownUntil, after.CooldownUntil)
				}
			})
		})
	}
}

func TestOnlyACallAdvancesAProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), answered(&l))
		defer f.stop()
		start := time.Now()
		f.openBreaker("a1")
		f.openBreaker("a2")
		for range 20 {
			f.eng.AdminAccounts(time.Now())
			if _, err := f.eng.AdminAccount("a1", time.Now()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute)
		}
		l.want(t)
		if ends := f.openEnds(start); !maps.Equal(ends, map[string]time.Duration{"a1": time.Minute, "a2": time.Minute}) {
			t.Fatalf("without a call the openings end at %v, want a minute each", ends)
		}
	})
}

func TestAHungProbeHoldsNobodyElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var mu sync.Mutex
		probes := map[string][]time.Duration{}
		start := time.Now()
		f := newFx(t, withPolicy("online", executionOnline()), accountsFor("a1", "a2"), scripted(&l, func(_ int, id string) error {
			mu.Lock()
			probes[id] = append(probes[id], time.Since(start))
			mu.Unlock()
			if id == "a1" {
				time.Sleep(10 * time.Minute)
			}
			return fail()
		}))
		defer f.stop()
		f.openBreaker("a1")
		f.openBreaker("a2")
		var wg sync.WaitGroup
		for range 130 {
			for range 3 {
				wg.Go(func() { f.serveReq(f.policyReq("online")) })
			}
			time.Sleep(2 * time.Second)
		}
		wg.Wait()
		hung := probes["a1"]
		for i, at := range hung {
			if due := quickProbe + time.Duration(i)*4*time.Minute; at < due || at > due+2*time.Second {
				t.Fatalf("the hung account was asked at %v, want once at 15 s and once at the end of each lease of 4 minutes", hung)
			}
		}
		during := slices.DeleteFunc(slices.Clone(probes["a2"]), func(at time.Duration) bool { return at > 4*time.Minute })
		if len(during) < 12 || len(during) > 16 {
			t.Fatalf("%d probes of the sibling in 4 minutes, want one every 15 to 20 seconds: %v", len(during), during)
		}
		var reasons []string
		for _, r := range recordsOf(f.records(), contract.RecordAccountChange) {
			if r.AccountID == "a1" && r.AccountChange.Transition == contract.TransitionBreakerHalfOpen {
				reasons = append(reasons, r.AccountChange.Reason)
			}
		}
		if len(hung) < 2 || len(reasons) != len(hung) || reasons[0] != "pool_exhausted" || reasons[1] != "probe_lease_expired" {
			t.Fatalf("the probes of the hung account at %v were granted for %v", hung, reasons)
		}
	})
}

func TestResetBreakerLetsTheNextCallProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		release := make(chan struct{})
		f := newFx(t, scripted(&l, holding(map[int]chan struct{}{1: release})))
		defer f.stop()
		reset := func(want bool, state breaker.State) {
			t.Helper()
			did, current, err := f.eng.ResetBreaker("a1")
			listed := f.eng.AdminAccounts(time.Now())[0].Breaker
			if err != nil || did != want || current == nil || *current != *listed || current.State != state {
				t.Fatalf("reset %t %+v %v; want %t, state %v and the listed %+v", did, current, err, want, state, listed)
			}
		}
		if did, current, err := f.eng.ResetBreaker("a1"); did || current != nil || err != nil {
			t.Fatalf("an account nobody called: %t %+v %v", did, current, err)
		}
		f.openBreaker("a1")
		start := time.Now()
		var waiting, probing sync.WaitGroup
		f.callFor(&waiting, "m")
		time.Sleep(2 * time.Second)
		reset(true, breaker.Open)
		synctest.Wait()
		l.want(t)
		f.callFor(&probing, "m")
		synctest.Wait()
		l.want(t, "a1")
		reset(false, breaker.HalfOpen)
		close(release)
		probing.Wait()
		if took := time.Since(start); took != 2*time.Second {
			t.Fatalf("the call after the reset ended at %v, want at once", took)
		}
		reset(false, breaker.Closed)
		waiting.Wait()
		if took := time.Since(start); took < quickProbe || took > quickProbe+cooldownJitterCap {
			t.Fatalf("the call that was waiting ended at %v, want the wait it had begun", took)
		}
		l.want(t, "a1", "a1")
		if n := f.count(SlotEngine, "", breaker.EventManuallyReset); n != 1 {
			t.Fatalf("%d resets counted, want 1", n)
		}
	})
}

func TestResetBreakerRefusalsAndReloads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.accounts = append(f.accounts, account.Account{ID: "tpl", Adapter: "up", Models: []string{"m"}, Template: true})
		})
		defer f.stop()
		for id, want := range map[string]error{"gone": account.ErrUnknownAccount, "tpl": account.ErrTemplateAccount} {
			if did, current, err := f.eng.ResetBreaker(id); did || current != nil || !errors.Is(err, want) {
				t.Fatalf("%s: %t %+v %v, want %v", id, did, current, err, want)
			}
		}
		f.openBreaker("a1")
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				for n := range 50 {
					if _, _, err := f.eng.ResetBreaker("a1"); err != nil {
						t.Error(err)
					}
					if i == 0 && n%10 == 0 {
						next := serving("m", "a1")[0]
						next.Settings = []byte{'0' + byte(n/10)}
						if err := f.eng.Reload(t.Context(), PutAccount(next)); err != nil {
							t.Error(err)
						}
					}
					f.serve(false)
				}
			})
		}
		wg.Wait()
		if did, current, err := f.eng.ResetBreaker("a1"); did || err != nil || current != nil && current.State != breaker.Closed {
			t.Fatalf("after the reloads: %t %+v %v, want a closed breaker", did, current, err)
		}
	})
}
