package engine

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func limitedAccounts(lims ...admission.Limits) func(*fx) {
	return func(f *fx) {
		f.accounts = nil
		for i, lim := range lims {
			id := "a" + strconv.Itoa(i+1)
			f.accounts = append(f.accounts, account.Account{ID: id, Adapter: "up", Models: []string{"m", "o" + id}, Limits: lim})
		}
	}
}

func noRetries(f *fx) { f.kind.retries = 0 }

func holding(holds map[int]chan struct{}) func(int, string) error {
	return func(n int, _ string) error {
		if ch := holds[n]; ch != nil {
			<-ch
		}
		return nil
	}
}

func (f *fx) callFor(wg *sync.WaitGroup, model string) {
	wg.Go(func() { f.serveReq(f.req(body(model, false))) })
}

func (f *fx) wantExhausted(rec *httptest.ResponseRecorder, after time.Duration) {
	f.t.Helper()
	want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: after}
	header := strconv.Itoa(int((after + time.Second - 1) / time.Second))
	if o := f.outcomeWritten(); !reflect.DeepEqual(o, want) || rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != header {
		f.t.Fatalf("status %d, Retry-After %q, outcome %+v; want 503, %q, %+v\n%s",
			rec.Code, rec.Header().Get("Retry-After"), o, header, want, f.logs.String())
	}
}

func TestFullAccountGivesWayAndTheCallQueues(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}

	t.Run("a full lane gives way to an account with room", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			hold := make(chan struct{})
			f := newFx(t, limitedAccounts(one, one), scripted(&l, holding(map[int]chan struct{}{1: hold})))
			defer f.stop()
			var wg sync.WaitGroup
			f.callFor(&wg, "m")
			synctest.Wait()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			l.want(t, "a1", "a2")
			close(hold)
			wg.Wait()
		})
	})

	t.Run("an account that has used its minute gives way", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1}, admission.Limits{}), scripted(&l, holding(nil)))
			defer f.stop()
			f.serve(false)
			f.serve(false)

			time.Sleep(61 * time.Second)
			f.serve(false)
			l.want(t, "a1", "a2", "a1")
		})
	})

	t.Run("with no room anywhere the call waits on every lane and takes the first freed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			holds := map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})}
			f := newFx(t, noRetries, limitedAccounts(one, one), scripted(&l, holding(holds)))
			defer f.stop()
			var wg sync.WaitGroup
			f.callFor(&wg, "m")
			synctest.Wait()
			f.callFor(&wg, "m")
			synctest.Wait()
			var third int
			wg.Go(func() { third = f.serve(false).Code })
			synctest.Wait()
			if f.eng.admit.Waiting("a1") != 1 || f.eng.admit.Waiting("a2") != 1 || f.eng.admit.Busy("a1") != 1 || f.eng.admit.Busy("a2") != 1 {
				t.Fatalf("waiting %d on a1 and %d on a2, busy %d and %d; want 1, 1, 1 and 1",
					f.eng.admit.Waiting("a1"), f.eng.admit.Waiting("a2"), f.eng.admit.Busy("a1"), f.eng.admit.Busy("a2"))
			}
			l.want(t, "a1", "a2")
			close(holds[2])
			synctest.Wait()
			l.want(t, "a1", "a2", "a2")
			if f.eng.admit.Waiting("a1") != 0 {
				t.Fatalf("waiting %d on a1, want none once a2 took the call", f.eng.admit.Waiting("a1"))
			}
			close(holds[1])
			wg.Wait()
			if third != http.StatusOK {
				t.Fatalf("the third call: status %d", third)
			}
			if st, _ := f.brk("a2"); st.Samples != 2 || st.Failures != 0 || st.Consecutive != 0 {
				t.Fatalf("breaker of a2: %+v, want two samples and no failure", st)
			}
			if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 2 {
				t.Fatalf("%d accounts are candidates, want 2: none cooled", len(cands))
			}
			if n := f.count(SlotEngine, "", EventAdmissionRejected) + f.count(SlotEngine, "", EventRetry); n != 0 {
				t.Fatalf("%d rejections and retries counted, want none", n)
			}
		})
	})
}

