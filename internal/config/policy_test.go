package config

import (
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCfgPolicyFields(t *testing.T) {
	c := cfgOK(t, cfgHead+`models:
  m:
    policy: overnight
    policies: [standard, overnight]
    fallback: [backup]
policies:
  overnight:
    base: standard
    retry_budget: unlimited
    max_rounds: 3
    backoff_base: 1s
    backoff_max: 2s
    round_wait_max: stall
    stall: 2h
    deadline: none
    fallback: true
    on_full: wait
    pushback: {retry: true, count: false, max_failures: unlimited}
    unreached: {retry: true, count: true, max_failures: 4}
    transient: {retry: true, count: false, max_failures: unlimited}
    source_dead: {retry: false, count: true, max_failures: 1}
    request_rejected: {retry: true, count: false, max_failures: 15}
`)
	m := c.Options.Models["m"]
	if m.Policy != "overnight" || len(m.Policies) != 2 || len(m.Fallback) != 1 || m.Fallback[0] != "backup" {
		t.Fatalf("models %+v", m)
	}
	p := c.Options.Policies["overnight"]
	if p.Base != "standard" || *p.Table.RetryBudget != contract.Unlimited || *p.Table.MaxRounds != 3 || *p.Table.RoundWaitMax != contract.WaitForStall || *p.Table.StallWindow != 2*time.Hour || *p.Table.Deadline != 0 || *p.Table.OnFull != contract.FullWait || !*p.Table.Fallback {
		t.Fatalf("policy %+v", p)
	}
	if p.Table.Pushback.Count || !p.Table.Unreached.Count || p.Table.SourceDead.Retry || p.Table.RequestRejected.MaxFailures != 15 {
		t.Fatal("failure rows decoded incorrectly")
	}
}

func TestCfgPolicyInvalidFields(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"empty default", "models:\n  m: {policy: \"\"}\n", "policy is empty"},
		{"empty allowed", "models:\n  m: {policies: []}\n", "policies is empty"},
		{"empty fallback", "models:\n  m: {fallback: []}\n", "fallback is empty"},
		{"empty allowed name", "models:\n  m: {policies: [\"\"]}\n", "empty name"},
		{"empty fallback name", "models:\n  m: {fallback: [\"\"]}\n", "empty name"},
		{"unknown model field", "models:\n  m: {polciy: standard}\n", "polciy"},
		{"missing base", "policies:\n  p: {stall: 2h}\n", "base are required"},
		{"unknown policy field", "policies:\n  p: {base: standard, stlal: 2h}\n", "stlal"},
		{"unknown row field", "policies:\n  p:\n    base: standard\n    transient: {retry: true, count: true, max_failures: unlimited, typo: true}\n", "typo"},
		{"partial row", "policies:\n  p:\n    base: standard\n    transient: {retry: true}\n", "whole row"},
		{"empty budget", "policies:\n  p: {base: standard, retry_budget: \"\"}\n", "retry_budget"},
		{"negative budget", "policies:\n  p: {base: standard, retry_budget: -2}\n", "retry_budget"},
		{"bad duration", "policies:\n  p: {base: standard, stall: malformed-private-value}\n", "stall"},
		{"empty deadline", "policies:\n  p: {base: standard, deadline: \"\"}\n", "deadline"},
		{"bad round wait", "policies:\n  p: {base: standard, round_wait_max: -1s}\n", "round_wait_max"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, cfgHead+tc.src)
			cfgHas(t, msg, path, tc.want)
			if strings.Contains(msg, "malformed-private-value") {
				t.Fatal("duration value leaked")
			}
		})
	}
}

func TestCfgPolicyOmittedAndExplicitZero(t *testing.T) {
	c := cfgOK(t, cfgHead+`policies:
  untouched: {base: standard}
  zero: {base: standard, retry_budget: 0, backoff_base: 0s, deadline: 0s, fallback: false}
`)
	a, b := c.Options.Policies["untouched"].Table, c.Options.Policies["zero"].Table
	if a.RetryBudget != nil || a.BackoffBase != nil || a.Deadline != nil || a.Fallback != nil {
		t.Fatal("omitted values became explicit")
	}
	if b.RetryBudget == nil || *b.RetryBudget != 0 || b.BackoffBase == nil || *b.BackoffBase != 0 || b.Deadline == nil || *b.Deadline != 0 || b.Fallback == nil || *b.Fallback {
		t.Fatal("explicit zeros became defaults")
	}
}

func TestCfgModelListsRejectNullEntries(t *testing.T) {
	for _, field := range []string{"policies", "fallback"} {
		for _, item := range []string{"null", "~", ""} {
			t.Run(field+"/"+item, func(t *testing.T) {
				path, msg := cfgErr(t, cfgHead+"models:\n  m:\n    "+field+":\n      - standard\n      - "+item+"\n")
				cfgHas(t, msg, path, `model "m"`, field, "line 7")
			})
		}
	}
}
