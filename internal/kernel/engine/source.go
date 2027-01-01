package engine

import (
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type roundView struct {
	cands        []account.Candidate
	skips        []contract.SkipRecord
	omittedSkips int
	skipSummary  *viewSkipSummary

	back time.Time

	shut bool
	open []breaker.OpenAccount
}

func (c *run) view(now time.Time) roundView {
	if c.direct() {
		return c.pinnedView()
	}
	return c.poolViewRecorded(now, c.traced())
}

func (c *run) poolView(now time.Time) roundView { return c.poolViewRecorded(now, false) }

func (c *run) poolViewRecorded(now time.Time, records bool) roundView {
	v := c.scanPool(now, records)
	if len(v.cands) == 0 && c.e.breakers.AdvanceProbes(v.open, now) {
		return c.scanPool(now, records)
	}
	return v
}

func (c *run) scanPool(now time.Time, records bool) roundView {
	models := c.models(c.own.policy.Fallback)
	var v roundView
	if records {
		v.skipSummary = &viewSkipSummary{}
	}

	seen := map[struct{ account, model string }]bool{}
	for _, model := range models {
		var cands []account.Candidate
		var back time.Time
		if records {
			var skips []contract.SkipRecord
			cands, back, skips = recordedCandidates(c.e.accounts, model, now, c.excluded, c.pool)
			for _, skip := range skips {
				v.skips = retain(v.skips, skip, &v.omittedSkips, c.detailLimit(), func(gone contract.SkipRecord) {
					v.skipSummary.add(gone)
				})
			}
		} else {
			cands, back = c.e.accounts.Candidates(model, now, c.excluded, c.pool)
		}
		if !back.IsZero() && (v.back.IsZero() || back.Before(v.back)) {
			v.back = back
		}
		for _, cand := range cands {
			key := struct{ account, model string }{cand.Account.ID, modelkey.Key(cand.Model)}
			if seen[key] || c.excludedCandidate(cand) {
				continue
			}
			seen[key] = true
			shut, until := c.e.breakers.Look(cand.Account.ID, cand.Generation, now)
			if shut && records {
				reason := contract.SkipBreakerOpen
				if until.IsZero() {
					reason = contract.SkipBreakerProbing
				}
				v.skips = retain(v.skips, contract.SkipRecord{Account: cand.Account.ID, Model: cand.Model, Reason: reason, Until: until}, &v.omittedSkips, c.detailLimit(), func(gone contract.SkipRecord) {
					v.skipSummary.add(gone)
				})
			}
			switch {
			case !shut:
				v.cands = append(v.cands, cand)
			case until.IsZero():
				v.shut = true
			default:
				v.open = append(v.open, breaker.OpenAccount{ID: cand.Account.ID, Generation: cand.Generation, Until: until})
				if v.back.IsZero() || until.Before(v.back) {
					v.back = until
				}
			}
		}
	}
	return v
}

type pinned struct {
	id  string
	gen uint64
}

func (c *run) pinnedView() roundView {
	ts := c.e.accounts.Templates(c.model)
	if c.pin.id == "" {
		if len(ts) == 0 {
			return roundView{}
		}
		c.pin = pinned{id: ts[0].Account.ID, gen: ts[0].Generation}
	}
	for _, t := range ts {
		if t.Account.ID == c.pin.id && t.Generation == c.pin.gen && !c.excludedCandidate(t) {
			return roundView{cands: []account.Candidate{t}}
		}
	}
	return roundView{}
}

func recordedCandidates(table *account.Table, model string, now time.Time, excluded map[account.CandidateKey]struct{}, scope *account.Scope) (cands []account.Candidate, back time.Time, skips []contract.SkipRecord) {
	cands, back = table.Candidates(model, now, excluded, scope, func(skip contract.SkipRecord) { skips = append(skips, skip) })
	return cands, back, skips
}