func TestCallKeptOnItsAccountWaitsThereAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		one := admission.Limits{MaxConcurrency: 1}
		holds := map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})}
		f := newFx(t, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a", Adapter: "up", Models: []string{"m"}, Limits: one},
				{ID: "b", Adapter: "up", Models: []string{"m"}, Limits: one},
			}
		}, scripted(&l, holding(holds)), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		var wg sync.WaitGroup
		f.callFor(&wg, "m")
		synctest.Wait()
		f.callFor(&wg, "m")
		synctest.Wait()
		var code int
		wg.Go(func() { code = f.serveIn("S", 2, false, false).Code })
		synctest.Wait()
		if f.eng.admit.Waiting("a") != 0 || f.eng.admit.Waiting("b") != 1 {
			t.Fatalf("waiting %d on a and %d on b; want 0 and 1", f.eng.admit.Waiting("a"), f.eng.admit.Waiting("b"))
		}
		close(holds[1])
		synctest.Wait()
		l.want(t, "a", "b")
		close(holds[2])
		wg.Wait()
		l.want(t, "a", "b", "b")
		if code != http.StatusOK {
			t.Fatalf("the kept call: status %d", code)
		}
	})
}

func TestCallKeptOnAFullAccountGoesToAMateWithRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		one := admission.Limits{MaxConcurrency: 1}
		holds := map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})}
		f := newFx(t, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a", Adapter: "up", Models: []string{"m"}, Limits: one},
				{ID: "b", Adapter: "up", Models: []string{"m"}, Limits: one},
			}
		}, scripted(&l, holding(holds)), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		var wg sync.WaitGroup
		f.callFor(&wg, "m")
		synctest.Wait()
		f.callFor(&wg, "m")
		synctest.Wait()
		close(holds[1])
		synctest.Wait()
		if code := f.serveIn("S", 2, false, false).Code; code != http.StatusOK {
			t.Fatalf("the kept call: status %d", code)
		}
		l.want(t, "a", "b", "a")
		if f.eng.admit.Waiting("b") != 0 {
			t.Fatalf("waiting %d on b, want none: a had room", f.eng.admit.Waiting("b"))
		}
		close(holds[2])
		wg.Wait()
	})
}

func TestRoundWithNoRoomEndsTheCall(t *testing.T) {
	t.Run("a full queue is a second", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			hold := make(chan struct{})
			f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}),
				scripted(&l, holding(map[int]chan struct{}{1: hold})))
			defer f.stop()
			var wg sync.WaitGroup
			f.callFor(&wg, "m")
			synctest.Wait()
			f.callFor(&wg, "m")
			synctest.Wait()
			start := time.Now()
			f.wantExhausted(f.serve(false), time.Second)
			if d := time.Since(start); d != 0 {
				t.Fatalf("the call waited %v", d)
			}
			if f.count(SlotEngine, "", EventAdmissionRejected) != 1 || f.count(SlotEngine, "", EventAdmissionExhausted) != 1 ||
				f.count(SlotEngine, "", EventRoundWait) != 0 {
				t.Fatalf("counts: rejected %d, exhausted %d, round waits %d; want 1, 1 and 0",
					f.count(SlotEngine, "", EventAdmissionRejected), f.count(SlotEngine, "", EventAdmissionExhausted),
					f.count(SlotEngine, "", EventRoundWait))
			}
			close(hold)
			wg.Wait()
		})
	})

	t.Run("the minute is the time to the next place", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: 10 * time.Second}), scripted(&l, holding(nil)))
			defer f.stop()
			f.serve(false)
			time.Sleep(2 * time.Second)
			f.wantExhausted(f.serve(false), 59*time.Second)
			l.want(t, "a1")
		})
	})

	t.Run("only the last account asked counts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			var armed atomic.Bool
			var once sync.Once
			hold := make(chan struct{})
			f := newFx(t, limitedAccounts(admission.Limits{}, admission.Limits{MaxConcurrency: 1, QueueLimit: 1}),
				scripted(&l, holding(map[int]chan struct{}{1: hold})))
			defer f.stop()

			f.ups[0].onProtocol = func() {
				if armed.Load() {
					once.Do(func() { f.eng.breakers.Enter("a1", 1, time.Now(), "other/1") })
				}
			}
			f.openBreaker("a1")
			var wg sync.WaitGroup
			f.callFor(&wg, "oa2")
			synctest.Wait()
			f.callFor(&wg, "oa2")
			synctest.Wait()
			time.Sleep(61 * time.Second)
			armed.Store(true)
			f.wantExhausted(f.serve(false), time.Second)
			l.want(t, "a2")
			close(hold)
			wg.Wait()
		})
	})
}

func TestRoundWithOneSentIsNotAnEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, admission.Limits{}),
			scripted(&l, func(n int, _ string) error {
				switch n {
				case 1:
					<-hold
				case 2:
					return fail()
				}
				return nil
			}))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		f.callFor(&wg, "oa1")
		synctest.Wait()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2", "a2")
		if gap := l.gaps()[1]; gap < 1600*time.Millisecond || gap > 2400*time.Millisecond {
			t.Fatalf("the call waited %v between its two sends, want 1.6 to 2.4 seconds", gap)
		}
		if f.count(SlotEngine, "", EventAdmissionExhausted) != 0 || f.count(SlotEngine, "", EventRoundWait) != 1 {
			t.Fatal("the call ended or did not wait where it should")
		}
		close(hold)
		wg.Wait()
	})
}

func TestFullAccountIsPassedWhileAMateHasRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, admission.Limits{}, admission.Limits{}),
			scripted(&l, func(n int, _ string) error {
				switch n {
				case 1:
					<-hold
				case 2:
					return fail()
				}
				return nil
			}))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		f.callFor(&wg, "oa1")
		synctest.Wait()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2", "a3")
		if n := f.count(SlotEngine, "", EventAdmissionRejected); n != 0 {
			t.Fatalf("a1 was turned away %d times, want none: a3 had room", n)
		}
		close(hold)
		wg.Wait()
	})
}

func TestGivingWayPassesOverSkippedAdapters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
			f.accounts = []account.Account{
				{ID: "a0", Adapter: "up2", Models: []string{"m"}},
				{ID: "a1", Adapter: "up", Models: []string{"m", "oa1"}, Limits: admission.Limits{MaxConcurrency: 1}},
				{ID: "a2", Adapter: "up2", Models: []string{"m"}},
				{ID: "a3", Adapter: "up", Models: []string{"m"}},
			}
		}, scripted(&l, holding(map[int]chan struct{}{1: hold})))
		defer f.stop()
		f.ups[1].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			return contract.Reply{}, &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: time.Second}
		}
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a0", "a3")
		close(hold)
		wg.Wait()
	})
}

func TestCallEndsWhileQueued(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcome  contract.OutcomeKind
		status   int
		after    time.Duration
		deadline string
	}{
		{"the caller gone", contract.OutcomeCanceled, 499, 3 * time.Second, ""},
		{"the deadline", contract.OutcomeDeadline, http.StatusGatewayTimeout, 5 * time.Second, "5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				hold := make(chan struct{})
				f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
				defer f.stop()
				var wg sync.WaitGroup
				f.callFor(&wg, "m")
				synctest.Wait()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				r := f.req(body("m", false)).WithContext(ctx)
				if tc.deadline != "" {
					r.Header.Set(contract.HeaderDeadline, tc.deadline)
				}
				start := time.Now()
				wg.Go(func() { f.serveReq(r) })
				time.Sleep(3 * time.Second)
				cancelNow := tc.deadline == ""
				if cancelNow {
					cancel()
				}
				time.Sleep(tc.after - 3*time.Second)
				synctest.Wait()
				if f.eng.admit.Waiting("a1") != 0 || time.Since(start) != tc.after {
					t.Fatalf("%d still waiting after %v, want none at %v", f.eng.admit.Waiting("a1"), time.Since(start), tc.after)
				}
				close(hold)
				wg.Wait()
				f.wantOutcome(tc.outcome, tc.status)
			})
		})
	}
}

func TestAnEarlierRefusalDoesNotEndTheCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		paced := admission.Limits{MaxRPM: 1, QueueWait: time.Second}
		one := admission.Limits{MaxConcurrency: 1}
		f := newFx(t, limitedAccounts(paced, one), scripted(&l, holding(nil)))
		defer f.stop()
		ctx := context.Background()
		p2, err := f.eng.admit.Admit(ctx, "a2", one)
		if err != nil {
			t.Fatal(err)
		}
		var asked atomic.Int64
		f.ups[0].onProtocol = func() {
			if asked.Add(1) == 2 {
				f.eng.breakers.Enter("a2", 1, time.Now(), "other/1")
			}
		}
		f.openBreaker("a2")
		time.Sleep(61 * time.Second)
		if _, err := f.eng.admit.Admit(ctx, "a1", paced); err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(time.Second)
			p2.Release()
		}()
		start := time.Now()
		rec := f.serve(false)
		elapsed := time.Since(start)
		if elapsed < 2600*time.Millisecond || elapsed > 3400*time.Millisecond {
			t.Fatalf("the call ended after %v, want the wait for a2 and one backoff of 1.6 to 2.4 seconds first", elapsed)
		}
		f.wantExhausted(rec, 61*time.Second-elapsed)
		if len(l.sent()) != 0 {
			t.Fatalf("sends %v, want none", l.sent())
		}
	})
}

func TestSubAttemptFindsNoRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var subErr error
		f := newFx(t, reaskCapturing(&subErr), limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: 5 * time.Second}), scripted(&l, holding(nil)))
		defer f.stop()
		f.wantExhausted(f.serve(false), 61*time.Second)
		var failure *contract.Failure
		if l.want(t, "a1"); !errors.As(subErr, &failure) {
			t.Fatalf("the sub-attempt returned %v, want a failure for the kind to pass back", subErr)
		}
	})
}

func TestUnsentAttemptGivesBackItsPlaceInTheMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.accounts[0].Limits = admission.Limits{MaxRPM: 1}
			f.translator.reqErr = errors.New("cannot translate")
		})
		defer f.stop()
		f.serve(false)
		f.translator.reqErr = nil
		start := time.Now()
		rec := f.serveReq(f.req(body("m2", false)))
		if rec.Code != http.StatusOK || time.Since(start) != 0 || f.j.count("up2.Send") != 1 {
			t.Fatalf("status %d after %v with %d sends; want 200 at once and 1", rec.Code, time.Since(start), f.j.count("up2.Send"))
		}
	})
}

func TestFullAccountsGiveWayToTheFreeOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		one := admission.Limits{MaxConcurrency: 1}
		hold := make(chan struct{})
		f := newFx(t, limitedAccounts(one, one, admission.Limits{}), scripted(&l, holding(map[int]chan struct{}{1: hold, 2: hold})))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		f.callFor(&wg, "oa2")
		synctest.Wait()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2", "a3")
		close(hold)
		wg.Wait()
	})
}

func TestReloadDropsTheLaneOfARemovedAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		one := admission.Limits{MaxConcurrency: 1}
		f := newFx(t, limitedAccounts(one, one), scripted(&l, holding(map[int]chan struct{}{1: hold, 2: hold})))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		f.callFor(&wg, "oa2")
		synctest.Wait()
		var queued *httptest.ResponseRecorder
		wg.Go(func() { queued = f.serveReq(f.req(body("oa2", false))) })
		synctest.Wait()
		state := func() [3]int {
			return [3]int{f.eng.admit.Busy("a1"), f.eng.admit.Busy("a2"), f.eng.admit.Waiting("a2")}
		}
		a1 := f.accounts[0]
		a1.Limits = admission.Limits{MaxConcurrency: 1, QueueLimit: 5}
		if err := f.eng.Reload(context.Background(), PutAccount(a1)); err != nil || state() != [3]int{1, 1, 1} {
			t.Fatalf("after a reload that kept both accounts: error %v, busy and waiting %v; want {1 1 1}", err, state())
		}
		if err := f.eng.Reload(context.Background(), RemoveAccount("a2")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if f.eng.admit.Waiting("a2") != 0 || f.eng.admit.Busy("a1") != 1 {
			t.Fatalf("after a2 was removed: waiting on a2 %d, busy on a1 %d; want 0 and 1", f.eng.admit.Waiting("a2"), f.eng.admit.Busy("a1"))
		}
		f.wantExhausted(queued, time.Second)
		close(hold)
		wg.Wait()
	})
}

func TestPassedOverCandidateDoesNotHideARefusal(t *testing.T) {
	for _, order := range [][]string{{"ghost", "a1"}, {"a1", "ghost"}} {
		t.Run(strings.Join(order, " then "), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				lim := admission.Limits{MaxRPM: 1, QueueWait: time.Second}
				f := newFx(t, func(f *fx) {
					f.ups = append(f.ups, &fakeUpstream{f: f, name: "ghost", proto: protoIn})
					f.accounts = nil
					for _, id := range order {
						a := account.Account{ID: id, Adapter: "ghost", Models: []string{"m"}}
						if id == "a1" {
							a = account.Account{ID: id, Adapter: "up", Models: []string{"m"}, Limits: lim}
						}
						f.accounts = append(f.accounts, a)
					}
				}, scripted(&l, holding(nil)))
				defer f.stop()
				f.dropPlugin("up-ghost")
				var once sync.Once
				f.ups[0].onProtocol = func() {
					once.Do(func() {
						if _, err := f.eng.admit.Admit(context.Background(), "a1", lim); err != nil {
							t.Error(err)
						}
					})
				}
				start := time.Now()
				f.wantExhausted(f.serve(false), 61*time.Second)
				if d := time.Since(start); d != 0 || len(l.sent()) != 0 {
					t.Fatalf("the call waited %v and sent %v", d, l.sent())
				}
			})
		})
	}
}

