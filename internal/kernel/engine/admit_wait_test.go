package engine

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestQueueWaitCountsTowardsTheStall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, cooldownLimit(5*time.Second), limitedAccounts(admission.Limits{MaxConcurrency: 1}), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				<-hold
				return nil
			}
			return pushedFor(5 * time.Second)
		}))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		wg.Go(func() { time.Sleep(200 * time.Second); close(hold) })
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := time.AfterFunc(400*time.Second, cancel)
		defer guard.Stop()
		start := time.Now()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		elapsed := time.Since(start)
		wg.Wait()
		if elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want just past 300 seconds", elapsed)
		}
		if n := len(l.sent()); n != 22 {
			t.Fatalf("%d sends, want 22", n)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestQueueWaitStaysUnproductiveWhenTheAttemptThatFollowsFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, func(f *fx) { f.kind.roundWaitMax, f.kind.retries = 60*time.Second, 100 },
			limitedAccounts(admission.Limits{MaxConcurrency: 1}), scripted(&l, func(n int, _ string) error {
				if n == 1 {
					<-hold
					return nil
				}
				return &contract.Failure{Category: contract.Transient, Status: 503, RetryAfter: 50 * time.Second}
			}))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		start := time.Now()
		var elapsed time.Duration
		wg.Go(func() { f.serve(false); elapsed = time.Since(start) })
		time.Sleep(200 * time.Second)
		close(hold)
		wg.Wait()
		if elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want just past 300 seconds", elapsed)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestQueueTimerIsForWhatIsLeftOfTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, func(f *fx) { f.kind.roundWaitMax = 100 * time.Second }, limitedAccounts(admission.Limits{MaxConcurrency: 1}),
			scripted(&l, func(n int, _ string) error {
				switch n {
				case 1:
					return &contract.Failure{Category: contract.Transient, Status: 503, RetryAfter: 100 * time.Second}
				case 2:
					<-hold
				}
				return nil
			}))
		defer f.stop()
		var wg sync.WaitGroup
		start := time.Now()
		var elapsed time.Duration
		wg.Go(func() { f.serve(false); elapsed = time.Since(start) })
		time.Sleep(time.Second)
		f.callFor(&wg, "oa1")
		synctest.Wait()
		time.Sleep(500 * time.Second)
		close(hold)
		wg.Wait()
		if elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want just past 300 seconds", elapsed)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestQueuedCallIsGivenUpAsStalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		start := time.Now()
		var rec int
		wg.Go(func() { rec = f.serve(false).Code })
		time.Sleep(300 * time.Second)
		synctest.Wait()
		if f.eng.admit.Waiting("a1") != 1 {
			t.Fatalf("%d waiting at second 300, want the call still in the queue", f.eng.admit.Waiting("a1"))
		}
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		if got := time.Since(start); got != 300*time.Second+50*time.Millisecond {
			t.Fatalf("now %v", got)
		}
		if f.eng.admit.Waiting("a1") != 0 || f.eng.admit.Busy("a1") != 1 {
			t.Fatalf("waiting %d, busy %d at 300.05 seconds; want the call out of the queue and the holder in its slot",
				f.eng.admit.Waiting("a1"), f.eng.admit.Busy("a1"))
		}
		close(hold)
		wg.Wait()
		if rec != http.StatusServiceUnavailable || f.count(SlotEngine, "", EventStalled) != 1 {
			t.Fatalf("status %d, %d stalls counted; want 503 and 1", rec, f.count(SlotEngine, "", EventStalled))
		}
		l.want(t, "a1")
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestQueuedCallIsKeptWhileTheModelSucceeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, withDirect, func(f *fx) { f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1} },
			scripted(&l, holding(map[int]chan struct{}{1: hold})))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "m2")
		synctest.Wait()
		f.directCalls(&wg, "m", 250*time.Second, time.Hour, 250*time.Second)
		var rec int
		wg.Go(func() { rec = f.serve(false).Code })
		time.Sleep(301 * time.Second)
		synctest.Wait()
		if f.eng.admit.Waiting("a1") != 1 || f.count(SlotEngine, "", EventStalled) != 0 {
			t.Fatalf("at second 301, %d waiting and %d stalls; want the call in the queue", f.eng.admit.Waiting("a1"),
				f.count(SlotEngine, "", EventStalled))
		}
		time.Sleep(99 * time.Second)
		close(hold)
		wg.Wait()
		if rec != http.StatusOK {
			t.Fatalf("status %d, want the call let go and answered", rec)
		}
		l.want(t, "a1", "t1", "a1")
	})
}
