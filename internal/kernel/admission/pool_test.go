package admission

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type pooled struct {
	permit *Permit
	k      int
	rejs   []*Rejected
	err    error
	when   time.Time
}

func startAny(ctx context.Context, tbl *Table, wants []Want, queueIn int) <-chan pooled {
	ch := make(chan pooled, 1)
	go func() {
		p, k, rejs, err := tbl.AdmitAny(ctx, wants, queueIn)
		ch <- pooled{permit: p, k: k, rejs: rejs, err: err, when: time.Now()}
	}()
	synctest.Wait()
	return ch
}

func pollAny(ch <-chan pooled) (pooled, bool) {
	select {
	case r := <-ch:
		return r, true
	default:
		return pooled{}, false
	}
}

func grantedAny(t *testing.T, ch <-chan pooled, k int, what string) pooled {
	t.Helper()
	r, ok := pollAny(ch)
	if !ok || r.err != nil || r.k != k {
		t.Fatalf("%s: done=%v k=%d err=%v, want admitted on want %d", what, ok, r.k, r.err, k)
	}
	return r
}

func waitingAny(t *testing.T, ch <-chan pooled, what string) {
	t.Helper()
	if r, ok := pollAny(ch); ok {
		t.Fatalf("%s should be waiting, but it ended: k=%d err=%v", what, r.k, r.err)
	}
}

func TestPoolWaitTakesTheFirstLaneThatFrees(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", lim)
		holderB := admitted(t, tbl, "b", lim)
		ch := startAny(t.Context(), tbl, []Want{{"a", lim}, {"b", lim}}, 2)
		waitingAny(t, ch, "the call waiting on a and b")
		counts(t, tbl, "a", 1, 1)
		counts(t, tbl, "b", 1, 1)

		holderB.Release()
		synctest.Wait()
		grantedAny(t, ch, 1, "the call after b was given back")
		counts(t, tbl, "a", 1, 0)
		counts(t, tbl, "b", 1, 0)
	})
}

func TestPoolWaitPrefersAnOpenSlotWithRoomInTheMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		rpm, one := Limits{MaxRPM: 1, QueueWait: 2 * time.Minute}, Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", rpm)
		r := grantedAny(t, startAny(t.Context(), tbl, []Want{{"a", rpm}, {"b", one}}, 2), 1, "the call with a's minute used")
		if len(tbl.sends["a"]) != 1 {
			t.Fatalf("a's minute holds %d sends, want 1: b was taken", len(tbl.sends["a"]))
		}
		counts(t, tbl, "b", 1, 0)
		r.permit.Release()
	})
}

func TestPoolWaitPacesAnOpenSlotBeforeItQueues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		tbl := New()
		one, rpm := Limits{MaxConcurrency: 1}, Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 2 * time.Minute}
		admitted(t, tbl, "a", one)
		first := admitted(t, tbl, "b", rpm)
		first.Release()
		ch := startAny(t.Context(), tbl, []Want{{"a", one}, {"b", rpm}}, 2)
		waitingAny(t, ch, "the call pacing b's minute")
		counts(t, tbl, "a", 1, 0)
		counts(t, tbl, "b", 1, 0)

		time.Sleep(61 * time.Second)
		synctest.Wait()
		r := grantedAny(t, ch, 1, "the call when b's minute frees")
		if got := r.when.Sub(begin); got != 61*time.Second {
			t.Fatalf("admitted after %v, want 61s", got)
		}
	})
}

func TestQueueLimitsAddUpAcrossAPool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, short := New(), Limits{MaxConcurrency: 1, QueueLimit: 1}
		wants := []Want{{"a", short}, {"b", short}, {"c", short}}
		var holders []*Permit
		for _, w := range wants {
			holders = append(holders, admitted(t, tbl, w.ID, short))
		}
		var calls []<-chan pooled
		for range 3 {
			calls = append(calls, startAny(t.Context(), tbl, wants, 3))
		}
		r, ok := pollAny(startAny(t.Context(), tbl, wants, 3))
		var rej *Rejected
		if !ok || !errors.As(r.err, &rej) || rej.Account != "c" || rej.Reason != ReasonQueueFull || r.rejs[0] == nil || r.rejs[1] == nil {
			t.Fatalf("the fourth call: done=%v err=%v rejections %+v, want queue_full for all three", ok, r.err, r.rejs)
		}
		counts(t, tbl, "a", 1, 3)
		for i, h := range holders {
			h.Release()
			synctest.Wait()
			grantedAny(t, calls[i], i, "a waiting call")
		}
	})
}

