package engine

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func hold(t *testing.T, f *fx, lim admission.Limits, ids ...string) []*admission.Permit {
	t.Helper()
	var held []*admission.Permit
	for _, id := range ids {
		p, err := f.eng.admit.Admit(t.Context(), id, lim)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, p)
	}
	return held
}

func TestPoolWaitShowsNoAccountUntilGranted(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, noRetries, limitedAccounts(one, one), scripted(&sent, holding(nil)))
		held := hold(t, f, one, "a1", "a2")
		done := startCall(t, f)
		synctest.Wait()
		d := inflightDetails(t, f)[0]
		if d.Call.Phase != ledgerapi.PhaseQueued || d.Call.Stage != contract.WaitAdmission || d.Call.Account != "" {
			t.Fatalf("%+v, want queued for admission on no account", d.Call)
		}
		if len(d.Waits) != 1 || d.Waits[0].Account != "" || d.Waits[0].Duration != nil {
			t.Fatalf("%+v, want one live wait on no account", d.Waits)
		}
		held[1].Release()
		<-done
		sent.want(t, "a2")
		end := lastCallEnd(t, f)
		var waits []contract.WaitRecord
		for _, w := range end.Waits {
			if w.Stage == contract.WaitAdmission {
				waits = append(waits, w)
			}
		}
		if len(waits) != 1 || waits[0].Account != "a2" {
			t.Fatalf("admission waits %+v, want one on a2, the account that took the call", waits)
		}
		held[0].Release()
	})
}

func TestGrantedMateIsTriedInPlaceOfTheFirst(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		holds := map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})}
		f := newFx(t, limitedAccounts(one, one), scripted(&l, func(n int, acct string) error {
			if err := holding(holds)(n, acct); err != nil {
				return err
			}
			if n == 3 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "m")
		synctest.Wait()
		f.callFor(&wg, "m")
		synctest.Wait()
		var code int
		wg.Go(func() { code = f.serve(false).Code })
		synctest.Wait()
		close(holds[2])
		synctest.Wait()
		l.want(t, "a1", "a2", "a2")
		close(holds[1])
		wg.Wait()
		l.want(t, "a1", "a2", "a2", "a1")
		if code != http.StatusOK {
			t.Fatalf("the third call: status %d", code)
		}
	})
}

func TestAMateThatCannotBeBuiltGivesItsSlotBack(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var asked atomic.Int64
		f := newFx(t, limitedAccounts(one, one), scripted(&l, holding(nil)))
		defer f.stop()
		f.ups[0].onProtocol = func() {
			if asked.Add(1) == 2 {
				panic("protocol failed")
			}
		}
		p1, err := f.eng.admit.Admit(t.Context(), "a1", one)
		if err != nil {
			t.Fatal(err)
		}
		var code int
		var wg sync.WaitGroup
		wg.Go(func() { code = f.serve(false).Code })
		synctest.Wait()
		if f.eng.admit.Busy("a2") != 0 || f.eng.admit.Waiting("a1") != 1 {
			t.Fatalf("busy %d on a2, waiting %d on a1; want 0 and 1: the slot of a2 was given back", f.eng.admit.Busy("a2"), f.eng.admit.Waiting("a1"))
		}
		p1.Release()
		wg.Wait()
		l.want(t, "a1")
		if code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		if skips := skipsOf(lastCallEnd(t, f), contract.SkipAdapterFailed); len(skips) != 1 || skips[0].Account != "a2" {
			t.Fatalf("adapter skips %+v, want one for a2", skips)
		}
	})
}

