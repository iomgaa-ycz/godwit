package admission

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

type fixedDeadline struct {
	context.Context
	at time.Time
}

func (f fixedDeadline) Deadline() (time.Time, bool) { return f.at, true }

type cancelOnDeadline struct {
	context.Context
	cancel context.CancelFunc
	at     time.Time
}

func (c cancelOnDeadline) Deadline() (time.Time, bool) {
	c.cancel()
	return c.at, true
}

func TestRPMReservationNotBeforeDeadlineIsRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		left time.Duration
	}{
		{"the place is later than the deadline", at(10)},
		{"the place is exactly at the deadline", at(61)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tbl := New()
				lim := Limits{MaxConcurrency: 1, MaxRPM: 1}
				admitted(t, tbl, "a", lim).Release()
				ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(tc.left))
				defer cancel()
				rej, _ := rejected(t, start(ctx, tbl, "a", lim), "a request whose place is not before the deadline")
				if rej.Reason != ReasonRPM || rej.Account != "a" || rej.RetryAfter != at(61) || rej.DeadlineLeft != tc.left {
					t.Fatalf("got %+v, want rpm for a, retry after 61s, deadline left %v", rej, tc.left)
				}
				if got := len(tbl.sends["a"]); got != 1 {
					t.Fatalf("%d times counted, want 1: the refused reservation left none", got)
				}
				counts(t, tbl, "a", 0, 0)
			})
		})
	}
}

func TestRPMReservationBeforeDeadlineIsKept(t *testing.T) {
	t.Run("a place one nanosecond before the deadline is kept", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			base := time.Now()
			tbl := New()
			lim := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", lim).Release()
			ctx, cancel := context.WithDeadline(t.Context(), base.Add(at(61)+time.Nanosecond))
			defer cancel()
			ch := start(ctx, tbl, "a", lim)
			waiting(t, ch, "a request whose place is one nanosecond before the deadline")
			time.Sleep(at(61))
			synctest.Wait()
			r, ok := poll(ch)
			if !ok || r.err != nil || r.when.Sub(base) != at(61) {
				t.Fatalf("done=%v err=%v at %v, want admitted at 61s, one nanosecond before the deadline", ok, r.err, r.when.Sub(base))
			}
		})
	})

	t.Run("the wait ends before the deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			base := time.Now()
			tbl := New()
			lim := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", lim).Release()
			ctx, cancel := context.WithDeadline(t.Context(), base.Add(at(70)))
			defer cancel()
			ch := start(ctx, tbl, "a", lim)
			waiting(t, ch, "a request whose place is before the deadline")
			time.Sleep(at(61))
			synctest.Wait()
			r, ok := poll(ch)
			if !ok || r.err != nil || r.when.Sub(base) != at(61) {
				t.Fatalf("done=%v err=%v at %v, want admitted at 61s, before the deadline", ok, r.err, r.when.Sub(base))
			}
			if got := len(tbl.sends["a"]); got != 2 {
				t.Fatalf("%d times counted, want 2", got)
			}
		})
	})

	t.Run("an accepted wait ended by the scope gives the place back", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tbl := New()
			lim := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", lim).Release()
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(at(70)))
			defer cancel()
			wait, stop := context.WithCancel(ctx)
			ch := start(wait, tbl, "a", lim)
			waiting(t, ch, "a request waiting before the deadline")
			time.Sleep(at(10))
			stop()
			synctest.Wait()
			r, ok := poll(ch)
			var rej *Rejected
			if !ok || !errors.Is(r.err, context.Canceled) || errors.As(r.err, &rej) {
				t.Fatalf("done=%v err=%v, want the scope's cancellation, not a Rejected", ok, r.err)
			}
			if got := len(tbl.sends["a"]); got != 1 {
				t.Fatalf("%d times counted, want 1: the accepted place was given back", got)
			}
		})
	})
}

