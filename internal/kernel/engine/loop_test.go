package engine

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type attemptLog struct {
	mu    sync.Mutex
	accts []string
	times []time.Time
}

func (l *attemptLog) add(acct string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.accts = append(l.accts, acct)
	l.times = append(l.times, time.Now())
	return len(l.accts)
}

func (l *attemptLog) sent() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.accts)
}

func (l *attemptLog) gaps() []time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []time.Duration
	for i := 1; i < len(l.times); i++ {
		out = append(out, l.times[i].Sub(l.times[i-1]))
	}
	return out
}

func (l *attemptLog) want(t *testing.T, accts ...string) {
	t.Helper()
	if got := l.sent(); !slices.Equal(got, accts) {
		t.Fatalf("the upstream was asked with the accounts %v, want %v", got, accts)
	}
}

func scripted(l *attemptLog, script func(n int, acct string) error) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if err := script(l.add(try.Target.AccountID), try.Target.AccountID); err != nil {
				return contract.Reply{}, err
			}
			if call.Stream {
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
	}
}

func accountsFor(ids ...string) func(*fx) {
	return func(f *fx) {
		f.accounts = nil
		for _, id := range ids {
			f.accounts = append(f.accounts, account.Account{ID: id, Adapter: "up", Models: []string{"m"}})
		}
	}
}

func fail() error {
	return &contract.Failure{Category: contract.Transient, Status: http.StatusServiceUnavailable}
}

func (f *fx) outcomeWritten() contract.Outcome {
	f.t.Helper()
	outcomes, _, _, _, _ := f.in.written()
	if len(outcomes) != 1 {
		f.t.Fatalf("%d outcomes written: %+v", len(outcomes), outcomes)
	}
	return outcomes[0]
}

func (f *fx) brk(id string) (breaker.Status, bool) {
	for _, st := range f.eng.breakers.Snapshot(time.Now()) {
		if st.ID == id {
			return st, true
		}
	}
	return breaker.Status{}, false
}

func TestRoundEndedBySkipAdapter(t *testing.T) {
	skip := &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: 7 * time.Second}

	t.Run("ends with the failure's Retry-After", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, twoAccounts, sendErr(skip))
			defer f.stop()
			start := time.Now()
			rec := f.serve(false)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "7" {
				t.Fatalf("status %d, Retry-After %q; want 503, 7", rec.Code, rec.Header().Get("Retry-After"))
			}
			outcomes, _, _, _, _ := f.in.written()
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 7 * time.Second}
			if len(outcomes) != 1 || !reflect.DeepEqual(outcomes[0], want) {
				t.Fatalf("outcome %+v, want %+v", outcomes, want)
			}

			if n := f.j.count("up.Send"); n != 1 {
				t.Fatalf("%d sends, want 1: %v", n, f.j.all())
			}
			if d := time.Since(start); d != 0 {
				t.Fatalf("the call waited %v", d)
			}
		})
	})

	for _, tc := range []struct {
		name  string
		other time.Duration
		want  time.Duration
	}{
		{"a wait that would be too long comes before the failure's own", 40 * time.Second, 40 * time.Second},
		{"a wait that is not too long does not", 10 * time.Second, 7 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) {
					f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
					f.accounts = []account.Account{
						{ID: "a1", Adapter: "up2", Models: []string{"m"}},
						{ID: "a2", Adapter: "up", Models: []string{"m"}},
					}
				}, sendErr(skip))
				defer f.stop()
				f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					return contract.Reply{}, &contract.Failure{Category: contract.Transient, RetryAfter: tc.other}
				}
				f.serve(false)
				if f.j.count("up2.Send") != 1 || f.j.count("up.Send") != 1 {
					t.Fatalf("sends: %v", f.j.all())
				}
				want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: tc.want}
				if o := f.outcomeWritten(); !reflect.DeepEqual(o, want) {
					t.Fatalf("outcome %+v, want %+v", o, want)
				}
			})
		})
	}

	t.Run("another adapter's account is tried in the same round", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
				f.accounts = []account.Account{
					{ID: "a1", Adapter: "up", Models: []string{"m"}},
					{ID: "a2", Adapter: "up", Models: []string{"m"}},
					{ID: "a3", Adapter: "up2", Models: []string{"m"}},
				}
			}, sendErr(skip))
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if f.j.count("up.Send") != 1 || f.j.count("up2.Send") != 1 {
				t.Fatalf("sends: %v", f.j.all())
			}
			if _, snaps, _ := f.ups[1].sent(); len(snaps) != 1 || snaps[0].Target.AccountID != "a3" {
				t.Fatalf("up2 was sent with %+v", snaps)
			}
		})
	})
}

func TestProtocolPanicSkipsTheCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}},
				{ID: "a2", Adapter: "up2", Models: []string{"m"}},
			}
		})
		defer f.stop()
		f.panicAt("up.Protocol")
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if f.j.count("up.Send") != 0 || f.j.count("up2.Send") != 1 {
			t.Fatalf("sends: %v", f.j.all())
		}
		if p, i := f.count(hook.SlotUpstream, "up-up", hook.EventPanic), f.count(hook.SlotUpstream, "up-up", hook.EventInternal); p != 1 || i != 1 {
			t.Fatalf("the panic was counted %d times and the internal error %d times, want 1 and 1: %v", p, i, f.g.Counts())
		}
		if n := f.count(SlotEngine, "", EventAdapterProtocolFailed); n != 1 {
			t.Fatalf("the skip was counted %d times, want 1: %v", n, f.g.Counts())
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

func TestQuotaSignalOfAFailureSurvivesAKernelStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		q := &contract.QuotaSignal{ObservedAt: start, Windows: []contract.QuotaWindow{{Name: "5h", Used: 100}}}
		f := newFx(t)
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			<-ctx.Done()
			return contract.Reply{}, &contract.Failure{Category: contract.Transient, Quota: q}
		}
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "1")
		if rec := f.serveReq(r); rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status %d, want 504", rec.Code)
		}
		cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		if len(cands) != 1 || !reflect.DeepEqual(cands[0].Info.Quota, q.Windows) {
			t.Fatalf("%d candidates, the first with the quota %+v, want one with %+v", len(cands), cands, q.Windows)
		}
	})
}

func TestFailoverWithinARoundWaitsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2", "a3"), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		start := time.Now()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2")
		if d := time.Since(start); d != 0 {
			t.Fatalf("the call waited %v between two accounts of one round", d)
		}
		if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 3 {
			t.Fatalf("%d candidates, want all three: a failure that is nobody's pushback cools no account", len(cands))
		}
		if st, ok := f.brk("a1"); !ok || st.Consecutive != 1 || st.State != breaker.Closed {
			t.Fatalf("breaker of a1: %+v", st)
		}
		if n := f.count(SlotEngine, "", EventRetry); n != 1 {
			t.Fatalf("%s counted %d times, want 1", EventRetry, n)
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

func TestRetryBudget(t *testing.T) {
	t.Run("three accounts in one round", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, accountsFor("a1", "a2", "a3"), scripted(&l, func(int, string) error { return fail() }))
			defer f.stop()
			start := time.Now()
			rec := f.serve(false)
			l.want(t, "a1", "a2", "a3")

			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
				t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
			}
			if d := time.Since(start); d != 0 {
				t.Fatalf("the call waited %v", d)
			}
		})
	})

	t.Run("one account, a wait between rounds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, scripted(&l, func(int, string) error { return fail() }))
			defer f.stop()
			rec := f.serve(false)
			l.want(t, "a1", "a1", "a1")
			gaps := l.gaps()
			if len(gaps) != 2 || gaps[0] < 1600*time.Millisecond || gaps[0] > 2400*time.Millisecond ||
				gaps[1] < 3200*time.Millisecond || gaps[1] > 4800*time.Millisecond {
				t.Fatalf("the waits were %v, want 1.6 to 2.4 seconds and then 3.2 to 4.8", gaps)
			}
			if n := f.count(SlotEngine, "", EventRoundWait); n != 2 {
				t.Fatalf("%s counted %d times, want 2", EventRoundWait, n)
			}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Reason != contract.ReasonRetryExhausted {
				t.Fatalf("status %d, outcome %+v", rec.Code, o)
			}
		})
	})

	t.Run("no retries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return fail() }),
				func(f *fx) { f.kind.retries = 0 })
			defer f.stop()
			f.serve(false)
			l.want(t, "a1")
			if o := f.outcomeWritten(); o.Reason != contract.ReasonRetryExhausted {
				t.Fatalf("outcome %+v", o)
			}
		})
	})
}

