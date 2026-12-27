package pluginrt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestStopWaitsForCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n notes
		var rep contract.Republisher
		rt := newRT(t, stratPlugin("x", "s", nil, &n), livePlugin("r", &rep, nil, nil))
		reconcile(t, rt, ent("x", "1"), ent("r", "{}"))
		before := gen(rt)
		_, release := rt.Acquire()

		done := make(chan error, 1)
		go func() { done <- rt.Stop(context.Background()) }()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("Stop returned (%v) with a call in flight", err)
		default:
		}
		if got := n.get(); len(got) != 0 {
			t.Fatalf("cleaned with a call in flight: %v", got)
		}
		if g := gen(rt); g != before+1 {
			t.Errorf("gen %d after Stop, want %d", g, before+1)
		}
		if strat(rt, "s") != "" || strat(rt, "fixed") != "" {
			t.Error("parts in the set after Stop")
		}

		release()
		if err := <-done; err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if got := n.get(); !slices.Equal(got, []string{"x:1"}) {
			t.Errorf("cleaned: %v, want [x:1]", got)
		}
		if s := status(t, rt, "x"); s.State != contract.PluginDisposed {
			t.Errorf("x after Stop: %s, want disposed", s.State)
		}

		if err := rt.Reconcile([]Entry{ent("x", "2")}); !errors.Is(err, errStopped) {
			t.Errorf("Reconcile after Stop: %v", err)
		}
		if err := rep.Republish(only("z")); !errors.Is(err, errStopped) {
			t.Errorf("Republish after Stop: %v", err)
		}

		if err := rt.Stop(context.Background()); err != nil {
			t.Errorf("second Stop: %v", err)
		}
		if g := gen(rt); g != before+1 {
			t.Errorf("gen %d after a second Stop, want %d", g, before+1)
		}
	})
}

func TestStopTimesOutOnCallInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := newRT(t, stratPlugin("x", "s", nil, nil))
		reconcile(t, rt, ent("x", "1"))
		_, release := rt.Acquire()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := rt.Stop(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Stop: %v, want the deadline", err)
		}
		if !strings.Contains(err.Error(), "x (generation 1: 1 calls in flight)") {
			t.Errorf("Stop's error does not name x and its call: %v", err)
		}
		release()
		if err := rt.Stop(context.Background()); err != nil {
			t.Errorf("Stop after release: %v", err)
		}
	})
}

func TestStopDuringSlowApply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n notes
		var taskRan atomic.Bool
		started, gate := make(chan struct{}), make(chan struct{})
		slow := contract.Manifest{ID: "slow", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
			c.OnDispose(n.note("slow"))
			if err := c.Go("t", func(ctx context.Context) error {
				taskRan.Store(true)
				<-ctx.Done()
				return ctx.Err()
			}); err != nil {
				return wrap(err)
			}
			_, err := c.Registry().Strategy("slow", &fakeStrat{tag: "slow"})
			close(started)
			<-gate
			return wrap(err)
		}}
		rt := newRT(t, stratPlugin("x", "s", nil, &n), slow)
		reconcile(t, rt, ent("x", "1"))

		recErr := make(chan error, 1)
		go func() { recErr <- rt.Reconcile([]Entry{ent("x", "1"), ent("slow", "{}")}) }()
		<-started
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := rt.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Stop during a slow Apply: %v, want the deadline", err)
		}
		if g := gen(rt); g != 1 {
			t.Errorf("gen %d while the swap lock is held, want 1", g)
		}

		close(gate)
		if err := <-recErr; !errors.Is(err, errStopped) {
			t.Errorf("the Reconcile Stop overtook: %v", err)
		}
		if g := gen(rt); g != 1 || strat(rt, "slow") != "" {
			t.Errorf("gen %d with slow %q: the Reconcile published", g, strat(rt, "slow"))
		}
		settle(t, rt)
		if got := n.get(); !slices.Equal(got, []string{"slow"}) {
			t.Errorf("cleaned after the unpublished Reconcile: %v, want [slow]", got)
		}
		if taskRan.Load() {
			t.Error("the unpublished instance's task ran")
		}

		if err := rt.Stop(context.Background()); err != nil {
			t.Fatalf("second Stop: %v", err)
		}
		if g := gen(rt); g != 2 || strat(rt, "s") != "" {
			t.Errorf("gen %d with s %q after the second Stop, want an empty generation 2", g, strat(rt, "s"))
		}
		if got := n.get(); !slices.Equal(got, []string{"slow", "x:1"}) {
			t.Errorf("cleaned: %v, want [slow x:1]", got)
		}
	})
}
