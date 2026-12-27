package engine

import (
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

const (
	demoteAfter   = 2
	demoteHealthy = 0.5
)

func (c *run) demote(cands []account.Candidate) []account.Candidate {
	failed := func(cand account.Candidate) bool { return c.led.perAccount[cand.Account.ID] >= demoteAfter }
	health := func(cand account.Candidate) float64 {
		return c.e.breakers.Health(cand.Account.ID, cand.Generation)
	}
	var moved, alts []account.Candidate
	for _, cand := range cands {
		if failed(cand) {
			moved = append(moved, cand)
		} else {
			alts = append(alts, cand)
		}
	}
	if len(moved) == 0 || len(alts) == 0 {
		return cands
	}

	moved = slices.DeleteFunc(moved, func(m account.Candidate) bool {
		return !slices.ContainsFunc(alts, func(a account.Candidate) bool { return health(a) >= demoteHealthy*health(m) })
	})
	if len(moved) == 0 {
		return cands
	}
	var bar float64
	for _, m := range moved {
		bar = max(bar, demoteHealthy*health(m))
	}
	var good, junk []account.Candidate
	for _, cand := range cands {
		switch {
		case slices.ContainsFunc(moved, func(m account.Candidate) bool { return m.Account.ID == cand.Account.ID }):
		case health(cand) >= bar:
			good = append(good, cand)
		default:
			junk = append(junk, cand)
		}
	}
	return slices.Concat(good, moved, junk)
}