func TestPushbackSpendsNoBudget(t *testing.T) {
	push := func() error { return &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429} }
	t.Run("the next account answers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(_ int, acct string) error {
				if acct == "a1" {
					return push()
				}
				return nil
			}), func(f *fx) { f.kind.retries = 0 })
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			l.want(t, "a1", "a2")
			if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 || cands[0].Account.ID != "a2" {
				t.Fatalf("candidates %+v, want a2 alone: a1 is cooled", cands)
			}
		})
	})
	t.Run("every account pushes back", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return push() }),
				func(f *fx) { f.kind.retries = 0 })
			defer f.stop()
			start := time.Now()
			rec := f.serve(false)
			l.want(t, "a1", "a2")
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: time.Minute}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) || rec.Header().Get("Retry-After") != "60" {
				t.Fatalf("status %d, Retry-After %q, outcome %+v, want 503, 60, %+v", rec.Code, rec.Header().Get("Retry-After"), o, want)
			}
			if d := time.Since(start); d != 0 {
				t.Fatalf("the call waited %v", d)
			}
		})
	})
}

func TestRoundWait(t *testing.T) {
	secondOK := func(l *attemptLog, first error) func(*fx) {
		return scripted(l, func(n int, _ string) error {
			if n == 1 {
				return first
			}
			return nil
		})
	}
	t.Run("the upstream's Retry-After is longer than the backoff", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, secondOK(&l, &contract.Failure{Category: contract.Transient, RetryAfter: 10 * time.Second}))
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if gaps := l.gaps(); len(gaps) != 1 || gaps[0] != 10*time.Second {
				t.Fatalf("the wait was %v, want 10 seconds, not the backoff's 2", gaps)
			}
		})
	})
	t.Run("the cooldown of the only account is longer than the backoff", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog

			f := newFx(t, func(f *fx) {
				secondOK(&l, &contract.Failure{
					Category: contract.Transient, Pushback: true,
					Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(5 * time.Second)},
				})(f)
			})
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}

			if gaps := l.gaps(); len(gaps) != 1 || gaps[0] < 5*time.Second || gaps[0] >= 6250*time.Millisecond {
				t.Fatalf("the wait was %v, want 5 to under 6.25 seconds: the cooldown and its jitter", gaps)
			}
		})
	})
	t.Run("a wait longer than the limit is not made", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, secondOK(&l, &contract.Failure{Category: contract.Transient, RetryAfter: 40 * time.Second}))
			defer f.stop()
			start := time.Now()
			rec := f.serve(false)
			l.want(t, "a1")
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 40 * time.Second}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "40" || !reflect.DeepEqual(o, want) {
				t.Fatalf("status %d, Retry-After %q, outcome %+v, want 503, 40, %+v", rec.Code, rec.Header().Get("Retry-After"), o, want)
			}
			if d := time.Since(start); d != 0 {
				t.Fatalf("the call waited %v", d)
			}
			if n := f.count(SlotEngine, "", EventRoundWaitTooLong); n != 1 {
				t.Fatalf("%s counted %d times, want 1", EventRoundWaitTooLong, n)
			}
		})
	})
	t.Run("a limit of zero is never to wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, secondOK(&l, fail()), func(f *fx) { f.kind.roundWaitMax = 0 })
			defer f.stop()
			rec := f.serve(false)
			l.want(t, "a1")

			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Reason != contract.ReasonNoSources ||
				o.RetryAfter < 1600*time.Millisecond || o.RetryAfter > 2400*time.Millisecond {
				t.Fatalf("status %d, outcome %+v, want no_sources and a Retry-After of 1.6 to 2.4 seconds", rec.Code, o)
			}
		})
	})
}

func TestSourceDeadAndUnreachedSpendBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		cool bool
	}{
		{"source dead", &contract.Failure{Category: contract.SourceDead, Status: 401}, true},
		{"unreached", &contract.Failure{Category: contract.Transient, Unreached: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, accountsFor("a1", "a2", "a3"), scripted(&l, func(int, string) error { return tc.err }),
					func(f *fx) { f.kind.retries = 1 })
				defer f.stop()
				f.serve(false)

				l.want(t, "a1", "a2")
				if o := f.outcomeWritten(); o.Reason != contract.ReasonRetryExhausted {
					t.Fatalf("outcome %+v", o)
				}
				if cooled := len(f.eng.AccountState(time.Now()).Cooldowns) > 0; cooled != tc.cool {
					t.Fatalf("cooldowns %+v, want some: %t", f.eng.AccountState(time.Now()).Cooldowns, tc.cool)
				}
				for _, id := range []string{"a1", "a2"} {
					st, ok := f.brk(id)
					if !ok || st.Consecutive != 0 || st.Samples != 0 || st.State != breaker.Closed {
						t.Fatalf("breaker of %s: %+v: it records no failure", id, st)
					}
				}

				wantHealth := 1.0
				if tc.cool {
					wantHealth = 0.8
				}
				if st, _ := f.brk("a1"); st.Health != wantHealth {
					t.Fatalf("health of a1 is %v, want %v", st.Health, wantHealth)
				}
			})
		})
	}
}

func TestBreakerOpensAndRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		healthy := false
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" && !healthy {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		start := time.Now()
		for range 5 {
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
		}
		l.want(t, "a1", "a2", "a1", "a2", "a1", "a2", "a1", "a2", "a1", "a2")
		st, _ := f.brk("a1")
		if st.State != breaker.Open || st.Consecutive != 5 || !st.Until.Equal(start.Add(time.Minute)) {
			t.Fatalf("breaker of a1 after five failures: %+v, want open until a minute from the start", st)
		}
		if n := f.count(SlotEngine, "", breaker.EventOpened); n != 1 {
			t.Fatalf("%s counted %d times, want 1", breaker.EventOpened, n)
		}

		f.serve(false)
		l.want(t, "a1", "a2", "a1", "a2", "a1", "a2", "a1", "a2", "a1", "a2", "a2")

		healthy = true
		time.Sleep(time.Minute)
		f.serve(false)
		got := l.sent()
		if got[len(got)-1] != "a1" {
			t.Fatalf("the call after the cooldown went to %v, want a1 with the probe", got[len(got)-1])
		}
		if st, _ := f.brk("a1"); st.State != breaker.Closed || st.Consecutive != 0 || st.ReopenStreak != 0 {
			t.Fatalf("breaker of a1 after its probe: %+v, want closed", st)
		}
		if n := f.count(SlotEngine, "", breaker.EventHalfOpen); n != 1 {
			t.Fatalf("%s counted %d times, want 1", breaker.EventHalfOpen, n)
		}
		f.serve(false)
		if got := l.sent(); got[len(got)-1] != "a1" {
			t.Fatalf("a1 is not first again: %v", got)
		}
	})
}

func (f *fx) openBreaker(id string) {
	f.t.Helper()
	for i := range breaker.DefaultThreshold {
		tk, _ := f.eng.breakers.Enter(id, 1, time.Now(), "t/"+id+"/"+string(rune('a'+i)))
		if tk == nil {
			f.t.Fatalf("the gate of %s turned away attempt %d", id, i)
		}
		f.eng.breakers.Write(tk, time.Now(), breaker.Failure, breaker.DefaultThreshold)
	}
}

func TestBreakerStartOfRoundTakesNoProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		f.openBreaker("a2")
		time.Sleep(time.Minute)
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1")
		if st, _ := f.brk("a2"); st.State != breaker.Open {
			t.Fatalf("breaker of a2: %+v, want it still open: the round took no probe for it", st)
		}
		if n := f.count(SlotEngine, "", breaker.EventHalfOpen); n != 0 {
			t.Fatalf("%s counted %d times, want none", breaker.EventHalfOpen, n)
		}
	})
}

func TestBreakerEveryAccountShut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		f.openBreaker("a1")
		time.Sleep(10 * time.Second)
		f.openBreaker("a2")
		time.Sleep(10 * time.Second)
		start := time.Now()
		rec := f.serve(false)
		l.want(t, "a1")
		if took := time.Since(start); rec.Code != http.StatusOK || took != 0 {
			t.Fatalf("status %d after %v, want 200 at once: a1 opened 20 seconds ago and its probe is due", rec.Code, took)
		}
		first, _ := f.brk("a1")
		second, _ := f.brk("a2")
		if first.State != breaker.Closed || second.State != breaker.Open || second.Until.Sub(start) != 5*time.Second {
			t.Fatalf("a1 %+v, a2 %+v; want a1 closed by its probe and a2 open for 5 more seconds", first, second)
		}
	})
}

