package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func policyTables() map[string]contract.PolicyTable {
	rule := func(retry, count bool, limit contract.Limit) *contract.FailureRule {
		return &contract.FailureRule{Retry: retry, Count: count, MaxFailures: limit}
	}
	return map[string]contract.PolicyTable{
		"none-set": {},
		"all-set": {
			RetryBudget: ptr(contract.Unlimited), MaxRounds: ptr(contract.Limit(7)), BackoffBase: ptr(1500 * time.Millisecond), BackoffMax: ptr(90 * time.Second),
			RoundWaitMax: ptr(contract.WaitForStall), StallWindow: ptr(5 * time.Minute), Deadline: ptr(2*time.Hour + 30*time.Minute), Fallback: ptr(true), OnFull: ptr(contract.FullWait),
			Pushback: rule(true, false, contract.Unlimited), Unreached: rule(true, true, 3), Transient: rule(false, true, 0), SourceDead: rule(false, false, 12), RequestRejected: rule(true, true, contract.Unlimited),
		},
		"explicit-zeros": {
			RetryBudget: ptr(contract.Limit(0)), MaxRounds: ptr(contract.Limit(0)), BackoffBase: ptr(time.Duration(0)), BackoffMax: ptr(time.Duration(0)),
			RoundWaitMax: ptr(contract.WaitLimit(0)), StallWindow: ptr(time.Duration(0)), Deadline: ptr(time.Duration(0)), Fallback: ptr(false), OnFull: ptr(contract.FullEnd),
			Pushback: rule(false, false, 0),
		},
		"waits": {RoundWaitMax: ptr(contract.WaitLimit(45 * time.Second)), Deadline: ptr(1500 * time.Millisecond), BackoffBase: ptr(250 * time.Microsecond)},
	}
}

func TestPolicyTableSerializationRoundTripsThroughTheConfigurationParser(t *testing.T) {
	tables := policyTables()
	section := map[string]any{}
	for name, table := range tables {
		raw, err := json.Marshal(policyTableJSON(table))
		if err != nil {
			t.Fatal(err)
		}
		fields := map[string]any{}
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		fields["base"] = contract.StandardPolicy
		section[name] = fields
	}
	policies, err := json.Marshal(section)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	text := "listen: 127.0.0.1:0\ndata_dir: " + dir + "\npolicies: " + string(policies) + "\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Options.Policies) != len(tables) {
		t.Fatalf("%d definitions parsed, %d written", len(cfg.Options.Policies), len(tables))
	}
	for name, want := range tables {
		if got := cfg.Options.Policies[name].Table; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: parsed %+v want %+v", name, got, want)
		}
	}
}

func TestPolicyTableWritesTheDocumentedSpellings(t *testing.T) {
	raw, err := json.Marshal(policyTableJSON(policyTables()["all-set"]))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		`"retry_budget":"unlimited"`, `"max_rounds":"7"`, `"backoff_base":"1.5s"`, `"round_wait_max":"stall"`, `"stall":"5m0s"`, `"deadline":"2h30m0s"`,
		`"fallback":true`, `"on_full":"wait"`, `"pushback":{"retry":true,"count":false,"max_failures":"unlimited"}`, `"transient":{"retry":false,"count":true,"max_failures":"0"}`,
	} {
		if !strings.Contains(string(raw), part) {
			t.Fatalf("%s missing from %s", part, raw)
		}
	}
	zero, err := json.Marshal(policyTableJSON(policyTables()["explicit-zeros"]))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"backoff_base":"0s"`, `"deadline":"none"`, `"round_wait_max":"0s"`, `"fallback":false`, `"retry_budget":"0"`, `"unreached":null`} {
		if !strings.Contains(string(zero), part) {
			t.Fatalf("%s missing from %s", part, zero)
		}
	}
}
