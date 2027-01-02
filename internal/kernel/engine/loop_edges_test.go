package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestHalfOpenAccountIsNotWaitedForAtItsCoolingNeighbour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		release := make(chan struct{})
		var once sync.Once
		letGo := func() { once.Do(func() { close(release) }) }
		f := newFx(t, accountsFor("a1", "a2"))
		f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if l.add(try.Target.AccountID) == 1 {
				<-release
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		defer f.stop()
		defer letGo()
		f.openBreaker("a1")
		time.Sleep(time.Minute)

		var wg sync.WaitGroup
		wg.Go(func() { f.serve(false) })
		synctest.Wait()
		if got := l.sent(); len(got) != 1 || got[0] != "a1" {
			t.Fatalf("X sent %v, want a1 alone, holding the probe", got)
		}

		f.coolUntil("a2", time.Minute)
		done := make(chan *httptest.ResponseRecorder, 1)
		wg.Go(func() { done <- f.serve(false) })
		time.Sleep(10 * time.Second)
		synctest.Wait()
		select {
		case rec := <-done:
			t.Fatalf("Y ended after 10 seconds with %d and Retry-After %q; want it still waiting", rec.Code, rec.Header().Get("Retry-After"))
		default:
		}

		time.Sleep(55 * time.Second)
		synctest.Wait()
		select {
		case rec := <-done:
			if rec.Code != http.StatusOK {
				t.Fatalf("Y got %d, want 200 from a2", rec.Code)
			}
		default:
			t.Fatal("Y is still waiting with a2 back")
		}
		l.want(t, "a1", "a2")
		letGo()
		wg.Wait()
		if st, _ := f.brk("a1"); st.State != breaker.Closed {
			t.Fatalf("breaker of a1: %+v, want closed by X's probe", st)
		}
	})
}

func TestFailureQuota(t *testing.T) {
	own := &contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "own"}}}
	kept := &contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "kept"}}}
	for _, tc := range []struct {
		name string
		v    hook.Verdict
		f    *contract.Failure
		want *contract.QuotaSignal
	}{
		{"no failure, the verdict's", hook.Verdict{Kind: hook.VerdictStopped, Quota: kept}, nil, kept},
		{"the failure's own", hook.Verdict{Kind: hook.VerdictFailure, Quota: own}, &contract.Failure{Quota: own}, own},
		{"a failure made by the executor", hook.Verdict{Kind: hook.VerdictAttemptStopped, Quota: kept}, &contract.Failure{Category: contract.Transient}, kept},
		{"neither", hook.Verdict{Kind: hook.VerdictFailure}, &contract.Failure{}, nil},
	} {
		if got := failureQuota(tc.v, tc.f); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestInvalidUsageOfAFailureIsNoFailureOfTheAccount(t *testing.T) {
	failure := &contract.Failure{Category: contract.Transient, Status: http.StatusServiceUnavailable, Usage: invalidUsage}
	t.Run("a closed breaker", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, sendErr(failure))
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500", rec.Code)
			}
			if st, ok := f.brk("a1"); !ok || st.Consecutive != 0 || st.Samples != 0 || st.Health != 1 || st.State != breaker.Closed {
				t.Fatalf("breaker of a1: %+v, want nothing recorded", st)
			}
		})
	})
	t.Run("a probe is given back", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, sendErr(failure))
			defer f.stop()
			f.openBreaker("a1")
			time.Sleep(time.Minute)
			if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500", rec.Code)
			}

			st, _ := f.brk("a1")
			if st.State != breaker.Open || st.Until.After(time.Now()) || st.ReopenStreak != 0 {
				t.Fatalf("breaker of a1: %+v, want open with the next gate free to take the probe", st)
			}
		})
	})
}

func (f *fx) feed(id string, n int) {
	f.t.Helper()
	for i := range n {
		tk, _ := f.eng.breakers.Enter(id, 1, time.Now(), "feed/"+id+"/"+string(rune('a'+i)))
		f.eng.breakers.Write(tk, time.Now(), breaker.Pushback, breaker.DefaultThreshold)
	}
}

