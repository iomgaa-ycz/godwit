package pluginrt

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestCarriedInstanceNotCleaned(t *testing.T) {
	var n notes
	rt := newRT(t, stratPlugin("c", "sc", nil, &n), stratPlugin("a", "sa", nil, &n))
	reconcile(t, rt, ent("c", "1"), ent("a", "1"))
	_, release := rt.Acquire()
	reconcile(t, rt, ent("c", "1"), ent("a", "2"))
	release()
	settle(t, rt)
	if got := n.get(); !slices.Equal(got, []string{"a:1"}) {
		t.Errorf("cleaned %v, want only the old a", got)
	}
}

func TestCleanupOrder(t *testing.T) {
	var n notes
	p3 := contract.Manifest{ID: "p3", Slots: []string{}, Apply: func(c contract.Ctx) error {
		c.OnDispose(n.note("p3.1"))
		c.OnDispose(func() { panic("p3 cleanup") })
		return nil
	}}
	rt, lb := newRTLog(t, stratPlugin("p1", "s1", nil, &n), stratPlugin("p2", "s2", nil, &n), p3)
	reconcile(t, rt, ent("p1", "x"), ent("p2", "x"), ent("p3", "x"))
	reconcile(t, rt)
	settle(t, rt)
	if got := n.get(); !slices.Equal(got, []string{"p3.1", "p2:x", "p1:x"}) {
		t.Errorf("cleaned %v, want [p3.1 p2:x p1:x]", got)
	}
	if runtimeCount(rt, "p3", hook.EventDisposePanic) != 1 {
		t.Error("the cleanup panic is not counted")
	}
	if !containsAll(lb.String(), "p3 cleanup", "stack") {
		t.Error("the cleanup panic is not logged with its stack")
	}
}

func TestTwoDrainsSerial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, proceed := make(chan string), make(chan struct{})
		cleanup := func(name string) func() {
			return func() { started <- name; <-proceed }
		}
		var applies atomic.Int32
		s := contract.Manifest{ID: "s", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
			name := "s" + strconv.Itoa(int(applies.Add(1)))
			c.OnDispose(cleanup(name))
			return wrap(c.Provide("svc", name))
		}}
		u := contract.Manifest{ID: "u", Slots: []string{}, Requires: []string{"svc"}, Apply: func(c contract.Ctx) error {
			v, _ := c.Service("svc")
			c.OnDispose(cleanup("u" + v.(string)[1:]))
			return nil
		}}
		rt := newRT(t, s, u)
		reconcile(t, rt, ent("s", "1"), ent("u", "{}"))
		_, releaseA := rt.Acquire()
		reconcile(t, rt, ent("s", "2"), ent("u", "{}"))
		_, releaseB := rt.Acquire()
		reconcile(t, rt, ent("s", "3"), ent("u", "{}"))
		var wg sync.WaitGroup
		wg.Go(releaseA)
		wg.Go(releaseB)
		var got []string
		for range 4 {
			name := <-started
			synctest.Wait()
			select {
			case other := <-started:
				t.Fatalf("%s started while %s was running", other, name)
			default:
			}
			got = append(got, name)
			proceed <- struct{}{}
		}
		wg.Wait()
		settle(t, rt)
		at := map[string]int{}
		for i, name := range got {
			at[name] = i
		}
		if len(at) != 4 || at["u1"] > at["s1"] || at["u2"] > at["s2"] {
			t.Errorf("cleanups %v, want 4 instances, each user before its provider", got)
		}
	})
}

func TestInFlightConcurrent(t *testing.T) {
	var mu sync.Mutex
	cleaned := map[*atomic.Bool]*atomic.Int32{}
	p := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		flag, times := new(atomic.Bool), new(atomic.Int32)
		mu.Lock()
		cleaned[flag] = times
		mu.Unlock()
		c.OnDispose(func() { flag.Store(true); times.Add(1) })
		_, err := c.Registry().Strategy("s", &fakeStrat{cleaned: flag})
		return wrap(err)
	}}
	rt := newRT(t, p)
	reconcile(t, rt, ent("p", "0"))
	stop := make(chan struct{})
	var callers sync.WaitGroup
	for range 8 {
		callers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				s, release := rt.Acquire()
				part, ok := s.Strategy("s")
				if !ok {
					t.Error("no strategy")
				} else if part.Impl.(*fakeStrat).cleaned.Load() {
					t.Error("used a cleaned instance")
				}
				release()
			}
		})
	}

	callers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			rt.Statuses()
		}
	})
	for i := 1; i <= 200; i++ {
		reconcile(t, rt, ent("p", strconv.Itoa(i)))
	}
	close(stop)
	callers.Wait()
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(cleaned) != 201 {
		t.Errorf("%d instances, want 201", len(cleaned))
	}
	for _, times := range cleaned {
		if times.Load() != 1 {
			t.Errorf("an instance cleaned %d times", times.Load())
		}
	}
}

func TestRetireBackOut(t *testing.T) {
	var n notes
	rt := newRT(t, stratPlugin("c", "s", nil, &n))
	reconcile(t, rt, ent("c", "1"))
	old := rt.cur.Load()
	old.enter()
	reconcile(t, rt, ent("c", "2"))
	if old.inflight.Load() != 1 {
		t.Fatalf("in flight %d, want 1", old.inflight.Load())
	}
	if !old.isRetired() {
		t.Fatal("the old set is not retired")
	}
	old.leave()
	settle(t, rt)
	if got := n.get(); !slices.Equal(got, []string{"c:1"}) {
		t.Errorf("cleaned %v, want [c:1]", got)
	}
}

func TestReleaseTwice(t *testing.T) {
	var n notes
	rt := newRT(t, stratPlugin("c", "s", nil, &n))
	reconcile(t, rt, ent("c", "1"))
	_, r1 := rt.Acquire()
	_, r2 := rt.Acquire()
	reconcile(t, rt, ent("c", "2"))
	r1()
	r1()
	settle(t, rt)
	if got := n.get(); len(got) != 0 {
		t.Fatalf("cleaned %v with a call still in flight", got)
	}
	if s := status(t, rt, "c"); len(s.Retiring) != 1 || s.Retiring[0].Sets[0].InFlight != 1 {
		t.Errorf("retiring %+v, want one old instance with 1 in flight", s.Retiring)
	}
	r2()
	settle(t, rt)
	if got := n.get(); !slices.Equal(got, []string{"c:1"}) {
		t.Errorf("cleaned %v, want [c:1]", got)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
