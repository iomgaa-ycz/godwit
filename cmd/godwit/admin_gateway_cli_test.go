package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestPluginsTableHasOneRowPerPluginAndSlot(t *testing.T) {
	data := `{"slots":[{"slot":"auth","on_path":true,"plugins":[{"id":"statickeys","builtin":true,"enabled":true},{"id":"other","builtin":false,"enabled":false}]},{"slot":"api","on_path":false,"plugins":[]}]}`
	var out bytes.Buffer
	if err := adminTable(&out, "plugins", []byte(data)); err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(rows) != 3 || strings.Join(strings.Fields(rows[0]), " ") != "SLOT ON_PATH PLUGIN BUILTIN ENABLED" {
		t.Fatalf("table = %q", out.String())
	}
	if strings.Join(strings.Fields(rows[1]), " ") != `"auth" true "statickeys" true true` || strings.Join(strings.Fields(rows[2]), " ") != `"auth" true "other" false false` {
		t.Fatalf("rows = %q", rows)
	}
}

func TestGatewayResponsesAreValidatedStrictly(t *testing.T) {
	valid := `{"version":"v","process_start":"2026-12-15T01:02:03.123456789Z","snapshot_at":"2026-12-15T01:02:04.123456789Z","in_flight":0,"queued":0,"accounts":{"total":1,"callable":1,"needs_person":[]},"models_without_callable":[],"running_projects":[],"last_reload":null}`
	check := func(body string) bool {
		var value map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &value); err != nil {
			t.Fatal(err)
		}
		return adminResponseFields["status"].validObject(value)
	}
	if !check(valid) {
		t.Fatal("valid status rejected")
	}
	for name, body := range map[string]string{
		"extra field":     strings.Replace(valid, `"queued":0,`, `"queued":0,"extra":1,`, 1),
		"negative count":  strings.Replace(valid, `"in_flight":0`, `"in_flight":-1`, 1),
		"short instant":   strings.Replace(valid, `.123456789Z","snapshot_at"`, `.123Z","snapshot_at"`, 1),
		"null needs list": strings.Replace(valid, `"needs_person":[]`, `"needs_person":null`, 1),
		"impossible date": strings.Replace(valid, `"last_reload":null`, `"last_reload":{"results":[],"watch_errors":[],"at":"2026-13-45T25:61:61.123Z"}`, 1),
		"bad last reload": strings.Replace(valid, `"last_reload":null`, `"last_reload":{"results":[],"watch_errors":[],"at":"2026-12-15T01:02:03.123456Z"}`, 1),
	} {
		if check(body) {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestConfigAndPluginsResponsesAreValidated(t *testing.T) {
	budget := `{"records":1,"fragments":1,"associations":1,"summaries":1,"inflight":1,"detail_items":1,"edges":1,"hits":1,"groups":1,"output_bytes":1}`
	config := `{"config_path":"c","accounts_dir":"a/","listen":":1","models":[],"policies":[],"projects":[],"keys":[],"auth_plugins":[],"keys_listed":false,"keys_complete":false,"keys_error":"no_service","byok":false,"proxy_set":false,"forward_all_headers":false,"expose_account_headers":false,"records":{"detail_limit":2},"events":{"slow_first_token":{"enabled":true,"threshold":"5s"},"merge_gap":"1m0s","running":false,"budget":` + budget + `}}`
	plugins := `{"slots":[{"slot":"auth","on_path":true,"plugins":[{"id":"x","builtin":true,"enabled":false}]}]}`
	check := func(operation, body string) bool {
		var value map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &value); err != nil {
			t.Fatal(err)
		}
		return adminResponseFields[operation].validObject(value)
	}
	if !check("config", config) || !check("plugins", plugins) {
		t.Fatal("a valid answer was rejected")
	}
	capabilities := `{"initialized":true,"authenticated":true,"must_change_password":false,"actor":null,"features":{"ledger":true,"events":false,"team":false,"pricing":false,"budgets":false},"permissions":["accounts.manage","gateway.read"]}`
	capabilitiesActor := strings.Replace(capabilities, `"actor":null`, `"actor":{"id":"u1","username":"root","role":"admin"}`, 1)
	if !check("capabilities", capabilities) || !check("capabilities", capabilitiesActor) {
		t.Fatal("a valid capabilities answer was rejected")
	}
	for name, bad := range map[string]struct{ operation, body string }{
		"config extra field":       {"config", strings.Replace(config, `"byok":false,`, `"byok":false,"extra":1,`, 1)},
		"config bad key error":     {"config", strings.Replace(config, `"no_service"`, `"bogus"`, 1)},
		"config small limit":       {"config", strings.Replace(config, `"detail_limit":2`, `"detail_limit":1`, 1)},
		"plugins unknown slot":     {"plugins", strings.Replace(plugins, `"auth"`, `"elsewhere"`, 1)},
		"plugins null list":        {"plugins", `{"slots":null}`},
		"capabilities extra":       {"capabilities", strings.Replace(capabilities, `"actor":null,`, `"actor":null,"extra":1,`, 1)},
		"capabilities bad perm":    {"capabilities", strings.Replace(capabilities, `"gateway.read"`, `"unknown.perm"`, 1)},
		"capabilities null perms":  {"capabilities", strings.Replace(capabilities, `["accounts.manage","gateway.read"]`, `null`, 1)},
		"capabilities bad role":    {"capabilities", strings.Replace(capabilitiesActor, `"admin"`, `"owner"`, 1)},
		"capabilities bad feature": {"capabilities", strings.Replace(capabilities, `"budgets":false`, `"budgets":"no"`, 1)},
	} {
		if check(bad.operation, bad.body) {
			t.Fatalf("%s accepted", name)
		}
	}
}
