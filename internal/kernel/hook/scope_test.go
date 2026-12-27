package hook_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestTwoLevelStop(t *testing.T) {
	g, _ := newGuard()
	scope := hook.NewCallScope(t.Context(), zeroTime)
	defer scope.End()

	first := scope.NewAttempt()
	first.StopWatchdog()

	v := g.Read(hook.Site{Method: hook.StreamNext, PluginID: "up"}, first.Stop(), fmt.Errorf("read: %w", first.Ctx().Err()))
	if v.Kind != hook.VerdictAttemptStopped || v.Failure == nil || v.Failure.Category != contract.Transient {
		t.Fatalf("first attempt: %v %+v, want the attempt ended Transient", v.Kind, v.Failure)
	}
	if _, ok := v.Outcome(); ok {
		t.Error("an attempt stop is not an outcome")
	}
	first.End()
	if scope.Ctx().Err() != nil {
		t.Fatal("the watchdog stopped the call")
	}

	second := scope.NewAttempt()
	defer second.End()
	v = g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "up"}, second.Stop(), &contract.Failure{Category: contract.Transient})
	if v.Kind != hook.VerdictFailure || v.Failure.Category != contract.Transient {
		t.Errorf("second attempt: %v, want a Transient failure", v.Kind)
	}
}

func TestDeadlineStopsAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := newGuard()
		scope := hook.NewCallScope(t.Context(), time.Now().Add(time.Second))
		defer scope.End()
		try := scope.NewAttempt()
		defer try.End()
		watched := scope.NewAttempt()
		defer watched.End()
		watched.StopWatchdog()

		<-try.Ctx().Done()
		var s *contract.Stopped
		if !errors.As(context.Cause(try.Ctx()), &s) || s.Reason != contract.StopDeadline {
			t.Fatalf("cause %v, want the deadline's Stopped", context.Cause(try.Ctx()))
		}
		for _, a := range []*hook.AttemptScope{try, watched} {
			v := g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "up"}, a.Stop(), errPlain)
			o, _ := v.Outcome()
			if v.Kind != hook.VerdictStopped || v.Reason != contract.StopDeadline || o.Kind != contract.OutcomeDeadline {
				t.Errorf("verdict %v %q, outcome %v; want stopped by deadline", v.Kind, v.Reason, o.Kind)
			}
		}
	})
}

func TestCallerGoneAndRetryBudget(t *testing.T) {
	g, _ := newGuard()
	req, cancel := context.WithCancel(t.Context())
	scope := hook.NewCallScope(req, zeroTime)
	defer scope.End()
	cancel()
	<-scope.Ctx().Done()
	scope.StopRetryBudget()
	v := g.Read(hook.Site{Method: hook.StreamErrorEvent, PluginID: "up"}, scope.Stop(), &contract.Failure{Category: contract.Transient})
	if o, _ := v.Outcome(); o.Kind != contract.OutcomeCanceled {
		t.Errorf("outcome %v, want canceled", o.Kind)
	}

	budget := hook.NewCallScope(t.Context(), zeroTime)
	defer budget.End()
	budget.StopRetryBudget()
	v = g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "up"}, budget.Stop(), errPlain)
	if o, _ := v.Outcome(); o.Kind != contract.OutcomeExhausted || o.Reason != contract.ReasonRetryExhausted {
		t.Errorf("outcome %v %q, want exhausted, retry_exhausted", o.Kind, o.Reason)
	}

	ended := hook.NewCallScope(t.Context(), zeroTime)
	ended.End()
	if s := ended.Stop(); s != (hook.Stop{}) {
		t.Errorf("an ended scope reads as stopped: %+v", s)
	}
}