func TestDemotionOrder(t *testing.T) {
	type acct struct {
		id    string
		fails int
		feeds int
	}
	for _, tc := range []struct {
		name  string
		cands []acct
		want  string
	}{
		{"not healthy enough to be sent to: the order stays", []acct{{"b", 0, 6}, {"a", 2, 0}}, "ba"},
		{"nor when it is behind already", []acct{{"a", 2, 0}, {"b", 0, 6}}, "ab"},
		{"healthy enough: goes behind", []acct{{"a", 2, 2}, {"b", 0, 1}}, "ba"},
		{"behind the healthy, ahead of the unhealthy", []acct{{"a", 2, 2}, {"j", 0, 6}, {"g", 0, 1}}, "gaj"},
		{"just healthy enough: 0.512 of half of 1", []acct{{"a", 2, 0}, {"b", 0, 3}}, "ba"},
		{"just not: 0.4096 of half of 1", []acct{{"a", 2, 0}, {"b", 0, 4}}, "ab"},

		{"the bar is the best of those moved", []acct{{"a", 2, 2}, {"m", 2, 0}, {"x", 0, 4}, {"g", 0, 1}}, "gamx"},
		{"every account failed twice: the order stays", []acct{{"a", 2, 0}, {"b", 3, 0}}, "ab"},
		{"none failed: the order stays", []acct{{"b", 0, 0}, {"a", 1, 0}}, "ba"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ids []string
			for _, a := range tc.cands {
				ids = append(ids, a.id)
			}
			f := newFx(t, accountsFor(ids...))
			defer f.stop()
			c := &run{e: f.eng, led: ledger{perAccount: map[string]int{}}}
			var cands []account.Candidate
			for _, a := range tc.cands {
				f.feed(a.id, a.feeds)
				c.led.perAccount[a.id] = a.fails
				cands = append(cands, account.Candidate{Account: contract.UpstreamAccount{ID: a.id}, Generation: 1})
			}
			got := ""
			for _, cand := range c.demote(cands) {
				got += cand.Account.ID
			}
			if got != tc.want {
				t.Fatalf("the order is %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPushbacksCountTowardsTheDemotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return pushedFor(time.Second)
			}
			return nil
		}), func(f *fx) { f.kind.backoffBase, f.kind.backoffMax = 2*time.Second, 2*time.Second })
		defer f.stop()
		f.coolUntil("a2", 4500*time.Millisecond)
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a1", "a1", "a2")
	})
}

func TestWhatTheBreakerIsToldOfAnAttempt(t *testing.T) {
	status := func(code int) *contract.Failure {
		return &contract.Failure{Category: contract.Transient, Status: code}
	}
	type result struct {
		consecutive, samples, failures int
		health                         float64
	}
	for _, tc := range []struct {
		name string
		send func(ctx context.Context) error

		panics, deadline bool
		want             result
	}{
		{"success: a sample, the consecutive count cleared", nil, false, false, result{0, 2, 1, 0.84}},
		{"a failure: counted twice over", func(context.Context) error { return status(503) }, false, false, result{2, 2, 2, 0.64}},
		{"a pushback: no channel, the health score down", func(context.Context) error {
			return &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429}
		}, false, false, result{1, 1, 1, 0.64}},
		{"a pushback of a full adapter: the same", func(context.Context) error {
			return &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true}
		}, false, false, result{1, 1, 1, 0.64}},
		{"a request that never arrived: nothing, not even the health score", func(context.Context) error {
			return &contract.Failure{Category: contract.Transient, Unreached: true}
		}, false, false, result{1, 1, 1, 0.8}},
		{"the account refused: no channel, the health score down", func(context.Context) error {
			return &contract.Failure{Category: contract.SourceDead, Status: 401}
		}, false, false, result{1, 1, 1, 0.64}},
		{"a rejected request the upstream answered: it is well, no sample", func(context.Context) error {
			return &contract.Failure{Category: contract.RequestRejected, Status: 400}
		}, false, false, result{0, 1, 1, 0.8}},
		{"an invalid result: the same", func(context.Context) error {
			return &contract.Failure{Category: contract.ResultInvalid}
		}, false, false, result{0, 1, 1, 0.8}},
		{"a request rejected before it was sent: nothing", func(context.Context) error {
			return &contract.Failure{Category: contract.RequestRejected}
		}, false, false, result{1, 1, 1, 0.8}},
		{"an adapter that panics: nothing", nil, true, false, result{1, 1, 1, 0.8}},
		{"a call that is stopped: nothing", func(ctx context.Context) error {
			<-ctx.Done()
			return fmt.Errorf("fake upstream: %w", ctx.Err())
		}, false, true, result{1, 1, 1, 0.8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, func(f *fx) { f.kind.retries = 0 })
				f.ups[0].send = func(ctx context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if l.add(try.Target.AccountID) == 1 {
						return contract.Reply{}, status(503)
					}
					if tc.panics {
						panic("fake adapter panics in Send")
					}
					if tc.send != nil {
						if err := tc.send(ctx); err != nil {
							return contract.Reply{}, err
						}
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
				defer f.stop()
				f.serve(false)
				r := f.req(body("m", false))
				if tc.deadline {
					r.Header.Set(contract.HeaderDeadline, "1")
				}
				f.serveReq(r)
				l.want(t, "a1", "a1")
				st, _ := f.brk("a1")
				got := result{st.Consecutive, st.Samples, st.Failures, st.Health}
				if got.consecutive != tc.want.consecutive || got.samples != tc.want.samples || got.failures != tc.want.failures ||
					math.Abs(got.health-tc.want.health) > 1e-9 {
					t.Fatalf("breaker of a1: consecutive %d, samples %d, failures %d, health %v; want %+v", got.consecutive, got.samples, got.failures, got.health, tc.want)
				}
			})
		})
	}
}