func TestFailedAttemptGivesItsSlotBackBeforeTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var f *fx
		var busyOnA1 atomic.Int64
		lim := admission.Limits{MaxConcurrency: 3}
		f = newFx(t, limitedAccounts(lim, lim), scripted(&l, func(n int, _ string) error {
			if n == 2 {
				busyOnA1.Store(int64(f.eng.admit.Busy("a1")))
			}
			if n == 1 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2")
		if busyOnA1.Load() != 0 || f.eng.admit.Busy("a1") != 0 || f.eng.admit.Busy("a2") != 0 {
			t.Fatalf("a1 was busy %d while the attempt on a2 ran; busy now %d and %d; want 0, 0 and 0",
				busyOnA1.Load(), f.eng.admit.Busy("a1"), f.eng.admit.Busy("a2"))
		}
	})
}

func TestGateTurnsAwayAnAdmittedAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		lim := admission.Limits{MaxConcurrency: 1, MaxRPM: 2}
		f := newFx(t, limitedAccounts(lim), scripted(&l, holding(map[int]chan struct{}{1: hold})))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "m")
		synctest.Wait()
		var rec *httptest.ResponseRecorder
		wg.Go(func() { rec = f.serve(false) })
		synctest.Wait()
		if f.eng.admit.Waiting("a1") != 1 {
			t.Fatalf("%d waiting, want the call in the queue", f.eng.admit.Waiting("a1"))
		}
		f.openBreaker("a1")
		opened := time.Now()
		close(hold)
		synctest.Wait()
		l.want(t, "a1")
		if busy := f.eng.admit.Busy("a1"); busy != 0 || !f.eng.admit.Ready("a1", lim) {
			t.Fatalf("busy %d, ready %t; want the slot and the place given back while the call waits", busy, f.eng.admit.Ready("a1", lim))
		}
		wg.Wait()
		l.want(t, "a1", "a1")
		if took := time.Since(opened); rec.Code != http.StatusOK || took < 15*time.Second || took > 17*time.Second {
			t.Fatalf("status %d after %v, want 200 from the probe 15 to 17 seconds after the opening", rec.Code, took)
		}
		if n := f.count(SlotEngine, "", EventRetry); n != 0 {
			t.Fatalf("%d retries counted, want none: a gate that turns an attempt away is no failure", n)
		}
		if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 {
			t.Fatalf("a1 is cooled: %d candidates", len(cands))
		}
	})
}

func TestBreakerThresholdFollowsConcurrency(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
		opens int
	}{
		{"no limit", 0, 5},
		{"twice the limit is under the default", 2, 5},
		{"twice the limit is over it", 10, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, noRetries, limitedAccounts(admission.Limits{MaxConcurrency: tc.limit}), sendErr(fail()))
				defer f.stop()
				for i := 1; i <= tc.opens; i++ {
					f.serve(false)
					st, _ := f.brk("a1")
					if i < tc.opens && (st.State != breaker.Closed || st.Consecutive != i) {
						t.Fatalf("after %d failures the breaker is %+v, want closed with %d in a row", i, st, i)
					}
					if i == tc.opens && st.State != breaker.Open {
						t.Fatalf("after %d failures the breaker is %+v, want open", i, st)
					}
					time.Sleep(31 * time.Second)
				}
			})
		})
	}
}

