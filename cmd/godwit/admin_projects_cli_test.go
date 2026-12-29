package main

import (
	"strings"
	"testing"
)

func TestCallValidatorsRefuseUnknownProjectSources(t *testing.T) {
	detail := callTree(t, "call_detail-sources_project")
	list := callTree(t, "calls-sources_project")
	if !callAccepts(adminCallDetailFields.check, detail) || !callAccepts(adminCallsFields.check, list) {
		t.Fatal("the shared project bodies were rejected")
	}
	for _, edit := range []callEdit{
		{"policy_source", `"projectx"`},
		{"policy_source", `"config"`},
		{"deadline_source", `"projectx"`},
	} {
		if callAccepts(adminCallDetailFields.check, callApply(t, detail, "", edit)) {
			t.Errorf("detail accepted %s=%s", edit.path, edit.raw)
		}
		if callAccepts(adminCallsFields.check, callApply(t, list, "rows.0.", edit)) {
			t.Errorf("list accepted %s=%s", edit.path, edit.raw)
		}
	}
}

func TestConfigValidatorRefusesBadProjectFields(t *testing.T) {
	const (
		eval  = `{"name":"eval","origin":"config","policy":"standard","deadline":"6h0m0s","max_concurrency":4,"queue_limit":0,"queue_wait_s":null,"models":["m","N"],"accounts":["a1"]}`
		night = `{"name":"night","origin":"config","policy":null,"deadline":"none","max_concurrency":null,"queue_limit":null,"queue_wait_s":null,"models":null,"accounts":null}`
		keyA  = `{"id":"k","projects":["eval"],"byok":false,"no_project":null,"source":"static-keys","origin":"config"}`
		keyB  = `{"id":"j","projects":[],"byok":false,"no_project":"reject","source":"static-keys","origin":"config"}`
	)
	budget := `{"records":1,"fragments":1,"associations":1,"summaries":1,"inflight":1,"detail_items":1,"edges":1,"hits":1,"groups":1,"output_bytes":1}`
	config := func(projects, keys string) bool {
		body := `{"config_path":"c","accounts_dir":"a/","listen":":1","models":[],"policies":[],"projects":` + projects + `,"keys":` + keys + `,` +
			`"auth_plugins":[],"keys_listed":true,"keys_complete":true,"keys_error":null,"byok":false,"proxy_set":false,"forward_all_headers":false,"expose_account_headers":false,` +
			`"records":{"detail_limit":2},"events":{"slow_first_token":{"enabled":true,"threshold":"5s"},"merge_gap":"1m0s","running":false,"budget":` + budget + `}}`
		return adminResponseFields["config"].check([]byte(body))
	}
	personal := strings.NewReplacer(`"night"`, `"~alice"`, `"config"`, `"store"`, `"none"`, `null`).Replace(night)
	stored := strings.NewReplacer(`"reject"`, `"personal"`, `"static-keys"`, `"store-keys"`, `"config"`, `"store"`).Replace(keyB)
	if !config("["+eval+","+night+","+personal+"]", "["+keyA+","+keyB+","+stored+"]") || !config("[]", "[]") {
		t.Fatal("a valid answer was rejected")
	}
	for name, bad := range map[string]struct{ projects, keys string }{
		"project origin":      {"[" + strings.Replace(eval, `"config"`, `"other"`, 1) + "]", "[]"},
		"project old source":  {"[" + strings.Replace(eval, `"origin"`, `"source"`, 1) + "]", "[]"},
		"project name empty":  {"[" + strings.Replace(eval, `"name":"eval"`, `"name":""`, 1) + "]", "[]"},
		"project concurrency": {"[" + strings.Replace(eval, `"max_concurrency":4`, `"max_concurrency":1001`, 1) + "]", "[]"},
		"models empty":        {"[" + strings.Replace(eval, `["m","N"]`, `[]`, 1) + "]", "[]"},
		"project deadline":    {"[" + strings.Replace(eval, `6h0m0s`, `6x`, 1) + "]", "[]"},
		"project extra":       {"[" + strings.Replace(night, `"models":null`, `"models":null,"extra":null`, 1) + "]", "[]"},
		"models type":         {"[" + strings.Replace(eval, `["m","N"]`, `"m"`, 1) + "]", "[]"},
		"models item":         {"[" + strings.Replace(eval, `"N"`, `1`, 1) + "]", "[]"},
		"accounts item":       {"[" + strings.Replace(eval, `["a1"]`, `[1]`, 1) + "]", "[]"},
		"models missing":      {"[" + strings.Replace(night, `,"models":null`, ``, 1) + "]", "[]"},
		"project policy type": {"[" + strings.Replace(eval, `"standard"`, `1`, 1) + "]", "[]"},
		"project missing":     {"[" + strings.Replace(eval, `,"deadline":"6h0m0s"`, ``, 1) + "]", "[]"},
		"projects null":       {"null", "[]"},
		"no_project value":    {"[]", "[" + strings.Replace(keyB, `"reject"`, `"maybe"`, 1) + "]"},
		"key origin":          {"[]", "[" + strings.Replace(keyA, `"origin":"config"`, `"origin":"file"`, 1) + "]"},
		"key origin missing":  {"[]", "[" + strings.Replace(keyA, `,"origin":"config"`, ``, 1) + "]"},
		"no_project missing":  {"[]", "[" + strings.Replace(keyA, `"no_project":null,`, ``, 1) + "]"},
	} {
		if config(bad.projects, bad.keys) {
			t.Errorf("%s accepted", name)
		}
	}
}