func TestRPMReservationWithoutDeadlineIsUnchanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl := New()
		lim := Limits{MaxRPM: 1}
		admitted(t, tbl, "a", lim).Release()
		ch := start(t.Context(), tbl, "a", lim)
		waiting(t, ch, "a request without a deadline")
		time.Sleep(at(61))
		synctest.Wait()
		r, ok := poll(ch)
		if !ok || r.err != nil || r.when.Sub(base) != at(61) {
			t.Fatalf("done=%v err=%v at %v, want admitted at 61s", ok, r.err, r.when.Sub(base))
		}
	})
}

func TestRPMDeadlineRejectionKeepsPlacesAndOrder(t *testing.T) {
	t.Run("a full minute stays as it was", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tbl := New()
			lim := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", lim).Release()
			before := slices.Clone(tbl.sends["a"])
			if tbl.Ready("a", lim) {
				t.Fatal("premise: a full minute is not ready before the refused reservation")
			}
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(at(10)))
			defer cancel()
			_, _ = rejected(t, start(ctx, tbl, "a", lim), "a request whose place is past the deadline")
			if tbl.Ready("a", lim) {
				t.Fatal("readiness changed by the refused reservation")
			}
			if after := tbl.sends["a"]; !slices.Equal(after, before) {
				t.Fatalf("places %v, want unchanged %v", after, before)
			}
			ch := start(t.Context(), tbl, "a", lim)
			waiting(t, ch, "the next request without a deadline")
			time.Sleep(at(61))
			synctest.Wait()
			r, ok := poll(ch)
			if !ok || r.err != nil || !r.when.Equal(before[0].Add(rpmSpan)) {
				t.Fatalf("done=%v err=%v at %v, want the same place as without the refused attempt", ok, r.err, r.when)
			}
		})
	})

	t.Run("ready stays true when the tail is in the future", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			base := time.Now()
			tbl := New()
			one := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", one).Release()
			queued := start(t.Context(), tbl, "a", one)
			waiting(t, queued, "a reservation that puts the tail in the future")
			roomy := Limits{MaxRPM: 5}
			ts := tbl.sends["a"]
			if len(ts) >= roomy.MaxRPM || !ts[len(ts)-1].After(base) {
				t.Fatal("premise: fewer places than the limit, but the tail is in the future")
			}
			if !tbl.Ready("a", roomy) {
				t.Fatal("premise: ready before the refused reservation")
			}
			before := slices.Clone(ts)
			ctx, cancel := context.WithDeadline(t.Context(), base.Add(at(10)))
			defer cancel()
			_, _ = rejected(t, start(ctx, tbl, "a", roomy), "a request whose place is past the deadline")
			if !tbl.Ready("a", roomy) {
				t.Fatal("the refused reservation changed readiness")
			}
			if after := tbl.sends["a"]; !slices.Equal(after, before) {
				t.Fatalf("places %v, want unchanged %v", after, before)
			}
			next := start(t.Context(), tbl, "a", roomy)
			time.Sleep(at(61))
			synctest.Wait()
			for i, ch := range []<-chan result{queued, next} {
				r, ok := poll(ch)
				if !ok || r.err != nil || r.when.Sub(base) != at(61) {
					t.Fatalf("request %d: done=%v err=%v at %v, want admitted at 61s", i, ok, r.err, r.when.Sub(base))
				}
			}
		})
	})
}

func TestRPMWaitLimitIsJudgedBeforeTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tbl := New()
		lim := Limits{MaxRPM: 1, QueueWait: at(5)}
		admitted(t, tbl, "a", lim).Release()
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(at(10)))
		defer cancel()
		rej, _ := rejected(t, start(ctx, tbl, "a", lim), "a request over the wait limit and past the deadline")
		if rej.Reason != ReasonRPM || rej.RetryAfter != at(61) || rej.DeadlineLeft != 0 {
			t.Fatalf("got %+v, want the wait-limit refusal with no deadline detail", rej)
		}
	})
}

