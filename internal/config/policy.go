package config

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

type rawPolicy struct {
	Base            string               `yaml:"base"`
	RetryBudget     *string              `yaml:"retry_budget"`
	MaxRounds       *string              `yaml:"max_rounds"`
	BackoffBase     *string              `yaml:"backoff_base"`
	BackoffMax      *string              `yaml:"backoff_max"`
	RoundWaitMax    *string              `yaml:"round_wait_max"`
	Stall           *string              `yaml:"stall"`
	Deadline        *string              `yaml:"deadline"`
	Fallback        *bool                `yaml:"fallback"`
	OnFull          *contract.FullAction `yaml:"on_full"`
	Pushback        *rawFailureRule      `yaml:"pushback"`
	Unreached       *rawFailureRule      `yaml:"unreached"`
	Transient       *rawFailureRule      `yaml:"transient"`
	SourceDead      *rawFailureRule      `yaml:"source_dead"`
	RequestRejected *rawFailureRule      `yaml:"request_rejected"`
}

type rawFailureRule struct {
	Retry       *bool   `yaml:"retry"`
	Count       *bool   `yaml:"count"`
	MaxFailures *string `yaml:"max_failures"`
}

func parsePolicyLimit(raw *string) (*contract.Limit, error) {
	if raw == nil {
		return nil, nil
	}
	v := contract.Unlimited
	if *raw != "unlimited" {
		n, err := strconv.Atoi(*raw)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("must be a nonnegative integer or unlimited")
		}
		v = contract.Limit(n)
	}
	return &v, nil
}

func parsePolicyDuration(raw *string) (*time.Duration, error) {
	if raw == nil {
		return nil, nil
	}
	d, err := time.ParseDuration(*raw)
	if err != nil || d < 0 {
		return nil, fmt.Errorf("must be a nonnegative duration")
	}
	return &d, nil
}

func parseDeadline(raw string) (*time.Duration, error) {
	if raw == "none" {
		return new(time.Duration), nil
	}
	return parsePolicyDuration(&raw)
}

func parsePolicies(raw map[string]rawPolicy) (map[string]engine.PolicyDefinition, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]engine.PolicyDefinition, len(raw))
	for name, p := range raw {
		if name == "" || p.Base == "" {
			return nil, fmt.Errorf("policies: a name and base are required")
		}
		table, err := parsePolicyTable(p)
		if err != nil {
			return nil, fmt.Errorf("policies: %q: %w", name, err)
		}
		out[name] = engine.PolicyDefinition{Base: p.Base, Table: table}
	}
	return out, nil
}

func parsePolicyTable(p rawPolicy) (contract.PolicyTable, error) {
	t := contract.PolicyTable{Fallback: p.Fallback, OnFull: p.OnFull}
	for field, item := range map[string]struct {
		raw *string
		dst **contract.Limit
	}{
		"retry_budget": {p.RetryBudget, &t.RetryBudget}, "max_rounds": {p.MaxRounds, &t.MaxRounds},
	} {
		v, err := parsePolicyLimit(item.raw)
		if err != nil {
			return t, fmt.Errorf("%s: %w", field, err)
		}
		*item.dst = v
	}
	for field, item := range map[string]struct {
		raw *string
		dst **time.Duration
	}{
		"backoff_base": {p.BackoffBase, &t.BackoffBase}, "backoff_max": {p.BackoffMax, &t.BackoffMax}, "stall": {p.Stall, &t.StallWindow},
	} {
		v, err := parsePolicyDuration(item.raw)
		if err != nil {
			return t, fmt.Errorf("%s: %w", field, err)
		}
		*item.dst = v
	}
	if p.Deadline != nil {
		v, err := parseDeadline(*p.Deadline)
		if err != nil {
			return t, fmt.Errorf("deadline: %w", err)
		}
		t.Deadline = v
	}
	if p.RoundWaitMax != nil {
		v := contract.WaitForStall
		if *p.RoundWaitMax != "stall" {
			d, err := parsePolicyDuration(p.RoundWaitMax)
			if err != nil {
				return t, fmt.Errorf("round_wait_max: %w", err)
			}
			v = contract.WaitLimit(*d)
		}
		t.RoundWaitMax = &v
	}
	for field, item := range map[string]struct {
		raw *rawFailureRule
		dst **contract.FailureRule
	}{
		"pushback": {p.Pushback, &t.Pushback}, "unreached": {p.Unreached, &t.Unreached}, "transient": {p.Transient, &t.Transient}, "source_dead": {p.SourceDead, &t.SourceDead}, "request_rejected": {p.RequestRejected, &t.RequestRejected},
	} {
		r := item.raw
		if r == nil {
			continue
		}
		if r.Retry == nil || r.Count == nil || r.MaxFailures == nil {
			return t, fmt.Errorf("%s: retry, count and max_failures are required for a whole row", field)
		}
		limit, err := parsePolicyLimit(r.MaxFailures)
		if err != nil {
			return t, fmt.Errorf("%s: max_failures: %w", field, err)
		}
		*item.dst = &contract.FailureRule{Retry: *r.Retry, Count: *r.Count, MaxFailures: *limit}
	}
	return t, nil
}

func checkModelListEntries(raw []byte) error {
	var f struct {
		Models map[string]struct {
			Policies []yaml.Node `yaml:"policies"`
			Fallback []yaml.Node `yaml:"fallback"`
		} `yaml:"models"`
	}
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return decodeFailure("decode model lists", err)
	}
	for _, model := range slices.Sorted(maps.Keys(f.Models)) {
		m := f.Models[model]
		for _, field := range []struct {
			name  string
			nodes []yaml.Node
		}{{"policies", m.Policies}, {"fallback", m.Fallback}} {
			for i, n := range field.nodes {
				if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
					return invalidf(reasonModelEntry, 0, "model %q: %s[%d] (line %d) is empty; write a name or delete the item", model, field.name, i, n.Line)
				}
			}
		}
	}
	return nil
}
