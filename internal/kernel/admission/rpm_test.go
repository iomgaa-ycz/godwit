package admission

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func at(s int) time.Duration { return time.Duration(s) * time.Second }

func TestRPMReservesTheNextPlaceInTheMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl, lim := New(), Limits{MaxRPM: 3}
		for i := range 3 {
			admitted(t, tbl, "a", lim)
			if i < 2 {
				time.Sleep(at(1))
			}
		}
		time.Sleep(at(1))
		var queue []<-chan result
		for range 5 {
			queue = append(queue, start(t.Context(), tbl, "a", lim))
		}
		for _, ch := range queue {
			waiting(t, ch, "a request waiting for its place in the minute")
		}
		rej, _ := rejected(t, start(t.Context(), tbl, "a", lim), "the 9th request")
		if rej.Reason != ReasonRPM || rej.RetryAfter != at(121) || rej.Account != "a" {
			t.Fatalf("got %+v, want rpm for a, retry after 121s", rej)
		}
		if got := len(tbl.sends["a"]); got != 8 {
			t.Fatalf("%d times counted, want 8 (0 1 2 61 62 63 122 123): the turned-away request left none", got)
		}

		time.Sleep(at(121))
		synctest.Wait()
		for i, want := range []int{61, 62, 63, 122, 123} {
			r, ok := poll(queue[i])
			if !ok || r.err != nil || r.when.Sub(base) != at(want) {
				t.Fatalf("request %d: done=%v err=%v at %v, want admitted at %v", i+4, ok, r.err, r.when.Sub(base), at(want))
			}
		}
	})
}

func TestRPMTimeIsDroppedAtSixtyOneSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxRPM: 1}
		admitted(t, tbl, "a", lim)
		time.Sleep(at(61) - time.Nanosecond)
		if tbl.Ready("a", lim) {
			t.Fatal("ready one nanosecond before the send is 61 seconds old")
		}
		time.Sleep(time.Nanosecond)
		if !tbl.Ready("a", lim) {
			t.Fatal("not ready when the send is 61 seconds old")
		}
		admitted(t, tbl, "a", lim)
		if got := len(tbl.sends["a"]); got != 1 {
			t.Fatalf("%d times counted, want 1: the old one was dropped", got)
		}
	})
}

func TestRPMWaitIsBoundedByQueueWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl := New()
		admitted(t, tbl, "a", Limits{MaxRPM: 1})

		short := Limits{MaxRPM: 1, QueueWait: at(5)}
		rej, _ := rejected(t, start(t.Context(), tbl, "a", short), "a request that waits 5s at most")
		if rej.Reason != ReasonRPM || rej.RetryAfter != at(61) {
			t.Fatalf("got %+v, want rpm, retry after 61s", rej)
		}

		exact := Limits{MaxRPM: 1, QueueWait: at(61)}
		ch := start(t.Context(), tbl, "a", exact)
		waiting(t, ch, "a request that waits exactly as long as it may")

		long := Limits{MaxRPM: 1, QueueWait: at(600)}
		rej, _ = rejected(t, start(t.Context(), tbl, "a", long), "a request that waits 10 minutes at most")
		if rej.Reason != ReasonRPM || rej.RetryAfter != at(122) {
			t.Fatalf("got %+v, want rpm, retry after 122s", rej)
		}

		time.Sleep(at(61))
		synctest.Wait()
		if r, ok := poll(ch); !ok || r.err != nil || r.when.Sub(base) != at(61) {
			t.Fatalf("done=%v err=%v at %v, want admitted at 61s", ok, r.err, r.when.Sub(base))
		}
	})
}

func TestRPMPlaceIsGivenBackWhenContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl, lim := New(), Limits{MaxRPM: 1}
		admitted(t, tbl, "a", lim)
		ctx, cancel := context.WithCancel(t.Context())
		leaver := start(ctx, tbl, "a", lim)
		time.Sleep(at(10))
		cancel()
		synctest.Wait()
		if r, ok := poll(leaver); !ok || !errors.Is(r.err, context.Canceled) {
			t.Fatalf("done=%v err=%v, want context.Canceled", ok, r.err)
		}
		if got := len(tbl.sends["a"]); got != 1 {
			t.Fatalf("%d times counted, want 1", got)
		}

		next := start(t.Context(), tbl, "a", lim)
		time.Sleep(at(51))
		synctest.Wait()
		if r, ok := poll(next); !ok || r.err != nil || r.when.Sub(base) != at(61) {
			t.Fatalf("done=%v err=%v at %v, want admitted at 61s", ok, r.err, r.when.Sub(base))
		}
	})
}

func TestWithdrawGivesThePlaceBackAndReleaseDoesNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl, lim := New(), Limits{MaxConcurrency: 1, MaxRPM: 1}
		first := admitted(t, tbl, "a", lim)
		first.Withdraw()
		counts(t, tbl, "a", 0, 0)
		if got := len(tbl.sends["a"]); got != 0 {
			t.Fatalf("%d times counted after Withdraw, want 0", got)
		}

		second := admitted(t, tbl, "a", lim)
		first.Withdraw()
		if got := len(tbl.sends["a"]); got != 1 {
			t.Fatalf("%d times counted after a second Withdraw, want the other request's 1", got)
		}
		second.Release()
		if got := len(tbl.sends["a"]); got != 1 {
			t.Fatalf("%d times counted after Release, want 1", got)
		}

		third := start(t.Context(), tbl, "a", lim)
		waiting(t, third, "a request after a send that was released")
		time.Sleep(at(61))
		synctest.Wait()
		if r, ok := poll(third); !ok || r.err != nil || r.when.Sub(base) != at(61) {
			t.Fatalf("done=%v err=%v at %v, want admitted at 61s", ok, r.err, r.when.Sub(base))
		}
	})
}

func TestWithdrawLeavesTheMinuteFreeForTheFirstInTheQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1, MaxRPM: 1}
		holder := admitted(t, tbl, "a", lim)
		next := start(t.Context(), tbl, "a", lim)
		counts(t, tbl, "a", 1, 1)
		time.Sleep(at(10))
		wake := time.Now()

		holder.Withdraw()
		synctest.Wait()
		r, ok := poll(next)
		if !ok || r.err != nil || !r.when.Equal(wake) {
			t.Fatalf("next request done=%v err=%v at +%v, want admitted at once", ok, r.err, r.when.Sub(wake))
		}
	})
}

func TestWithdrawNeverHandsTheSlotOnBeforeTheMinuteIsFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lim := Limits{MaxConcurrency: 1, MaxRPM: 1}
		for round := range 200 {
			tbl := New()
			holder := admitted(t, tbl, "a", lim)
			mine := &waiter{ready: make(chan struct{})}
			tbl.mu.Lock()
			tbl.lanes["a"].queue = append(tbl.lanes["a"].queue, mine)
			tbl.mu.Unlock()

			go holder.Withdraw()
			for letGo := false; !letGo; {
				select {
				case <-mine.ready:
					letGo = true
				default:
				}
			}
			tbl.mu.Lock()
			counted := slices.ContainsFunc(tbl.sends["a"], holder.at.Equal)
			tbl.mu.Unlock()
			if counted {
				t.Fatalf("round %d: the slot was handed on while the withdrawn place was still counted", round)
			}
			synctest.Wait()
		}
	})
}

func TestRPMRaisedLimitKeepsTheOrderOfArrival(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl := New()
		one, three := Limits{MaxRPM: 1}, Limits{MaxRPM: 3}
		admitted(t, tbl, "a", one)
		second := start(t.Context(), tbl, "a", one)
		time.Sleep(at(2))
		third := start(t.Context(), tbl, "a", one)
		fourth := start(t.Context(), tbl, "a", three)

		time.Sleep(at(121))
		synctest.Wait()
		var got []int
		for _, ch := range []<-chan result{second, third, fourth} {
			r, ok := poll(ch)
			if !ok || r.err != nil {
				t.Fatalf("done=%v err=%v", ok, r.err)
			}
			got = append(got, int(r.when.Sub(base)/time.Second))
		}
		if want := []int{61, 122, 122}; !slices.Equal(got, want) {
			t.Fatalf("sent at seconds %v, want %v", got, want)
		}
	})
}

