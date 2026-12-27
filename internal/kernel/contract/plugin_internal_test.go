package contract

import (
	"slices"
	"testing"
)

func noApply(Ctx) error { return nil }

func mustPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: no panic", what)
		}
	}()
	f()
}

func TestRegisterRejectsProgrammingErrors(t *testing.T) {
	tab := &manifests{byID: map[string]Manifest{}}
	mustPanic(t, "empty ID", func() { tab.add(Manifest{Apply: noApply}) })
	tab.add(Manifest{ID: "x", Apply: noApply})
	mustPanic(t, "same ID twice", func() { tab.add(Manifest{ID: "x", Apply: noApply}) })
	mustPanic(t, "nil Apply", func() { tab.add(Manifest{ID: "y"}) })
	if got := tab.list(); len(got) != 1 || got[0].ID != "x" {
		t.Errorf("table after the panics = %v, want only x", got)
	}
}

func TestRegisteredSortedByID(t *testing.T) {
	tab := &manifests{byID: map[string]Manifest{}}
	for _, id := range []string{"m", "a", "z", "b"} {
		tab.add(Manifest{ID: id, Apply: noApply})
	}
	var ids []string
	for _, m := range tab.list() {
		ids = append(ids, m.ID)
	}
	if want := []string{"a", "b", "m", "z"}; !slices.Equal(ids, want) {
		t.Errorf("Registered order = %v, want %v", ids, want)
	}
}

func TestRegisteredDoesNotAlias(t *testing.T) {
	tab := &manifests{byID: map[string]Manifest{}}
	req := []string{"s"}
	tab.add(Manifest{ID: "a", Requires: req, Apply: noApply})
	req[0] = "changed"
	got := tab.list()
	got[0].Requires[0] = "changed too"
	if again := tab.list(); again[0].Requires[0] != "s" {
		t.Errorf("Requires = %q, want %q unchanged by callers", again[0].Requires[0], "s")
	}
}

func TestRegisterClonesSlots(t *testing.T) {
	tab := &manifests{byID: map[string]Manifest{}}
	slots := []string{"strategy", "store"}
	tab.add(Manifest{ID: "a", Slots: slots, Builtin: true, Apply: noApply})
	slots[0] = "changed"

	got := tab.list()
	if !slices.Equal(got[0].Slots, []string{"strategy", "store"}) || !got[0].Builtin {
		t.Fatalf("registered = slots %v, builtin %v; want a copy taken at Register", got[0].Slots, got[0].Builtin)
	}
	got[0].Slots[1] = "changed too"
	if again := tab.list(); !slices.Equal(again[0].Slots, []string{"strategy", "store"}) {
		t.Errorf("Slots = %v after a caller edited a returned copy", again[0].Slots)
	}
}

func TestRegisterKeepsNilAndEmptySlotsApart(t *testing.T) {
	tab := &manifests{byID: map[string]Manifest{}}
	tab.add(Manifest{ID: "undeclared", Apply: noApply})
	tab.add(Manifest{ID: "none", Slots: []string{}, Apply: noApply})
	for _, m := range tab.list() {
		switch m.ID {
		case "undeclared":
			if m.Slots != nil || m.Builtin {
				t.Errorf("an undeclared Slots became %#v (builtin %v)", m.Slots, m.Builtin)
			}
		case "none":
			if m.Slots == nil || len(m.Slots) != 0 {
				t.Errorf("an empty Slots became %#v", m.Slots)
			}
		}
	}
}