func TestGateTurnsAwayACandidateWhoseProbeWasTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var other *breaker.Ticket
		var once sync.Once
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return nil }),
			func(f *fx) { f.kind.retries = 0 })
		defer f.stop()
		f.ups[0].onProtocol = func() {
			once.Do(func() { other, _ = f.eng.breakers.Enter("a1", 1, time.Now(), "other/1") })
		}
		f.openBreaker("a1")
		time.Sleep(time.Minute)

		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 from a2", rec.Code)
		}
		l.want(t, "a2")
		if other == nil || !other.Probe {
			t.Fatalf("the other call's ticket is %+v, want the probe", other)
		}
		if st, _ := f.brk("a1"); st.State != breaker.HalfOpen || st.Consecutive != 5 {
			t.Fatalf("breaker of a1: %+v, want half open with its five failures as they were", st)
		}
		if n := f.count(SlotEngine, "", EventRetry); n != 0 {
			t.Fatalf("%s counted %d times: a candidate turned away is no failure", EventRetry, n)
		}

		f.eng.breakers.Write(other, time.Now(), breaker.Success, breaker.DefaultThreshold)
		if st, _ := f.brk("a1"); st.State != breaker.Closed {
			t.Fatalf("breaker of a1: %+v, want closed by the call that held the probe", st)
		}
	})
}

func TestGateTurnsAwayTheOnlyCandidateAndTheCallWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var other *breaker.Ticket
		var once sync.Once
		f := newFx(t, scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		f.ups[0].onProtocol = func() {
			once.Do(func() { other, _ = f.eng.breakers.Enter("a1", 1, time.Now(), "other/1") })
		}
		f.openBreaker("a1")
		time.Sleep(time.Minute)

		done := make(chan int, 1)
		var wg sync.WaitGroup
		wg.Go(func() { done <- f.serve(false).Code })
		time.Sleep(5 * time.Second)
		synctest.Wait()
		select {
		case code := <-done:
			t.Fatalf("the call ended with %d, want it waiting for the probe", code)
		default:
		}
		f.eng.breakers.Write(other, time.Now(), breaker.Success, breaker.DefaultThreshold)
		wg.Wait()
		if code := <-done; code != http.StatusOK {
			t.Fatalf("status %d, want 200 once the breaker is closed", code)
		}
		l.want(t, "a1")
	})
}

func TestDirectKeyPushbackIsWaitedOutForWhatTheUpstreamAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withDirect, scripted(&l, func(int, string) error {
			return &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429, RetryAfter: 10 * time.Second}
		}))
		defer f.stop()
		rec := f.serveReq(f.directReq("m", false))
		l.want(t, "t1", "t1", "t1")
		if gaps := l.gaps(); !reflect.DeepEqual(gaps, []time.Duration{10 * time.Second, 10 * time.Second}) {
			t.Fatalf("the waits were %v, want 10 seconds each", gaps)
		}
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted, RetryAfter: 10 * time.Second}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
			t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
		}
	})
}

func TestCooldownAdviceIsNotWaitedForTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, scripted(&l, func(n int, _ string) error {
			if n > 1 {
				return nil
			}
			return &contract.Failure{
				Category: contract.Transient, RetryAfter: 20 * time.Second,
				Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(5 * time.Second)},
			}
		}))
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}

		if gaps := l.gaps(); len(gaps) != 1 || gaps[0] < 5*time.Second || gaps[0] >= 6250*time.Millisecond {
			t.Fatalf("the wait was %v, want 5 to under 6.25 seconds: the cooldown and its jitter", gaps)
		}
	})
}

func TestRoundEndsByItsLastAttemptNotByAnEarlierSkip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		skip := &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: 7 * time.Second}
		f := newFx(t, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}},
				{ID: "a2", Adapter: "up2", Models: []string{"m"}},
			}
		}, sendErr(skip))
		f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			return contract.Reply{}, fail()
		}
		defer f.stop()
		rec := f.serve(false)
		if f.j.count("up.Send") != 3 || f.j.count("up2.Send") != 3 {
			t.Fatalf("sends: %v, want three to each adapter", f.j.all())
		}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Reason != contract.ReasonRetryExhausted {
			t.Fatalf("status %d, outcome %+v, want retry_exhausted", rec.Code, o)
		}
	})
}

func TestEveryAccountShutTheSoonestEndIsToldWhateverTheOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"), func(f *fx) { f.kind.roundWaitMax = 4 * time.Second })
		defer f.stop()
		f.openBreaker("a2")
		time.Sleep(5 * time.Second)
		f.openBreaker("a1")
		time.Sleep(5 * time.Second)
		rec := f.serve(false)
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 5 * time.Second}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
			t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
		}
	})
}

func TestUntranslatableRequestIsNoResultForTheBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.translator.reqErr = errors.New("cannot express")
			f.kind.retries = 0
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", rec.Code)
		}
		if st, ok := f.brk("a1"); !ok || st.Consecutive != 0 || st.Samples != 0 || st.Health != 1 {
			t.Fatalf("breaker of a1: %+v, want nothing recorded", st)
		}
	})
}
