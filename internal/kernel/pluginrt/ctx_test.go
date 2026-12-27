package pluginrt

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestServices(t *testing.T) {
	var errs struct {
		undeclared, second  error
		undeclOK, missingOK bool
	}
	p1 := contract.Manifest{ID: "p1", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		errs.undeclared = c.Provide("other", 1)
		return wrap(c.Provide("svc", 1))
	}}
	p2 := contract.Manifest{ID: "p2", Slots: []string{}, Requires: []string{"svc"}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		errs.second = c.Provide("svc", 2)
		_, errs.undeclOK = c.Service("not.required")
		return nil
	}}
	rt := newRT(t, p1, p2)
	reconcile(t, rt, ent("p1", "{}"), ent("p2", "{}"))
	if errs.undeclared == nil {
		t.Error("providing an undeclared service: no error")
	}
	if errs.second == nil || !strings.Contains(errs.second.Error(), "p1") {
		t.Errorf("second provider: %v, want an error naming p1", errs.second)
	}
	if errs.undeclOK || runtimeCount(rt, "p2", hook.EventUndeclared) != 1 {
		t.Errorf("undeclared Service: ok=%v, count %d; want false, 1", errs.undeclOK, runtimeCount(rt, "p2", hook.EventUndeclared))
	}

	m := contract.Manifest{ID: "p3", Slots: []string{}, Requires: []string{"none"}, Apply: func(c contract.Ctx) error {
		_, errs.missingOK = c.Service("none")
		return nil
	}}
	if _, err := rt.apply(newBuilder(nil), m, nil); err != nil {
		t.Fatal(err)
	}
	if errs.missingOK {
		t.Error("a service no one provides: ok")
	}
}

func TestCtxAfterApply(t *testing.T) {
	var kept contract.Ctx
	var goTwice error
	p := contract.Manifest{ID: "p", Slots: []string{}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		kept = c
		run := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		if err := c.Go("t", run); err != nil {
			return wrap(err)
		}
		goTwice = c.Go("t", run)
		return nil
	}}
	q := contract.Manifest{ID: "q", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error { return c.Provide("svc", 1) }}
	rt := newRT(t, p, q)
	reconcile(t, rt, ent("q", "{}"), ent("p", "{}"))
	if goTwice == nil {
		t.Error("Go with a name twice: no error")
	}
	if err := kept.Provide("svc", 1); err == nil {
		t.Error("Provide after Apply: no error")
	}
	if err := kept.Go("t2", func(context.Context) error { return nil }); err == nil {
		t.Error("Go after Apply: no error")
	}
	if _, err := kept.Republisher(); err == nil {
		t.Error("Republisher after Apply: no error")
	}
	if _, err := kept.Registry().Strategy("late", &fakeStrat{}); err == nil {
		t.Error("registering after Apply: no error")
	}
	before := runtimeCount(rt, "p", hook.EventCtxAfterApply)
	kept.OnDispose(func() {})
	if _, ok := kept.Service("svc"); ok {
		t.Error("Service after Apply: ok")
	}
	if n := runtimeCount(rt, "p", hook.EventCtxAfterApply); n != before+2 {
		t.Errorf("after-Apply count went from %d to %d, want +2", before, n)
	}
	if strat(rt, "late") != "" {
		t.Error("a part registered after Apply is in the set")
	}
	reconcile(t, rt)
	settle(t, rt)
}

func TestCtxRace(t *testing.T) {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	p := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		started := make(chan struct{})
		wg.Go(func() {
			close(started)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				c.Service("svc")
				if i < 200 {
					if _, err := c.Registry().Strategy("s"+strconv.Itoa(i), &fakeStrat{}); err != nil && !errors.Is(err, errClosed) {
						t.Errorf("register %d: %v", i, err)
					}
				}
			}
		})
		<-started
		time.Sleep(time.Millisecond)
		return nil
	}}
	q := contract.Manifest{ID: "q", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error { return c.Provide("svc", 1) }}
	rt := newRT(t, p, q, stratPlugin("x", "x", nil, nil))
	var others sync.WaitGroup
	others.Go(func() {
		for i := range 50 {
			if err := rt.Reconcile([]Entry{ent("q", "{}"), ent("p", "{}"), ent("x", strconv.Itoa(i))}); err != nil {
				t.Error(err)
			}
		}
	})
	reconcile(t, rt, ent("q", "{}"), ent("p", "{}"), ent("x", "start"))
	others.Wait()
	close(stop)
	wg.Wait()
}

