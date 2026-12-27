package pluginrt

import (
	"context"
	"log/slog"
	"slices"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestHostServiceSuppressesOnlyDeclaredWarning(t *testing.T) {
	h := &recordLog{}
	log := slog.New(h)
	rt, err := New([]contract.Manifest{providerOf("provider", "ledger.query", "unused")}, hook.NewGuard(log), log, "ledger.query")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	reconcile(t, rt, ent("provider", "{}"))
	var names []string
	for _, w := range h.warnings() {
		names = append(names, w.service)
	}
	if !slices.Equal(names, []string{"unused"}) || runtimeCount(rt, "provider", hook.EventUnrequired) != 1 {
		t.Fatalf("warnings %v", names)
	}
	set, release := rt.Acquire()
	defer release()
	if value, ok := set.Service("ledger.query"); !ok || value != "secret-value-of-ledger.query" {
		t.Fatal("declared service lookup failed")
	}
	if value, ok := set.Service("missing"); ok || value != nil {
		t.Fatal("missing service exists")
	}
}