func TestHomeIsGivenBackWhenItsWaiterLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, short := New(), Limits{MaxConcurrency: 1, QueueLimit: 1, QueueWait: 5 * time.Second}
		holder := admitted(t, tbl, "a", short)
		first := start(t.Context(), tbl, "a", short)
		if rej, _ := rejected(t, start(t.Context(), tbl, "a", short), "a call with a's home taken"); rej.Reason != ReasonQueueFull {
			t.Fatalf("a call with a's home taken: %s, want queue_full", rej.Reason)
		}
		holder.Release()
		synctest.Wait()
		granted(t, first, "the call at home")
		waiting(t, start(t.Context(), tbl, "a", short), "a call after the home was given back on grant")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		waiting(t, start(ctx, tbl, "a", short), "a call after the home was given back on time out")
		cancel()
		synctest.Wait()
		waiting(t, start(t.Context(), tbl, "a", short), "a call after the home was given back on cancel")
	})
}

func TestHomeRemovedLeavesTheWaiterOnTheOtherQueues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, short := New(), Limits{MaxConcurrency: 1, QueueLimit: 1}
		admitted(t, tbl, "a", short)
		holderB := admitted(t, tbl, "b", short)
		ch := startAny(t.Context(), tbl, []Want{{"a", short}, {"b", short}}, 2)
		tbl.Retain([]string{"b"})
		later := start(t.Context(), tbl, "b", short)
		waiting(t, later, "a call homing on b")
		counts(t, tbl, "b", 1, 2)
		holderB.Release()
		synctest.Wait()
		grantedAny(t, ch, 1, "the call that lost its home").permit.Release()
		synctest.Wait()
		granted(t, later, "the call at home on b")
	})
}

func TestLoweredQueueLimitKeepsItsWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, two, one := New(), Limits{MaxConcurrency: 1, QueueLimit: 2}, Limits{MaxConcurrency: 1, QueueLimit: 1}
		holder := admitted(t, tbl, "a", two)
		first, second := start(t.Context(), tbl, "a", two), start(t.Context(), tbl, "a", two)
		if rej, _ := rejected(t, start(t.Context(), tbl, "a", one), "a call after the limit was lowered"); rej.Reason != ReasonQueueFull {
			t.Fatalf("a call after the limit was lowered: %s, want queue_full", rej.Reason)
		}
		counts(t, tbl, "a", 1, 2)
		holder.Release()
		synctest.Wait()
		granted(t, first, "the first waiter")
		waiting(t, second, "the second waiter")
		if rej, _ := rejected(t, start(t.Context(), tbl, "a", one), "a call while one waiter is still at home"); rej.Reason != ReasonQueueFull {
			t.Fatalf("a call while one waiter is still at home: %s, want queue_full", rej.Reason)
		}
	})
}

func TestPoolLeavesNoLaneForAnAccountItDidNotTake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		grantedAny(t, startAny(t.Context(), tbl, []Want{{"a", lim}, {"b", lim}, {"c", lim}}, 3), 0, "the call with every slot open").permit.Release()
		if len(tbl.lanes) != 0 {
			t.Fatalf("%d lanes stay, want none", len(tbl.lanes))
		}
	})
}