func TestStopStalled(t *testing.T) {
	g, _ := newGuard()
	site := hook.Site{Method: hook.UpstreamSend, PluginID: "up"}

	stalled := hook.NewCallScope(t.Context(), zeroTime)
	defer stalled.End()
	stalled.StopStalled()
	if s := stalled.Stop(); s != (hook.Stop{Call: contract.StopStalled}) {
		t.Fatalf("stop %+v, want the call stopped as stalled", s)
	}
	v := g.Read(site, stalled.Stop(), errPlain)
	if o, ok := v.Outcome(); !ok || o.Kind != contract.OutcomeStalled || o.StatusCode() != http.StatusServiceUnavailable {
		t.Errorf("outcome %+v (%v), status %d, want stalled with 503", o, ok, o.StatusCode())
	}

	budget := hook.NewCallScope(t.Context(), zeroTime)
	defer budget.End()
	budget.StopRetryBudget()
	budget.StopStalled()
	if s := budget.Stop(); s.Call != contract.StopRetryBudget {
		t.Errorf("stop %+v, want the retry budget's, which came first", s)
	}
	later := hook.NewCallScope(t.Context(), zeroTime)
	defer later.End()
	later.StopStalled()
	later.StopRetryBudget()
	if s := later.Stop(); s.Call != contract.StopStalled {
		t.Errorf("stop %+v, want the stall's, which came first", s)
	}
}

func TestAfterHandOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := newGuard()
		req, cancel := context.WithCancel(t.Context())
		scope := hook.NewCallScope(req, zeroTime)
		defer scope.End()
		w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: &fakeIngress{}}, nil, &contract.Call{}, nil, nil)
		if v := w.OpenStream(); v.Kind != hook.VerdictOK {
			t.Fatalf("OpenStream: %v", v.Kind)
		}
		if v := w.WriteEvent(end); v.Kind != hook.VerdictOK {
			t.Fatalf("hand-over: %v", v.Kind)
		}
		cancel()
		synctest.Wait()
		if scope.Ctx().Err() != nil || scope.Stop() != (hook.Stop{}) {
			t.Fatalf("the call stopped after the hand-over: %v %+v", scope.Ctx().Err(), scope.Stop())
		}
		after, done := scope.AfterHandOverContext()
		defer done()
		if _, has := after.Deadline(); after.Err() != nil || !has {
			t.Errorf("after-hand-over context: err %v, deadline %v", after.Err(), has)
		}
		for _, m := range []hook.Method{hook.CacheStore, hook.SinkWrite, hook.MeterSettle} {
			v := g.Read(hook.Site{Method: m, PluginID: "p"}, scope.Stop(), errPlain)
			if v.Kind != hook.VerdictDegraded {
				t.Errorf("%v: verdict %v, want degraded", m, v.Kind)
			}
			if g.Counts()[hook.Key{Slot: m.Slot(), PluginID: "p", Event: hook.EventDegraded}] != 1 {
				t.Errorf("%v: not counted as degraded", m)
			}
		}
	})
}

func TestCallerLeavesDuringDeliveringWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := newGuard()
		req, cancel := context.WithCancel(t.Context())
		defer cancel()
		scope := hook.NewCallScope(req, zeroTime)
		defer scope.End()
		in := &fakeIngress{before: func() { cancel(); synctest.Wait() }, only: "Event:end"}
		w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: in}, nil, &contract.Call{}, nil, nil)
		if v := w.OpenStream(); v.Kind != hook.VerdictOK {
			t.Fatalf("OpenStream: %v", v.Kind)
		}
		if v := w.WriteEvent(contract.Event{Class: contract.EventEnd}); v.Kind != hook.VerdictOK {
			t.Fatalf("delivering write: %v", v.Kind)
		}
		if scope.Ctx().Err() == nil {
			t.Fatal("the caller's leaving did not reach the scope during the write; the test does not test the race")
		}
		if s := scope.Stop(); s != (hook.Stop{}) {
			t.Errorf("stop %+v after the hand-over, want none", s)
		}
		v := g.Read(hook.Site{Method: hook.StreamErrorEvent, PluginID: "up"}, scope.Stop(), failure(contract.Transient))
		if v.Kind != hook.VerdictFailure {
			t.Errorf("verdict %v %q, want the failure, not a caller gone", v.Kind, v.Reason)
		}
	})
}

func TestDeadlineBeforeHandOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, _ := newGuard()
		scope := hook.NewCallScope(t.Context(), time.Now().Add(time.Second))
		defer scope.End()
		try := scope.NewAttempt()
		defer try.End()
		time.Sleep(2 * time.Second)
		if scope.Stop().Call != contract.StopDeadline {
			t.Fatalf("stop %+v before the hand-over, want the deadline; the test does not test the case", scope.Stop())
		}
		w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: &fakeIngress{}}, nil, &contract.Call{}, nil, nil)
		if v := w.OpenStream(); v.Kind != hook.VerdictOK {
			t.Fatalf("OpenStream: %v", v.Kind)
		}
		if v := w.WriteEvent(contract.Event{Class: contract.EventEnd}); v.Kind != hook.VerdictOK {
			t.Fatalf("delivering write: %v", v.Kind)
		}
		if s := scope.Stop(); s != (hook.Stop{}) {
			t.Errorf("call stop %+v after the hand-over, want none", s)
		}
		if s := try.Stop(); s != (hook.Stop{}) {
			t.Errorf("attempt stop %+v after the hand-over, want none", s)
		}
	})
}

func TestDecodedDeadlineSetOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope := hook.NewCallScope(t.Context(), time.Time{})
		defer scope.End()
		before := scope.Ctx()
		deadline := time.Now().Add(time.Second)
		if !scope.SetDeadline(deadline) || scope.SetDeadline(deadline.Add(time.Second)) {
			t.Fatal("deadline was not set exactly once")
		}
		if got, ok := scope.Ctx().Deadline(); !ok || !got.Equal(deadline) {
			t.Fatalf("context deadline %v, %v", got, ok)
		}
		attempt := scope.NewAttempt()
		defer attempt.End()
		if got, ok := attempt.Ctx().Deadline(); !ok || !got.Equal(deadline) {
			t.Fatalf("attempt deadline %v, %v", got, ok)
		}
		<-attempt.Ctx().Done()
		if scope.Stop().Call != contract.StopDeadline || attempt.Stop().Call != contract.StopDeadline {
			t.Fatal("deadline lost stop reason")
		}
		if before.Err() != nil {
			t.Fatal("pre-decode context changed")
		}
	})
}

func TestDecodedDeadlinePreservesStops(t *testing.T) {
	for _, stop := range []string{"caller", "budget", "end"} {
		t.Run(stop, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				req, cancel := context.WithCancel(t.Context())
				defer cancel()
				scope := hook.NewCallScope(req, time.Time{})
				defer scope.End()
				want := contract.StopRetryBudget
				switch stop {
				case "caller":
					cancel()
					synctest.Wait()
					want = contract.StopCallerGone
				case "budget":
					scope.StopRetryBudget()
				case "end":
					scope.End()
					want = ""
				}
				if !scope.SetDeadline(time.Now().Add(time.Second)) {
					t.Fatal("deadline refused")
				}
				if got := scope.Stop().Call; got != want {
					t.Fatalf("stop %q, want %q", got, want)
				}
			})
		})
	}
}

func TestDecodedDeadlineCannotReplaceExplicitOrNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		explicit := hook.NewCallScope(t.Context(), time.Now().Add(time.Second))
		defer explicit.End()
		if explicit.SetDeadline(time.Now().Add(time.Hour)) {
			t.Fatal("explicit deadline replaced")
		}
		none := hook.NewCallScope(t.Context(), time.Time{})
		defer none.End()
		if !none.SetDeadline(time.Time{}) || none.SetDeadline(time.Now().Add(time.Hour)) {
			t.Fatal("explicit absence replaced")
		}
		attempt := none.NewAttempt()
		defer attempt.End()
		if _, ok := attempt.Ctx().Deadline(); ok {
			t.Fatal("absence installed a deadline")
		}
	})
}
