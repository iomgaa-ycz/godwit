package account

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func applyAccount(t *testing.T, tb *Table, a Account) {
	t.Helper()
	p, err := NewPlan([]Account{a}, func(string, json.RawMessage) (any, error) { return struct{}{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	tb.Apply(p)
}

func TestDiscoveryIdentityRetentionAndInvalidation(t *testing.T) {
	for _, c := range []struct {
		name       string
		change     func(*Account)
		invalidate bool
	}{
		{"models", func(a *Account) { a.Models = []string{"other"} }, false},
		{"proxy", func(a *Account) { a.Proxy = "direct" }, false},
		{"priority", func(a *Account) { a.Priority = 2 }, false},
		{"weight", func(a *Account) { a.Weight = 2 }, false},
		{"limits", func(a *Account) { a.Limits.MaxRPM = 5 }, false},
		{"settings formatting", func(a *Account) { a.Settings = []byte(`{ "a" : 1 }`) }, false},
		{"settings content", func(a *Account) { a.Settings = []byte(`{"a":2}`) }, true},
		{"credential", func(a *Account) { a.Credential = contract.NewCredential([]byte("different")) }, true},
		{"adapter", func(a *Account) { a.Adapter = "new-adapter" }, true},
		{"template", func(a *Account) {
			a.Template = true
			a.AutoModels = false
			a.AutoModelsSet = false
			a.Credential = contract.Credential{}
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := autoAcct("a", "hand")
			a.Settings = []byte(`{"a":1}`)
			tb := newTable(t, a)
			id := identityOf(t, tb, "a")
			if _, err := tb.SetGoodList("a", id, []string{"listed"}, time.Now(), nil); err != nil {
				t.Fatal(err)
			}
			var deleted bool
			tb.SetListSink(func(_ string, identity string, names []string, _ time.Time) {
				if names == nil {
					state, ok := tb.ListState("a")
					deleted = ok && state.Identity == identity && len(state.Names) == 0
				}
			})
			c.change(&a)
			applyAccount(t, tb, a)
			s := tb.adminStatus(tb.byID["a"], time.Now()).Discovery
			if c.invalidate {
				if len(s.Models) != 0 || !s.FetchedAt.IsZero() || !s.AttemptedAt.IsZero() || !deleted {
					t.Fatalf("list survived identity change: %+v deleted=%v", s, deleted)
				}
			} else if !slices.Equal(s.Models, []string{"listed"}) || deleted {
				t.Fatalf("list lost without identity change: %+v", s)
			}
		})
	}
}

func TestDiscoveryUnservedRecheckPrecedenceAndWholeFailureWriteback(t *testing.T) {
	tb := newTable(t, autoAcct("a", "hand"))
	id := identityOf(t, tb, "a")
	if _, err := tb.SetGoodList("a", id, []string{"one"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if err := tb.Fail("a", 1, "one", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := tb.SetGoodList("a", id, []string{"two"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if why := tb.Unusable("a", 1, "one", time.Now()); why != "unserved" {
		t.Fatal(why)
	}
	if why := tb.Unusable("a", 0, "one", time.Now()); why != "changed" {
		t.Fatal(why)
	}
	f := &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "one", Until: time.Now().Add(time.Hour)}}
	if _, err := tb.FailChangesFor("a", 1, "one", "one", f, false, time.Now(), nil); !errors.Is(err, ErrModelLeftServed) {
		t.Fatal(err)
	}
	if s := tb.AdminStatuses()[0]; !s.CooldownUntil.IsZero() || len(s.ModelCooldowns) != 0 {
		t.Fatalf("late report changed cooldowns: %+v", s)
	}
}

func TestDiscoveryCaseOnlyGoodListChangeDropsInFlightUpstreamCooldown(t *testing.T) {
	tb := newTable(t, autoAcct("a", "hand"))
	id := identityOf(t, tb, "a")
	if _, err := tb.SetGoodList("a", id, []string{"Model-A"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tb.SetGoodList("a", id, []string{"model-a"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	sameUpstream := &contract.Failure{
		Category: contract.Transient, Pushback: true,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "Model-A", Until: time.Now().Add(time.Hour)},
	}
	if _, err := tb.FailChangesFor("a", 1, "Model-A", "Model-A", sameUpstream, false, time.Now(), nil); !errors.Is(err, ErrModelLeftServed) {
		t.Fatalf("err %v, want ErrModelLeftServed", err)
	}
	otherUpstream := &contract.Failure{
		Category: contract.Transient,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "other-model", Until: time.Now().Add(time.Hour)},
	}
	if _, err := tb.FailChangesFor("a", 1, "Model-A", "Model-A", otherUpstream, false, time.Now(), nil); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("err %v, want ErrUnknownModel", err)
	}
	if s := tb.AdminStatuses()[0]; !s.CooldownUntil.IsZero() || len(s.ModelCooldowns) != 0 {
		t.Fatalf("in-flight case change wrote cooldowns: %+v", s)
	}
}

func TestDiscoveryReloadDefaultExplicitFieldsDoNotBumpGeneration(t *testing.T) {
	a := Account{ID: "a", Adapter: "up", Models: []string{"m"}}
	tb := newTable(t, a)
	var records []contract.Record
	tb.SetReporter(nil, func(rs []contract.Record) { records = append(records, rs...) })
	explicit := Account{
		ID: "a", Adapter: "up", Models: []string{"m"},
		AutoModels: false, AutoModelsSet: true,
		ExcludeModels: []string{}, ExcludeModelsSet: true,
	}
	applyAccount(t, tb, explicit)
	if s := tb.AdminStatuses()[0]; s.Generation != 1 {
		t.Fatalf("generation %d, want 1", s.Generation)
	}
	if len(records) != 0 {
		t.Fatalf("unexpected account change records: %+v", records)
	}
}

func TestDiscoveryPlanReportsMissingAdapterBeforeUnsupportedAutoModels(t *testing.T) {
	missingErr := errors.New(`adapter "missing" is not in the plugin set`)
	_, err := NewPlan(
		[]Account{{ID: "a", Adapter: "missing", AutoModels: true, AutoModelsSet: true}},
		func(string, json.RawMessage) (any, error) { return nil, missingErr },
		func(string) bool { return false },
	)
	if !errors.Is(err, missingErr) || errors.Is(err, ErrAutoUnsupported) {
		t.Fatalf("err %v, want the missing-adapter parse error", err)
	}
}
