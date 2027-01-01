package all_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

var builtinSlots = map[string]string{
	"ordered": "strategy", "smart": "strategy", "weighted": "strategy",
	"openai-chat": "ingress", "typesafe-systemone": "ingress", "anthropic-messages": "ingress", "openai-responses": "ingress",
	"static-keys": "auth", "store-keys": "auth",
	"chat-anthropic": "translator", "chat-responses": "translator",
	"chat": "kind", "systemone": "kind",
	"experiment": "policy", "online": "policy",
	"budgets": "meter", "pricing": "meter",
	"ledger":    "observer",
	"anthropic": "upstream", "codex": "upstream", "openai-compat": "upstream", "typesafe": "upstream",
	"file": "store",
}

func TestEveryBuiltinPluginDeclaresItsOneSlot(t *testing.T) {
	registered := contract.Registered()
	if len(registered) != len(builtinSlots) || len(registered) != 23 {
		t.Fatalf("%d plugins registered, want 23", len(registered))
	}
	perSlot := map[string]int{}
	known := map[string]bool{}
	for _, s := range pluginrt.SlotTable() {
		known[s.Name] = true
	}
	for _, m := range registered {
		want, ok := builtinSlots[m.ID]
		switch {
		case !ok:
			t.Errorf("plugin %q is not in the expectation table", m.ID)
		case len(m.Slots) != 1 || m.Slots[0] != want:
			t.Errorf("plugin %q declares %v, want [%s]", m.ID, m.Slots, want)
		case !known[m.Slots[0]]:
			t.Errorf("plugin %q declares the unknown slot %q", m.ID, m.Slots[0])
		}
		if !m.Builtin {
			t.Errorf("plugin %q is not marked Builtin", m.ID)
		}
		if len(m.Slots) > 0 {
			perSlot[m.Slots[0]]++
		}
	}
	wantCounts := map[string]int{
		"strategy": 3, "ingress": 4, "auth": 2, "translator": 2, "kind": 2,
		"policy": 2, "meter": 2, "observer": 1, "upstream": 4, "store": 1,
	}
	if !maps.Equal(perSlot, wantCounts) {
		t.Errorf("plugins per slot = %v, want %v", perSlot, wantCounts)
	}
}

func TestOnlyOnePluginAsksForEachOfTheseHostServices(t *testing.T) {
	for service, want := range map[string]string{pricingapi.ServiceCostsWriter: "pricing", pricingapi.ServiceOverrides: "pricing", budgetsapi.ServiceHost: "budgets"} {
		var asking []string
		for _, m := range contract.Registered() {
			if slices.Contains(m.Requires, service) {
				asking = append(asking, m.ID)
			}
		}
		if !slices.Equal(asking, []string{want}) {
			t.Errorf("plugins that ask for %s = %v, want only %s", service, asking, want)
		}
	}
}

type noTags struct{}

func (noTags) AccountSourceTags() authapi.AccountSourceTagsSnapshot {
	return authapi.AccountSourceTagsSnapshot{}
}

func TestBuiltinSlotsMatchWhatEachPluginRegisters(t *testing.T) {
	configs := map[string]string{
		"budgets":     string(budgetstest.Config()),
		"codex":       fmt.Sprintf(`{"dir": %q}`, t.TempDir()),
		"file":        fmt.Sprintf(`{"dir": %q}`, t.TempDir()),
		"ledger":      fmt.Sprintf(`{"dir": %q, "retention_days": 1, "index_max_calls": 10}`, t.TempDir()),
		"pricing":     string(pricingtest.Config()),
		"static-keys": `{"keys": [{"id": "fake-caller", "key": "fake-key-value"}]}`,
	}
	log := slog.New(slog.DiscardHandler)
	services := budgetstest.Services()
	services[authapi.AccountSourceTagsService], services[authapi.AdminAuthSnapshotService] = noTags{}, store.OpenMemory()
	rt, err := pluginrt.NewWithHost(contract.Registered(), hook.NewGuard(log), log, pluginrt.Host{Provides: services})
	if err != nil {
		t.Fatal(err)
	}
	var entries []pluginrt.Entry
	for _, m := range contract.Registered() {
		cfg, ok := configs[m.ID]
		if !ok {
			cfg = `{}`
		}
		entries = append(entries, pluginrt.Entry{ID: m.ID, Config: json.RawMessage(cfg)})
	}
	pr, err := rt.Prepare(entries)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := pr.Discard(); err != nil {
			t.Errorf("Discard: %v", err)
		}
	}()
	if err := pr.CheckActive(entries); err != nil {
		t.Fatalf("a built-in plugin does not apply with its declared slot: %v", err)
	}
	members := pr.Set().MemberIDs()
	if want := slices.Sorted(maps.Keys(builtinSlots)); !slices.Equal(members, want) {
		t.Errorf("members = %v, want %v", members, want)
	}
}