func TestRPMDeadlineScopeStates(t *testing.T) {
	t.Run("the scope is already done at the entrance", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tbl := New()
			lim := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", lim).Release()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			r, ok := poll(start(ctx, tbl, "a", lim))
			var rej *Rejected
			if !ok || !errors.Is(r.err, context.Canceled) || errors.As(r.err, &rej) {
				t.Fatalf("done=%v err=%v, want the scope's end, not a Rejected", ok, r.err)
			}
			if got := len(tbl.sends["a"]); got != 1 {
				t.Fatalf("%d times counted, want 1", got)
			}
		})
	})

	t.Run("the scope ends as the deadline is read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tbl := New()
			lim := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", lim).Release()
			base, stop := context.WithCancel(context.Background())
			ctx := cancelOnDeadline{Context: base, cancel: stop, at: time.Now().Add(at(10))}
			r, ok := poll(start(ctx, tbl, "a", lim))
			var rej *Rejected
			if !ok || !errors.Is(r.err, context.Canceled) || errors.As(r.err, &rej) {
				t.Fatalf("done=%v err=%v, want the scope's end after the place was given back, not a Rejected", ok, r.err)
			}
			if got := len(tbl.sends["a"]); got != 1 {
				t.Fatalf("%d times counted, want 1: the accepted place was given back", got)
			}
		})
	})

	t.Run("the scope ends while queued for a slot", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tbl := New()
			lim := Limits{MaxConcurrency: 1, MaxRPM: 1}
			holder := admitted(t, tbl, "a", lim)
			defer holder.Release()
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(at(70)))
			defer cancel()
			wait, stop := context.WithCancel(ctx)
			ch := start(wait, tbl, "a", lim)
			counts(t, tbl, "a", 1, 1)
			stop()
			synctest.Wait()
			r, ok := poll(ch)
			var rej *Rejected
			if !ok || !errors.Is(r.err, context.Canceled) || errors.As(r.err, &rej) {
				t.Fatalf("done=%v err=%v, want the scope's end, not a Rejected", ok, r.err)
			}
			counts(t, tbl, "a", 1, 0)
		})
	})

	t.Run("a deadline not after now is not judged", func(t *testing.T) {
		t.Run("an empty table admits at once", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tbl := New()
				lim := Limits{MaxRPM: 1}
				base, stop := context.WithCancel(context.Background())
				defer stop()
				ctx := fixedDeadline{Context: base, at: time.Now()}
				p, err := tbl.Admit(ctx, "a", lim)
				if err != nil || p == nil {
					t.Fatalf("Admit err=%v, want an immediate success, not a Rejected", err)
				}
				p.Release()
				if got := len(tbl.sends["a"]); got != 1 {
					t.Fatalf("%d times counted, want 1: admitted in place, nothing given back", got)
				}
			})
		})

		t.Run("a future tail waits and the scope's end gives the place back", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tbl := New()
				lim := Limits{MaxRPM: 1}
				admitted(t, tbl, "a", lim).Release()
				base, stop := context.WithCancel(context.Background())
				ctx := fixedDeadline{Context: base, at: time.Now().Add(-time.Second)}
				ch := start(ctx, tbl, "a", lim)
				waiting(t, ch, "a request whose deadline is not after now")
				if got := len(tbl.sends["a"]); got != 2 {
					t.Fatalf("%d times counted, want 2: the reservation was accepted", got)
				}
				stop()
				synctest.Wait()
				r, ok := poll(ch)
				var rej *Rejected
				if !ok || !errors.Is(r.err, context.Canceled) || errors.As(r.err, &rej) {
					t.Fatalf("done=%v err=%v, want the scope's cancellation, not a Rejected", ok, r.err)
				}
				if got := len(tbl.sends["a"]); got != 1 {
					t.Fatalf("%d times counted, want 1: the accepted place was given back", got)
				}
			})
		})

		t.Run("the wait limit still refuses without the deadline detail", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tbl := New()
				lim := Limits{MaxRPM: 1, QueueWait: at(5)}
				admitted(t, tbl, "a", lim).Release()
				base, stop := context.WithCancel(context.Background())
				defer stop()
				ctx := fixedDeadline{Context: base, at: time.Now()}
				rej, _ := rejected(t, start(ctx, tbl, "a", lim), "a request over the wait limit")
				if rej.Reason != ReasonRPM || rej.DeadlineLeft != 0 {
					t.Fatalf("got %+v, want the wait-limit refusal with no deadline detail", rej)
				}
			})
		})
	})
}

