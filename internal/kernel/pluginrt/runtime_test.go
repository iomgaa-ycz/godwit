package pluginrt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestReconcileMagpie(t *testing.T) {
	for _, order := range [][]string{{"a", "b", "bad", "boom", "wait"}, {"b", "a", "wait", "bad", "boom"}} {
		t.Run(strings.Join(order, ","), func(t *testing.T) {
			var n notes
			ms := []contract.Manifest{
				{ID: "a", Slots: []string{}, Requires: []string{"svc.b"}, Apply: func(c contract.Ctx) error {
					if v, ok := c.Service("svc.b"); !ok || v != "b" {
						t.Errorf("a got %v, %v", v, ok)
					}
					c.OnDispose(n.note("a.1"))
					c.OnDispose(n.note("a.2"))
					return nil
				}},
				{ID: "b", Slots: []string{}, Provides: []string{"svc.b"}, Apply: func(c contract.Ctx) error {
					if err := c.Provide("svc.b", "b"); err != nil {
						return wrap(err)
					}
					c.OnDispose(n.note("b"))
					return nil
				}},
				{ID: "bad", Slots: []string{}, Apply: func(c contract.Ctx) error { c.OnDispose(n.note("bad")); return errors.New("no") }},
				{ID: "boom", Slots: []string{}, Apply: func(c contract.Ctx) error { c.OnDispose(n.note("boom")); panic("boom") }},
				{ID: "wait", Slots: []string{}, Requires: []string{"svc.none"}, Apply: func(contract.Ctx) error { return nil }},
			}
			rt := newRT(t, ms...)
			var all []Entry
			for _, id := range order {
				all = append(all, ent(id, "{}"))
			}
			reconcile(t, rt, all...)
			want := map[string]contract.PluginState{
				"a": contract.PluginActive, "b": contract.PluginActive, "bad": contract.PluginFailed,
				"boom": contract.PluginFailed, "wait": contract.PluginPending,
			}
			for _, s := range rt.Statuses() {
				if s.State != want[s.ID] {
					t.Errorf("%s is %s (%s), want %s", s.ID, s.State, s.Why, want[s.ID])
				}
				if s.ID == "wait" && !strings.Contains(s.Why, "svc.none") {
					t.Errorf("wait says %q", s.Why)
				}
			}
			got := n.get()
			slices.Sort(got)
			if !slices.Equal(got, []string{"bad", "boom"}) {
				t.Fatalf("the failed ones' cleanups: %v", got)
			}
			n.reset()

			reconcile(t, rt, ent("a", "{}"))
			settle(t, rt)
			if got := n.get(); !slices.Equal(got, []string{"a.2", "a.1", "b"}) {
				t.Fatalf("cleaned: %v", got)
			}
			if s := status(t, rt, "a"); s.State != contract.PluginPending || !strings.Contains(s.Why, "svc.b") {
				t.Errorf("a after b off: %s (%s), want pending for svc.b", s.State, s.Why)
			}
			if s := status(t, rt, "b"); s.State != contract.PluginDisposed {
				t.Errorf("b after off and cleaned: %s, want disposed", s.State)
			}

			reconcile(t, rt, all...)
			for _, id := range []string{"a", "b"} {
				if s := status(t, rt, id); s.State != contract.PluginActive {
					t.Errorf("%s after b on: %s (%s)", id, s.State, s.Why)
				}
			}

			n.reset()
			if err := rt.Stop(context.Background()); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if got := n.get(); !slices.Equal(got, []string{"a.2", "a.1", "b"}) {
				t.Errorf("cleaned at Stop: %v", got)
			}
		})
	}
}

func TestFailedNotRetried(t *testing.T) {
	var applies atomic.Int32
	f := contract.Manifest{ID: "f", Slots: []string{}, Apply: func(contract.Ctx) error { applies.Add(1); return errors.New("no") }}
	rt := newRT(t, f, stratPlugin("x", "x", nil, nil))
	reconcile(t, rt, ent("f", "1"))
	reconcile(t, rt, ent("f", "1"), ent("x", "1"))
	reconcile(t, rt, ent("f", "1"), ent("x", "2"))
	if n := applies.Load(); n != 1 {
		t.Fatalf("Apply called %d times, want 1", n)
	}
	reconcile(t, rt, ent("f", "2"), ent("x", "2"))
	if n := applies.Load(); n != 2 {
		t.Errorf("after a changed byte Apply called %d times, want 2", n)
	}
}