func TestAnUngrantedWaitNamesItsAccountOnlyWhenItWaitedOnOne(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lanes   int
		account string
	}{{"one account", 1, "a1"}, {"two accounts", 2, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lim := admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}
				lims := make([]admission.Limits, tc.lanes)
				for i := range lims {
					lims[i] = lim
				}
				f := newFx(t, limitedAccounts(lims...))
				defer f.stop()
				for _, a := range f.accounts {
					p, err := f.eng.admit.Admit(t.Context(), a.ID, lim)
					if err != nil {
						t.Fatal(err)
					}
					defer p.Release()
				}
				f.serve(false)
				var waits []contract.WaitRecord
				for _, w := range lastCallEnd(t, f).Waits {
					if w.Stage == contract.WaitAdmission {
						waits = append(waits, w)
					}
				}
				if len(waits) != 1 || waits[0].Account != tc.account || waits[0].Duration != time.Second {
					t.Fatalf("admission waits %+v, want one of 1s on %q", waits, tc.account)
				}
			})
		})
	}
}

func pacedThenBusy(t *testing.T, f *fx, paced, one admission.Limits) {
	t.Helper()
	hold(t, f, paced, "a1")[0].Release()
	p2 := hold(t, f, one, "a2")[0]
	go func() {
		time.Sleep(time.Second)
		p2.Release()
	}()
}

func TestAPacedMateTurnedAwayLeavesTheCallWaitingOnTheFullOne(t *testing.T) {
	one, paced := admission.Limits{MaxConcurrency: 1}, admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, limitedAccounts(one, paced), scripted(&l, holding(nil)))
		defer f.stop()
		held := hold(t, f, one, "a1")
		hold(t, f, paced, "a2")[0].Release()
		go func() {
			time.Sleep(time.Second)
			held[0].Release()
		}()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 from a1 once it frees: a2 turning the call away leaves it waiting on a1", rec.Code)
		}
		l.want(t, "a1")
	})
}

func TestQueueLimitsAddUpForCallsOnAPool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		lim := admission.Limits{MaxConcurrency: 1, QueueLimit: 1}
		f := newFx(t, limitedAccounts(lim, lim, lim), scripted(&l, holding(nil)))
		defer f.stop()
		held := hold(t, f, lim, "a1", "a2", "a3")
		codes := make([]int, 4)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() { codes[i] = f.serve(false).Code })
			synctest.Wait()
		}
		if codes[3] != http.StatusServiceUnavailable || f.eng.admit.Waiting("a3") != 3 {
			t.Fatalf("codes %v, waiting %d on a3; want the fourth call turned away and three waiting", codes, f.eng.admit.Waiting("a3"))
		}
		for _, p := range held {
			p.Release()
		}
		wg.Wait()
		if !slices.Equal(codes[:3], []int{http.StatusOK, http.StatusOK, http.StatusOK}) {
			t.Fatalf("codes %v, want three answered", codes)
		}
	})
}

func TestAMateThatCannotBeBuiltKeepsTheRoundRefusal(t *testing.T) {
	paced, one := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}, admission.Limits{MaxConcurrency: 1}
	for _, onFull := range []contract.FullAction{contract.FullEnd, contract.FullWait} {
		t.Run(string(onFull), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("p", contract.PolicyTable{OnFull: policyPtr(onFull), RoundWaitMax: policyPtr(contract.WaitLimit(120 * time.Second))}),
					limitedAccounts(paced, one), scripted(&l, holding(nil)))
				defer f.stop()
				var asked atomic.Int64
				f.ups[0].onProtocol = func() {
					if asked.Add(1) == 2 {
						panic("protocol failed")
					}
				}
				pacedThenBusy(t, f, paced, one)
				rec := f.serveReq(f.policyReq("p"))
				if onFull == contract.FullEnd {
					f.wantExhausted(rec, 61*time.Second)
					callEndWithStop(t, f, contract.CallStopAdmissionFull)
					return
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d, want 200 from a1 in the next round", rec.Code)
				}
				l.want(t, "a1")
			})
		})
	}
}

func TestAGrantedMateIsTheLastCandidateWhenTheRestTurnedTheCallAway(t *testing.T) {
	paced, one := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}, admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, continuationFixture, noRetries, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up2", Models: []string{"m"}, Limits: paced},
				{ID: "a2", Adapter: "up2", Models: []string{"m"}, Limits: one},
			}
			f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(metadata("hidden"), errEv(emptyFailure()))}, nil
			}
		})
		defer f.stop()
		pacedThenBusy(t, f, paced, one)
		f.serve(true)
		if n := f.count(SlotEngine, "", EventEmptyReask); n != emptyDefaultRetries {
			t.Fatalf("%d re-asks, want %d: a1 turned the call away, so a2 was the last candidate", n, emptyDefaultRetries)
		}
	})
}

