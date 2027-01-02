package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

func cliResponseSchema(t *testing.T, c admintest.Case) *jsonschema.Schema {
	t.Helper()
	data, err := admincontract.Files.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	path, _ := contractRoute(t, c)
	op := doc["paths"].(map[string]any)[path].(map[string]any)[strings.ToLower(c.Request.Method)].(map[string]any)
	response := op["responses"].(map[string]any)[fmt.Sprint(c.Expect.Status)].(map[string]any)
	if ref, ok := response["$ref"].(string); ok {
		response = doc["components"].(map[string]any)["responses"].(map[string]any)[strings.TrimPrefix(ref, "#/components/responses/")].(map[string]any)
	}
	schema := response["content"].(map[string]any)["application/json"].(map[string]any)["schema"]
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	const resource = "urn:godwit:cli-response"
	if err := compiler.AddResource(resource, map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "components": doc["components"], "allOf": []any{schema}}); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile(resource)
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

func TestAdminRejectsContractInvalidResponses(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	ids := []string{"accounts-balances", "accounts-active", "accounts-discovery", "accounts-state-breaker-expired", "counters-success", "clear_cooldown-success", "reset_breaker-success", "reset_breaker-closed", "restore-success", "reload-result-applied", "reload-unauthorized", "login-status-done", "login-status-failed", "refresh_models-success", "refresh_models-failed"}
	for _, c := range replayCases(t) {
		if !slices.Contains(ids, c.ID) {
			continue
		}
		t.Run(c.ID, func(t *testing.T) {
			schema := cliResponseSchema(t, c)
			var body any
			if err := json.Unmarshal(c.Expect.Body, &body); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(body); err != nil {
				t.Fatal("invalid base case", err)
			}
			var response atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assertClientRequest(t, r, c.Request)
				w.WriteHeader(c.Expect.Status)
				_, _ = w.Write(response.Load().([]byte))
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			rejected := 0
			check := func(label string) {
				t.Helper()
				if schema.Validate(body) == nil {
					return
				}
				rejected++
				wire, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				response.Store(wire)
				var stdout, stderr bytes.Buffer
				if code := cli(t.Context(), replayArgs(t, c), &stdout, &stderr); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "format") {
					t.Errorf("%s: malformed response exit %d, stdout empty %t, format diagnostic %t", label, code, stdout.Len() == 0, strings.Contains(stderr.String(), "format"))
				}
			}
			wrongValues := []any{nil, true, 17, -1, 0.5, "wrong", []any{}, map[string]any{}}
			var walk func(any, string)
			walk = func(node any, path string) {
				switch node := node.(type) {
				case map[string]any:
					keys := make([]string, 0, len(node))
					for name := range node {
						keys = append(keys, name)
					}
					slices.Sort(keys)
					for _, name := range keys {
						value := node[name]
						delete(node, name)
						check(path + "/" + name + ": missing")
						for _, wrong := range wrongValues {
							node[name] = wrong
							check(path + "/" + name + ": wrong value")
						}
						node[name] = value
						walk(value, path+"/"+name)
					}
					node["unexpected"] = true
					check(path + ": unexpected field")
					delete(node, "unexpected")
				case []any:
					for i, value := range node {
						for _, wrong := range wrongValues {
							node[i] = wrong
							check(fmt.Sprintf("%s/%d: wrong item", path, i))
						}
						node[i] = value
						walk(value, fmt.Sprintf("%s/%d", path, i))
					}
				}
			}
			walk(body, "")
			if rejected == 0 {
				t.Fatal("no malformed responses tested")
			}
			t.Logf("rejected %d Schema-invalid responses", rejected)
		})
	}
}

