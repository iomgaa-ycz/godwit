package ordered

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type fakeCtx struct {
	contract.Ctx
	cfg      json.RawMessage
	reg      *fakeRegistry
	disposed int
}

func (c *fakeCtx) ID() string                  { return ID }
func (c *fakeCtx) Config() json.RawMessage     { return c.cfg }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(func())            { c.disposed++ }

type fakeRegistry struct {
	contract.Registry
	name     string
	strategy contract.Strategy
}

func (r *fakeRegistry) Strategy(name string, s contract.Strategy) (contract.Undo, error) {
	r.name, r.strategy = name, s
	return func() {}, nil
}

func TestOrderKeepsTheOrder(t *testing.T) {
	busy := []contract.QuotaWindow{{Name: "5h", Used: 99.5}}
	cands := []contract.Candidate{
		{AccountID: "a", Weight: 1, Quota: busy},
		{AccountID: "b", Weight: 1000},
		{AccountID: "c", Cooling: true},
		{AccountID: "d", Weight: 7},
		{AccountID: "e"},
	}
	for n := 0; n <= len(cands); n++ {
		got, err := strategy{}.Order(context.Background(), &contract.Call{Model: "m"}, cands[:n])
		if err != nil {
			t.Fatalf("Order of %d candidates: %v", n, err)
		}
		want := make([]int, n)
		for i := range want {
			want[i] = i
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Order of %d candidates = %v, want %v", n, got, want)
		}
		if err := contract.ValidatePermutation(n, got); err != nil {
			t.Errorf("Order of %d candidates is not a permutation: %v", n, err)
		}
	}
}

func TestApplyRegistersTheStrategy(t *testing.T) {
	c := &fakeCtx{reg: &fakeRegistry{}}
	if err := apply(c); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if c.reg.name != "ordered" || c.reg.strategy == nil || c.disposed != 1 {
		t.Errorf("registered %q (%v), disposed %d; want the strategy ordered, undone once on dispose", c.reg.name, c.reg.strategy, c.disposed)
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
		if c.reg.strategy != nil {
			t.Errorf("apply with %q registered a strategy and then failed", bad)
		}
	}
}

func TestRegistered(t *testing.T) {
	for _, m := range contract.Registered() {
		if m.ID == "ordered" {
			return
		}
	}
	t.Fatal("plugin ordered is not registered")
}
