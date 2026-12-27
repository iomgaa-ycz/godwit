package pluginrt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type noteObserver struct {
	nopObserver
	n   *notes
	tag string
}

func (o noteObserver) ObserveRecord(context.Context, contract.Record) { o.n.add("observe " + o.tag) }

func richPlugin(id string, n *notes) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{"strategy", "observer"}, Apply: func(c contract.Ctx) error {
		tag := id + ":" + string(c.Config())
		if _, err := c.Registry().Strategy("s"+id, &fakeStrat{tag: string(c.Config())}); err != nil {
			return wrap(err)
		}
		if _, err := c.Registry().Observer(id, noteObserver{n: n, tag: tag}); err != nil {
			return wrap(err)
		}
		c.OnDispose(n.note(tag))
		return wrap(c.Go("t", func(ctx context.Context) error {
			n.add("task " + tag)
			<-ctx.Done()
			return ctx.Err()
		}))
	}}
}

func recordAll(s *Set) {
	for _, o := range s.Observers() {
		o.Impl.Record(contract.Record{})
	}
}

func prepare(t *testing.T, rt *Runtime, es ...Entry) *Prepared {
	t.Helper()
	pr, err := rt.Prepare(es)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	return pr
}

func preparedStatus(t *testing.T, pr *Prepared, id string) PreparedStatus {
	t.Helper()
	for _, s := range pr.Statuses() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no prepared status for %s", id)
	return PreparedStatus{}
}

func lockFree(rt *Runtime) bool { return len(rt.lock) == 0 }

func TestPrepareDiscard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n notes
		rt := newRT(t, richPlugin("p1", &n), richPlugin("p2", &n))
		reconcile(t, rt, ent("p1", "1"), ent("p2", "1"))
		synctest.Wait()
		before := rt.Statuses()
		cur, g, entries, pos, plugs := rt.cur.Load(), gen(rt), rt.entries, rt.pos, maps.Clone(rt.plugs)
		n.reset()

		pr := prepare(t, rt, ent("p1", "2"), ent("p2", "2"))
		if stratIn(pr.Set(), "sp1") != "2" || stratIn(pr.Set(), "sp2") != "2" {
			t.Error("the prepared set lacks the new instances' parts")
		}
		if got := strat(rt, "sp1"); got != "1" {
			t.Errorf("a call during the swap gets %q, want the current set's 1", got)
		}
		if s, release := rt.Acquire(); s == pr.Set() {
			t.Error("Acquire returned the prepared set")
		} else {
			release()
		}

		recordAll(pr.Set())
		synctest.Wait()

		if err := pr.Discard(); err != nil {
			t.Fatalf("Discard: %v", err)
		}
		settle(t, rt)

		if got := n.get(); !reflect.DeepEqual(got, []string{"p2:2", "p1:2"}) {
			t.Errorf("notes after Discard: %v, want [p2:2 p1:2]", got)
		}
		if rt.cur.Load() != cur || gen(rt) != g {
			t.Errorf("current set or generation changed: gen %d, want %d", gen(rt), g)
		}
		if !sameEntries(rt.entries, entries) || !maps.Equal(rt.pos, pos) || !maps.Equal(rt.plugs, plugs) {
			t.Error("entries, positions or plugs changed")
		}
		if got := rt.plugs["p1"].in.config; string(got) != "1" {
			t.Errorf("p1 runs configuration %s, want 1", got)
		}
		if after := rt.Statuses(); !reflect.DeepEqual(after, before) {
			t.Errorf("Statuses changed:\nbefore %+v\nafter  %+v", before, after)
		}
		if !lockFree(rt) {
			t.Error("the swap lock is still held")
		}
		if err := rt.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	})
}

func TestPrepareCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var viaReconcile, viaCommit notes
		a := newRT(t, richPlugin("p", &viaReconcile))
		reconcile(t, a, ent("p", "1"))
		reconcile(t, a, ent("p", "2"))
		b := newRT(t, richPlugin("p", &viaCommit))
		reconcile(t, b, ent("p", "1"))
		pr := prepare(t, b, ent("p", "2"))
		if gen(b) != 1 {
			t.Fatalf("gen %d while prepared, want 1", gen(b))
		}
		if err := pr.Commit(); err != nil {
			t.Fatalf("Commit: %v", err)
		}
		synctest.Wait()
		settle(t, a)
		settle(t, b)

		if gen(b) != 2 || strat(b, "sp") != "2" {
			t.Errorf("gen %d, strategy %q; want 2 and 2", gen(b), strat(b, "sp"))
		}

		if b.cur.Load() != pr.Set() {
			t.Error("Commit published a set other than the prepared one")
		}
		if !lockFree(b) {
			t.Error("the swap lock is still held")
		}
		st := status(t, b, "p")
		if st.State != contract.PluginActive || st.Current == nil || len(st.Current.Tasks) != 1 || !st.Current.Tasks[0].Running {
			t.Errorf("p after Commit: %+v, want active with its task running", st)
		}
		if !reflect.DeepEqual(a.Statuses(), b.Statuses()) {
			t.Errorf("Statuses differ:\nReconcile %+v\nCommit    %+v", a.Statuses(), b.Statuses())
		}

		s, release := b.Acquire()
		recordAll(s)
		release()
		synctest.Wait()
		got := viaCommit.get()
		slices.Sort(got)
		if want := []string{"observe p:2", "p:1", "task p:1", "task p:2"}; !slices.Equal(got, want) {
			t.Errorf("notes %v, want %v", got, want)
		}
		for _, rt := range []*Runtime{a, b} {
			if err := rt.Stop(context.Background()); err != nil {
				t.Fatalf("Stop: %v", err)
			}
		}
	})
}

func TestPreparedStatusesAndRollback(t *testing.T) {
	roll := contract.Manifest{ID: "roll", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == "bad" {
			return errors.New("cannot use bad")
		}
		_, err := c.Registry().Strategy("sr", &fakeStrat{tag: string(c.Config())})
		return wrap(err)
	}}
	boom := contract.Manifest{ID: "boom", Slots: []string{}, Apply: func(contract.Ctx) error { return errors.New("boom does not start") }}
	wait := contract.Manifest{ID: "wait", Slots: []string{}, Requires: []string{"svc.none"}, Apply: func(contract.Ctx) error { return nil }}
	rt, lb := newRTLog(t, roll, boom, wait, stratPlugin("ok", "k", nil, nil))
	reconcile(t, rt, ent("roll", "good"), ent("ok", "1"))
	entries := []Entry{ent("roll", "bad"), ent("boom", "1"), ent("wait", "1"), ent("ok", "1")}
	before := rt.Statuses()

	check := func(pr *Prepared) {
		t.Helper()
		type want struct {
			state      contract.PluginState
			why        string
			rolledBack bool
		}
		for id, w := range map[string]want{
			"roll": {contract.PluginActive, "cannot use bad", true},
			"boom": {contract.PluginFailed, "boom does not start", false},
			"wait": {contract.PluginPending, "svc.none", false},
			"ok":   {contract.PluginActive, "", false},
		} {
			got := preparedStatus(t, pr, id)
			if got.State != w.state || !strings.Contains(got.Why, w.why) || got.RolledBack != w.rolledBack {
				t.Errorf("prepared %s: state %s, why %q, rolled back %v; want %s, %q, %v",
					id, got.State, got.Why, got.RolledBack, w.state, w.why, w.rolledBack)
			}
		}
		if got := rt.Statuses(); !reflect.DeepEqual(got, before) {
			t.Errorf("Statuses changed before Commit:\nbefore %+v\nnow    %+v", before, got)
		}
	}

	pr := prepare(t, rt, entries...)
	check(pr)
	if err := pr.Discard(); err != nil {
		t.Fatal(err)
	}
	settle(t, rt)
	if n := runtimeCount(rt, "roll", hook.EventRollback); n != 0 {
		t.Errorf("a discarded rollback counted %d times", n)
	}
	logged := lb.String()
	if strings.Contains(logged, "plugin rolled back to its previous configuration") {
		t.Error("a discarded rollback was logged as a rollback")
	}
	if !containsAll(logged, "new configuration rejected", `"plugin":"roll"`, "cannot use bad") {
		t.Errorf("no log naming the plugin and the reason of the rejection:\n%s", logged)
	}
	if got := rt.Statuses(); !reflect.DeepEqual(got, before) {
		t.Errorf("Statuses changed by Discard:\nbefore %+v\nnow    %+v", before, got)
	}
	if strat(rt, "sr") != "good" {
		t.Errorf("roll's strategy is %q, want good", strat(rt, "sr"))
	}

	pr = prepare(t, rt, entries...)
	check(pr)
	if err := pr.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := runtimeCount(rt, "roll", hook.EventRollback); n != 1 {
		t.Errorf("a committed rollback counted %d times, want 1", n)
	}
	if !strings.Contains(lb.String(), "plugin rolled back to its previous configuration") {
		t.Error("a committed rollback was not logged")
	}
	if s := status(t, rt, "roll"); s.State != contract.PluginActive || !strings.Contains(s.Why, "cannot use bad") {
		t.Errorf("roll after Commit: %s (%s)", s.State, s.Why)
	}

	pr = prepare(t, rt, ent("roll", "bad"), ent("boom", "1"), ent("wait", "1"), ent("ok", "1"))
	defer func() {
		if err := pr.Discard(); err != nil {
			t.Error(err)
		}
	}()
	if preparedStatus(t, pr, "roll").RolledBack {
		t.Error("roll reported rolled back by a Prepare that did not roll it back")
	}
}