func TestAdminResponseConstraints(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, tc := range []struct {
		args   []string
		status int
		body   string
	}{
		{[]string{"accounts", "restore", "a", "-json"}, 200, `{"account":"a","result":"uncertain","quota":{"observed_at":null,"windows":[]}}`},
		{[]string{"reload", "-json"}, 200, `{"results":[{"source":"config.yaml","result":"invalid","reason":"` + strings.Repeat("x", 513) + `"}],"watch_errors":[]}`},
		{[]string{"counters", "-json"}, 401, `{"error":{"code":"internal_error","message":"wrong status"}}`},
		{[]string{"counters", "-json"}, 404, `{"error":{"code":"account_not_found","message":"wrong route"}}`},
		{[]string{"accounts", "refresh-models", "a", "-json"}, 200, `{"account":"a","result":"succeeded","discovery":{"models":["m"],"fetched_at":"2026-01-01T00:00:00,5Z","attempted_at":"2026-01-01T00:00:00Z","last_error":null,"last_error_status":null}}`},
		{[]string{"accounts", "refresh-models", "a", "-json"}, 200, `{"account":"a","result":"succeeded","discovery":{"models":["m"],"fetched_at":"2026-01-01T00:00:00Z","attempted_at":"2026-01-01T00:00:00Z","last_error":"http_status","last_error_status":65536}}`},
		{[]string{"accounts", "list", "-json"}, 200, `{"accounts":[{"id":"a","adapter":"up","models":["m"],"configured_models":["m"],"auto_models":true,"exclude_models":[],"discovery":{"models":["m"],"fetched_at":"2026-01-01T00:00:00Z","attempted_at":"2026-01-01T00:00:00Z","last_error":"http_status","last_error_status":1e999},"generation":1,"cooldown_until":null,"credential_locked":false,"model_cooldowns":[],"quota":null,"breaker":{"state":"closed","open_until":null,"consecutive_failures":0,"samples":0,"failures":0,"health":null},"in_flight":0,"queued":0}],"discovery_storage":"memory"}`},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		t.Setenv("GODWIT_URL", server.URL)
		var stdout, stderr bytes.Buffer
		code := cli(t.Context(), tc.args, &stdout, &stderr)
		server.Close()
		if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "format") {
			t.Error("invalid result accepted", code)
		}
	}
}

func TestAdminStatusBounds(t *testing.T) {
	for _, raw := range []string{"65536", "1e999", "65535.5", "-1", `"502"`, "null"} {
		if adminStatus(json.RawMessage(raw)) {
			t.Fatalf("status %s accepted", raw)
		}
	}
	for _, raw := range []string{"502", "502.0", "65535", "0", "1e3"} {
		if !adminStatus(json.RawMessage(raw)) {
			t.Fatalf("status %s rejected", raw)
		}
	}
}

func TestAdminQuotaDoublePrecisionBounds(t *testing.T) {
	if !adminQuotaFields.check(json.RawMessage(`{"observed_at":null,"windows":[{"name":"w","used_percent":1.7976931348623158e308,"resets_at":null,"span_seconds":1}]}`)) {
		t.Fatal("a value that rounds to the largest double was rejected")
	}
	if adminQuotaFields.check(json.RawMessage(`{"observed_at":null,"windows":[{"name":"w","used_percent":0,"resets_at":null,"span_seconds":1e-999}]}`)) {
		t.Fatal("a span that underflows to zero was accepted")
	}
}

func TestAdminTimestampRejectsCommaFraction(t *testing.T) {
	if adminTimestamp(json.RawMessage(`"2026-01-01T00:00:00,5Z"`)) {
		t.Fatal("comma fraction accepted")
	}
	if adminTimestamp(json.RawMessage(`"2026-01-01T1:00:00Z"`)) {
		t.Fatal("one-digit hour accepted")
	}
	if !adminTimestamp(json.RawMessage(`"2026-01-01T00:00:00.5Z"`)) || !adminTimestamp(json.RawMessage(`"2026-01-01T00:00:00Z"`)) {
		t.Fatal("period fraction or whole second rejected")
	}
}
