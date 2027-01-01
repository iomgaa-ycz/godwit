package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestPricingShowAddsTheRateAttribution(t *testing.T) {
	const line = "Derived from European Central Bank euro reference rates, converted to a US dollar base: " +
		"https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html\n"
	rate := func(source string) string {
		return `{"currency":"EUR","rate":"1.1","rate_source":"` + source + `","rate_at":null}`
	}
	for _, tc := range []struct {
		display, rates string
		want           bool
	}{
		{`"live"`, `[]`, true},
		{`"builtin"`, `[]`, true},
		{`"config"`, `[]`, false},
		{`null`, `[]`, false},
		{`"config"`, `[` + rate("config") + `]`, false},
		{`null`, `[` + rate("config") + `,` + rate("live") + `]`, true},
		{`"config"`, `[` + rate("builtin") + `]`, true},
	} {
		body := callApply(t, callTree(t, "pricing-success"), "", callEdit{"display_rate_source", tc.display}, callEdit{"conversion_rates", tc.rates})
		wire, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		_, run := serveOnce(t, 200, string(wire))
		code, table, stderr := run("pricing", "show")
		if code != 0 || strings.HasSuffix(table, "\n"+line) != tc.want || strings.Contains(table, "European Central Bank") != tc.want {
			t.Errorf("%s %s: exit %d %s\n%s", tc.display, tc.rates, code, stderr, table)
		}
		for _, field := range []string{"UPSTREAM MODEL", "up-m", "account_rates", "overrides", "conversion_rates", "cost_log", "unmatched_accounts"} {
			if !strings.Contains(table, field) {
				t.Errorf("the table has no %s", field)
			}
		}
		if code, raw, _ := run("pricing", "show", "--json"); code != 0 || raw != string(wire) {
			t.Errorf("%s %s: --json changed the answer: exit %d %s", tc.display, tc.rates, code, raw)
		}
	}
	_, run := serveOnce(t, 200, caseBody(t, "calls-pricing"))
	if code, table, _ := run("calls", "list"); code != 0 || strings.Contains(table, "European Central Bank") {
		t.Errorf("calls list: exit %d\n%s", code, table)
	}
}

func TestPricingShowNamesTheSourceOfEveryPrice(t *testing.T) {
	lines := tableLines(t, "pricing-success")
	if !strings.HasSuffix(lines[0], "SOURCE") {
		t.Fatalf("header %q", lines[0])
	}
	var got []string
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, `"up-`) {
			break
		}
		cells := regexp.MustCompile(` {2,}`).Split(line, -1)
		got = append(got, strings.Join([]string{cells[0], cells[1], cells[2], cells[len(cells)-1]}, " "))
	}
	want := []string{
		`"up-free" "(list price)" 0 "model_default (store)"`,
		`"up-free" "a2" 0 "model_default (store)"`,
		`"up-m" "(list price)" 1000000 "catalog"`,
		`"up-m" "a1" 500000 "catalog"`,
		`"up-m" "a2" 700000 "account_model (store)"`,
		`"up-m" "a3" 300000 "account_default (config)"`,
		`"up-n" "(list price)" null null`,
		`"up-n" "a1" 4000000 "account_model (config)"`,
		`"up-n" "a2" 4000000 "highest_known"`,
		`"up-x" "(list price)" null null`,
		`"up-x" "a2" null null`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	table := strings.Join(lines, "\n")
	for field := range callTree(t, "pricing-success") {
		if field != "models" && !strings.Contains(table, "\n"+field+" ") {
			t.Errorf("the table has no %s", field)
		}
	}
	if old := strings.Join(tableLines(t, "pricing-success-unsupported"), "\n"); !strings.Contains(old, "overrides") || strings.Contains(old, "(store)") {
		t.Errorf("without settings:\n%s", old)
	}
}

func TestPricingFailuresPrintNoTable(t *testing.T) {
	_, run := serveOnce(t, 503, `{"error":{"code":"pricing_unavailable","message":"x"}}`)
	if code, out, stderr := run("pricing", "show"); code != 3 || out != "" || !strings.Contains(stderr, "pricing_unavailable (HTTP 503)") {
		t.Errorf("exit %d %q %q", code, out, stderr)
	}
}

