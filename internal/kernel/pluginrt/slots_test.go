package pluginrt

import (
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func noop(contract.Ctx) error { return nil }

func TestSlotTable(t *testing.T) {
	var names []string
	for _, s := range SlotTable() {
		names = append(names, s.Name)
	}
	want := []string{
		"ingress", "kind", "auth", "transform", "cache", "meter", "strategy", "upstream", "translator",
		"policy", "observer", "sink", "store", "api",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("slots = %v, want %v", names, want)
	}
	for i, s := range SlotTable() {
		if wantOnPath := i < 9; s.OnPath != wantOnPath {
			t.Errorf("%s: OnPath = %v, want %v", s.Name, s.OnPath, wantOnPath)
		}
		if wantOrder := i%9 + 1; i < 9 && s.Order != wantOrder || i >= 9 && s.Order != i-8 {
			t.Errorf("%s: Order = %d", s.Name, s.Order)
		}
		if !knownSlot(s.Name) {
			t.Errorf("%s is not a known slot", s.Name)
		}
	}
	if knownSlot("") || knownSlot("Strategy") || knownSlot("kind ") {
		t.Error("a malformed slot name is known")
	}
}

func TestNewChecksSlots(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	cases := []struct {
		name    string
		slots   []string
		wantErr string
	}{
		{"nil", nil, "does not declare Slots"},
		{"unknown", []string{"strategy", "tool"}, `unknown slot "tool"`},
		{"duplicate", []string{"strategy", "strategy"}, `slot "strategy" twice`},
		{"empty", []string{}, ""},
		{"all", []string{"ingress", "kind", "auth", "transform", "cache", "meter", "strategy", "upstream", "translator", "policy", "observer", "sink", "store", "api"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok := contract.Manifest{ID: "ok", Slots: []string{}, Apply: noop}
			bad := contract.Manifest{ID: "subject", Slots: tc.slots, Apply: noop}
			_, err := New([]contract.Manifest{ok, bad}, hook.NewGuard(log), log)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("New: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), `"subject"`)):
				t.Fatalf("New = %v, want an error naming the plugin and %q", err, tc.wantErr)
			}
		})
	}
}

func TestNewChecksSlotsOfPluginsThatAreNotEnabled(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	_, err := New([]contract.Manifest{{ID: "never-enabled", Apply: noop}}, hook.NewGuard(log), log)
	if err == nil {
		t.Fatal("New accepted a manifest without Slots that no entry enables")
	}
}

func TestNewKeepsItsOwnSlots(t *testing.T) {
	slots := []string{"strategy"}
	rt := newRT(t, contract.Manifest{ID: "a", Slots: slots, Builtin: true, Apply: noop})
	slots[0] = "store"
	got := rt.Manifests()
	if len(got) != 1 || !slices.Equal(got[0].Slots, []string{"strategy"}) {
		t.Fatalf("Manifests = %+v after the caller edited its Slots", got)
	}
	got[0].Slots[0] = "api"
	if again := rt.Manifests(); !slices.Equal(again[0].Slots, []string{"strategy"}) {
		t.Errorf("Manifests = %+v after the caller edited a returned copy", again)
	}
}

func TestManifestsReadOut(t *testing.T) {
	rt := newRT(t,
		contract.Manifest{ID: "z", Slots: []string{"kind"}, Apply: noop},
		contract.Manifest{ID: "a", Slots: []string{}, Builtin: true, Apply: noop},
		contract.Manifest{ID: "m", Slots: []string{"policy", "store"}, Apply: noop},
	)
	got := rt.Manifests()
	want := []ManifestInfo{
		{ID: "a", Slots: []string{}, Builtin: true},
		{ID: "m", Slots: []string{"policy", "store"}},
		{ID: "z", Slots: []string{"kind"}},
	}
	if len(got) != len(want) {
		t.Fatalf("Manifests = %+v", got)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Builtin != want[i].Builtin || !slices.Equal(got[i].Slots, want[i].Slots) || got[i].Slots == nil {
			t.Errorf("Manifests[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func applyFails(t *testing.T, m contract.Manifest) string {
	t.Helper()
	rt := newRT(t, m)
	reconcile(t, rt, ent(m.ID, "{}"))
	if err := rt.CheckActive([]Entry{ent(m.ID, "{}")}); err == nil {
		t.Fatal("CheckActive accepted the plugin")
	}
	if st := status(t, rt, m.ID); st.State != contract.PluginFailed || st.Current != nil {
		t.Fatalf("status = %+v, want a failed plugin with no running instance", st)
	}
	if n := runtimeCount(rt, m.ID, hook.EventApplyFailed); n != 1 {
		t.Errorf("apply_failed = %d, want 1", n)
	}
	return status(t, rt, m.ID).Why
}

func TestApplyRegisteringAnUndeclaredSlotFails(t *testing.T) {
	why := applyFails(t, contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		if _, err := c.Registry().Strategy("s", &fakeStrat{tag: "s"}); err != nil {
			return wrap(err)
		}
		_, err := c.Registry().Store(fakeStore{})
		return wrap(err)
	}})
	if !strings.Contains(why, "slot store") || !strings.Contains(why, "Slots does not list") {
		t.Errorf("why = %q", why)
	}
}

func TestApplyIgnoringTheErrorOfAnUndeclaredSlotStillFails(t *testing.T) {
	applyFails(t, contract.Manifest{ID: "p", Slots: []string{}, Apply: func(c contract.Ctx) error {
		if _, err := c.Registry().Strategy("s", &fakeStrat{tag: "s"}); err == nil {
			t.Error("an undeclared slot was accepted")
		}
		return nil
	}})
}

func TestApplyNotRegisteringADeclaredSlotFails(t *testing.T) {
	why := applyFails(t, contract.Manifest{ID: "p", Slots: []string{"strategy", "store"}, Apply: func(c contract.Ctx) error {
		_, err := c.Registry().Strategy("s", &fakeStrat{tag: "s"})
		return wrap(err)
	}})
	if !strings.Contains(why, "declares the slots store") {
		t.Errorf("why = %q", why)
	}
}

func TestApplyUndoingADeclaredSlotFails(t *testing.T) {
	applyFails(t, contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		undo, err := c.Registry().Strategy("s", &fakeStrat{tag: "s"})
		if err != nil {
			return wrap(err)
		}
		undo()
		return nil
	}})
}

