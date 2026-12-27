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
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestTaskStartsAfterPublish(t *testing.T) {
	ran := make(chan struct{})
	notYet := func(where string) {
		select {
		case <-ran:
			t.Errorf("the task ran %s", where)
		default:
		}
	}
	p1 := contract.Manifest{ID: "p1", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		if err := c.Go("t", func(context.Context) error { close(ran); return nil }); err != nil {
			return wrap(err)
		}
		notYet("during its Apply")
		return wrap(c.Provide("svc", 1))
	}}
	p2 := contract.Manifest{ID: "p2", Slots: []string{}, Requires: []string{"svc"}, Apply: func(contract.Ctx) error {
		notYet("before the set was published")
		return nil
	}}
	rt := newRT(t, p1, p2)
	reconcile(t, rt, ent("p1", "{}"), ent("p2", "{}"))
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("the task never ran")
	}
}

func TestTaskStoppedBeforeEarlierCleanup(t *testing.T) {
	var n notes
	p := contract.Manifest{ID: "p", Slots: []string{}, Apply: func(c contract.Ctx) error {
		c.OnDispose(n.note("dispose"))
		return c.Go("t", func(ctx context.Context) error {
			<-ctx.Done()
			n.add("task stopped")
			return ctx.Err()
		})
	}}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "{}"))
	reconcile(t, rt)
	settle(t, rt)
	if got := n.get(); !slices.Equal(got, []string{"task stopped", "dispose"}) {
		t.Errorf("order %v, want the task stopped, then dispose", got)
	}
	if runtimeCount(rt, "p", hook.EventTaskFailed) != 0 {
		t.Error("a task stopped as asked counted as failed")
	}
}

func TestTaskPanicAndError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		task := func(id string, run func(context.Context) error) contract.Manifest {
			return contract.Manifest{ID: id, Slots: []string{}, Apply: func(c contract.Ctx) error { return c.Go("t", run) }}
		}
		rt, lb := newRTLog(t,
			task("boom", func(context.Context) error { panic("task boom") }),
			task("fail", func(context.Context) error { return errors.New("task failed") }),
			stratPlugin("other", "s", nil, nil))
		reconcile(t, rt, ent("boom", "{}"), ent("fail", "{}"), ent("other", "1"))
		synctest.Wait()
		if runtimeCount(rt, "boom", hook.EventTaskPanic) != 1 || runtimeCount(rt, "fail", hook.EventTaskFailed) != 1 {
			t.Errorf("counts %v", rt.guard.Counts())
		}
		if !containsAll(lb.String(), "task boom", "task failed") {
			t.Errorf("not logged: %s", lb.String())
		}
		for id, want := range map[string]string{"boom": "task boom", "fail": "task failed"} {
			s := status(t, rt, id)
			if s.State != contract.PluginActive || s.Current == nil || len(s.Current.Tasks) != 1 {
				t.Fatalf("%s: %+v", id, s)
			}
			if ts := s.Current.Tasks[0]; ts.Running || !strings.Contains(ts.Err, want) {
				t.Errorf("%s task: %+v", id, ts)
			}
		}
		if strat(rt, "s") != "1" {
			t.Error("the other plugin is gone")
		}
	})
}

func TestTaskStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		var n notes
		p := contract.Manifest{ID: "p", Slots: []string{}, Apply: func(c contract.Ctx) error {
			c.OnDispose(n.note("dispose"))
			return wrap(c.Go("t", func(context.Context) error { <-gate; return nil }))
		}}
		rt, lb := newRTLog(t, p)
		reconcile(t, rt, ent("p", "{}"))
		reconcile(t, rt)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		settle(t, rt)
		if got := n.get(); !slices.Equal(got, []string{"dispose"}) {
			t.Errorf("after 10s the cleanup did %v, want it at the next item", got)
		}
		if runtimeCount(rt, "p", hook.EventTaskStuck) != 1 || !strings.Contains(lb.String(), "did not stop") {
			t.Error("the stuck task is not counted or logged")
		}
		s := status(t, rt, "p")
		if len(s.Retiring) != 1 || s.Retiring[0].Cleaning || len(s.Retiring[0].Tasks) != 1 ||
			!s.Retiring[0].Tasks[0].Stuck || !s.Retiring[0].Tasks[0].Running {
			t.Fatalf("status %+v, want the cleaned instance's task stuck and running", s.Retiring)
		}
		close(gate)
		synctest.Wait()
		if s := status(t, rt, "p"); len(s.Retiring) != 0 || s.State != contract.PluginDisposed {
			t.Errorf("after the task returned: %s, %+v; want disposed with nothing left", s.State, s.Retiring)
		}
	})
}

func TestCleanupStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		var n notes
		p := contract.Manifest{ID: "p", Slots: []string{}, Apply: func(c contract.Ctx) error {
			c.OnDispose(n.note("earlier"))
			c.OnDispose(func() { <-gate })
			return nil
		}}
		rt, lb := newRTLog(t, p)
		reconcile(t, rt, ent("p", "{}"))
		reconcile(t, rt)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		settle(t, rt)
		if got := n.get(); !slices.Equal(got, []string{"earlier"}) {
			t.Errorf("cleanups %v, want the earlier one run", got)
		}
		if runtimeCount(rt, "p", hook.EventDisposeStuck) != 1 || !strings.Contains(lb.String(), "cleanup did not return") {
			t.Error("the stuck cleanup is not counted or logged")
		}
		s := status(t, rt, "p")
		if len(s.Retiring) != 1 || s.Retiring[0].Cleaning || s.Retiring[0].StuckCleanups != 1 {
			t.Fatalf("status %+v, want the cleaned instance with one stuck cleanup", s.Retiring)
		}
		close(gate)
		synctest.Wait()
		if s := status(t, rt, "p"); len(s.Retiring) != 0 || s.State != contract.PluginDisposed {
			t.Errorf("after the cleanup returned: %s, %+v; want disposed with nothing left", s.State, s.Retiring)
		}
	})
}

type nilErr struct{ inner error }

func (e *nilErr) Error() string { return e.inner.Error() }

func (e *nilErr) Unwrap() error { return e.inner }

func TestTaskTypedNilError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failing := contract.Manifest{ID: "failing", Slots: []string{}, Apply: func(c contract.Ctx) error {
			return c.Go("t", func(context.Context) error { var e *nilErr; return e })
		}}
		stopping := contract.Manifest{ID: "stopping", Slots: []string{}, Apply: func(c contract.Ctx) error {
			return c.Go("t", func(ctx context.Context) error { <-ctx.Done(); var e *nilErr; return e })
		}}
		rt := newRT(t, failing, stopping)
		reconcile(t, rt, ent("failing", "{}"), ent("stopping", "{}"))
		synctest.Wait()
		s := status(t, rt, "failing")
		if s.Current == nil || s.Current.Tasks[0].Running || s.Current.Tasks[0].Err == "" {
			t.Errorf("failing task status %+v, want ended with an error", s.Current)
		}
		reconcile(t, rt)
		settle(t, rt)
		for _, id := range []string{"failing", "stopping"} {
			if n := runtimeCount(rt, id, hook.EventTaskPanic); n != 1 {
				t.Errorf("%s: task_panic = %d, want 1", id, n)
			}
		}
	})
}

func TestObserverHangingAfterCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		var calls atomic.Int32
		obs := funcObserver(func() {
			switch calls.Add(1) {
			case 1:
				time.Sleep(4 * time.Second)
			case 2:
				time.Sleep(2 * time.Second)
			default:
				<-gate
			}
		})
		p := contract.Manifest{ID: "p", Slots: []string{"observer"}, Apply: func(c contract.Ctx) error {
			_, err := c.Registry().Observer("p", obs)
			return wrap(err)
		}}
		rt := newRT(t, p)
		reconcile(t, rt, ent("p", "{}"))
		s, release := rt.Acquire()
		for range 3 {
			s.Observers()[0].Impl.Record(contract.Record{})
		}
		release()
		reconcile(t, rt)
		time.Sleep(11 * time.Second)
		synctest.Wait()
		settle(t, rt)
		st := status(t, rt, "p")
		if len(st.Retiring) != 1 || st.Retiring[0].ObserverCallsHanging != 1 {
			t.Errorf("status %+v, want the cleaned instance with one observer call hanging", st.Retiring)
		}
		close(gate)
		synctest.Wait()
		if st := status(t, rt, "p"); len(st.Retiring) != 0 {
			t.Errorf("after the call returned: %+v, want nothing left", st.Retiring)
		}
	})
}

type funcObserver func()

func (f funcObserver) ObserveRecord(context.Context, contract.Record) { f() }

func (funcObserver) ObserveEvent(context.Context, *contract.Call, *contract.Attempt, contract.Event) {
}
