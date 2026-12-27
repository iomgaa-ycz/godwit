package pluginrt

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func storePlugin(id string, n *notes) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{"store"}, Apply: func(c contract.Ctx) error {
		c.OnDispose(n.note(id + ":" + string(c.Config())))
		_, err := c.Registry().Store(&struct{ contract.Store }{})
		return wrap(err)
	}}
}

func cleanups(n *notes) []string {
	var out []string
	for _, s := range n.get() {
		if !strings.HasPrefix(s, "task ") && !strings.HasPrefix(s, "observe ") {
			out = append(out, s)
		}
	}
	return out
}

func TestCleanupAfter(t *testing.T) {
	for _, tc := range []string{"Discard", "Commit after Stop"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var n notes
				rt := newRT(t, richPlugin("p1", &n), richPlugin("p2", &n))
				reconcile(t, rt, ent("p1", "1"), ent("p2", "1"))
				synctest.Wait()
				n.reset()

				pr := prepare(t, rt, ent("p1", "2"), ent("p2", "1"))
				gate := make(chan struct{})
				pr.CleanupAfter(gate)
				if tc == "Discard" {
					if err := pr.Discard(); err != nil {
						t.Fatal(err)
					}
					if !lockFree(rt) {
						t.Fatal("Discard did not give the swap lock back at once")
					}
				} else {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					if err := rt.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("Stop while prepared: %v, want the deadline waiting for the swap lock", err)
					}
					if err := pr.Commit(); !errors.Is(err, errStopped) {
						t.Fatalf("Commit after Stop: %v, want the stop error", err)
					}
				}
				synctest.Wait()
				if got := cleanups(&n); len(got) != 0 {
					t.Fatalf("cleaned up %v before the signal", got)
				}
				if tc == "Discard" {

					reconcile(t, rt, ent("p1", "1"), ent("p2", "3"))
					synctest.Wait()
					if got := cleanups(&n); !reflect.DeepEqual(got, []string{"p2:1"}) {
						t.Fatalf("cleaned up %v while the signal is open, want the replaced p2:1 alone", got)
					}
				}
				close(gate)
				synctest.Wait()
				want := []string{"p1:2"}
				if tc == "Discard" {
					want = []string{"p2:1", "p1:2"}
				}
				if got := cleanups(&n); !reflect.DeepEqual(got, want) {
					t.Errorf("cleaned up %v after the signal, want %v", got, want)
				}
				if err := rt.Stop(context.Background()); err != nil {
					t.Fatalf("Stop: %v", err)
				}
			})
		})
	}
}

func TestCleanupAfterClosedSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n notes
		rt := newRT(t, richPlugin("p1", &n), richPlugin("p2", &n))
		reconcile(t, rt, ent("p1", "1"), ent("p2", "1"))
		synctest.Wait()
		n.reset()

		pr := prepare(t, rt, ent("p1", "2"), ent("p2", "2"))
		gate := make(chan struct{})
		close(gate)
		pr.CleanupAfter(gate)
		if err := pr.Discard(); err != nil {
			t.Fatal(err)
		}
		reconcile(t, rt, ent("p1", "3"), ent("p2", "1"))
		synctest.Wait()
		if got, want := cleanups(&n), []string{"p2:2", "p1:2", "p1:1"}; !reflect.DeepEqual(got, want) {
			t.Errorf("cleaned up %v, want %v", got, want)
		}
		if err := rt.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	})
}

func TestCheckActive(t *testing.T) {
	roll := contract.Manifest{ID: "roll", Slots: []string{}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == "bad" {
			return errors.New("cannot use bad")
		}
		return nil
	}}
	boom := contract.Manifest{ID: "boom", Slots: []string{}, Apply: func(contract.Ctx) error { return errors.New("boom does not start") }}
	wait := contract.Manifest{ID: "wait", Slots: []string{}, Requires: []string{"svc.none"}, Apply: func(contract.Ctx) error { return nil }}
	rt := newRT(t, roll, boom, wait, stratPlugin("ok", "k", nil, nil))

	good := []Entry{ent("roll", "good"), ent("ok", "1")}
	reconcile(t, rt, good...)
	if err := rt.CheckActive(good); err != nil {
		t.Errorf("CheckActive of plugins that run: %v", err)
	}

	entries := []Entry{ent("roll", "bad"), ent("wait", "1"), ent("ok", "1"), ent("boom", "1")}
	pr := prepare(t, rt, entries...)
	err := pr.CheckActive(entries)
	if derr := pr.Discard(); derr != nil {
		t.Fatal(derr)
	}

	want := []string{
		`plugin "roll" rolled back to its previous instance: new configuration failed to apply; still running the previous one: apply: plugin roll: cannot use bad`,
		`plugin "wait" is pending: waiting for svc.none`,
		`plugin "boom" is failed: apply: plugin boom: boom does not start; no running instance to roll back to`,
	}
	if err == nil || err.Error() != strings.Join(want, "\n") {
		t.Errorf("CheckActive of a Prepared with a rollback, a pending and a failed plugin:\n%v\nwant\n%s", err, strings.Join(want, "\n"))
	}

	reconcile(t, rt, entries...)
	err = rt.CheckActive(entries)
	if err == nil || !strings.Contains(err.Error(), `plugin "wait" is pending`) || !strings.Contains(err.Error(), `plugin "boom" is failed`) {
		t.Errorf("CheckActive of the runtime after Reconcile: %v, want the pending and the failed plugin", err)
	}
}

func TestSameStore(t *testing.T) {
	var n notes
	rt := newRT(t, storePlugin("st", &n), stratPlugin("other", "k", nil, nil))
	empty, release := rt.Acquire()
	defer release()
	reconcile(t, rt, ent("st", "1"), ent("other", "1"))
	withStore, release2 := rt.Acquire()
	defer release2()

	check := func(name string, a, b *Set, want bool) {
		t.Helper()
		if got := a.SameStore(b); got != want {
			t.Errorf("%s: SameStore = %v, want %v", name, got, want)
		}
	}
	check("a set and itself", withStore, withStore, true)
	check("two sets with no store", empty, empty, true)
	check("none and one", empty, withStore, false)
	check("one and none", withStore, empty, false)

	same := prepare(t, rt, ent("st", "1"), ent("other", "1"))
	check("the prepared set of the same entries", withStore, same.Set(), true)
	if err := same.Discard(); err != nil {
		t.Fatal(err)
	}
	kept := prepare(t, rt, ent("st", "1"), ent("other", "2"))
	check("another plugin's new instance, the store carried over", withStore, kept.Set(), true)
	if err := kept.Discard(); err != nil {
		t.Fatal(err)
	}
	renewed := prepare(t, rt, ent("st", "2"), ent("other", "1"))
	check("the store plugin's new instance", withStore, renewed.Set(), false)
	if err := renewed.Discard(); err != nil {
		t.Fatal(err)
	}
}