func TestApplyRegisteringADeclaredSlotTwiceIsOneSlot(t *testing.T) {
	rt := newRT(t, contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		for _, name := range []string{"a", "b"} {
			if _, err := c.Registry().Strategy(name, &fakeStrat{tag: name}); err != nil {
				return wrap(err)
			}
		}
		return nil
	}})
	reconcile(t, rt, ent("p", "{}"))
	s, release := rt.Acquire()
	defer release()
	if _, ok := s.Strategy("a"); !ok {
		t.Error("strategy a is missing")
	}
	if _, ok := s.Strategy("b"); !ok {
		t.Error("strategy b is missing")
	}
}

func TestApplyWithNoSlotsAndNoRegistrationIsFine(t *testing.T) {
	rt := newRT(t, contract.Manifest{ID: "p", Slots: []string{}, Provides: []string{"svc"}, Apply: func(c contract.Ctx) error {
		return wrap(c.Provide("svc", 1))
	}})
	reconcile(t, rt, ent("p", "{}"))
	if err := rt.CheckActive([]Entry{ent("p", "{}")}); err != nil {
		t.Fatal(err)
	}
}

func TestSlotMismatchOnReloadRollsBack(t *testing.T) {
	m := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == `"skip"` {
			return nil
		}
		_, err := c.Registry().Strategy("s", &fakeStrat{tag: string(c.Config())})
		return wrap(err)
	}}
	rt := newRT(t, m)
	good := []Entry{ent("p", `"v1"`)}
	reconcile(t, rt, good...)
	skip := []Entry{ent("p", `"skip"`)}
	pr := prepare(t, rt, skip...)
	defer func() {
		if err := pr.Discard(); err != nil {
			t.Errorf("Discard: %v", err)
		}
	}()
	err := pr.CheckActive(skip)
	if err == nil || !strings.Contains(err.Error(), "rolled back") || !strings.Contains(err.Error(), "declares the slots strategy") {
		t.Fatalf("CheckActive = %v, want the reload refused as a rollback naming the slot", err)
	}
	if st := preparedStatus(t, pr, "p"); !st.RolledBack {
		t.Errorf("status = %+v, want RolledBack", st)
	}
	if got := strat(rt, "s"); got != `"v1"` {
		t.Errorf("the running strategy = %q, want the previous instance's", got)
	}
}

func TestStartupRefusesAMismatchedPlugin(t *testing.T) {
	m := contract.Manifest{ID: "p", Slots: []string{"strategy"}, Apply: noop}
	rt := newRT(t, m)
	entries := []Entry{ent("p", "{}")}
	pr := prepare(t, rt, entries...)
	defer func() {
		if err := pr.Discard(); err != nil {
			t.Errorf("Discard: %v", err)
		}
	}()
	if err := pr.CheckActive(entries); err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("CheckActive = %v, want the plugin refused as failed", err)
	}
}