func TestCtxClosedConcurrent(t *testing.T) {
	gate := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var bad []string
	report := func(what string, refused bool) {
		if !refused {
			mu.Lock()
			bad = append(bad, what)
			mu.Unlock()
		}
	}
	p := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		undo, err := c.Registry().Strategy("s", &fakeStrat{tag: "p"})
		if err != nil {
			return wrap(err)
		}
		calls := []func(){
			func() { c.OnDispose(func() {}) },
			func() { report("Provide", c.Provide("x", 1) != nil) },
			func() { _, ok := c.Service("x"); report("Service", !ok) },
			func() { report("Go", c.Go("t", func(context.Context) error { return nil }) != nil) },
			func() { _, err := c.Republisher(); report("Republisher", err != nil) },
			func() {
				_, err := c.Registry().Strategy("late", &fakeStrat{})
				report("register", errors.Is(err, errClosed))
			},
			undo,
		}
		for _, f := range calls {
			wg.Go(func() { <-gate; f() })
		}
		return nil
	}}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "{}"))
	afterApply := runtimeCount(rt, "p", hook.EventCtxAfterApply)
	undoRunning := runtimeCount(rt, "p", hook.EventUndoWhileRunning)
	close(gate)
	wg.Wait()
	if len(bad) != 0 {
		t.Errorf("not refused after Apply: %v", bad)
	}
	if n := runtimeCount(rt, "p", hook.EventCtxAfterApply); n != afterApply+6 {
		t.Errorf("ctx_after_apply went from %d to %d, want +6", afterApply, n)
	}
	if n := runtimeCount(rt, "p", hook.EventUndoWhileRunning); n != undoRunning+1 {
		t.Errorf("undo_while_running went from %d to %d, want +1", undoRunning, n)
	}
	if strat(rt, "s") != "p" || strat(rt, "late") != "" {
		t.Error("the set changed after Apply")
	}
}

func TestOnDisposeNil(t *testing.T) {
	p := contract.Manifest{ID: "nil-cleanup-plugin", Slots: []string{}, Apply: func(c contract.Ctx) error {
		c.OnDispose(nil)
		return nil
	}}
	rt := newRT(t, p)
	if err := rt.Reconcile([]Entry{ent("nil-cleanup-plugin", "{}")}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	settle(t, rt)
	s := status(t, rt, "nil-cleanup-plugin")
	if s.State != contract.PluginFailed || !strings.Contains(s.Why, "nil-cleanup-plugin") {
		t.Errorf("state %s (%s), want failed naming the plugin", s.State, s.Why)
	}
	if n := runtimeCount(rt, "nil-cleanup-plugin", hook.EventDisposePanic); n != 0 {
		t.Errorf("dispose_panic = %d, want 0", n)
	}
}

func TestOnlyOne(t *testing.T) {
	r := contract.Route{Method: "POST", Path: "/x"}
	type onlyCase struct {
		slot string
		want string
		fn   func(reg contract.Registry) error
	}
	cases := map[string]onlyCase{
		"ingress route": {"ingress", "already taken", func(reg contract.Registry) error {
			return twice(func() error { _, err := reg.Ingress(r, fakeIngress{}); return wrap(err) })
		}},
		"cache": {"cache", "already taken", func(reg contract.Registry) error {
			return twice(func() error { _, err := reg.Cache(fakeCache{}); return wrap(err) })
		}},
		"store": {"store", "already taken", func(reg contract.Registry) error {
			return twice(func() error { _, err := reg.Store(fakeStore{}); return wrap(err) })
		}},
		"kind": {"kind", "already taken", func(reg contract.Registry) error {
			return twice(func() error { _, err := reg.Kind("k", fakeKind{}); return wrap(err) })
		}},
		"translator": {"translator", "already taken", func(reg contract.Registry) error {
			return twice(func() error { _, err := reg.Translator("p", "q", fakeTrans{}); return wrap(err) })
		}},
		"chain twice": {"auth", "already taken", func(reg contract.Registry) error {
			return twice(func() error { _, err := reg.Auth("p", fakeAuth{}); return wrap(err) })
		}},
		"chain as another": {"meter", "its own ID", func(reg contract.Registry) error {
			_, err := reg.Meter("someone-else", fakeMeter{})
			if err == nil || !strings.Contains(err.Error(), "its own ID") {
				return nil
			}
			return wrap(err)
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var regErr error
			p := contract.Manifest{ID: "p", Slots: []string{tc.slot}, Apply: func(c contract.Ctx) error {
				regErr = tc.fn(c.Registry())
				return nil
			}}
			rt := newRT(t, p)
			reconcile(t, rt, ent("p", "{}"))
			if regErr == nil || !strings.Contains(regErr.Error(), tc.want) {
				t.Errorf("registration error = %v, want one containing %q", regErr, tc.want)
			}
			if s := status(t, rt, "p"); s.State != contract.PluginFailed {
				t.Errorf("p is %s, want failed: a part it meant to hang is missing", s.State)
			}
		})
	}
}

func twice(f func() error) error {
	if err := f(); err != nil {
		return errors.New("first registration failed: " + err.Error())
	}
	return f()
}

func TestReplacementTakesSameRoute(t *testing.T) {
	r := contract.Route{Method: "POST", Path: "/x"}
	p := contract.Manifest{ID: "p", Slots: []string{"ingress"}, Apply: func(c contract.Ctx) error {
		_, err := c.Registry().Ingress(r, fakeIngress{})
		return wrap(err)
	}}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "1"))
	first := rt.cur.Load()
	reconcile(t, rt, ent("p", "2"))
	if s := status(t, rt, "p"); s.State != contract.PluginActive {
		t.Fatalf("p is %s (%s)", s.State, s.Why)
	}
	s, release := rt.Acquire()
	defer release()
	if s == first {
		t.Fatal("no new set")
	}
	if _, ok := s.Ingress(r); !ok {
		t.Error("route missing in the new set")
	}
}