func TestFailedRetriedWhenProviderReplaced(t *testing.T) {
	var applies atomic.Int32
	a := contract.Manifest{ID: "a", Slots: []string{}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		applies.Add(1)
		if v, _ := c.Service("svc"); v != "good" {
			return errors.New("bad service")
		}
		return nil
	}}
	b := contract.Manifest{ID: "b", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		return wrap(c.Provide("svc", string(c.Config())))
	}}
	rt := newRT(t, a, b)
	reconcile(t, rt, ent("a", "{}"), ent("b", "bad"))
	if s := status(t, rt, "a"); s.State != contract.PluginFailed {
		t.Fatalf("a is %s, want failed", s.State)
	}
	reconcile(t, rt, ent("a", "{}"), ent("b", "good"))
	if s := status(t, rt, "a"); s.State != contract.PluginActive || applies.Load() != 2 {
		t.Errorf("a is %s after b replaced, Apply called %d times; want active, 2", s.State, applies.Load())
	}
}

func TestReplacedInstanceWaitsForCalls(t *testing.T) {
	var n notes
	rt := newRT(t, stratPlugin("c", "s", nil, &n))
	reconcile(t, rt, ent("c", "1"))
	old, release := rt.Acquire()
	reconcile(t, rt, ent("c", "2"))
	settle(t, rt)
	if got := n.get(); len(got) != 0 {
		t.Fatalf("cleaned while a call holds the old set: %v", got)
	}
	if got := strat(rt, "s"); got != "2" {
		t.Errorf("new call's strategy is %q, want 2", got)
	}
	if got := stratIn(old, "s"); got != "1" {
		t.Errorf("old call's strategy is %q, want 1", got)
	}
	release()
	settle(t, rt)
	if got := n.get(); !slices.Equal(got, []string{"c:1"}) {
		t.Errorf("cleaned %v, want [c:1]", got)
	}
}

func TestRollback(t *testing.T) {
	var n notes
	var aApplies, bApplies atomic.Int32
	a := contract.Manifest{ID: "a", Slots: []string{}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		aApplies.Add(1)
		if _, ok := c.Service("svc"); !ok {
			return errors.New("no svc")
		}
		return nil
	}}
	b := contract.Manifest{ID: "b", Slots: []string{"strategy"}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		bApplies.Add(1)
		cfg := string(c.Config())
		if cfg == "bad" {
			return errors.New("cannot use bad")
		}
		if _, err := c.Registry().Strategy("sb", &fakeStrat{tag: cfg}); err != nil {
			return wrap(err)
		}
		c.OnDispose(n.note("b:" + cfg))
		return wrap(c.Provide("svc", cfg))
	}}
	rt := newRT(t, a, b, stratPlugin("x", "x", nil, nil))
	reconcile(t, rt, ent("a", "{}"), ent("b", "good"))
	reconcile(t, rt, ent("a", "{}"), ent("b", "bad"))
	settle(t, rt)
	if got := strat(rt, "sb"); got != "good" {
		t.Errorf("strategy after the rollback is %q, want good", got)
	}
	if got := n.get(); len(got) != 0 {
		t.Errorf("old b cleaned: %v", got)
	}
	if aApplies.Load() != 1 {
		t.Errorf("a applied %d times, want 1", aApplies.Load())
	}
	s := status(t, rt, "b")
	if s.State != contract.PluginActive || !strings.Contains(s.Why, "cannot use bad") {
		t.Errorf("b is %s (%s), want active with the error", s.State, s.Why)
	}
	if runtimeCount(rt, "b", hook.EventRollback) != 1 {
		t.Error("rollback not counted")
	}

	reconcile(t, rt, ent("a", "{}"), ent("b", "bad"), ent("x", "1"))
	if bApplies.Load() != 2 {
		t.Errorf("b applied %d times, want 2", bApplies.Load())
	}

	reconcile(t, rt, ent("a", "{}"), ent("b", "good"), ent("x", "1"))
	if s := status(t, rt, "b"); s.State != contract.PluginActive || s.Why != "" || bApplies.Load() != 2 {
		t.Errorf("b is %s (%q), applied %d times; want active, no reason, 2", s.State, s.Why, bApplies.Load())
	}
}

