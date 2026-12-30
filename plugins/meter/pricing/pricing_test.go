package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func start(t *testing.T, services map[string]any, raw json.RawMessage) (*pluginrt.Runtime, error) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	rt, err := pluginrt.NewWithHost(contract.Registered(), hook.NewGuard(log), log, pluginrt.Host{Reads: []string{pricingapi.ServiceTable}, Provides: services})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	entries := []pluginrt.Entry{{ID: ID, Config: raw}}
	if err := rt.Reconcile(entries); err != nil {
		return rt, fmt.Errorf("reconcile: %w", err)
	}
	if err := rt.CheckActive(entries); err != nil {
		return rt, fmt.Errorf("check active: %w", err)
	}
	return rt, nil
}

func TestThePluginMetersWithoutRefusingAndServesAnEmptyTable(t *testing.T) {
	rt, err := start(t, pricingtest.Services(), pricingtest.Config())
	if err != nil {
		t.Fatal(err)
	}
	set, release := rt.Acquire()
	defer release()
	meters := set.Meter()
	if len(meters) != 1 || meters[0].PluginID != ID {
		t.Fatalf("meters = %+v", meters)
	}
	m, call := meters[0].Impl, &contract.Call{ID: "c"}
	if err := m.Reserve(t.Context(), call); err != nil {
		t.Errorf("Reserve = %v", err)
	}
	service, ok := set.Service(pricingapi.ServiceTable)
	prices, typed := service.(pricingapi.Table)
	if !ok || !typed {
		t.Fatalf("price table = %T, %v", service, ok)
	}
	state := prices.State(time.Now())
	if state.Display != (pricingapi.Display{Currency: "USD"}) || state.CostLog.Storage != "memory" {
		t.Errorf("state = %+v", state)
	}
	if _, _, ok := state.Prices.Price("a", "m"); ok {
		t.Error("the empty table has a price")
	}
	if _, ok := state.Prices.ListPrice("m"); ok {
		t.Error("the empty table has a list price")
	}
}

func TestThePluginRefusesABadConfiguration(t *testing.T) {
	for _, raw := range []string{``, `null`, `[]`, `{}`, `{"memory_only": false}`, `{"memory_only": null}`, `{"memory_only": true, "fx_sync": null}`, `{"memory_only": true, "other": 1}`, `{"memory_only": true} {}`} {
		if _, err := start(t, pricingtest.Services(), json.RawMessage(raw)); err == nil {
			t.Errorf("configuration %q is accepted", raw)
		}
	}
}

func TestThePluginNeedsTheCostsWriterOfTheHost(t *testing.T) {
	if _, err := start(t, nil, pricingtest.Config()); err == nil {
		t.Error("the plugin is active without the host service")
	}
	if _, err := start(t, map[string]any{pricingapi.ServiceCostsWriter: 1}, pricingtest.Config()); err == nil {
		t.Error("the plugin takes a host service of another type")
	}
}
