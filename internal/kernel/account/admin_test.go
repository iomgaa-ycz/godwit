package account

import (
	"errors"
	"testing"
	"time"
)

func TestAdminViewCopiesAndManualClear(t *testing.T) {
	tb := newTable(t, acct("a", "m"), tmpl("template", "m"))
	e := tb.byID["a"]
	e.until = time.Now().Add(time.Hour)
	e.mark = coolMark{kind: markRate, rateN: 4}
	e.models["m"] = time.Now().Add(time.Hour)
	e.lockCredential()
	view := tb.AdminStatuses()
	if len(view) != 1 || view[0].Generation != gen1 || !view[0].CredentialLocked {
		t.Fatalf("view %+v", view)
	}
	view[0].Models[0] = "changed"
	delete(view[0].ModelCooldowns, "m")
	if tb.AdminStatuses()[0].Models[0] != "m" || len(e.models) != 1 {
		t.Fatal("read view aliased table")
	}
	if _, err := tb.ClearCooldowns("a", 0); !errors.Is(err, ErrStaleAccount) {
		t.Fatal("stale clear accepted")
	}
	if _, err := tb.ClearCooldowns("template", gen1); !errors.Is(err, ErrTemplateAccount) {
		t.Fatal("template clear accepted")
	}
	if _, err := tb.ClearCooldowns("missing", gen1); !errors.Is(err, ErrUnknownAccount) {
		t.Fatal("unknown clear accepted")
	}
	got, err := tb.ClearCooldowns("a", gen1)
	if err != nil || got.Models != 1 || got.Until.IsZero() || !got.CredentialLocked {
		t.Fatalf("clear %+v %v", got, err)
	}
	if !e.until.IsZero() || len(e.models) != 0 || e.mark != (coolMark{}) || !e.locked() {
		t.Fatal("clear state wrong")
	}
	select {
	case <-tb.Changed():
	default:
		t.Fatal("clear did not trigger save")
	}
	if _, err := tb.ClearCooldowns("a", gen1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tb.Changed():
		t.Fatal("no-op clear triggered save")
	default:
	}
}

func TestAdminCooldownsOnlyExposeAndCountActiveTimers(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	e := tb.byID["a"]
	now := time.Now()
	e.until = now.Add(-time.Second)
	e.models["expired"] = now.Add(-time.Second)
	e.models["active"] = now.Add(time.Hour)
	view := tb.AdminStatuses()[0]
	if !view.CooldownUntil.IsZero() || len(view.ModelCooldowns) != 1 || view.ModelCooldowns["active"].IsZero() {
		t.Fatal(view)
	}

	if e.until.IsZero() || len(e.models) != 2 {
		t.Fatal("read mutated timers")
	}
	got, err := tb.ClearCooldowns("a", gen1)
	if err != nil || !got.Until.IsZero() || got.Models != 1 || len(e.models) != 0 {
		t.Fatal(got, err)
	}
	e.until = now.Add(time.Hour)
	e.models["expired"] = now.Add(-time.Second)
	got, err = tb.ClearCooldowns("a", gen1)
	if err != nil || got.Until.IsZero() || got.Models != 0 {
		t.Fatal(got, err)
	}
}