func TestRepublishIsLimitedToDeclaredSlots(t *testing.T) {
	var rep contract.Republisher
	rt := newRT(t, livePlugin("r", &rep, nil, nil))
	reconcile(t, rt, ent("r", "{}"))
	if err := rep.Republish(only("x")); err != nil {
		t.Fatal(err)
	}
	before := rt.cur.Load()
	g := gen(rt)

	err := rep.Republish(func(r contract.Registry) error {
		if _, err := r.Strategy("ok", &fakeStrat{tag: "ok"}); err != nil {
			return wrap(err)
		}
		_, err := r.Store(fakeStore{})
		return wrap(err)
	})
	if err == nil || !strings.Contains(err.Error(), "slot store") {
		t.Fatalf("Republish of an undeclared slot = %v", err)
	}
	if rt.cur.Load() != before || gen(rt) != g {
		t.Error("a refused Republish changed the current set")
	}
	if got := strat(rt, "ok"); got != "" {
		t.Errorf("the strategy of the refused Republish is published: %q", got)
	}
	if got := strat(rt, "x"); got != "x" {
		t.Errorf("the previous republished strategy = %q, want x kept", got)
	}

	err = rep.Republish(func(r contract.Registry) error {
		if _, err := r.Store(fakeStore{}); err == nil {
			t.Error("the registration of an undeclared slot returned no error")
		}
		return nil
	})
	if err == nil {
		t.Error("a Republish whose fn ignored the refusal of an undeclared slot succeeded")
	}
}

func TestRepublishKeepsTheSlotSetOfTheManifest(t *testing.T) {
	var rep contract.Republisher
	rt := newRT(t, livePlugin("r", &rep, nil, nil))
	reconcile(t, rt, ent("r", "{}"))
	if err := rep.Republish(only("x", "y")); err != nil {
		t.Fatal(err)
	}
	if err := rep.Republish(func(contract.Registry) error { return nil }); err != nil {
		t.Fatal(err)
	}
	in := rt.cur.Load().members[0]
	got := slotSet(in.parts)
	for _, bd := range rt.cur.Load().bundles {
		for slot := range slotSet(bd.parts) {
			got[slot] = true
		}
	}
	if len(got) != 1 || !got["strategy"] {
		t.Errorf("slots in the published set = %v, want exactly the manifest's strategy", got)
	}
}

func TestSetMembersAndServiceProvider(t *testing.T) {
	p := contract.Manifest{ID: "p", Slots: []string{}, Provides: []string{"svc.p"}, Apply: func(c contract.Ctx) error { return wrap(c.Provide("svc.p", 1)) }}
	q := contract.Manifest{ID: "q", Slots: []string{}, Requires: []string{"svc.p"}, Provides: []string{"svc.q"}, Apply: func(c contract.Ctx) error { return wrap(c.Provide("svc.q", 2)) }}
	off := contract.Manifest{ID: "off", Slots: []string{}, Apply: noop}
	rt := newRT(t, q, p, off)
	reconcile(t, rt, ent("q", "{}"), ent("p", "{}"))

	s, release := rt.Acquire()
	defer release()
	members := s.MemberIDs()
	if !slices.Equal(members, []string{"p", "q"}) {
		t.Fatalf("MemberIDs = %v, want [p q]", members)
	}
	members[0] = "changed"
	if again := s.MemberIDs(); !slices.Equal(again, []string{"p", "q"}) {
		t.Errorf("MemberIDs = %v after the caller edited a returned copy", again)
	}
	for name, want := range map[string]string{"svc.p": "p", "svc.q": "q"} {
		if got, ok := s.ServiceProvider(name); !ok || got != want {
			t.Errorf("ServiceProvider(%s) = %q, %v, want %q", name, got, ok, want)
		}
	}
	if got, ok := s.ServiceProvider("svc.none"); ok || got != "" {
		t.Errorf("ServiceProvider of a service nobody provides = %q, %v", got, ok)
	}
	if ids := rt.cur.Load().MemberIDs(); len(ids) != 2 {
		t.Errorf("the acquired set has %d members", len(ids))
	}
	rt2 := newRT(t, p)
	s2, release2 := rt2.Acquire()
	defer release2()
	if ids := s2.MemberIDs(); ids == nil || len(ids) != 0 {
		t.Errorf("the empty set's members = %#v, want an empty non-nil list", ids)
	}
}

func TestMemberIDsAreSortedWhateverTheDependencyOrder(t *testing.T) {
	z := contract.Manifest{ID: "z", Slots: []string{}, Provides: []string{"svc.z"}, Apply: func(c contract.Ctx) error { return wrap(c.Provide("svc.z", 1)) }}
	a := contract.Manifest{ID: "a", Slots: []string{}, Requires: []string{"svc.z"}, Apply: noop}
	rt := newRT(t, a, z)
	reconcile(t, rt, ent("a", "{}"), ent("z", "{}"))
	s, release := rt.Acquire()
	defer release()
	if got := s.MemberIDs(); !slices.Equal(got, []string{"a", "z"}) {
		t.Errorf("MemberIDs = %v, want [a z]", got)
	}
}
