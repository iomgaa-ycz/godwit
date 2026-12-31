package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
)

func contractRoute(t *testing.T, c admintest.Case) (path, operation string) {
	t.Helper()
	doc, err := readAdminContract()
	if err != nil {
		t.Fatal(err)
	}
	for path, methods := range doc.Paths {
		for _, op := range methods {
			n := len(op.CLI.Command)
			if n != 0 && len(c.CLI.Args) >= n && slices.Equal(c.CLI.Args[:n], op.CLI.Command) {
				return path, op.ID
			}
		}
	}
	t.Fatalf("%s runs no contract command", c.ID)
	return "", ""
}

func acceptsAnswer(t *testing.T, operation string, body any) bool {
	t.Helper()
	wire, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(wire, &value) != nil {
		return false
	}
	_, err = adminResult(operation, value)
	return err == nil
}

func eachMutation(body any, visit func(label string)) {
	wrongValues := []any{nil, true, 17.0, -1.0, 0.5, 20000.0, "", "wrong", "2026-01-01T00:00:00Z", strings.Repeat("x", 600), []any{}, []any{""}, []any{"same", "same"}, map[string]any{}, map[string]any{"wrong": "wrong"}}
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
				visit(path + "/" + name + ": missing")
				for _, wrong := range wrongValues {
					node[name] = wrong
					visit(fmt.Sprintf("%s/%s: %.40v", path, name, wrong))
				}
				node[name] = value
				walk(value, path+"/"+name)
			}
			node["unexpected"] = true
			visit(path + ": unexpected field")
			delete(node, "unexpected")
		case []any:
			for i, value := range node {
				for _, wrong := range wrongValues {
					node[i] = wrong
					visit(fmt.Sprintf("%s/%d: %.40v", path, i, wrong))
				}
				node[i] = value
				walk(value, fmt.Sprintf("%s/%d", path, i))
			}
		}
	}
	walk(body, "")
}

func accessWithoutAMember(label string) bool {
	path, change, _ := strings.Cut(label, ": ")
	if change != "missing" && change != "map[]" {
		return false
	}
	for _, field := range []string{"source_access", "model_access", "extra_sources", "restrict_sources", "extra_models", "restrict_models"} {
		if strings.Contains(path, "/"+field) {
			return true
		}
	}
	return false
}

func TestTeamValidatorsAgreeWithTheContract(t *testing.T) {
	covered := map[string]bool{}
	for _, c := range replayCases(t) {
		if c.Expect.Status != 200 {
			continue
		}
		_, operation := contractRoute(t, c)
		if !strings.HasPrefix(operation, "my_") && !strings.HasPrefix(operation, "team_") &&
			!slices.Contains([]string{"disable_user", "change_user_access", "create_group", "update_group", "delete_group", "create_project", "update_project", "delete_project", "grant_project_member", "revoke_project_member", "disable_key", "disable_my_key", "config", "pricing", "budgets"}, operation) {
			continue
		}
		covered[operation] = true
		t.Run(c.ID, func(t *testing.T) {
			t.Parallel()
			schema := cliResponseSchema(t, c)
			var body any
			if err := json.Unmarshal(c.Expect.Body, &body); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(body); err != nil || !acceptsAnswer(t, operation, body) {
				t.Fatalf("the shared answer is refused: %v", err)
			}
			accepted, rejected := 0, 0
			eachMutation(body, func(label string) {
				valid, taken := schema.Validate(body) == nil, acceptsAnswer(t, operation, body)
				if valid {
					accepted++
				} else {
					rejected++
				}
				if valid != taken && (!valid || !accessWithoutAMember(label)) {
					t.Errorf("%s: contract valid %t, accepted %t", label, valid, taken)
				}
			})
			if rejected == 0 {
				t.Fatal("no answer was refused")
			}
			t.Logf("%d valid and %d invalid answers", accepted, rejected)
		})
	}
	if len(covered) != 33 {
		t.Errorf("covered %d operations: %v", len(covered), covered)
	}
}

func TestMemberAnswersRefuseAdministratorFields(t *testing.T) {
	for id, fields := range map[string][]string{
		"my-sources-success":    {"quota", "credential_locked", "source_tags", "needs_person", "proxy_set"},
		"my-projects-success":   {"accounts", "members"},
		"my-calls-success":      {"attempt_path", "events", "message", "cost_micros", "failed_cost_micros", "blocked_cost_micros", "pricing_status"},
		"my-calls-show-success": {"message", "upstream_error_body", "summaries", "skips", "omitted_skips", "events", "attempt_path", "cost_micros", "failed_cost_micros", "blocked_cost_micros", "pricing_status", "price_version"},
		"my-keys-success":       {"prefix", "owner_username", "updated_at"},
		"my-budgets-success":    {"user_id", "username", "uncovered_aliases"},
	} {
		c := teamCase(t, id)
		_, operation := contractRoute(t, c)
		for _, field := range fields {
			var body map[string]any
			if err := json.Unmarshal(c.Expect.Body, &body); err != nil {
				t.Fatal(err)
			}
			target := body
			if list := adminTables[operation].list; list != "" {
				target = body[list].([]any)[0].(map[string]any)
			}
			target[field] = nil
			if acceptsAnswer(t, operation, body) {
				t.Errorf("%s: %s is accepted", id, field)
			}
		}
	}
	c := teamCase(t, "my-calls-show-success")
	for _, field := range []string{"adapter", "error", "request_id", "cost_micros", "price_source"} {
		var body map[string]any
		if err := json.Unmarshal(c.Expect.Body, &body); err != nil {
			t.Fatal(err)
		}
		body["attempt_records"].([]any)[0].(map[string]any)[field] = nil
		if acceptsAnswer(t, "my_call", body) {
			t.Errorf("attempt_records: %s is accepted", field)
		}
	}
}

func TestAccessAnswersGiveEveryMember(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"all":false,"source_tags":["a","b"],"accounts":[]}`: true,
		`{"all":false,"source_tags":["a","a"],"accounts":[]}`: false,
		`{"all":false,"source_tags":["A"],"accounts":[]}`:     false,
		`{"all":false,"source_tags":null,"accounts":[]}`:      false,
		`{"all":false,"source_tags":[],"accounts":[""]}`:      false,
		`{"all":true}`: false,
		`{}`:           false,
		`null`:         false,
	} {
		if got := teamSourceAccess.check(json.RawMessage(raw)); got != want {
			t.Errorf("%s: accepted %t", raw, got)
		}
	}
	if teamModelAccess.check(json.RawMessage(`{"models":["m"]}`)) || !teamModelAccess.check(json.RawMessage(`{"all":true,"models":[]}`)) {
		t.Error("the model access check is wrong")
	}
}