func TestCallTablesShowTheCosts(t *testing.T) {
	for id, want := range map[string][]string{
		"calls-pricing":               {`"priced"`, `"unpriced"`, `"no_usage"`, `"exempt"`},
		"my-calls-success_pricing":    {"LIST COST MICROS"},
		"my-projects-success_pricing": {"LIST COST MICROS"},
	} {
		table := strings.Join(tableLines(t, id), "\n")
		for _, cell := range want {
			if !strings.Contains(table, cell) {
				t.Errorf("%s has no %s:\n%s", id, cell, table)
			}
		}
	}
}

func TestPricingFieldsAreStrictlyChecked(t *testing.T) {
	list, detail, stats := callTree(t, "calls-pricing"), callTree(t, "call_detail-success"), callTree(t, "calls_stats-dimension")
	for _, edit := range []callEdit{
		{"currency", `"usd"`},
		{"display_currency", `"CN"`},
		{"display_rate", `"7.10"`},
		{"display_rate", `7.1`},
		{"display_rate_source", `"guessed"`},
		{"display_rate_at", `"2026-01-01T23:00:00Z"`},
		{"display_rate_stale", `"yes"`},
	} {
		if callAccepts(adminCallsFields.check, callApply(t, list, "", edit)) || callAccepts(adminCallDetailFields.check, callApply(t, detail, "", edit)) || statsAccepted(t, callApply(t, stats, "", edit)) {
			t.Errorf("%s=%s accepted", edit.path, edit.raw)
		}
	}
	for _, edit := range []callEdit{
		{"cost_micros", `-1`},
		{"cost_micros", `9007199254740992`},
		{"list_cost_micros", `0.5`},
		{"failed_cost_micros", `"1"`},
		{"blocked_cost_micros", `true`},
		{"pricing_status", `"free"`},
		{"list_unpriced", `0`},
	} {
		if callAccepts(adminCallsFields.check, callApply(t, list, "rows.0.", edit)) || callAccepts(adminCallDetailFields.check, callApply(t, detail, "", edit)) {
			t.Errorf("%s=%s accepted", edit.path, edit.raw)
		}
	}
	for _, edit := range []callEdit{
		{"price_version", `"0123456789AB"`},
		{"attempt_records.0.price_source", `"guessed"`},
		{"attempt_records.0.cost_micros", `-1`},
		{"attempt_records.0.list_cost_micros", `"1"`},
	} {
		if callAccepts(adminCallDetailFields.check, callApply(t, detail, "", edit)) {
			t.Errorf("%s=%s accepted", edit.path, edit.raw)
		}
	}
	for _, field := range []string{"cost_micros", "list_cost_micros", "failed_cost_micros", "blocked_cost_micros", "unpriced_calls", "list_unpriced_calls", "cost_missing_calls"} {
		for _, where := range []string{"total", "groups.0", "buckets.0", "groups.0.buckets.0"} {
			if statsAccepted(t, callApply(t, stats, "", callEdit{where + "." + field, `-1`})) {
				t.Errorf("%s.%s=-1 accepted", where, field)
			}
		}
	}
	member := callTree(t, "my-calls-stats-success_pricing_by_project")
	for _, field := range []string{"cost_micros", "failed_cost_micros", "blocked_cost_micros", "unpriced_calls"} {
		for _, where := range []string{"total", "groups.0", "buckets.0", "groups.0.buckets.0"} {
			if acceptsAnswer(t, "my_calls_stats", callApply(t, member, "", callEdit{where + "." + field, `null`})) {
				t.Errorf("a member may not see %s.%s", where, field)
			}
		}
	}
	if acceptsAnswer(t, "my_calls_stats", callTree(t, "calls_stats-success")) || !acceptsAnswer(t, "my_calls_stats", member) {
		t.Error("the member statistics check is wrong")
	}
}