func TestPreparedHoldsRepublish(t *testing.T) {
	for _, tc := range []struct{ name, other string }{
		{"entries changed", "2"},
		{"entries the same", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rep contract.Republisher
			rt := newRT(t, livePlugin("r", &rep, nil, nil), stratPlugin("other", "taken", nil, nil))
			reconcile(t, rt, ent("r", "{}"), ent("other", "1"))
			g := gen(rt)
			pr := prepare(t, rt, ent("r", "{}"), ent("other", tc.other))

			err := rep.Republish(only("x"))
			if !errors.Is(err, contract.ErrRepublishBusy) {
				t.Fatalf("Republish while prepared: %v, want busy", err)
			}
			if runtimeCount(rt, "r", hook.EventRepublishBusy) != 1 {
				t.Error("busy not counted")
			}
			if gen(rt) != g || strat(rt, "x") != "" {
				t.Error("the refused Republish published")
			}
			if err := pr.Discard(); err != nil {
				t.Fatal(err)
			}
			if err := rep.Republish(only("x")); err != nil {
				t.Errorf("Republish after Discard: %v", err)
			}
			if strat(rt, "x") != "x" {
				t.Error("the Republish after Discard did not take effect")
			}
			settle(t, rt)
		})
	}
}

func TestStopWhilePrepared(t *testing.T) {
	for _, tc := range []struct {
		name, cfg string
		cleaned   []string
	}{
		{"entries changed", "2", []string{"x:2"}},
		{"entries the same", "1", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var n notes
				rt := newRT(t, stratPlugin("x", "s", nil, &n))
				reconcile(t, rt, ent("x", "1"))
				pr := prepare(t, rt, ent("x", tc.cfg))

				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				err := rt.Stop(ctx)
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "swap lock") {
					t.Fatalf("Stop while prepared: %v, want the deadline waiting for the swap lock", err)
				}
				if err := pr.Commit(); !errors.Is(err, errStopped) {
					t.Fatalf("Commit after Stop: %v, want the stop error", err)
				}
				settle(t, rt)
				if got := n.get(); !reflect.DeepEqual(got, tc.cleaned) {
					t.Errorf("cleaned %v, want %v", got, tc.cleaned)
				}
				if gen(rt) != 1 || strat(rt, "s") != "1" {
					t.Errorf("gen %d, strategy %q: Commit published after Stop", gen(rt), strat(rt, "s"))
				}
				if !lockFree(rt) {
					t.Fatal("Commit left the swap lock held")
				}
				if err := rt.Stop(context.Background()); err != nil {
					t.Fatalf("Stop after Commit: %v", err)
				}
				if got := n.get(); !reflect.DeepEqual(got, append(tc.cleaned, "x:1")) {
					t.Errorf("cleaned %v after Stop, want %v then x:1", got, tc.cleaned)
				}
			})
		})
	}
}

func TestPrepareSameEntries(t *testing.T) {
	for _, op := range []string{"Commit", "Discard"} {
		t.Run(op, func(t *testing.T) {
			var applies atomic.Int32
			rt, lb := newRTLog(t, stratPlugin("x", "s", &applies, nil))
			reconcile(t, rt, ent("x", "1"))
			cur := rt.cur.Load()
			pr := prepare(t, rt, ent("x", "1"))
			if pr.Set() != cur {
				t.Error("the handle's set is not the current one")
			}
			if st := preparedStatus(t, pr, "x"); st.State != contract.PluginActive || st.RolledBack {
				t.Errorf("x: %s, rolled back %v; want active", st.State, st.RolledBack)
			}
			if lockFree(rt) {
				t.Fatal("the handle does not hold the swap lock")
			}
			var err error
			if op == "Commit" {
				err = pr.Commit()
			} else {
				err = pr.Discard()
			}
			if err != nil {
				t.Fatalf("%s: %v", op, err)
			}
			if !lockFree(rt) {
				t.Error("the swap lock is still held")
			}
			if rt.cur.Load() != cur || gen(rt) != 1 || applies.Load() != 1 {
				t.Errorf("gen %d, applies %d: something was published or applied", gen(rt), applies.Load())
			}
			if n := strings.Count(lb.String(), "plugin set published"); n != 1 {
				t.Errorf("%d publish log lines, want the first Reconcile's alone", n)
			}
		})
	}
}