func TestAKeptCallMovedOffTheFirstPlaceWaitsWithItsMates(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, func(f *fx) {
			f.accounts = nil
			for _, id := range []string{"a", "b", "c"} {
				f.accounts = append(f.accounts, account.Account{ID: id, Adapter: "up", Models: []string{"m"}, Limits: one})
			}
		}, scripted(&l, func(_ int, acct string) error {
			if acct == "a" {
				return fail()
			}
			return nil
		}), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		held := hold(t, f, one, "b", "c")
		var code int
		var wg sync.WaitGroup
		wg.Go(func() { code = f.serveIn("S", 2, false, false).Code })
		synctest.Wait()
		if f.eng.admit.Waiting("b") != 1 || f.eng.admit.Waiting("c") != 1 {
			t.Fatalf("waiting %d on b and %d on c; want 1 and 1: b no longer leads the round", f.eng.admit.Waiting("b"), f.eng.admit.Waiting("c"))
		}
		held[1].Release()
		wg.Wait()
		l.want(t, "a", "c")
		if code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		held[0].Release()
	})
}

func TestAnAccountThatTurnedTheCallAwayIsNotGroupedAgain(t *testing.T) {
	one, paced := admission.Limits{MaxConcurrency: 1}, admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, limitedAccounts(one, one, paced), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		held := hold(t, f, one, "a1", "a2")
		hold(t, f, paced, "a3")[0].Release()
		go func() {
			time.Sleep(time.Second)
			held[0].Release()
			time.Sleep(time.Second)
			held[1].Release()
		}()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a2")
		if skips := skipsOf(lastCallEnd(t, f), contract.SkipRPM); len(skips) != 1 || skips[0].Account != "a3" {
			t.Fatalf("rpm skips %+v, want one for a3", skips)
		}
	})
}

func TestAGrantedMateKeepsTheOrderOfTheRest(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		block := make(chan struct{})
		f := newFx(t, limitedAccounts(one, one, one), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				<-block
				return fail()
			}
			return nil
		}))
		defer f.stop()
		held := hold(t, f, one, "a1", "a2", "a3")
		var code int
		var wg sync.WaitGroup
		wg.Go(func() { code = f.serve(false).Code })
		synctest.Wait()
		held[2].Release()
		synctest.Wait()
		held[0].Release()
		held[1].Release()
		close(block)
		wg.Wait()
		l.want(t, "a3", "a1")
		if code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
	})
}

func TestAGrantedMateThatCannotExpressTheCallIsTheOneExcluded(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withTranslated, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: one},
				{ID: "a2", Adapter: "up2", Models: []string{"m"}, Limits: one},
			}
			f.translator.reqErr = &contract.Unsupported{Feature: "fake-feature"}
		}, scripted(&l, holding(nil)))
		defer f.stop()
		held := hold(t, f, one, "a1", "a2")
		var code int
		var wg sync.WaitGroup
		wg.Go(func() { code = f.serve(false).Code })
		synctest.Wait()
		held[1].Release()
		synctest.Wait()
		held[0].Release()
		wg.Wait()
		l.want(t, "a1")
		if code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
	})
}

type onLog struct {
	slog.Handler
	msg string
	do  func()
}

func (h onLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.do()
	}
	if err := h.Handler.Handle(ctx, r); err != nil {
		return fmt.Errorf("log: %w", err)
	}
	return nil
}

func (h onLog) WithAttrs(a []slog.Attr) slog.Handler {
	return onLog{Handler: h.Handler.WithAttrs(a), msg: h.msg, do: h.do}
}

func cancelOnLog(cancel func(), msg string) func(*fx) {
	return func(f *fx) {
		f.logWrap = func(h slog.Handler) slog.Handler {
			return onLog{Handler: h, msg: msg, do: func() {
				cancel()
				time.Sleep(time.Millisecond)
			}}
		}
	}
}

