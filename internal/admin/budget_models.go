package admin

import (
	"cmp"
	"slices"
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type servedModel struct {
	name      string
	upstreams []string
}

func servedModels(pairs []account.ModelPair, written []engine.AdminModel) []servedModel {
	spelling := make(map[string]string, len(written))
	for _, m := range written {
		spelling[modelkey.Key(m.Model)] = m.Model
	}
	var out []servedModel
	for _, p := range pairs {
		if n := len(out); n == 0 || !modelkey.Equal(out[n-1].name, p.Model) {
			out = append(out, servedModel{name: cmp.Or(spelling[modelkey.Key(p.Model)], p.Model)})
		}
		last := &out[len(out)-1]
		last.upstreams = append(last.upstreams, p.Upstream)
	}
	return out
}

type budgetMatch struct{ matched, uncovered []string }

func matchBudget(pattern string, models []servedModel) budgetMatch {
	out := budgetMatch{matched: []string{}, uncovered: []string{}}
	p, err := budgetsapi.ParsePattern(pattern)
	if err != nil {
		return out
	}
	for _, m := range models {
		switch {
		case p.Match(m.name):
			out.matched = append(out.matched, m.name)
		case slices.ContainsFunc(m.upstreams, p.Match):
			out.uncovered = append(out.uncovered, m.name)
		}
	}
	return out
}

type budgetMatches struct {
	mu     sync.Mutex
	models []servedModel
	found  map[string]budgetMatch
}

func (m *budgetMatches) of(models []servedModel, rules []budgetsapi.RuleState) map[string]budgetMatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.EqualFunc(m.models, models, func(a, b servedModel) bool { return a.name == b.name && slices.Equal(a.upstreams, b.upstreams) }) {
		m.models, m.found = models, nil
	}
	next := make(map[string]budgetMatch, len(m.found))
	for _, r := range rules {
		if _, done := next[r.ModelPattern]; done || r.ModelPattern == "" {
			continue
		}
		match, known := m.found[r.ModelPattern]
		if !known {
			match = matchBudget(r.ModelPattern, models)
		}
		next[r.ModelPattern] = match
	}
	m.found = next
	return next
}