func TestFailedApplyUndone(t *testing.T) {
	var n notes
	ran := make(chan struct{})
	p := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		if _, err := c.Registry().Strategy("s", &fakeStrat{tag: "p"}); err != nil {
			return wrap(err)
		}
		if err := c.Provide("svc", 1); err != nil {
			return wrap(err)
		}
		if err := c.Go("t", func(context.Context) error { close(ran); return nil }); err != nil {
			return wrap(err)
		}
		c.OnDispose(n.note("disposed"))
		return errors.New("no")
	}}
	rt := newRT(t, p, stratPlugin("x", "x", nil, nil))
	reconcile(t, rt, ent("p", "{}"), ent("x", "1"))
	s, release := rt.Acquire()
	if stratIn(s, "s") != "" {
		t.Error("the failed plugin's part is in the set")
	}
	if _, ok := s.services["svc"]; ok {
		t.Error("the failed plugin's service is in the set")
	}
	release()
	if got := n.get(); len(got) != 1 || got[0] != "disposed" {
		t.Errorf("cleanups %v, want [disposed]", got)
	}
	select {
	case <-ran:
		t.Error("the task ran")
	default:
	}
	if runtimeCount(rt, "p", hook.EventTaskStuck) != 0 || runtimeCount(rt, "p", hook.EventApplyFailed) != 1 {
		t.Error("counted a stuck task, or not the failed apply")
	}
}

func TestRepublishCannotRegisterWhatApplyRegistered(t *testing.T) {
	var rep contract.Republisher
	p := contract.Manifest{ID: "p", Slots: []string{"observer"}, Apply: func(c contract.Ctx) error {
		r, err := c.Republisher()
		rep = r
		if err != nil {
			return wrap(err)
		}
		_, err = c.Registry().Observer(c.ID(), nopObserver{})
		return wrap(err)
	}}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "{}"))
	err := rep.Republish(func(reg contract.Registry) error {
		_, err := reg.Observer("p", nopObserver{})
		return wrap(err)
	})
	if err == nil || !strings.Contains(err.Error(), "already taken") {
		t.Fatalf("Republish of a part the Apply registered: %v, want an error naming the taken key", err)
	}
	s, release := rt.Acquire()
	defer release()
	if len(s.Observers()) != 1 {
		t.Errorf("observers = %d, want the Apply's one kept", len(s.Observers()))
	}
}

func TestFailedApplyUnwindLeavesNothing(t *testing.T) {
	var n notes
	p := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		undo, err := c.Registry().Strategy("early", &fakeStrat{tag: "early"})
		if err != nil {
			return wrap(err)
		}
		c.OnDispose(func() {
			undo()
			if _, err := c.Registry().Strategy("late", &fakeStrat{tag: "late"}); err != nil {
				n.add("register: " + err.Error())
			}
			if err := c.Provide("svc", 1); err != nil {
				n.add("provide: " + err.Error())
			}
			c.OnDispose(n.note("late dispose"))
		})
		return errors.New("no")
	}}
	q := contract.Manifest{ID: "q", Slots: []string{}, Requires: []string{"svc"}, Apply: func(contract.Ctx) error { return nil }}
	rt := newRT(t, p, q)
	reconcile(t, rt, ent("p", "{}"), ent("q", "{}"))
	if got := strat(rt, "late"); got != "" {
		t.Error("a part registered while undoing a failed Apply is in the set")
	}
	if s := status(t, rt, "q"); s.State != contract.PluginPending {
		t.Errorf("q is %s: a service provided while undoing a failed Apply reached it", s.State)
	}
	if got := n.get(); len(got) != 1 || got[0] != "late dispose" {
		t.Errorf("notes %v, want the late OnDispose run", got)
	}
	if runtimeCount(rt, "p", hook.EventUndoWhileRunning) != 0 {
		t.Error("an Undo while undoing a failed Apply counted as one while running")
	}
}
