package engine

import (
	"cmp"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func (c *run) rank(cands []account.Candidate) []account.Candidate {
	out := slices.Clone(cands)
	if c.direct() {
		return out
	}

	for i := 0; i < len(out); {
		groupKey := modelkey.Key(out[i].Model)
		j := i + 1
		for j < len(out) && modelkey.Key(out[j].Model) == groupKey {
			j++
		}
		group := out[i:j]
		slices.SortStableFunc(group, func(a, b account.Candidate) int { return cmp.Compare(b.Priority, a.Priority) })
		if st, ok := c.strategy(group[0].Model); ok {
			call := *c.call
			for k := 0; k < len(group); {
				end := k + 1
				for end < len(group) && group[end].Priority == group[k].Priority {
					end++
				}
				if end-k > 1 {

					call.Model = c.model
					c.orderBucket(st, &call, group[k:end])
				}
				k = end
			}
		}
		i = j
	}
	return out
}

func (c *run) orderBucket(st hook.Part[contract.Strategy], call *contract.Call, bucket []account.Candidate) {
	infos := make([]contract.Candidate, len(bucket))
	for i, cand := range bucket {
		infos[i] = cand.Info
		infos[i].Quota = slices.Clone(cand.Info.Quota)
	}
	order := c.g.Order(c.scope, st, call, infos)
	ordered := make([]account.Candidate, len(bucket))
	for k, i := range order {
		ordered[k] = bucket[i]
	}
	copy(bucket, ordered)
}

func (c *run) strategy(model string) (st hook.Part[contract.Strategy], ok bool) {
	name := c.opts.modelPolicy(model).Strategy
	if name == "" {
		return st, false
	}
	if st, ok = c.set.Strategy(name); !ok {
		c.e.count(EventStrategyMissing)
		c.e.log.Warn("the model's selection strategy is not in the plugin set; its accounts are tried in the configured order",
			"call", c.id, "policy", c.own.policyName, "model", model, "strategy", name)
	}
	return st, ok
}
