package pluginrt

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const hostedService = "host.facts"

func newHosted(t *testing.T, provides map[string]any, ms ...contract.Manifest) (*Runtime, *recordLog) {
	t.Helper()
	h := &recordLog{}
	log := slog.New(h)
	rt, err := NewWithHost(ms, hook.NewGuard(log), log, Host{Provides: provides})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return rt, h
}

func hostedIn(rt *Runtime) any {
	set, release := rt.Acquire()
	defer release()
	v, _ := set.Service(hostedService)
	return v
}

func TestHostProvidedServiceWithoutARequirerIsSilent(t *testing.T) {
	rt, h := newHosted(t, map[string]any{hostedService: "v"}, providerOf("p", "svc"), stratPlugin("s", "k", nil, nil))
	if hostedIn(rt) != "v" {
		t.Fatal("the set before the first swap lacks the host service")
	}
	reconcile(t, rt, ent("s", "1"))
	reconcile(t, rt, ent("s", "2"))
	if hostedIn(rt) != "v" {
		t.Fatal("a published set lacks the host service")
	}
	if got := h.warnings(); len(got) != 0 {
		t.Fatalf("warnings %+v", got)
	}
	reconcile(t, rt, ent("p", "{}"))
	if got := h.warnings(); len(got) != 1 || got[0].service != "svc" || runtimeCount(rt, "", hook.EventUnrequired) != 0 {
		t.Fatalf("warnings %+v, want only the plugin's own service", got)
	}
}

func TestHostProvidedServiceReachesItsRequirers(t *testing.T) {
	var applies atomic.Int32
	var rep contract.Republisher
	var got any
	needs := contract.Manifest{ID: "needs", Slots: []string{"strategy"}, Requires: []string{hostedService}, Apply: func(c contract.Ctx) error {
		if string(c.Config()) == "bad" {
			return context.Canceled
		}
		applies.Add(1)
		v, ok := c.Service(hostedService)
		if !ok {
			t.Error("the host service is missing")
		}
		got = v
		r, err := c.Republisher()
		if err != nil {
			return wrap(err)
		}
		rep = r
		_, err = c.Registry().Strategy("needs", &fakeStrat{tag: "needs"})
		return wrap(err)
	}}
	undeclared := contract.Manifest{ID: "undeclared", Slots: []string{}, Apply: func(c contract.Ctx) error {
		if _, ok := c.Service(hostedService); ok {
			t.Error("a plugin took the host service without declaring it")
		}
		return nil
	}}
	rt, _ := newHosted(t, map[string]any{hostedService: "v"}, needs, undeclared, stratPlugin("other", "o", nil, nil))

	reconcile(t, rt, ent("needs", "1"), ent("undeclared", "{}"), ent("other", "1"))
	if got != "v" || applies.Load() != 1 || runtimeCount(rt, "undeclared", hook.EventUndeclared) != 1 {
		t.Fatalf("service %v after %d applies", got, applies.Load())
	}
	reconcile(t, rt, ent("needs", "1"), ent("other", "2"))
	if applies.Load() != 1 {
		t.Fatal("an unrelated change replaced the requirer of a host service")
	}
	if err := rep.Republish(only("x")); err != nil {
		t.Fatal(err)
	}
	if hostedIn(rt) != "v" {
		t.Fatal("a republished set lacks the host service")
	}
	reconcile(t, rt, ent("needs", "bad"), ent("other", "2"))
	if st := status(t, rt, "needs"); st.State != contract.PluginActive || strat(rt, "needs") != "needs" {
		t.Fatalf("the requirer did not roll back: %+v", st)
	}
	reconcile(t, rt, ent("needs", "2"))
	if applies.Load() != 2 || hostedIn(rt) != "v" {
		t.Fatalf("%d applies after a new configuration", applies.Load())
	}
}

func TestRequirerWaitsWhenTheHostProvidesNothing(t *testing.T) {
	rt := newRT(t, requirerOf("needs", hostedService))
	reconcile(t, rt, ent("needs", "{}"))
	if st := status(t, rt, "needs"); st.State != contract.PluginPending || !strings.Contains(st.Why, hostedService) {
		t.Fatalf("status %+v", st)
	}
}

func TestOnlyTheHostProvidesItsServices(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for name, tc := range map[string]struct {
		provides map[string]any
		ms       []contract.Manifest
		want     []string
	}{
		"a plugin declares the same service": {map[string]any{hostedService: "v"}, []contract.Manifest{providerOf("rival", "svc", hostedService)}, []string{"rival", hostedService, "only the host provides"}},
		"no value":                           {map[string]any{hostedService: nil}, nil, []string{hostedService}},
		"no name":                            {map[string]any{"": "v"}, nil, []string{"no name"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewWithHost(tc.ms, hook.NewGuard(log), log, Host{Provides: tc.provides})
			if err == nil {
				t.Fatal("accepted")
			}
			for _, word := range tc.want {
				if !strings.Contains(err.Error(), word) {
					t.Errorf("error %q lacks %q", err, word)
				}
			}
		})
	}
}
