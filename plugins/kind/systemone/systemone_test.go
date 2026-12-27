package systemone

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCapabilitiesMeasuresDefaults(t *testing.T) {
	k := kind{}
	if c := k.Capabilities(); c.Streamable {
		t.Errorf("Capabilities = %+v, want not streamable", c)
	}

	if _, ok := any(k).(contract.CacheableKind); ok {
		t.Error("the System One kind implements CacheableKind, want it not cacheable")
	}

	want := []contract.Measure{
		{Name: "input_tokens", Unit: contract.UnitToken, Role: contract.RoleInput},
		{Name: "output_tokens", Unit: contract.UnitToken},
	}
	got := k.Measures()
	if len(got) != len(want) {
		t.Fatalf("Measures = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Measures[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	d := k.Defaults()
	if d.FirstEventTimeout != defaultFirstEventTimeout || d.EventGapTimeout != defaultEventGapTimeout {
		t.Errorf("watchdog defaults = %v, %v; want constants %v, %v", d.FirstEventTimeout, d.EventGapTimeout, defaultFirstEventTimeout, defaultEventGapTimeout)
	}

	if d.Retries != 2 || d.BackoffBase != 500*time.Millisecond || d.BackoffMax != 5*time.Second || d.RoundWaitMax != 30*time.Second || d.Deadline != 15*time.Second {
		t.Errorf("Defaults = %+v, want 2 retries, 500ms backoff capped at 5s, 30s between rounds at most, 15s deadline", d)
	}
}

func TestEstimate(t *testing.T) {
	for _, tc := range []struct {
		size  int
		input float64
	}{
		{400, 100},
		{403, 100},
		{0, 0},
	} {
		call := &contract.Call{Body: []byte(strings.Repeat("x", tc.size))}
		u, err := kind{}.Estimate(context.Background(), call)
		if err != nil {
			t.Fatalf("Estimate(%d bytes): %v", tc.size, err)
		}
		want := contract.Usage{
			"input_tokens":  {Value: tc.input, Source: contract.SourceEstimated},
			"output_tokens": {Value: 0, Source: contract.SourceEstimated},
		}
		if len(u) != len(want) {
			t.Fatalf("Estimate(%d bytes) = %v, want %v", tc.size, u, want)
		}
		for name, q := range want {
			if u[name] != q {
				t.Errorf("Estimate(%d bytes)[%s] = %+v, want %+v", tc.size, name, u[name], q)
			}
		}
		if err := contract.ValidateUsage(kind{}.Measures(), u); err != nil {
			t.Errorf("estimate does not validate: %v", err)
		}
	}
}

func TestCheckConfig(t *testing.T) {
	for _, ok := range []string{"", "  ", "null", "{}", " {} "} {
		if err := checkConfig(json.RawMessage(ok)); err != nil {
			t.Errorf("checkConfig(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{`{"retries":3}`, `[]`, `1`, `{} {}`, `{`} {
		if err := checkConfig(json.RawMessage(bad)); err == nil {
			t.Errorf("checkConfig(%q) = nil, want an error", bad)
		}
	}
}

func TestRegistered(t *testing.T) {
	for _, m := range contract.Registered() {
		if m.ID == "systemone" {
			return
		}
	}
	t.Fatal("plugin systemone is not registered")
}