func TestPoolWaitTimeOutSkipsARemovedLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1, QueueWait: 2 * time.Second}
		admitted(t, tbl, "a", lim)
		admitted(t, tbl, "b", lim)
		ch := startAny(t.Context(), tbl, []Want{{"a", lim}, {"b", lim}}, 2)
		tbl.Retain([]string{"b"})
		time.Sleep(2 * time.Second)
		synctest.Wait()
		r, ok := pollAny(ch)
		if !ok || r.rejs[0] != nil || r.rejs[1] == nil || r.rejs[1].Reason != ReasonQueueWait {
			t.Fatalf("done=%v rejections %+v, want queue_wait for b only", ok, r.rejs)
		}
	})
}

func TestPoolWaitIsBoundedByTheLongestQueueWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		tbl := New()
		two, five := Limits{MaxConcurrency: 1, QueueWait: 2 * time.Second}, Limits{MaxConcurrency: 1, QueueWait: 5 * time.Second}
		admitted(t, tbl, "a", two)
		admitted(t, tbl, "b", five)
		ch := startAny(t.Context(), tbl, []Want{{"a", two}, {"b", five}}, 2)

		time.Sleep(5*time.Second - time.Nanosecond)
		synctest.Wait()
		waitingAny(t, ch, "the call before the longer wait is up")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		r, ok := pollAny(ch)
		if !ok || r.when.Sub(begin) != 5*time.Second || r.rejs[0] == nil || r.rejs[1] == nil || r.rejs[0].Reason != ReasonQueueWait || r.rejs[1].Reason != ReasonQueueWait {
			t.Fatalf("done=%v after %v rejections %+v, want queue_wait for both at 5s", ok, r.when.Sub(begin), r.rejs)
		}
		counts(t, tbl, "a", 1, 0)
		counts(t, tbl, "b", 1, 0)
	})
}

func TestPoolWaitWithAnUnboundedLaneHasNoEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		two, open := Limits{MaxConcurrency: 1, QueueWait: 2 * time.Second}, Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", two)
		holderB := admitted(t, tbl, "b", open)
		ch := startAny(t.Context(), tbl, []Want{{"a", two}, {"b", open}}, 2)
		time.Sleep(time.Hour)
		synctest.Wait()
		waitingAny(t, ch, "the call with an unbounded lane")
		holderB.Release()
		synctest.Wait()
		grantedAny(t, ch, 1, "the call after b was given back")
	})
}

func TestPoolWaitAloneQueuesOnTheFirstOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		holderA := admitted(t, tbl, "a", lim)
		holderB := admitted(t, tbl, "b", lim)
		ch := startAny(t.Context(), tbl, []Want{{"a", lim}, {"b", lim}}, 1)
		counts(t, tbl, "a", 1, 1)
		counts(t, tbl, "b", 1, 0)

		holderB.Release()
		synctest.Wait()
		waitingAny(t, ch, "the call waiting on a alone after b frees")
		counts(t, tbl, "b", 0, 0)
		holderA.Release()
		synctest.Wait()
		grantedAny(t, ch, 0, "the call after a was given back")
	})
}

func TestPoolWaiterLeavesEveryQueueWhenItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		holderA := admitted(t, tbl, "a", lim)
		admitted(t, tbl, "b", lim)
		ctx, cancel := context.WithCancel(t.Context())
		ch := startAny(ctx, tbl, []Want{{"a", lim}, {"b", lim}}, 2)
		cancel()
		synctest.Wait()
		r, ok := pollAny(ch)
		if !ok || !errors.Is(r.err, context.Canceled) {
			t.Fatalf("done=%v err=%v, want context.Canceled", ok, r.err)
		}
		counts(t, tbl, "a", 1, 0)
		counts(t, tbl, "b", 1, 0)
		holderA.Release()
		counts(t, tbl, "a", 0, 0)
	})
}

