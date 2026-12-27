package experiment

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type fakeCtx struct {
	contract.Ctx
	cfg      json.RawMessage
	reg      *fakeRegistry
	disposed int
}

func (c *fakeCtx) Config() json.RawMessage     { return c.cfg }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(func())            { c.disposed++ }

type fakeRegistry struct {
	contract.Registry
	name   string
	policy contract.Policy
}

func (r *fakeRegistry) Policy(name string, p contract.Policy) (contract.Undo, error) {
	r.name, r.policy = name, p
	return func() {}, nil
}

func TestApplyRegistersThePolicy(t *testing.T) {
	c := &fakeCtx{reg: &fakeRegistry{}}
	if err := apply(c); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if c.reg.name != "experiment" || c.reg.policy == nil || c.disposed != 1 {
		t.Errorf("registered %q (%v), disposed %d; want the policy experiment, undone once on dispose", c.reg.name, c.reg.policy, c.disposed)
	}
}

func TestApplyRejectsConfiguration(t *testing.T) {
	for _, ok := range []string{"", "  ", "null", "{}", " {} "} {
		c := &fakeCtx{cfg: json.RawMessage(ok), reg: &fakeRegistry{}}
		if err := apply(c); err != nil {
			t.Errorf("apply with %q = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{`{"first":"a"}`, `[]`, `1`, `{} {}`, `{`} {
		c := &fakeCtx{cfg: json.RawMessage(bad), reg: &fakeRegistry{}}
		if err := apply(c); err == nil {
			t.Errorf("apply with %q = nil, want an error", bad)
		}
		if c.reg.policy != nil {
			t.Errorf("apply with %q registered a policy and then failed", bad)
		}
	}
}

func TestTableMatchesModeParameters(t *testing.T) {
	table, err := (policy{}).Table()
	if err != nil {
		t.Fatal(err)
	}
	if table.RetryBudget == nil || *table.RetryBudget != contract.Unlimited || table.MaxRounds == nil || *table.MaxRounds != contract.Unlimited || table.BackoffBase != nil || table.BackoffMax != nil || table.RoundWaitMax == nil || *table.RoundWaitMax != contract.WaitForStall || table.StallWindow == nil || *table.StallWindow != 30*time.Minute || table.Deadline == nil || *table.Deadline != 0 || table.Fallback == nil || *table.Fallback || table.OnFull == nil || *table.OnFull != contract.FullWait {
		t.Fatalf("mode parameters differ: %+v", table)
	}
	for _, row := range []*contract.FailureRule{table.Pushback, table.Unreached, table.Transient, table.SourceDead} {
		if row == nil || !row.Retry || row.Count || row.MaxFailures != contract.Unlimited {
			t.Errorf("recoverable failure row = %+v", row)
		}
	}
	if row := table.RequestRejected; row == nil || !row.Retry || row.Count || row.MaxFailures != 15 {
		t.Errorf("request rejection row = %+v", row)
	}
}

func TestTableDoesNotShareMutableValues(t *testing.T) {
	first, err := (policy{}).Table()
	if err != nil {
		t.Fatal(err)
	}
	second, err := (policy{}).Table()
	if err != nil {
		t.Fatal(err)
	}
	*first.RetryBudget = 7
	first.Transient.Retry = false
	if *second.RetryBudget != contract.Unlimited || !second.Transient.Retry {
		t.Error("separate table reads share mutable data")
	}
	if !reflect.DeepEqual(first.Pushback, second.Pushback) {
		t.Error("one failure row changed another")
	}
}