func TestSlotIsGivenBackWhereverTheAttemptEnds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stream  bool
		reply   func(f *fx) (contract.Reply, error)
		mod     func(f *fx, cancel context.CancelFunc)
		reached bool
		halfway bool
	}{
		{name: "a result", reached: true, reply: func(*fx) (contract.Reply, error) { return contract.Reply{Result: defaultResult()}, nil }},
		{name: "a stream read to its end", stream: true, reached: true, reply: func(f *fx) (contract.Reply, error) {
			return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
		}},
		{name: "a failure", reached: true, reply: func(*fx) (contract.Reply, error) { return contract.Reply{}, fail() }},
		{
			name: "the caller gone halfway through a stream", stream: true, reached: true, halfway: true,
			reply: func(f *fx) (contract.Reply, error) { return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil },
			mod: func(f *fx, cancel context.CancelFunc) {
				f.in.eventErr = func(ev contract.Event) error {
					if ev.Class == contract.EventContent {
						cancel()
						return errors.New("the caller hung up")
					}
					return nil
				}
			},
		},
		{name: "the adapter panics in Send", mod: func(f *fx, _ context.CancelFunc) { f.panicAt("up.Send") }},
		{
			name: "the adapter panics in a stream", stream: true, reached: true,
			reply: func(f *fx) (contract.Reply, error) { return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil },
			mod:   func(f *fx, _ context.CancelFunc) { f.panicAt("stream.Next") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var busy atomic.Int64
				var st *fakeStream
				f := newFx(t, noRetries, limitedAccounts(admission.Limits{MaxConcurrency: 3}), func(f *fx) {
					f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						busy.Store(int64(f.eng.admit.Busy("a1")))
						reply, err := tc.reply(f)
						st, _ = reply.Stream.(*fakeStream)
						return reply, err
					}
					if tc.mod != nil {
						tc.mod(f, cancel)
					}
				})
				defer f.stop()
				f.serveReq(f.req(body("m", tc.stream)).WithContext(ctx))
				if got := f.eng.admit.Busy("a1"); got != 0 {
					t.Fatalf("%d slots busy after the call, want 0", got)
				}
				if tc.reached && busy.Load() != 1 {
					t.Fatalf("%d slots busy while the attempt ran, want 1", busy.Load())
				}
				if tc.halfway && st.nexts >= len(defaultEvents()) {
					t.Fatalf("the stream was read to its end (%d events)", st.nexts)
				}
			})
		})
	}
}

func TestSlotIsGivenBackWhenTheEnginePanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1}), func(f *fx) {
			f.logWrap = func(h slog.Handler) slog.Handler {
				return panicHandler{Handler: h, msg: "breaker half open: one probe attempt may go to the account"}
			}
		})
		defer f.stop()
		f.openBreaker("a1")
		time.Sleep(61 * time.Second)
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			f.serve(false)
		}()
		if recovered == nil || f.count(SlotEngine, "", EventEnginePanic) != 1 {
			t.Fatalf("the engine's panic did not happen (%v)", recovered)
		}
		if got := f.eng.admit.Busy("a1"); got != 0 {
			t.Fatalf("%d slots busy after the engine's panic, want 0", got)
		}
	})
}

func TestAnAccountThatTurnedTheCallAwayIsNotSkippedAgainForItsAdapter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		paced, one := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}, admission.Limits{MaxConcurrency: 1}
		f := newFx(t, noRetries, limitedAccounts(paced, one), func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: time.Second}
			}
		})
		defer f.stop()
		hold(t, f, paced, "a1")[0].Release()
		p2 := hold(t, f, one, "a2")[0]
		go func() {
			time.Sleep(500 * time.Millisecond)
			p2.Release()
		}()
		f.serve(false)
		var a1 []contract.SkipReason
		for _, s := range lastCallEnd(t, f).Skips {
			if s.Account == "a1" {
				a1 = append(a1, s.Reason)
			}
		}
		if !slices.Equal(a1, []contract.SkipReason{contract.SkipRPM}) {
			t.Fatalf("a1 skips %v, want the rpm refusal only", a1)
		}
	})
}

func TestASafetyRefusalNamesAsNextOnlyAnAccountThatIsStillAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		paced, one := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}, admission.Limits{MaxConcurrency: 1}
		f := newFx(t, noRetries, limitedAccounts(paced, one), func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{}, safetyRefusal("safety")
			}
		})
		defer f.stop()
		hold(t, f, paced, "a1")[0].Release()
		p2 := hold(t, f, one, "a2")[0]
		go func() {
			time.Sleep(500 * time.Millisecond)
			p2.Release()
		}()
		f.serve(false)
		next, seen := "", false
		for _, m := range f.logged("INFO") {
			if msg, _ := m["msg"].(string); strings.Contains(msg, "safety filter refused") {
				next, seen = m["next_account"].(string), true
			}
		}
		if !seen || next != "end" {
			t.Fatalf("safety refusal seen %v, next_account %q, want end: a1 turned the call away and is not asked again", seen, next)
		}
	})
}