func TestRetainLeavesAPoolWaiterOnTheLanesThatStay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", lim)
		holderB := admitted(t, tbl, "b", lim)
		ch := startAny(t.Context(), tbl, []Want{{"a", lim}, {"b", lim}}, 2)

		tbl.Retain([]string{"b"})
		synctest.Wait()
		waitingAny(t, ch, "the call that still has b")
		counts(t, tbl, "b", 1, 1)
		holderB.Release()
		synctest.Wait()
		grantedAny(t, ch, 1, "the call after b was given back")

		other := startAny(t.Context(), tbl, []Want{{"b", lim}, {"c", lim}}, 2)
		grantedAny(t, other, 1, "a call with c free")
		admitted(t, tbl, "d", lim)
		last := startAny(t.Context(), tbl, []Want{{"b", lim}, {"c", lim}, {"d", lim}}, 3)
		tbl.Retain(nil)
		synctest.Wait()
		r, ok := pollAny(last)
		var rej *Rejected
		if !ok || !errors.As(r.err, &rej) || rej.Reason != ReasonRemoved {
			t.Fatalf("done=%v err=%v, want removed once no lane stays", ok, r.err)
		}
		for i, x := range r.rejs {
			if x == nil || x.Reason != ReasonRemoved {
				t.Fatalf("rejection %d is %+v, want removed for every lane", i, x)
			}
		}
	})
}

func TestPoolNeverExceedsALimitUnderLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		ids := []string{"a", "b", "c"}
		lims := map[string]Limits{"a": {MaxConcurrency: 1}, "b": {MaxConcurrency: 2}, "c": {MaxConcurrency: 3}}
		var mu sync.Mutex
		cur, peak := map[string]int{}, map[string]int{}
		var done int
		var wg sync.WaitGroup
		for n := range 60 {
			wg.Go(func() {
				var wants []Want
				for x := range 1 + n%len(ids) {
					id := ids[(n/len(ids)+x)%len(ids)]
					wants = append(wants, Want{id, lims[id]})
				}
				p, k, _, err := tbl.AdmitAny(t.Context(), wants, len(wants))
				if err != nil {
					t.Error(err)
					return
				}
				id := wants[k].ID
				mu.Lock()
				cur[id]++
				peak[id] = max(peak[id], cur[id])
				mu.Unlock()
				time.Sleep(time.Duration(1+n%4) * time.Second)
				mu.Lock()
				cur[id]--
				done++
				mu.Unlock()
				p.Release()
			})
		}
		wg.Wait()
		for _, id := range ids {
			if peak[id] > lims[id].MaxConcurrency {
				t.Errorf("%s peaked at %d, over its limit %d", id, peak[id], lims[id].MaxConcurrency)
			}
			counts(t, tbl, id, 0, 0)
		}
		if done != 60 {
			t.Fatalf("done=%d, want 60", done)
		}
	})
}

func TestPoolWaitAsksTheRestWhenAPaceIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		one, paced := Limits{MaxConcurrency: 1}, Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}
		holderA := admitted(t, tbl, "a", one)
		admitted(t, tbl, "b", paced).Release()
		ch := startAny(t.Context(), tbl, []Want{{"a", one}, {"b", paced}}, 2)
		counts(t, tbl, "a", 1, 1)
		counts(t, tbl, "b", 0, 0)
		holderA.Release()
		synctest.Wait()
		r := grantedAny(t, ch, 0, "the call waiting on a")
		if len(r.rejs) != 2 || r.rejs[0] != nil || r.rejs[1] == nil || r.rejs[1].Reason != ReasonRPM {
			t.Fatalf("rejections %+v, want rpm for b only", r.rejs)
		}
	})
}

func TestPoolWaitNamesTheLastRefusalInGroupOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		short, paced := Limits{MaxConcurrency: 1, QueueLimit: 1}, Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: time.Second}
		admitted(t, tbl, "a", short)
		waiting(t, start(t.Context(), tbl, "a", short), "the one at home in a's queue")
		holderB := admitted(t, tbl, "b", paced)
		ch := startAny(t.Context(), tbl, []Want{{"a", short}, {"b", paced}}, 2)
		holderB.Release()
		synctest.Wait()
		r, ok := pollAny(ch)
		var rej *Rejected
		if !ok || !errors.As(r.err, &rej) || rej.Account != "b" || rej.Reason != ReasonRPM {
			t.Fatalf("done=%v err=%v, want rpm for b", ok, r.err)
		}
		if len(r.rejs) != 2 || r.rejs[0] == nil || r.rejs[0].Reason != ReasonQueueFull || r.rejs[1] == nil || r.rejs[1].Reason != ReasonRPM {
			t.Fatalf("rejections %+v, want queue_full for a and rpm for b", r.rejs)
		}
		counts(t, tbl, "b", 0, 0)
	})
}

