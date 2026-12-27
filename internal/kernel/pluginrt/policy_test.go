package pluginrt

import (
	"context"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type emptyPolicy struct{}

func (emptyPolicy) Table() (contract.PolicyTable, error) { return contract.PolicyTable{}, nil }

func policyPlugin(id, name string) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{"policy"}, Apply: func(c contract.Ctx) error {
		undo, err := c.Registry().Policy(name, emptyPolicy{})
		if err != nil {
			return wrap(err)
		}
		c.OnDispose(undo)
		return nil
	}}
}

func TestPolicyRegistrationByName(t *testing.T) {
	rt := newRT(t, policyPlugin("a", "first"), policyPlugin("b", "second"))
	defer stopRT(t, rt)
	reconcile(t, rt, ent("a", "{}"))
	set, release := rt.Acquire()
	if p, ok := set.Policy("first"); !ok || p.PluginID != "a" || p.Impl == nil {
		t.Errorf("first = %+v, %v", p, ok)
	}
	if _, ok := set.Policy("second"); ok {
		t.Error("disabled policy is registered")
	}
	if _, ok := set.Policy(contract.StandardPolicy); ok {
		t.Error("kernel standard mode must not appear as a plugin")
	}
	policies := set.Policies()
	delete(policies, "first")
	if len(set.Policies()) != 1 {
		t.Error("Policies exposed the set's map")
	}
	release()
	reconcile(t, rt, ent("a", "{}"), ent("b", "{}"))
	set, release = rt.Acquire()
	defer release()
	if p, ok := set.Policy("second"); !ok || p.PluginID != "b" {
		t.Errorf("enabled second = %+v, %v", p, ok)
	}
}

func TestPolicyRegistrationRejectsDuplicateAndStandard(t *testing.T) {
	for _, tc := range []struct{ name, first, second, why string }{
		{"duplicate", "mode", "mode", `"mode"`},
		{"reserved", "mode", contract.StandardPolicy, `"standard"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := newRT(t, policyPlugin("a", tc.first), policyPlugin("b", tc.second))
			defer stopRT(t, rt)
			entries := []Entry{ent("a", "{}"), ent("b", "{}")}
			pr := prepare(t, rt, entries...)
			defer func() {
				if err := pr.Discard(); err != nil {
					t.Errorf("Discard: %v", err)
				}
			}()
			if err := pr.CheckActive(entries); err == nil || !strings.Contains(err.Error(), tc.why) {
				t.Errorf("CheckActive = %v, want conflicting name %s", err, tc.why)
			}
			if _, ok := pr.Set().Policy(tc.first); !ok {
				t.Error("first registration was lost")
			}
			if p, ok := pr.Set().Policy(tc.second); ok && p.PluginID == "b" {
				t.Error("conflicting plugin was retained")
			}
		})
	}
}

func TestPolicyReservedNameCannotBeIgnored(t *testing.T) {
	m := contract.Manifest{ID: "p", Slots: []string{"policy"}, Apply: func(c contract.Ctx) error {
		_, err := c.Registry().Policy(contract.StandardPolicy, emptyPolicy{})
		if err == nil {
			t.Error("reserved name was accepted")
		}
		return nil
	}}
	rt := newRT(t, m)
	defer stopRT(t, rt)
	pr := prepare(t, rt, ent("p", "{}"))
	defer func() {
		if err := pr.Discard(); err != nil {
			t.Errorf("Discard: %v", err)
		}
	}()
	if err := pr.CheckActive([]Entry{ent("p", "{}")}); err == nil {
		t.Error("ignored registration error did not fail Apply")
	}
}

func stopRT(t *testing.T, rt *Runtime) {
	t.Helper()
	if err := rt.Stop(context.Background()); err != nil {
		t.Errorf("Stop: %v", err)
	}
}
