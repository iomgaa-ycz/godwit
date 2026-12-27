package hook_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type tablePolicy struct {
	read func() (contract.PolicyTable, error)
}

func (p tablePolicy) Table() (contract.PolicyTable, error) { return p.read() }

func TestPolicyTableGuard(t *testing.T) {
	budget := contract.Limit(0)
	for _, tc := range []struct {
		name     string
		read     func() (contract.PolicyTable, error)
		failed   bool
		panicked bool
	}{
		{"table", func() (contract.PolicyTable, error) { return contract.PolicyTable{RetryBudget: &budget}, nil }, false, false},
		{"error", func() (contract.PolicyTable, error) { return contract.PolicyTable{RetryBudget: &budget}, errPlain }, true, false},
		{"panic", func() (contract.PolicyTable, error) { panic("table broke") }, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, log := newGuard()
			table, err := g.PolicyTable(hook.Part[contract.Policy]{PluginID: "p", Impl: tablePolicy{read: tc.read}})
			if (err != nil) != tc.failed {
				t.Fatalf("PolicyTable error = %v, want failed %v", err, tc.failed)
			}
			if tc.failed {
				if !reflect.DeepEqual(table, contract.PolicyTable{}) {
					t.Errorf("failed table leaked: %+v", table)
				}
				if !strings.Contains(log.String(), `"slot":"policy"`) || !strings.Contains(log.String(), `"plugin":"p"`) || cnt(g, hook.SlotPolicy, "p", hook.EventInternal) != 1 {
					t.Errorf("missing failure log/count: %s, %v", log.String(), g.Counts())
				}
				if tc.panicked && cnt(g, hook.SlotPolicy, "p", hook.EventPanic) != 1 {
					t.Error("panic not counted")
				}
				if !tc.panicked && !errors.Is(err, errPlain) {
					t.Errorf("original error lost: %v", err)
				}
			} else if table.RetryBudget == nil || *table.RetryBudget != 0 || len(g.Counts()) != 0 {
				t.Errorf("table %+v, counts %v", table, g.Counts())
			}
		})
	}
}

type defaultsKind struct {
	contract.Kind
	panics bool
}

func (k defaultsKind) Defaults() contract.GovernanceDefaults {
	if k.panics {
		panic("defaults broke")
	}
	return contract.GovernanceDefaults{Retries: 2, BackoffBase: time.Second, BackoffMax: 3 * time.Second}
}

func TestKindDefaultsGuard(t *testing.T) {
	for _, panics := range []bool{false, true} {
		g, log := newGuard()
		d, err := g.KindDefaults(hook.Part[contract.Kind]{PluginID: "k", Impl: defaultsKind{panics: panics}})
		if panics {
			if err == nil || d != (contract.GovernanceDefaults{}) || cnt(g, hook.SlotKind, "k", hook.EventPanic) != 1 || cnt(g, hook.SlotKind, "k", hook.EventInternal) != 1 || !strings.Contains(log.String(), `"slot":"kind"`) {
				t.Errorf("defaults %+v, err %v, counts %v, log %s", d, err, g.Counts(), log.String())
			}
		} else if err != nil || d.Retries != 2 || d.BackoffBase != time.Second || d.BackoffMax != 3*time.Second || len(g.Counts()) != 0 {
			t.Errorf("defaults %+v, err %v, counts %v", d, err, g.Counts())
		}
	}
}
