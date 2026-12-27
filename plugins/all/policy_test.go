package all_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

func TestPolicyPluginsMustBeEnabled(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	guard := hook.NewGuard(log)
	rt, err := pluginrt.New(contract.Registered(), guard, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}()
	entries := []pluginrt.Entry{{ID: "experiment"}}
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
		t.Fatal(err)
	}
	part, ok := pr.Set().Policy("experiment")
	if !ok {
		t.Fatal("enabled experiment is missing")
	}
	table, err := guard.PolicyTable(part)
	if err != nil || table.Deadline == nil || *table.Deadline != 0 {
		t.Errorf("experiment deadline = %+v, err %v", table.Deadline, err)
	}
	if _, ok := pr.Set().Policy("online"); ok {
		t.Error("disabled online is present")
	}
	if _, ok := pr.Set().Policy(contract.StandardPolicy); ok {
		t.Error("standard registered as a plugin")
	}
}

func TestPolicyPluginsRejectSettingsDuringPreparation(t *testing.T) {
	for _, id := range []string{"experiment", "online"} {
		t.Run(id, func(t *testing.T) {
			log := slog.New(slog.DiscardHandler)
			rt, err := pluginrt.New(contract.Registered(), hook.NewGuard(log), log)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := rt.Stop(context.Background()); err != nil {
					t.Errorf("Stop: %v", err)
				}
			}()
			entries := []pluginrt.Entry{{ID: id, Config: []byte(`{"stall":"1h"}`)}}
			pr, err := rt.Prepare(entries)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := pr.Discard(); err != nil {
					t.Errorf("Discard: %v", err)
				}
			}()
			if err := pr.CheckActive(entries); err == nil || !strings.Contains(err.Error(), "takes no configuration") {
				t.Errorf("CheckActive = %v, want settings refusal", err)
			}
		})
	}
}