func TestACallerGoneWhenTheOnlyAccountTurnsTheCallAwayEndsAsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := newFx(t, noRetries, limitedAccounts(lim), cancelOnLog(cancel, "an attempt is not admitted: its account has no room for it; the next candidate is tried"))
		defer f.stop()
		defer hold(t, f, lim, "a1")[0].Release()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		if end := lastCallEnd(t, f); end.Stop != contract.CallStopCallerGone {
			t.Fatalf("stop %s, want caller_gone", end.Stop)
		}
	})
}

func TestAMateThatCannotBeBuiltWhileTheCallerLeavesEndsTheCallAsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		paced, one := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}, admission.Limits{MaxConcurrency: 1}
		f := newFx(t, noRetries, limitedAccounts(paced, one))
		defer f.stop()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var asked atomic.Int64
		f.ups[0].onProtocol = func() {
			if asked.Add(1) == 2 {
				cancel()
				time.Sleep(time.Millisecond)
				panic("protocol failed")
			}
		}
		hold(t, f, paced, "a1")[0].Release()
		p2 := hold(t, f, one, "a2")[0]
		var wg sync.WaitGroup
		req := f.req(body("m", false)).WithContext(ctx)
		wg.Go(func() { f.serveReq(req) })
		synctest.Wait()
		p2.Release()
		wg.Wait()
		if end := lastCallEnd(t, f); end.Stop != contract.CallStopCallerGone || f.eng.admit.Busy("a2") != 0 {
			t.Fatalf("stop %s with a2 busy %d, want caller_gone and the slot given back", end.Stop, f.eng.admit.Busy("a2"))
		}
	})
}

func TestAStallThatFallsOnTheQueueWaitEndsTheCallAsStalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := admission.Limits{MaxConcurrency: 1, QueueWait: 10*time.Minute + 50*time.Millisecond}
		p := executionExperiment()
		p.StallWindow = policyPtr(10 * time.Minute)
		f := newFx(t, withPolicy("p", p), limitedAccounts(lim))
		defer f.stop()
		defer hold(t, f, lim, "a1")[0].Release()
		f.serveReq(f.policyReq("p"))
		if end := lastCallEnd(t, f); end.Stop != contract.CallStopStalled || len(skipsOf(end, contract.SkipQueueWait)) != 0 {
			t.Fatalf("stop %s with skips %+v, want stalled and no queue_wait skip", end.Stop, end.Skips)
		}
	})
}

func TestACallerGoneWhileAnAdapterIsSkippedRecordsNoSkipForItsMate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := newFx(t, limitedAccounts(admission.Limits{}, admission.Limits{}), func(f *fx) { f.kind.retries = 1 }, cancelOnLog(cancel, "an attempt failed; the call goes on"),
			sendErr(&contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: time.Second}))
		defer f.stop()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		if end := lastCallEnd(t, f); end.Stop != contract.CallStopCallerGone || len(skipsOf(end, contract.SkipAdapterSkipped)) != 0 {
			t.Fatalf("stop %s with skips %+v, want caller_gone and no adapter_skipped after the caller left", end.Stop, end.Skips)
		}
	})
}

func TestACallerGoneInTheQueueOfAMateStillRecordsTheEarlierPaceRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		paced, one := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}, admission.Limits{MaxConcurrency: 1, QueueWait: 5 * time.Second}
		f := newFx(t, noRetries, limitedAccounts(paced, one))
		defer f.stop()
		hold(t, f, paced, "a1")[0].Release()
		defer hold(t, f, one, "a2")[0].Release()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		end := lastCallEnd(t, f)
		if skips := skipsOf(end, contract.SkipRPM); end.Stop != contract.CallStopCallerGone || len(skips) != 1 || skips[0].Account != "a1" {
			t.Fatalf("stop %s with skips %+v, want caller_gone and the rpm skip of a1", end.Stop, end.Skips)
		}
	})
}