func TestRPMRaisedLimitNeverSendsMoreThanTheNewLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl := New()
		var results []<-chan result
		for _, req := range []struct{ second, limit int }{
			{0, 1}, {0, 1}, {2, 3}, {63, 3}, {83, 3}, {103, 3}, {105, 3}, {125, 3}, {127, 3},
		} {
			time.Sleep(time.Until(base.Add(at(req.second))))
			results = append(results, start(t.Context(), tbl, "a", Limits{MaxRPM: req.limit}))
		}
		time.Sleep(time.Until(base.Add(at(184))))
		synctest.Wait()

		var sent []int
		for _, ch := range results {
			r, ok := poll(ch)
			if !ok || r.err != nil {
				t.Fatalf("done=%v err=%v", ok, r.err)
			}
			sent = append(sent, int(r.when.Sub(base)/time.Second))
		}
		if want := []int{0, 61, 61, 63, 122, 122, 124, 183, 183}; !slices.Equal(sent, want) {
			t.Fatalf("sent at seconds %v, want %v", sent, want)
		}

		for _, end := range sent {
			n := 0
			for _, s := range sent {
				if s > end-61 && s <= end && s >= 2 {
					n++
				}
			}
			if n > 3 {
				t.Fatalf("%d sends in the 61 seconds up to second %d, want at most 3: %v", n, end, sent)
			}
		}
	})
}

func TestRPMReserveCutsTheOldTimesItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl, lim := New(), Limits{MaxRPM: 1}
		admitted(t, tbl, "a", lim)
		time.Sleep(at(100))
		admitted(t, tbl, "a", lim)
		if got := len(tbl.sends["a"]); got != 1 {
			t.Fatalf("%d times counted, want 1: the one from second 0 is cut", got)
		}
		ch := start(t.Context(), tbl, "a", lim)
		waiting(t, ch, "the third request")
		time.Sleep(at(61))
		synctest.Wait()
		if r, ok := poll(ch); !ok || r.err != nil || r.when.Sub(base) != at(161) {
			t.Fatalf("done=%v err=%v at %v, want admitted at 161s", ok, r.err, r.when.Sub(base))
		}
	})
}

func TestSlotAndMinuteTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		lim := Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: at(5)}
		first := admitted(t, tbl, "a", lim)
		first.Release()
		if rej, _ := rejected(t, start(t.Context(), tbl, "a", lim), "a request with a slot and no place in the minute"); rej.Reason != ReasonRPM {
			t.Fatalf("got %+v, want rpm", rej)
		}
		counts(t, tbl, "a", 0, 0)

		ctx, cancel := context.WithCancel(t.Context())
		long := Limits{MaxConcurrency: 1, MaxRPM: 1}
		gone := start(ctx, tbl, "a", long)
		counts(t, tbl, "a", 1, 0)
		cancel()
		synctest.Wait()
		if r, ok := poll(gone); !ok || !errors.Is(r.err, context.Canceled) {
			t.Fatalf("done=%v err=%v, want context.Canceled", ok, r.err)
		}
		counts(t, tbl, "a", 0, 0)

		roomy := Limits{MaxConcurrency: 1, MaxRPM: 10}
		holder := admitted(t, tbl, "b", roomy)
		queued := start(t.Context(), tbl, "b", roomy)
		if got := len(tbl.sends["b"]); got != 1 {
			t.Fatalf("%d times counted for b while one waits for the slot, want the holder's 1", got)
		}
		holder.Release()
		synctest.Wait()
		granted(t, queued, "the request that got the slot")
		if got := len(tbl.sends["b"]); got != 2 {
			t.Fatalf("%d times counted for b, want 2", got)
		}
	})
}