func TestRPMDeadlineCancelKeepsLaterReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		base := time.Now()
		tbl := New()
		lim := Limits{MaxRPM: 2}
		admitted(t, tbl, "a", lim).Release()
		time.Sleep(at(2))
		admitted(t, tbl, "a", lim).Release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		front := start(ctx, tbl, "a", lim)
		waiting(t, front, "the earlier reservation")
		back := start(t.Context(), tbl, "a", lim)
		waiting(t, back, "the later reservation")
		cancel()
		synctest.Wait()
		r, ok := poll(front)
		if !ok || !errors.Is(r.err, context.Canceled) {
			t.Fatalf("the earlier reservation done=%v err=%v, want cancellation", ok, r.err)
		}
		time.Sleep(at(59))
		synctest.Wait()
		waiting(t, back, "the later reservation must not be moved earlier")
		time.Sleep(at(2))
		synctest.Wait()
		r, ok = poll(back)
		if !ok || r.err != nil || r.when.Sub(base) != at(63) {
			t.Fatalf("the later reservation done=%v err=%v at %v, want admitted at 63s, unmoved and with no leaked place", ok, r.err, r.when.Sub(base))
		}
	})
}

func TestRPMDeadlineUsesTheLimitsOfThisAdmission(t *testing.T) {
	t.Run("a lowered limit refuses what the old limit accepts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			base := time.Now()
			tbl := New()
			three := Limits{MaxRPM: 3}
			for range 2 {
				admitted(t, tbl, "a", three).Release()
				time.Sleep(at(2))
			}
			admitted(t, tbl, "a", three).Release()
			ctx, cancel := context.WithDeadline(t.Context(), base.Add(at(63)))
			defer cancel()
			accepted := start(ctx, tbl, "a", three)
			waiting(t, accepted, "a reservation accepted under the old limit")
			rej, _ := rejected(t, start(ctx, tbl, "a", Limits{MaxRPM: 1}), "a request admitted with the lowered limit")
			if rej.Reason != ReasonRPM || rej.RetryAfter != at(118) || rej.DeadlineLeft != at(59) {
				t.Fatalf("got %+v, want rpm, retry after 118s, deadline left 59s", rej)
			}
			if got := len(tbl.sends["a"]); got != 4 {
				t.Fatalf("%d times counted, want 4: the refused reservation left none", got)
			}
			time.Sleep(at(57))
			synctest.Wait()
			r, ok := poll(accepted)
			if !ok || r.err != nil || r.when.Sub(base) != at(61) {
				t.Fatalf("done=%v err=%v at %v, want the accepted wait admitted at 61s, unrevised", ok, r.err, r.when.Sub(base))
			}
		})
	})

	t.Run("a raised limit admits what the old limit refuses", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tbl := New()
			one := Limits{MaxRPM: 1}
			admitted(t, tbl, "a", one).Release()
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(at(10)))
			defer cancel()
			rej, _ := rejected(t, start(ctx, tbl, "a", one), "a request under the old limit")
			if rej.DeadlineLeft != at(10) {
				t.Fatalf("got %+v, want the deadline refusal under the old limit", rej)
			}
			p, err := tbl.Admit(ctx, "a", Limits{MaxRPM: 3})
			if err != nil || p == nil {
				t.Fatalf("Admit with the raised limit err=%v, want admitted at once with the same deadline", err)
			}
			p.Release()
			if got := len(tbl.sends["a"]); got != 2 {
				t.Fatalf("%d times counted, want 2: the old refusal left none, the raised limit added one", got)
			}
		})
	})
}
