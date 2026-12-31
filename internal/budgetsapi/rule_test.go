package budgetsapi

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCheckRule(t *testing.T) {
	valid := Rule{ID: "a", Origin: OriginStore, ManagedBy: ManagedByAdmin, Project: "paper", UserID: "usr_a", Metric: MetricTokens, Cap: 5, Cycle: CycleWeek, ModelPattern: " claude-* "}
	got, err := CheckRule(valid)
	want := valid
	want.ModelPattern = "claude-*"
	if err != nil || got != want {
		t.Fatalf("CheckRule = %+v, %v; want %+v", got, err, want)
	}
	for name, tc := range map[string]struct {
		change func(*Rule)
		want   string
	}{
		"key only":              {func(r *Rule) { r.Project, r.UserID, r.KeyID = "", "", "k" }, ""},
		"global, every model":   {func(r *Rule) { r.Project, r.UserID, r.ModelPattern = "", "", "" }, ""},
		"cap zero":              {func(r *Rule) { r.Cap = 0 }, ""},
		"largest cap":           {func(r *Rule) { r.Cap = 9_007_199_254_740_991 }, ""},
		"one hour":              {func(r *Rule) { r.Cycle, r.CycleHours = CycleHours, 1 }, ""},
		"168 hours":             {func(r *Rule) { r.Cycle, r.CycleHours = CycleHours, 168 }, ""},
		"longest note":          {func(r *Rule) { r.Note = strings.Repeat("n", 200) }, ""},
		"key and project":       {func(r *Rule) { r.UserID, r.KeyID = "", "k" }, "together"},
		"key and user":          {func(r *Rule) { r.Project, r.KeyID = "", "k" }, "together"},
		"unknown metric":        {func(r *Rule) { r.Metric = "cost" }, "metric must be one of list_cost, tokens, requests"},
		"negative cap":          {func(r *Rule) { r.Cap = -1 }, "cap must be"},
		"cap over the largest":  {func(r *Rule) { r.Cap = 9_007_199_254_740_992 }, "cap must be"},
		"unknown cycle":         {func(r *Rule) { r.Cycle = "year" }, "cycle must be one of"},
		"hours without a count": {func(r *Rule) { r.Cycle = CycleHours }, "cycle_hours must be"},
		"169 hours":             {func(r *Rule) { r.Cycle, r.CycleHours = CycleHours, 169 }, "cycle_hours must be"},
		"hours on a week":       {func(r *Rule) { r.CycleHours = 5 }, "cycle_hours is only"},
		"long note":             {func(r *Rule) { r.Note = strings.Repeat("注", 67) }, "200 bytes"},
		"blank pattern":         {func(r *Rule) { r.ModelPattern = "  " }, "blank"},
		"bad expression":        {func(r *Rule) { r.ModelPattern = "re:a)|(?:b" }, "does not compile"},
	} {
		rule := valid
		tc.change(&rule)
		if _, err := CheckRule(rule); (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, tc.want)
		}
	}
}

func TestCheckConfigID(t *testing.T) {
	for id, ok := range map[string]bool{
		"a": true, "all-monthly_spend.2": true, strings.Repeat("a", 64): true, "Bud_1": true,
		"": false, strings.Repeat("a", 65): false, "a b": false, "a/b": false, "模": false, "bud_1": false, "a\n": false,
	} {
		if err := CheckConfigID(id); (err == nil) != ok {
			t.Errorf("CheckConfigID(%q) = %v, want accepted %v", id, err, ok)
		}
	}
}

func TestParseCap(t *testing.T) {
	for _, tc := range []struct {
		metric, text string
		want         int64
	}{
		{MetricListCost, "500", 500_000_000},
		{MetricListCost, "0.000001", 1},
		{MetricListCost, "9007199254.740991", 9_007_199_254_740_991},
		{MetricListCost, "9007199254.740992", -1},
		{MetricListCost, "0.0000001", -1},
		{MetricTokens, "200000000", 200_000_000},
		{MetricTokens, "9007199254740992", -1},
		{MetricTokens, "1.0", -1},
		{MetricRequests, "0", 0},
		{MetricRequests, "-1", -1},
		{MetricRequests, "1e3", -1},
	} {
		if got, err := ParseCap(tc.metric, tc.text); err == nil && got != tc.want || (err != nil) != (tc.want < 0) {
			t.Errorf("ParseCap(%s, %s) = %d, %v; want %d", tc.metric, tc.text, got, err, tc.want)
		}
	}
}

func TestRefusalShowsOnlyTheRuleAndTheReason(t *testing.T) {
	refusal := &Refusal{RuleID: "team-weekly", Reason: ReasonBudgetExceeded, Wait: 90 * time.Second}
	if got := fmt.Sprintf("%v %+v", refusal, refusal); got != `budget "team-weekly": budget_exceeded budget "team-weekly": budget_exceeded` {
		t.Errorf("refusal is shown as %s", got)
	}
	var waits interface{ RetryAfter() time.Duration }
	if !errors.As(fmt.Errorf("refused: %w", refusal), &waits) || waits.RetryAfter() != 90*time.Second {
		t.Errorf("the wait is not readable through a wrapped refusal: %v", waits)
	}
}
