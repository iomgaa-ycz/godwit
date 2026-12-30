package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const budgetWeights = `{"cache_read":"0.1","cache_write":"1.25","cache_write_1h":"2","input":"1","output":"5"}`

func TestBudgetTablesShowTheRulesAndTheWeights(t *testing.T) {
	for id, want := range map[string]struct {
		headers, tails []string
		groups         []string
	}{
		"budgets-success":    {[]string{"USER", "MANAGED BY", "MODEL PATTERN", "MATCHED MODELS"}, []string{"count_log", "unpriced_models"}, []string{"rules"}},
		"my-budgets-success": {[]string{"GROUP", "MANAGED BY", "MODEL PATTERN", "MATCHED MODELS"}, nil, []string{"own", "shared"}},
	} {
		body := callTree(t, id)
		var rules []map[string]any
		for _, group := range want.groups {
			for _, rule := range body[group].([]any) {
				rules = append(rules, rule.(map[string]any))
			}
		}
		lines := tableLines(t, id)
		for _, header := range want.headers {
			if !strings.Contains(lines[0], header) {
				t.Errorf("%s has no column %s: %s", id, header, lines[0])
			}
		}
		if len(lines) <= len(rules) {
			t.Fatalf("%s has %d lines for %d rules", id, len(lines), len(rules))
		}
		for i, rule := range rules {
			for _, field := range []string{"id", "managed_by", "model_pattern"} {
				cell, err := json.Marshal(rule[field])
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(lines[i+1], string(cell)) {
					t.Errorf("%s: %s is not in %s", id, cell, lines[i+1])
				}
			}
		}
		tail := lines[len(rules)+1:]
		if !slices.ContainsFunc(tail, func(line string) bool {
			return strings.HasPrefix(line, "token_weights") && strings.HasSuffix(line, budgetWeights)
		}) {
			t.Errorf("%s does not show the token weights: %q", id, tail)
		}
		for _, field := range slices.Concat([]string{"timezone", "unpriced", "currency", "display_rate", "display_rate_source"}, want.tails) {
			if !slices.ContainsFunc(tail, func(line string) bool { return strings.HasPrefix(line, field+" ") }) {
				t.Errorf("%s has no line %s: %q", id, field, tail)
			}
		}
	}
}

func TestOwnBudgetsComeBeforeSharedOnes(t *testing.T) {
	lines := tableLines(t, "my-budgets-success")
	body := callTree(t, "my-budgets-success")
	own, shared := len(body["own"].([]any)), len(body["shared"].([]any))
	for i, line := range lines[1 : own+shared+1] {
		want := `"own"`
		if i >= own {
			want = `"shared"`
		}
		if !strings.HasPrefix(line, want) {
			t.Errorf("row %d is not in the group %s: %s", i, want, line)
		}
	}
}

func TestBudgetListsAddTheRateAttribution(t *testing.T) {
	for id, args := range map[string][]string{"budgets-success": {"budgets", "list"}, "my-budgets-success": {"my", "budgets", "list"}} {
		for source, want := range map[string]bool{`"live"`: true, `"builtin"`: true, `"config"`: false, `null`: false} {
			wire, err := json.Marshal(callApply(t, callTree(t, id), "", callEdit{"display_rate_source", source}))
			if err != nil {
				t.Fatal(err)
			}
			_, run := serveOnce(t, 200, string(wire))
			code, table, stderr := run(args...)
			if code != 0 || strings.HasSuffix(table, "\n"+rateAttribution+"\n") != want || strings.Contains(table, "European Central Bank") != want {
				t.Errorf("%v %s: exit %d %s\n%s", args, source, code, stderr, table)
			}
			if code, raw, _ := run(append(slices.Clone(args), "--json")...); code != 0 || raw != string(wire) {
				t.Errorf("%v %s: --json changed the answer: exit %d %s", args, source, code, raw)
			}
		}
	}
}

func TestBudgetFieldsAreStrictlyChecked(t *testing.T) {
	many := `["` + strings.Repeat(`m","`, 20) + `m"]`
	for id, operation := range map[string]string{"budgets-success": "budgets", "my-budgets-success": "my_budgets"} {
		rule := map[string]string{"budgets": "rules.0.", "my_budgets": "own.0."}[operation]
		for _, edit := range []callEdit{
			{"token_weights.output", `5`},
			{"token_weights.output", `"5.0"`},
			{"unpriced", `"block"`},
			{"timezone", `""`},
			{rule + "used", `9007199254740992`},
			{rule + "cap", `0.5`},
			{rule + "cycle_hours", `169`},
			{rule + "matched_models", many},
			{rule + "managed_by", `"owner"`},
			{rule + "problem", `"broken"`},
		} {
			if acceptsAnswer(t, operation, callApply(t, callTree(t, id), "", edit)) {
				t.Errorf("%s: %s=%.40s accepted", id, edit.path, edit.raw)
			}
		}
	}
	for _, edit := range []callEdit{{"shared.0.editable", `true`}, {"count_log", `null`}, {"unpriced_models", `[]`}, {"shared.0.note", `""`}, {"shared.0.key_id", `null`}} {
		if acceptsAnswer(t, "my_budgets", callApply(t, callTree(t, "my-budgets-success"), "", edit)) {
			t.Errorf("a member may not see %s=%s", edit.path, edit.raw)
		}
	}
}
