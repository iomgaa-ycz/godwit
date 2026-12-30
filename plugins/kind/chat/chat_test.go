package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestMeasuresAndDefaults(t *testing.T) {
	k := kind{}
	want := []contract.Measure{
		{Name: "input_tokens", Unit: contract.UnitToken, Role: contract.RoleInput},
		{Name: "output_tokens", Unit: contract.UnitToken},
		{Name: "cache_read_tokens", Unit: contract.UnitToken, Role: contract.RoleCacheRead},
		{Name: "cache_write_tokens", Unit: contract.UnitToken, Role: contract.RoleCacheWrite},
		{Name: "cache_write_1h_tokens", Unit: contract.UnitToken},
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

	if d.Retries != 2 || d.BackoffBase != 2*time.Second || d.BackoffMax != 30*time.Second || d.RoundWaitMax != 30*time.Second || d.Deadline != 0 {
		t.Errorf("Defaults = %+v, want 2 retries, 2s backoff capped at 30s, 30s between rounds at most, no deadline", d)
	}
	c := k.Capabilities()
	if !c.Streamable {
		t.Errorf("Capabilities = %+v, want streamable", c)
	}

	if _, ok := any(k).(contract.CacheableKind); ok {
		t.Error("the chat kind implements CacheableKind, want it not cacheable")
	}
}

func TestMeasureRoles(t *testing.T) {
	byRole := map[contract.Role]string{}
	for _, m := range (kind{}).Measures() {
		if m.Role == contract.RoleNone {
			if m.Name != OutputTokens && m.Name != CacheWrite1hTokens {
				t.Errorf("measure %q has no role", m.Name)
			}
			continue
		}
		if prev, dup := byRole[m.Role]; dup {
			t.Errorf("role %d is on both %q and %q", m.Role, prev, m.Name)
		}
		byRole[m.Role] = m.Name
	}
	want := map[contract.Role]string{
		contract.RoleInput: "input_tokens", contract.RoleCacheRead: "cache_read_tokens", contract.RoleCacheWrite: "cache_write_tokens",
	}
	for role, name := range want {
		if byRole[role] != name {
			t.Errorf("role %d is on %q, want %q", role, byRole[role], name)
		}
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
			"input_tokens":       {Value: tc.input, Source: contract.SourceEstimated},
			"output_tokens":      {Value: 0, Source: contract.SourceEstimated},
			"cache_read_tokens":  {Value: 0, Source: contract.SourceEstimated},
			"cache_write_tokens": {Value: 0, Source: contract.SourceEstimated},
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
		if m.ID == "chat" {
			return
		}
	}
	t.Fatal("plugin chat is not registered")
}