func TestNoRollbackForSpread(t *testing.T) {
	a := contract.Manifest{ID: "a", Slots: []string{}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		if v, _ := c.Service("svc"); v == "2" {
			return errors.New("a dislikes 2")
		}
		return nil
	}}
	b := contract.Manifest{ID: "b", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		return wrap(c.Provide("svc", string(c.Config())))
	}}
	rt := newRT(t, a, b)
	reconcile(t, rt, ent("a", "{}"), ent("b", "1"))
	reconcile(t, rt, ent("a", "{}"), ent("b", "2"))
	s := status(t, rt, "a")
	if s.State != contract.PluginFailed || !strings.Contains(s.Why, "now provided by another instance") {
		t.Errorf("a is %s (%s), want failed for a replaced service", s.State, s.Why)
	}
}

func TestNoRollbackWhenProviderChangedToo(t *testing.T) {
	var n notes
	y := contract.Manifest{ID: "y", Slots: []string{}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		if _, ok := c.Service("svc"); !ok {
			return errors.New("no svc")
		}
		if string(c.Config()) == "bad" {
			return errors.New("bad y")
		}
		c.OnDispose(n.note("y:" + string(c.Config())))
		return nil
	}}
	d := contract.Manifest{ID: "d", Slots: []string{"strategy"}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		if _, err := c.Registry().Strategy("sd", &fakeStrat{tag: string(c.Config())}); err != nil {
			return wrap(err)
		}
		return wrap(c.Provide("svc", string(c.Config())))
	}}
	rt := newRT(t, y, d)
	reconcile(t, rt, ent("y", "1"), ent("d", "1"))
	reconcile(t, rt, ent("y", "bad"), ent("d", "2"))
	settle(t, rt)
	if s := status(t, rt, "y"); s.State != contract.PluginFailed {
		t.Errorf("y is %s (%s), want failed", s.State, s.Why)
	}
	if got := n.get(); !slices.Equal(got, []string{"y:1"}) {
		t.Errorf("cleaned %v, want old y", got)
	}
	if got := strat(rt, "sd"); got != "2" {
		t.Errorf("d's strategy is %q, want the new d's", got)
	}
}

func TestRollbackKeepsRepublishedParts(t *testing.T) {
	var rep contract.Republisher
	b := contract.Manifest{ID: "b", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == "bad" {
			return errors.New("bad")
		}
		if _, err := c.Registry().Strategy("base", &fakeStrat{tag: "base"}); err != nil {
			return wrap(err)
		}
		r, err := c.Republisher()
		rep = r
		return wrap(err)
	}}
	rt := newRT(t, b)
	reconcile(t, rt, ent("b", "1"))
	if err := rep.Republish(func(r contract.Registry) error {
		_, err := r.Strategy("rb", &fakeStrat{tag: "live"})
		return wrap(err)
	}); err != nil {
		t.Fatal(err)
	}
	reconcile(t, rt, ent("b", "bad"))
	if got := strat(rt, "rb"); got != "live" {
		t.Errorf("republished strategy after rollback is %q, want live", got)
	}
}

func TestRollbackUndoesSpread(t *testing.T) {
	var aApplies, bApplies atomic.Int32
	a := contract.Manifest{ID: "a", Slots: []string{"strategy"}, Requires: []string{"svc.b"}, Apply: func(c contract.Ctx) error {
		aApplies.Add(1)
		c.Service("svc.b")
		_, err := c.Registry().Strategy("sa", &fakeStrat{tag: "a"})
		return wrap(err)
	}}
	b := contract.Manifest{ID: "b", Slots: []string{"strategy"}, Requires: []string{"svc.d"}, Provides: []string{"svc.b"}, Apply: func(c contract.Ctx) error {
		bApplies.Add(1)
		c.Service("svc.d")
		if _, err := c.Registry().Strategy("sbb", &fakeStrat{tag: "b"}); err != nil {
			return wrap(err)
		}
		return wrap(c.Provide("svc.b", "b"))
	}}
	d := contract.Manifest{ID: "d", Slots: []string{}, Provides: []string{"svc.d"}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == "bad" {
			return errors.New("bad d")
		}
		return wrap(c.Provide("svc.d", "d"))
	}}
	rt := newRT(t, a, b, d)
	reconcile(t, rt, ent("a", "{}"), ent("b", "{}"), ent("d", "1"))
	reconcile(t, rt, ent("a", "{}"), ent("b", "{}"), ent("d", "bad"))
	if aApplies.Load() != 1 || bApplies.Load() != 1 {
		t.Errorf("a applied %d, b %d times; want 1 each", aApplies.Load(), bApplies.Load())
	}
	s, release := rt.Acquire()
	defer release()
	if stratIn(s, "sa") != "a" || stratIn(s, "sbb") != "b" {
		t.Error("a's or b's parts are missing")
	}
	for _, svc := range []string{"svc.b", "svc.d"} {
		if _, ok := s.services[svc]; !ok {
			t.Errorf("service %s missing", svc)
		}
	}
	for _, id := range []string{"a", "b", "d"} {
		if st := status(t, rt, id); st.State != contract.PluginActive {
			t.Errorf("%s is %s (%s)", id, st.State, st.Why)
		}
	}
}