func TestPreparedUsedOnce(t *testing.T) {
	ops := map[string]func(*Prepared) error{
		"Commit":  (*Prepared).Commit,
		"Discard": (*Prepared).Discard,
	}
	for _, cfg := range []string{"1", "2"} {
		for first, op1 := range ops {
			for second, op2 := range ops {
				t.Run(fmt.Sprintf("config %s, %s then %s", cfg, first, second), func(t *testing.T) {
					rt := newRT(t, stratPlugin("x", "s", nil, nil))
					reconcile(t, rt, ent("x", "1"))
					pr := prepare(t, rt, ent("x", cfg))
					if err := op1(pr); err != nil {
						t.Fatalf("%s: %v", first, err)
					}
					g := gen(rt)
					rt.lock <- struct{}{}
					if err := op2(pr); err == nil {
						t.Errorf("%s after %s: no error", second, first)
					}
					if len(rt.lock) != 1 {
						t.Fatalf("%s after %s gave back a lock it no longer held", second, first)
					}
					rt.unlock()
					if gen(rt) != g {
						t.Errorf("%s after %s published", second, first)
					}
					settle(t, rt)
				})
			}
		}
	}
}

type panicOnMsg struct {
	slog.Handler
	msg string
}

func (panicOnMsg) Enabled(context.Context, slog.Level) bool { return true }

func (h panicOnMsg) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg {
		panic("log handler: " + r.Message)
	}
	return h.Handler.Handle(ctx, r) //nolint:wrapcheck
}

func TestPrepareReleasesLockOnEveryPath(t *testing.T) {
	panicking := func(msg string, ms ...contract.Manifest) *Runtime {
		log := slog.New(panicOnMsg{Handler: slog.DiscardHandler, msg: msg})
		rt, err := New(ms, hook.NewGuard(log), log)
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	failing := contract.Manifest{ID: "f", Slots: []string{}, Apply: func(contract.Ctx) error { return errors.New("no") }}

	for _, tc := range []struct {
		name      string
		rt        func() *Runtime
		call      func(*Runtime) error
		wantErr   string
		wantPanic bool
	}{
		{
			name:    "entries invalid: the lock is never taken",
			rt:      func() *Runtime { return newRT(t, stratPlugin("a", "sa", nil, nil)) },
			call:    func(rt *Runtime) error { _, err := rt.Prepare([]Entry{ent("zz", "1")}); return err },
			wantErr: "not registered",
		},
		{
			name: "runtime stopped",
			rt: func() *Runtime {
				rt := newRT(t, stratPlugin("a", "sa", nil, nil))
				rt.stopped.Store(true)
				return rt
			},
			call:    func(rt *Runtime) error { _, err := rt.Prepare([]Entry{ent("a", "1")}); return err },
			wantErr: errStopped.Error(),
		},
		{
			name: "a member cannot be carried over",
			rt: func() *Runtime {
				rt := newRT(t, stratPlugin("a", "sa", nil, nil), stratPlugin("b", "sb", nil, nil))
				reconcile(t, rt, ent("a", "1"), ent("b", "1"))
				for _, m := range rt.cur.Load().members {
					if m.id == "b" {
						m.parts = append(m.parts, &part{key: partKey{slotStrategy, "sa"}, owner: m, impl: &fakeStrat{}})
					}
				}
				return rt
			},
			call: func(rt *Runtime) error {
				_, err := rt.Prepare([]Entry{ent("b", "1"), ent("a", "1")})
				return err
			},
			wantErr: "carrying plugin",
		},
		{
			name: "panic while preparing",
			rt:   func() *Runtime { return panicking("plugin failed to apply", failing) },
			call: func(rt *Runtime) error {
				_, err := rt.Prepare([]Entry{ent("f", "1")})
				return err
			},
			wantPanic: true,
		},
		{
			name: "panic while committing",
			rt:   func() *Runtime { return panicking("plugin set published", stratPlugin("a", "sa", nil, nil)) },
			call: func(rt *Runtime) error {
				pr, err := rt.Prepare([]Entry{ent("a", "1")})
				if err != nil {
					return err
				}
				return pr.Commit()
			},
			wantPanic: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := tc.rt()
			var err error
			panicked := func() (p bool) {
				defer func() { p = recover() != nil }()
				err = tc.call(rt)
				return false
			}()
			if panicked != tc.wantPanic {
				t.Fatalf("panicked %v, want %v (err %v)", panicked, tc.wantPanic, err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("error %v, want one with %q", err, tc.wantErr)
			}
			if !lockFree(rt) {
				t.Error("the swap lock is still held")
			}
		})
	}
}
