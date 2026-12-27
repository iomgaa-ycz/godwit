package pluginrt

import (
	"runtime"
	"strconv"
	"sync"
	"testing"
	"weak"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type leakPart struct {
	contract.Strategy
	undo contract.Undo
}

type tracker struct {
	mu sync.Mutex
	ws []weak.Pointer[leakPart]
}

func (k *tracker) track(p *leakPart) {
	k.mu.Lock()
	k.ws = append(k.ws, weak.Make(p))
	k.mu.Unlock()
}

func (k *tracker) alive(t *testing.T, rt *Runtime) int {
	t.Helper()
	settle(t, rt)
	runtime.GC()
	runtime.GC()
	k.mu.Lock()
	defer k.mu.Unlock()
	n := 0
	for _, w := range k.ws {
		if w.Value() != nil {
			n++
		}
	}

	runtime.KeepAlive(rt)
	return n
}

func leakPlugin(id string, k *tracker, keepUndo bool) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		p := &leakPart{}
		k.track(p)
		u, err := c.Registry().Strategy(id, p)
		if keepUndo {
			p.undo = u
		}
		return wrap(err)
	}}
}

func alternate(t *testing.T, rt *Runtime, rounds int) {
	t.Helper()
	ca, cb := 0, 0
	for i := range rounds {
		if i%2 == 0 {
			ca++
		} else {
			cb++
		}
		reconcile(t, rt, ent("a", strconv.Itoa(ca)), ent("b", strconv.Itoa(cb)))
	}
}

func TestCleanedInstancesCollected(t *testing.T) {
	var k tracker
	rt := newRT(t, leakPlugin("a", &k, false), leakPlugin("b", &k, false))
	alternate(t, rt, 200)
	if n := k.alive(t, rt); n != 2 {
		t.Errorf("%d of %d parts still reachable, want 2 (the current a and b)", n, len(k.ws))
	}
}

func TestCleanedInstancesCollectedWithService(t *testing.T) {
	var k tracker
	a := contract.Manifest{ID: "a", Slots: []string{"strategy"}, Provides: []string{"x"}, Apply: func(c contract.Ctx) error {
		p := &leakPart{}
		k.track(p)
		if _, err := c.Registry().Strategy("a", p); err != nil {
			return wrap(err)
		}
		return wrap(c.Provide("x", 1))
	}}
	b := contract.Manifest{ID: "b", Slots: []string{"strategy"}, Requires: []string{"x"}, Apply: func(c contract.Ctx) error {
		p := &leakPart{}
		k.track(p)
		c.Service("x")
		_, err := c.Registry().Strategy("b", p)
		return wrap(err)
	}}
	rt := newRT(t, a, b)
	alternate(t, rt, 200)
	if n := k.alive(t, rt); n != 2 {
		t.Errorf("%d of %d parts still reachable, want 2 (the current a and b)", n, len(k.ws))
	}
}

func TestRepublishedPartsCollected(t *testing.T) {
	var k tracker
	var rep contract.Republisher
	r := contract.Manifest{ID: "r", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		p := &leakPart{}
		k.track(p)
		if _, err := c.Registry().Strategy("r", p); err != nil {
			return wrap(err)
		}
		var err error
		rep, err = c.Republisher()
		return wrap(err)
	}}
	rt := newRT(t, r, leakPlugin("a", &k, false))
	ca := 0
	reconcile(t, rt, ent("r", "{}"), ent("a", "0"))
	for i := range 200 {
		err := rep.Republish(func(reg contract.Registry) error {
			p := &leakPart{}
			k.track(p)
			_, err := reg.Strategy("r2", p)
			return wrap(err)
		})
		if err != nil {
			t.Fatalf("Republish %d: %v", i, err)
		}
		if i%5 == 0 {
			ca++
			reconcile(t, rt, ent("r", "{}"), ent("a", strconv.Itoa(ca)))
		}
	}
	if n := k.alive(t, rt); n != 3 {
		t.Errorf("%d of %d parts still reachable, want 3 (r's from Apply and from its last Republish, a's)", n, len(k.ws))
	}
}

func TestKeptUndoDoesNotHoldCleaned(t *testing.T) {
	var k tracker
	rt := newRT(t, leakPlugin("a", &k, true), leakPlugin("b", &k, true))
	alternate(t, rt, 200)
	if n := k.alive(t, rt); n != 2 {
		t.Errorf("%d of %d parts still reachable, want 2 (the current a and b)", n, len(k.ws))
	}
}