func TestSpread(t *testing.T) {
	provider := func(id string) contract.Manifest {
		return contract.Manifest{ID: id, Slots: []string{}, Provides: []string{"svc." + id}, Apply: func(c contract.Ctx) error {
			return wrap(c.Provide("svc."+id, id+string(c.Config())))
		}}
	}
	var got []any
	a := contract.Manifest{ID: "a", Slots: []string{}, Requires: []string{"svc.b", "svc.c"}, Apply: func(c contract.Ctx) error {
		v, _ := c.Service("svc.b")
		got = append(got, v)
		return nil
	}}
	rt := newRT(t, a, provider("b"), provider("c"))
	reconcile(t, rt, ent("a", "{}"), ent("b", "1"), ent("c", "1"))
	reconcile(t, rt, ent("a", "{}"), ent("b", "2"), ent("c", "1"))
	if !slices.Equal(got, []any{"b1", "b2"}) {
		t.Errorf("a took %v, want [b1 b2]", got)
	}
	if s := status(t, rt, "a"); !slices.Equal(s.SpreadBy, []string{"b"}) {
		t.Errorf("spread by %v, want [b]", s.SpreadBy)
	}
	reconcile(t, rt, ent("a", "{}"), ent("b", "3"), ent("c", "3"))
	if s := status(t, rt, "a"); !slices.Equal(s.SpreadBy, []string{"b", "c"}) {
		t.Errorf("spread by %v, want [b c]", s.SpreadBy)
	}
}

func TestOrderOnly(t *testing.T) {
	var n notes
	var applies atomic.Int32
	chained := func(id string) contract.Manifest {
		return contract.Manifest{ID: id, Slots: []string{"auth"}, Apply: func(c contract.Ctx) error {
			applies.Add(1)
			c.OnDispose(n.note(id))
			_, err := c.Registry().Auth(id, fakeAuth{})
			return wrap(err)
		}}
	}
	rt := newRT(t, chained("p1"), chained("p2"))
	reconcile(t, rt, ent("p1", "{}"), ent("p2", "{}"))
	if gen(rt) != 1 {
		t.Fatalf("gen %d, want 1", gen(rt))
	}
	reconcile(t, rt, ent("p2", "{}"), ent("p1", "{}"))
	settle(t, rt)
	if applies.Load() != 2 || len(n.get()) != 0 {
		t.Errorf("applies %d, cleanups %v; want 2 and none", applies.Load(), n.get())
	}
	s, release := rt.Acquire()
	var ids []string
	for _, p := range s.Auth() {
		ids = append(ids, p.PluginID)
	}
	release()
	if !slices.Equal(ids, []string{"p2", "p1"}) {
		t.Errorf("auth chain %v, want [p2 p1]", ids)
	}
	if gen(rt) != 2 {
		t.Errorf("gen %d, want 2", gen(rt))
	}
	reconcile(t, rt, ent("p2", "{}"), ent("p1", "{}"))
	if gen(rt) != 2 {
		t.Errorf("gen %d after the same entries, want 2", gen(rt))
	}
}

func TestGenerationZero(t *testing.T) {
	rt := newRT(t, stratPlugin("c", "s", nil, nil))
	s, release := rt.Acquire()
	defer release()
	if s.Gen() != 0 || stratIn(s, "s") != "" || len(s.Auth()) != 0 {
		t.Errorf("gen %d with parts, want an empty generation 0", s.Gen())
	}
	if _, ok := s.Cache(); ok {
		t.Error("a cache in generation 0")
	}
}

