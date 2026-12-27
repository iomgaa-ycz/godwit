package pluginrt

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func livePlugin(id string, rep *contract.Republisher, reqs chan func(contract.Registry) error, errs chan error) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		if _, err := c.Registry().Strategy("fixed", &fakeStrat{tag: "fixed"}); err != nil {
			return wrap(err)
		}
		r, err := c.Republisher()
		if err != nil {
			return wrap(err)
		}
		*rep = r
		if reqs == nil {
			return nil
		}
		return c.Go("refresh", func(ctx context.Context) error {
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case fn := <-reqs:
					errs <- r.Republish(fn)
				}
			}
		})
	}}
}

func only(names ...string) func(contract.Registry) error {
	return func(r contract.Registry) error {
		for _, n := range names {
			if _, err := r.Strategy(n, &fakeStrat{tag: n}); err != nil {
				return wrap(err)
			}
		}
		return nil
	}
}

func TestRepublish(t *testing.T) {
	var rep contract.Republisher
	reqs, errs := make(chan func(contract.Registry) error), make(chan error)
	rt := newRT(t, livePlugin("r", &rep, reqs, errs), stratPlugin("other", "taken", nil, nil))
	reconcile(t, rt, ent("r", "{}"), ent("other", "1"))
	republish := func(fn func(contract.Registry) error) error { reqs <- fn; return <-errs }

	g := gen(rt)
	if err := republish(only("x1")); err != nil {
		t.Fatal(err)
	}
	if gen(rt) != g+1 || strat(rt, "x1") != "x1" || strat(rt, "fixed") != "fixed" {
		t.Fatalf("after x1: gen %d (was %d), x1 %q", gen(rt), g, strat(rt, "x1"))
	}
	old, release := rt.Acquire()
	if err := republish(only("x2")); err != nil {
		t.Fatal(err)
	}
	if stratIn(old, "x1") != "x1" || stratIn(old, "x2") != "" {
		t.Error("the call holding the old set does not see x1 alone")
	}
	if stratIn(old, "fixed") != "fixed" {
		t.Error("the old set lost the part registered in Apply")
	}
	release()
	if strat(rt, "x2") != "x2" || strat(rt, "x1") != "" || strat(rt, "fixed") != "fixed" {
		t.Error("the new set does not have x2 and fixed alone")
	}

	if err := republish(only("x3")); err != nil {
		t.Fatal(err)
	}
	if strat(rt, "x3") != "x3" || strat(rt, "x2") != "" {
		t.Error("x2 survived a Republish of x3 alone")
	}

	reconcile(t, rt, ent("r", "{}"), ent("other", "2"))
	if strat(rt, "x3") != "x3" {
		t.Error("x3 lost on another plugin's change")
	}

	for name, fn := range map[string]func(contract.Registry) error{
		"error": func(contract.Registry) error { return errors.New("no") },
		"panic": func(contract.Registry) error { panic("republish boom") },
		"taken": only("x4", "taken"),
	} {
		before, g := rt.cur.Load(), gen(rt)
		if err := republish(fn); err == nil {
			t.Errorf("%s: no error", name)
		}
		if rt.cur.Load() != before || gen(rt) != g {
			t.Errorf("%s: the current set changed", name)
		}
	}
	if runtimeCount(rt, "r", hook.EventRepublishPanic) != 1 {
		t.Error("the fn's panic is not counted")
	}

	oldRep := rep
	reconcile(t, rt, ent("r", "2"), ent("other", "2"))
	if err := oldRep.Republish(only("x5")); !errors.Is(err, errNotCurrent) {
		t.Errorf("replaced instance's Republish: %v", err)
	}
	reconcile(t, rt)
	settle(t, rt)
}

func TestRepublishDuringApply(t *testing.T) {
	var ownErr, otherErr error
	r := contract.Manifest{ID: "r", Slots: []string{}, Provides: []string{"poke"}, Apply: func(c contract.Ctx) error {
		rep, err := c.Republisher()
		if err != nil {
			return wrap(err)
		}
		ownErr = rep.Republish(only("x"))
		return wrap(c.Provide("poke", func() error { return rep.Republish(only("y")) }))
	}}
	q := contract.Manifest{ID: "q", Slots: []string{}, Requires: []string{"poke"}, Apply: func(c contract.Ctx) error {
		poke, _ := c.Service("poke")
		otherErr = poke.(func() error)()
		return nil
	}}
	rt := newRT(t, r, q)
	reconcile(t, rt, ent("r", "{}"))
	if ownErr == nil || !strings.Contains(ownErr.Error(), "Registry") {
		t.Errorf("own Apply: %v, want an error naming Registry", ownErr)
	}
	reconcile(t, rt, ent("r", "{}"), ent("q", "{}"))
	if !errors.Is(otherErr, contract.ErrRepublishBusy) {
		t.Errorf("another Apply: %v, want busy", otherErr)
	}
	if runtimeCount(rt, "r", hook.EventRepublishBusy) != 1 {
		t.Error("busy not counted")
	}
}

func TestRepublishDoesNotGrowCleanupStack(t *testing.T) {
	var rep contract.Republisher
	rt := newRT(t, livePlugin("r", &rep, nil, nil))
	reconcile(t, rt, ent("r", "{}"))
	in := rt.cur.Load().members[0]
	in.mu.Lock()
	base := len(in.stack)
	in.mu.Unlock()

	const n = 5
	for i := 1; i <= n; i++ {
		if err := rep.Republish(only("x" + strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
	settle(t, rt)
	if got := strat(rt, "x"+strconv.Itoa(n)); got != "x"+strconv.Itoa(n) {
		t.Errorf("the latest republished strategy = %q", got)
	}
	if got := strat(rt, "x1"); got != "" {
		t.Errorf("a replaced strategy is still published: %q", got)
	}
	in.mu.Lock()
	grown := len(in.stack) - base
	in.mu.Unlock()
	if grown != 0 {
		t.Errorf("the cleanup stack grew by %d over %d Republishes", grown, n)
	}
}

func TestRollbackKeepsRepublishedPart(t *testing.T) {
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
	if err := rep.Republish(only("live")); err != nil {
		t.Fatal(err)
	}
	reconcile(t, rt, ent("b", "bad"))
	settle(t, rt)
	if got := strat(rt, "live"); got != "live" {
		t.Errorf("the rolled-back instance's republished strategy = %q, want live", got)
	}
	if got := strat(rt, "base"); got != "base" {
		t.Errorf("the rolled-back instance's own strategy = %q, want base", got)
	}
}