func TestBreakerProbeGivenBackWhenTheCallIsStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		f.openBreaker("a1")
		time.Sleep(time.Minute)
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			<-ctx.Done()
			return contract.Reply{}, fmt.Errorf("fake upstream: %w", ctx.Err())
		}
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "1")
		if rec := f.serveReq(r); rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status %d, want 504", rec.Code)
		}
		st, _ := f.brk("a1")
		if st.State != breaker.Open || st.Until.After(time.Now()) {
			t.Fatalf("breaker of a1: %+v, want open with the next gate free to take the probe", st)
		}
	})
}

func TestDemotionWithinACall(t *testing.T) {
	for _, tc := range []struct {
		name string

		before int
		want   []string
	}{
		{"an account as healthy goes first", 0, []string{"a1", "a2", "a1", "a2"}},
		{"an account that is not keeps the order", 6, []string{"a1", "a2", "a1", "a1", "a2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				pushed := false
				f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(_ int, acct string) error {
					switch {
					case acct == "a1":
						return fail()
					case !pushed:
						pushed = true
						return &contract.Failure{
							Category: contract.Transient, Pushback: true,
							Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(3 * time.Second)},
						}
					}
					return nil
				}), func(f *fx) {
					f.kind.retries, f.kind.backoffBase, f.kind.backoffMax = 5, 2*time.Second, 2*time.Second
				})
				defer f.stop()
				for i := range tc.before {
					tk, _ := f.eng.breakers.Enter("a2", 1, time.Now(), "pre/"+string(rune('a'+i)))
					f.eng.breakers.Write(tk, time.Now(), breaker.Pushback, breaker.DefaultThreshold)
				}
				if rec := f.serve(false); rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				l.want(t, tc.want...)
			})
		})
	}
}

func TestStopDuringRoundWait(t *testing.T) {
	t.Run("the deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, scripted(&l, func(int, string) error { return fail() }))
			defer f.stop()
			start := time.Now()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "3")
			rec := f.serveReq(r)

			l.want(t, "a1", "a1")
			elapsed := time.Since(start)
			if elapsed < 1600*time.Millisecond || elapsed > 2400*time.Millisecond {
				t.Fatalf("the call ended after %v, want at once after the first wait of 1.6 to 2.4 seconds", elapsed)
			}
			f.wantOutcome(contract.OutcomeExhausted, http.StatusServiceUnavailable)
			wantDeadlineWait(t, f, rec, 3200*time.Millisecond, 4800*time.Millisecond, 3*time.Second-elapsed, "standard")
		})
	})
	t.Run("the caller goes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, scripted(&l, func(int, string) error { return fail() }))
			defer f.stop()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			time.AfterFunc(time.Second, cancel)
			start := time.Now()
			f.serveReq(f.req(body("m", false)).WithContext(ctx))
			l.want(t, "a1")
			if d := time.Since(start); d != time.Second {
				t.Fatalf("the call ended after %v, want when the caller left, 1 second", d)
			}
			f.wantOutcome(contract.OutcomeCanceled, 499)
		})
	})
}

func TestReloadAndTheBreakers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"))
		defer f.stop()
		ctx := context.Background()
		f.openBreaker("a1")
		f.openBreaker("a2")
		if err := f.eng.Reload(ctx, RemoveAccount("a1")); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.brk("a1"); ok {
			t.Fatal("the breaker of a removed account is still there")
		}
		if st, ok := f.brk("a2"); !ok || st.State != breaker.Open {
			t.Fatalf("breaker of a2: %+v, want it kept, open", st)
		}

		changed := account.Account{ID: "a2", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte("ck-new"))}
		if err := f.eng.Reload(ctx, PutAccount(changed)); err != nil {
			t.Fatal(err)
		}
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d: the account with its new key was not tried", rec.Code)
		}
		if st, _ := f.brk("a2"); st.State != breaker.Closed || st.Generation != 2 || st.Consecutive != 0 {
			t.Fatalf("breaker of a2 with its new key: %+v, want closed, generation 2", st)
		}
	})
}

func TestRetryBillsEachAttemptOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withMeter("m1"), accountsFor("a1", "a2"))
		f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			if try.Target.AccountID == "a1" {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Usage: use(7, 0)}
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		m := f.meters[0]
		m.mu.Lock()
		defer m.mu.Unlock()
		if len(m.reserved) != 1 || len(m.settled) != 1 {
			t.Fatalf("%d reservations and %d settlements, want 1 and 1", len(m.reserved), len(m.settled))
		}
		if len(m.recorded) != 2 || m.recorded[0]["in"].Value != 7 || m.recorded[1]["in"].Value != 3 {
			t.Fatalf("usage recorded %+v, want the failed attempt's 7 and the answer's 3", m.recorded)
		}
		if m.tries[0].Seq != 1 || m.tries[1].Seq != 2 {
			t.Fatalf("attempt numbers %d and %d, want 1 and 2", m.tries[0].Seq, m.tries[1].Seq)
		}
		if f.j.count("m1.Refund") != 0 {
			t.Fatal("the reservation was given back as well as settled")
		}
	})
}

func TestNoNewAccountOnceBytesWentOut(t *testing.T) {
	t.Run("before the first event", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, accountsFor("a1", "a2"))
			f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
				if try.Target.AccountID == "a1" {
					return contract.Reply{Stream: f.stream(errEv(&contract.Failure{Category: contract.Transient}))}, nil
				}
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
			defer f.stop()
			rec := f.serve(true)
			if rec.Code != http.StatusOK || f.j.count("up.Send") != 2 {
				t.Fatalf("status %d, %d sends, want 200 and 2", rec.Code, f.j.count("up.Send"))
			}
			_, streamErrs, events, _, started := f.in.written()
			if len(streamErrs) != 0 || started != 1 || len(events) != 5 {
				t.Fatalf("stream errors %v, %d streams, %d events written, want none, 1 and all 5 of the answer's", streamErrs, started, len(events))
			}
		})
	})
	t.Run("after it", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, accountsFor("a1", "a2"), sendStream(nil, content("a"), errEv(&contract.Failure{Category: contract.Transient})))
			defer f.stop()
			f.serve(true)
			if n := f.j.count("up.Send"); n != 1 {
				t.Fatalf("%d sends, want 1: the caller had its first event", n)
			}
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
			if _, streamErrs, _, _, _ := f.in.written(); len(streamErrs) != 1 || !reflect.DeepEqual(streamErrs[0], want) {
				t.Fatalf("stream errors %+v, want %+v", streamErrs, want)
			}
		})
	})
}

func TestDirectKeyRetriesOnlyOnItsFirstTemplateAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"a failure", fail()},
		{"a pushback", &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withDirect, func(f *fx) {
					f.accounts = append(f.accounts, account.Account{ID: "t2", Adapter: "up", Models: []string{"m"}, Template: true})
				}, scripted(&l, func(int, string) error { return tc.err }))
				defer f.stop()
				rec := f.serveReq(f.directReq("m", false))

				l.want(t, "t1", "t1", "t1")
				if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Reason != contract.ReasonRetryExhausted {
					t.Fatalf("status %d, outcome %+v, want 503, retry_exhausted", rec.Code, o)
				}
				if len(f.eng.breakers.Snapshot(time.Now())) != 0 {
					t.Fatalf("the breaker table has %+v: a template account is not in it", f.eng.breakers.Snapshot(time.Now()))
				}
			})
		})
	}
}

func TestCallWaitsWhileAnotherHoldsTheProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		release := make(chan struct{})
		f := newFx(t)
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			if l.add("a1") == 1 {
				<-release
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		defer f.stop()
		f.openBreaker("a1")
		time.Sleep(time.Minute)

		var wg sync.WaitGroup
		var first, second int
		wg.Go(func() { first = f.serve(false).Code })
		synctest.Wait()
		wg.Go(func() { second = f.serve(false).Code })
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if got := len(l.sent()); got != 1 {
			t.Fatalf("%d sends while the probe is out, want only the probe's", got)
		}
		if st, _ := f.brk("a1"); st.State != breaker.HalfOpen {
			t.Fatalf("breaker of a1: %+v, want half open", st)
		}
		if n := f.count(SlotEngine, "", EventRoundWait); n < 3 || n > 4 {
			t.Fatalf("%s counted %d times in 5 seconds, want 3 or 4", EventRoundWait, n)
		}

		close(release)
		wg.Wait()
		if first != http.StatusOK || second != http.StatusOK || len(l.sent()) != 2 {
			t.Fatalf("statuses %d and %d with %d sends, want 200, 200 and 2", first, second, len(l.sent()))
		}
		if st, _ := f.brk("a1"); st.State != breaker.Closed {
			t.Fatalf("breaker of a1: %+v, want closed after the probe", st)
		}
	})
}