func TestInvalidEntries(t *testing.T) {
	rt := newRT(t, stratPlugin("c", "s", nil, nil))
	reconcile(t, rt, ent("c", "1"))
	before := rt.cur.Load()
	for name, es := range map[string][]Entry{
		"empty ID":       {ent("", "1")},
		"twice":          {ent("c", "2"), ent("c", "2")},
		"not registered": {ent("c", "2"), ent("zz", "1")},
	} {
		if err := rt.Reconcile(es); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if rt.cur.Load() != before || strat(rt, "s") != "1" {
		t.Error("the current set changed")
	}
	if s := status(t, rt, "c"); s.State != contract.PluginActive {
		t.Errorf("c is %s", s.State)
	}
}

func TestPendingResolvedInOneReconcile(t *testing.T) {
	a := contract.Manifest{ID: "a", Slots: []string{}, Requires: []string{"svc"}, Apply: func(contract.Ctx) error { return nil }}
	b := contract.Manifest{ID: "b", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error { return c.Provide("svc", 1) }}
	rt := newRT(t, a, b)
	reconcile(t, rt, ent("a", "{}"), ent("b", "{}"))
	for _, id := range []string{"a", "b"} {
		if s := status(t, rt, id); s.State != contract.PluginActive {
			t.Errorf("%s is %s (%s)", id, s.State, s.Why)
		}
	}
}

func TestStatusesListAll(t *testing.T) {
	rt := newRT(t, stratPlugin("c", "s", nil, nil), stratPlugin("a", "t", nil, nil))
	reconcile(t, rt, ent("c", "1"))
	got := rt.Statuses()
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "c" {
		t.Fatalf("statuses %+v, want a and c by ID", got)
	}
	if got[0].State != contract.PluginOff || got[1].State != contract.PluginActive {
		t.Errorf("a %s, c %s; want off, active", got[0].State, got[1].State)
	}
}

func TestApplyPanicCounted(t *testing.T) {
	p := contract.Manifest{ID: "p", Slots: []string{}, Apply: func(contract.Ctx) error { panic("apply boom") }}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "{}"))
	if runtimeCount(rt, "p", hook.EventApplyPanic) != 1 || runtimeCount(rt, "p", hook.EventApplyFailed) != 0 {
		t.Errorf("counts %v, want one apply_panic", rt.guard.Counts())
	}
	if s := status(t, rt, "p"); s.State != contract.PluginFailed || !strings.Contains(s.Why, "apply boom") {
		t.Errorf("p is %s (%s), want failed with the panic", s.State, s.Why)
	}
}

func TestUndoWhileRunning(t *testing.T) {
	var undo contract.Undo
	p := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		u, err := c.Registry().Strategy("s", &fakeStrat{tag: "p"})
		undo = u
		return wrap(err)
	}}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "{}"))
	g := gen(rt)
	undo()
	if runtimeCount(rt, "p", hook.EventUndoWhileRunning) != 1 {
		t.Error("the Undo while running is not counted")
	}
	if strat(rt, "s") != "p" || gen(rt) != g {
		t.Error("the Undo while running changed the set")
	}
}

func TestKeptAfterAllConflictCounted(t *testing.T) {
	b := contract.Manifest{ID: "b", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == "bad" {
			return errors.New("bad")
		}
		return wrap(c.Provide("svc", 1))
	}}
	a := contract.Manifest{ID: "a", Slots: []string{"strategy"}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
		c.Service("svc")
		_, err := c.Registry().Strategy("k", &fakeStrat{tag: "a"})
		return wrap(err)
	}}
	rt, lb := newRTLog(t, b, stratPlugin("c", "k", nil, nil), a)
	reconcile(t, rt, ent("b", "1"), ent("a", "{}"))

	reconcile(t, rt, ent("b", "bad"), ent("c", "1"), ent("a", "{}"))
	if runtimeCount(rt, "a", hook.EventKeepConflict) != 1 || !strings.Contains(lb.String(), "could not be kept") {
		t.Errorf("the conflict is not counted or logged: %v", rt.guard.Counts())
	}
	if s := status(t, rt, "a"); s.State != contract.PluginFailed {
		t.Errorf("a is %s, want failed", s.State)
	}
}
