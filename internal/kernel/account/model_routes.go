package account

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type ModelRoute struct {
	Account  string
	Upstream string
}

type ModelPair struct {
	Model    string
	Upstream string
}

func (t *Table) ModelRoutes(model string) []ModelRoute {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := modelkey.Key(model)
	var out []ModelRoute
	for _, e := range t.entries {
		if own, serves := e.modelIndex[key]; serves && !e.acct.Template {
			out = append(out, ModelRoute{Account: e.acct.ID, Upstream: e.acct.upstreamName(own)})
		}
	}
	return out
}

func (t *Table) ServedModel(accountID, upstreamModel string) (model string, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[accountID]
	if !ok {
		return "", false
	}
	model, ok = e.byUpstream[upstreamModel]
	return model, ok
}

func (t *Table) ModelPairs() []ModelPair {
	t.mu.Lock()
	defer t.mu.Unlock()
	type pairKey struct{ key, upstream string }
	var written, listed []string
	pairs := map[pairKey]struct{}{}
	for _, e := range slices.SortedFunc(slices.Values(t.entries), func(a, b *entry) int { return strings.Compare(a.acct.ID, b.acct.ID) }) {
		if e.acct.Template {
			continue
		}
		written, listed = append(written, e.acct.Models...), append(listed, e.auto...)
		for key, own := range e.modelIndex {
			pairs[pairKey{key, e.acct.upstreamName(own)}] = struct{}{}
		}
	}
	shown := map[string]string{}
	for _, name := range append(written, listed...) {
		if key := modelkey.Key(name); shown[key] == "" {
			shown[key] = name
		}
	}
	sorted := slices.SortedFunc(maps.Keys(pairs), func(a, b pairKey) int {
		return cmp.Or(strings.Compare(a.key, b.key), strings.Compare(a.upstream, b.upstream))
	})
	out := make([]ModelPair, len(sorted))
	for i, p := range sorted {
		out[i] = ModelPair{Model: shown[p.key], Upstream: p.upstream}
	}
	return out
}
