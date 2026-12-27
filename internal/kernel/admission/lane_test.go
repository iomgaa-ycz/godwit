package admission

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestLaneQueuesTheRequestsOverTheLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 2}
		first := admitted(t, tbl, "a", lim)
		admitted(t, tbl, "a", lim)
		third := start(t.Context(), tbl, "a", lim)
		waiting(t, third, "the third request")
		counts(t, tbl, "a", 2, 1)

		first.Release()
		synctest.Wait()
		granted(t, third, "the third request after one was given back")
		counts(t, tbl, "a", 2, 0)
	})
}

func TestLaneLetsTheQueueGoInTheOrderItCame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		holder := admitted(t, tbl, "a", lim)
		var queue []<-chan result
		for range 4 {
			queue = append(queue, start(t.Context(), tbl, "a", lim))
		}
		counts(t, tbl, "a", 1, 4)

		for i := range queue {
			holder.Release()
			synctest.Wait()
			for j, ch := range queue {
				if j > i {
					waiting(t, ch, "a later request")
				}
			}
			holder = granted(t, queue[i], "the next request in line")
			counts(t, tbl, "a", 1, len(queue)-1-i)
		}
	})
}

func TestQueueLimitTurnsTheNextAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1, QueueLimit: 1}
		admitted(t, tbl, "a", lim)
		waiting(t, start(t.Context(), tbl, "a", lim), "the one in the queue")

		rej, _ := rejected(t, start(t.Context(), tbl, "a", lim), "the second in the queue")
		if rej.Reason != ReasonQueueFull || rej.RetryAfter != time.Second || rej.Account != "a" {
			t.Fatalf("got %+v, want queue_full for a, retry after 1s", rej)
		}
		counts(t, tbl, "a", 1, 1)
	})
}

func TestQueueWaitTurnsARequestAwayWhenItIsUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		tbl, lim := New(), Limits{MaxConcurrency: 1, QueueWait: 5 * time.Second}
		holder := admitted(t, tbl, "a", lim)
		ch := start(t.Context(), tbl, "a", lim)

		time.Sleep(5*time.Second - time.Nanosecond)
		synctest.Wait()
		waiting(t, ch, "the request one nanosecond before its wait is up")

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		rej, when := rejected(t, ch, "the request whose wait is up")
		if rej.Reason != ReasonQueueWait || rej.RetryAfter != time.Second {
			t.Fatalf("got %+v, want queue_wait, retry after 1s", rej)
		}
		if got := when.Sub(begin); got != 5*time.Second {
			t.Fatalf("turned away after %v, want exactly 5s", got)
		}

		counts(t, tbl, "a", 1, 0)
		holder.Release()
		counts(t, tbl, "a", 0, 0)
	})
}

func TestQueuedRequestLeavesWhenItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		holder := admitted(t, tbl, "a", lim)
		ctx, cancel := context.WithCancel(t.Context())
		leaver := start(ctx, tbl, "a", lim)
		behind := start(t.Context(), tbl, "a", lim)
		counts(t, tbl, "a", 1, 2)

		cancel()
		synctest.Wait()
		r, ok := poll(leaver)
		var rej *Rejected
		if !ok || !errors.Is(r.err, context.Canceled) || errors.As(r.err, &rej) {
			t.Fatalf("the request whose context ended: done=%v err=%v, want context.Canceled and not Rejected", ok, r.err)
		}
		counts(t, tbl, "a", 1, 1)

		holder.Release()
		synctest.Wait()
		granted(t, behind, "the request that moved up")
		counts(t, tbl, "a", 1, 0)
	})
}

func TestSlotGivenToARequestThatGivesUpGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		holder := admitted(t, tbl, "a", lim)
		ctx, cancel := context.WithCancel(t.Context())
		leaver := start(ctx, tbl, "a", lim)
		next := start(t.Context(), tbl, "a", lim)

		tbl.mu.Lock()
		cancel()
		holder.giveSlotBack()
		tbl.mu.Unlock()
		synctest.Wait()

		if r, ok := poll(leaver); !ok || !errors.Is(r.err, context.Canceled) {
			t.Fatalf("the request that gave up: done=%v err=%v, want context.Canceled", ok, r.err)
		}

		granted(t, next, "the request behind the one that gave up")
		counts(t, tbl, "a", 1, 0)
	})
}

func TestSlotIsGivenBackOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 2}
		p := admitted(t, tbl, "a", lim)
		admitted(t, tbl, "a", lim)
		p.Release()
		p.Release()
		p.Withdraw()
		counts(t, tbl, "a", 1, 0)

		admitted(t, tbl, "a", lim)
		waiting(t, start(t.Context(), tbl, "a", lim), "the request over the limit")
		counts(t, tbl, "a", 2, 1)

		var none *Permit
		none.Release()
		none.Withdraw()
	})
}

func TestIdleLaneIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", lim).Release()
		if len(tbl.lanes) != 0 {
			t.Fatalf("%d lanes left after the only slot was given back, want 0", len(tbl.lanes))
		}
	})
}

func TestRaisedLimitLetsTheQueueGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, one := New(), Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", one)
		w1 := start(t.Context(), tbl, "a", one)
		w2 := start(t.Context(), tbl, "a", one)
		counts(t, tbl, "a", 1, 2)

		four := Limits{MaxConcurrency: 4}
		newcomer := start(t.Context(), tbl, "a", four)
		granted(t, w1, "the first waiting")
		granted(t, w2, "the second waiting")
		granted(t, newcomer, "the request that raised the limit")
		counts(t, tbl, "a", 4, 0)
	})
}

func TestRaisedLimitFillsBeforeTheNewcomerTakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, one := New(), Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", one)
		w1 := start(t.Context(), tbl, "a", one)
		w2 := start(t.Context(), tbl, "a", one)

		newcomer := start(t.Context(), tbl, "a", Limits{MaxConcurrency: 3})
		granted(t, w1, "the first waiting")
		granted(t, w2, "the second waiting")
		waiting(t, newcomer, "the request that raised the limit to exactly what is held")
		counts(t, tbl, "a", 3, 1)
	})
}

func TestLoweredLimitLeavesHoldersAndHoldsTheNewcomers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, three := New(), Limits{MaxConcurrency: 3}
		p1 := admitted(t, tbl, "a", three)
		p2 := admitted(t, tbl, "a", three)
		p3 := admitted(t, tbl, "a", three)

		newcomer := start(t.Context(), tbl, "a", Limits{MaxConcurrency: 1})
		waiting(t, newcomer, "the newcomer under the lowered limit")
		counts(t, tbl, "a", 3, 1)

		p1.Release()
		p2.Release()
		synctest.Wait()
		waiting(t, newcomer, "the newcomer while one still holds a slot")
		p3.Release()
		synctest.Wait()
		granted(t, newcomer, "the newcomer when the last holder is gone")
	})
}

func TestLimitLiftedLetsTheQueueGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		admitted(t, tbl, "a", Limits{MaxConcurrency: 1})
		w := start(t.Context(), tbl, "a", Limits{MaxConcurrency: 1})
		p := admitted(t, tbl, "a", Limits{})
		granted(t, w, "the one waiting")
		if p.ln != nil {
			t.Fatal("a request with no limit took a slot")
		}
	})
}

func TestAdmitOfACallThatIsOverTakesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := tbl.Admit(ctx, "a", Limits{MaxConcurrency: 1, MaxRPM: 1})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		counts(t, tbl, "a", 0, 0)
		if len(tbl.sends) != 0 {
			t.Fatalf("a place in the minute was counted: %v", tbl.sends)
		}
	})
}

func TestRetainTurnsTheQueueOfARemovedAccountAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1, MaxRPM: 5}
		holderA := admitted(t, tbl, "a", lim)
		admitted(t, tbl, "b", lim)
		waitA := start(t.Context(), tbl, "a", lim)
		waitB := start(t.Context(), tbl, "b", lim)
		counts(t, tbl, "a", 1, 1)

		tbl.Retain([]string{"b"})
		synctest.Wait()
		rej, _ := rejected(t, waitA, "the request waiting on the removed account")
		if rej.Reason != ReasonRemoved || rej.Account != "a" {
			t.Fatalf("got %+v, want removed for a", rej)
		}
		counts(t, tbl, "a", 0, 0)
		counts(t, tbl, "b", 1, 1)
		waiting(t, waitB, "the request waiting on the account that stays")
		if _, ok := tbl.sends["a"]; ok || len(tbl.sends["b"]) != 1 {
			t.Fatalf("send times after Retain: %v, want only b's", tbl.sends)
		}

		holderA.Release()
		counts(t, tbl, "a", 0, 0)
		counts(t, tbl, "b", 1, 1)
	})
}

func TestReadyOnlyReadsAndTellsWhetherARequestWouldGoAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		if !tbl.Ready("a", lim) {
			t.Fatal("a fresh account is not ready")
		}
		p := admitted(t, tbl, "a", lim)
		if tbl.Ready("a", lim) {
			t.Fatal("a full lane is ready")
		}
		if !tbl.Ready("a", Limits{MaxConcurrency: 2}) || !tbl.Ready("a", Limits{}) {
			t.Fatal("a lane with room under the limit given, or none, is not ready")
		}
		if !tbl.Ready("b", lim) {
			t.Fatal("another account is not ready")
		}
		counts(t, tbl, "a", 1, 0)

		waiting(t, start(t.Context(), tbl, "a", lim), "the waiter")
		if tbl.Ready("a", Limits{MaxConcurrency: 2}) {
			t.Fatal("a lane with a queue is ready")
		}
		p.Release()
	})
}

func TestLaneNeverExceedsItsLimitUnderLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 3}
		var mu sync.Mutex
		var cur, peak, done int
		var wg sync.WaitGroup
		for range 40 {
			wg.Go(func() {
				p, err := tbl.Admit(t.Context(), "a", lim)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				cur++
				peak = max(peak, cur)
				mu.Unlock()
				time.Sleep(time.Second)
				mu.Lock()
				cur--
				done++
				mu.Unlock()
				p.Release()
			})
		}
		wg.Wait()

		if peak != 3 || done != 40 {
			t.Fatalf("peak=%d done=%d, want 3 and 40", peak, done)
		}
		counts(t, tbl, "a", 0, 0)
	})
}