func TestAPassOverDropsTheQueueWaitOfTheAccountThatTurnedTheCallAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		paced, one := Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 5 * time.Second}, Limits{MaxConcurrency: 1}
		holderA, holderB := admitted(t, tbl, "a", paced), admitted(t, tbl, "b", one)
		timing := &Timing{}
		ch := make(chan pooled, 1)
		go func() {
			p, k, rejs, err := tbl.AdmitAny(t.Context(), []Want{{"a", paced}, {"b", one}}, 1, timing)
			ch <- pooled{permit: p, k: k, rejs: rejs, err: err}
		}()
		synctest.Wait()
		holderB.Release()
		time.Sleep(2 * time.Second)
		holderA.Release()
		synctest.Wait()
		grantedAny(t, ch, 1, "the kept call a let through and then turned away")
		if !timing.QueueStart.IsZero() || timing.QueueWait != 0 {
			t.Errorf("queue start %v, wait %v, want none: b took the call at once, and the wait on a stays a's", timing.QueueStart, timing.QueueWait)
		}
	})
}

func TestAKeptAccountThatTurnsTheCallAwayLeavesTheRestWaitingTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		kept, one := Limits{MaxConcurrency: 2, MaxRPM: 1, QueueWait: time.Second}, Limits{MaxConcurrency: 1}
		admitted(t, tbl, "a", kept)
		admitted(t, tbl, "b", one)
		admitted(t, tbl, "c", one)
		ch := startAny(t.Context(), tbl, []Want{{"a", kept}, {"b", one}, {"c", one}}, 1)
		waitingAny(t, ch, "the kept call a turned away")
		if tbl.Waiting("b") != 1 || tbl.Waiting("c") != 1 {
			t.Errorf("waiting b %d c %d, want 1 and 1: with the kept account out, the rest wait as an ordinary group", tbl.Waiting("b"), tbl.Waiting("c"))
		}
	})
}

func TestPoolWaitTimeOutRacingTheRemovalOfTheLastLaneEndsAsRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 32 {
			tbl, lim := New(), Limits{MaxConcurrency: 1, QueueWait: time.Second}
			admitted(t, tbl, "a", lim)
			admitted(t, tbl, "b", lim)
			ch := startAny(t.Context(), tbl, []Want{{"a", lim}, {"b", lim}}, 2)
			time.Sleep(time.Second / 2)
			tbl.Retain([]string{"b"})
			time.Sleep(time.Second / 2)
			tbl.Retain(nil)
			synctest.Wait()
			r := <-ch
			a, b := r.rejs[0], r.rejs[1]
			removed := a != nil && b != nil && a.Reason == ReasonRemoved && b.Reason == ReasonRemoved
			timedOut := a == nil && b != nil && b.Reason == ReasonQueueWait
			if r.k != -1 || !removed && !timedOut {
				t.Fatalf("k %d, rejections %v and %v, want both removed, or only b timed out", r.k, a, b)
			}
		}
	})
}

func TestPoolWaitWhoseDeadlineIsTheQueueWaitIsEndedByTheCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl, lim := New(), Limits{MaxConcurrency: 1, QueueWait: time.Second}
		admitted(t, tbl, "a", lim)
		for range 32 {
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(time.Second))
			ch := startAny(ctx, tbl, []Want{{"a", lim}}, 1)
			time.Sleep(time.Second)
			synctest.Wait()
			r, ok := pollAny(ch)
			cancel()
			if !ok || r.rejs != nil || !errors.Is(r.err, context.DeadlineExceeded) {
				t.Fatalf("done=%v rejections %+v err %v, want the end of the caller's deadline and no rejection", ok, r.rejs, r.err)
			}
		}
	})
}
