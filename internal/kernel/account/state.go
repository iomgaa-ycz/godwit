package account

import (
	"container/heap"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	affinityKeep = 24 * time.Hour
	affinityKept = 512
)

func (t *Table) Changed() <-chan struct{} { return t.changed }

func (t *Table) notify() {
	select {
	case t.changed <- struct{}{}:
	default:
	}
}

func (t *Table) Snapshot(now time.Time) contract.State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshot(now)
}

func (t *Table) SnapshotForSave(now time.Time) (contract.State, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.entries) == 0 {
		return contract.State{}, false
	}
	return t.snapshot(now), true
}

func (t *Table) snapshot(now time.Time) contract.State {
	var s contract.State
	for _, e := range t.entries {
		if e.acct.Template {
			continue
		}
		s.Cooldowns = append(s.Cooldowns, e.cooldownRecords(now)...)
		if !e.quotaAt.IsZero() {
			s.Quotas = append(s.Quotas, contract.QuotaRecord{AccountID: e.acct.ID, Windows: slices.Clone(e.quota), Balances: slices.Clone(e.balances), ObservedAt: e.quotaAt})
		}
	}
	s.Affinities = t.snapshotAffinities(now)
	return s
}

func (t *Table) snapshotAffinities(now time.Time) []contract.AffinityRecord {
	h := make(affinityHeap, 0, affinityKept)
	for k, e := range t.affinities {
		switch {
		case now.Sub(e.rec.At) > affinityKeep:
			delete(t.affinities, k)
		case len(h) < affinityKept:
			h = append(h, e)
			if len(h) == affinityKept {
				heap.Init(&h)
			}
		case e.before(h[0]):
			h[0] = e
			heap.Fix(&h, 0)
		}
	}
	slices.SortFunc(h, func(a, b affinityEntry) int {
		switch {
		case a.before(b):
			return -1
		case b.before(a):
			return 1
		}
		return 0
	})
	var out []contract.AffinityRecord
	for _, e := range h {
		out = append(out, e.rec)
	}
	return out
}

type affinityHeap []affinityEntry

func (h affinityHeap) Len() int           { return len(h) }
func (h affinityHeap) Less(i, j int) bool { return h[j].before(h[i]) }
func (h affinityHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *affinityHeap) Push(x any) { *h = append(*h, x.(affinityEntry)) }

func (h *affinityHeap) Pop() any {
	old := *h
	e := old[len(old)-1]
	*h = old[:len(old)-1]
	return e
}

func (e *entry) cooldownRecords(now time.Time) []contract.CooldownRecord {
	var rs []contract.CooldownRecord
	if e.locked() && e.version != "" {
		rs = append(rs, contract.CooldownRecord{AccountID: e.acct.ID, UntilCredentialChange: true, CredentialVersion: e.lockVer})
	}
	if e.until.After(now) {
		r := contract.CooldownRecord{AccountID: e.acct.ID, Until: e.until}
		switch e.mark.kind {
		case markRate:
			r.RateLimit, r.RateCount = true, e.mark.rateN
		case markAuth:
			r.AuthFailure, r.CredentialVersion = true, e.mark.version
		}
		rs = append(rs, r)
	}
	for _, m := range e.servedNames() {
		if u := e.models[m]; u.After(now) {
			rs = append(rs, contract.CooldownRecord{AccountID: e.acct.ID, Model: m, UpstreamModel: e.acct.upstreamName(m), Until: u})
		}
	}
	return rs
}

type SkipReason string

const (
	SkipCooldownNoAccountID    SkipReason = "cooldown_no_account_id"
	SkipCooldownUnknownAccount SkipReason = "cooldown_unknown_account"
	SkipCooldownTemplate       SkipReason = "cooldown_template_account"
	SkipCooldownExpired        SkipReason = "cooldown_expired"

	SkipCooldownCredential SkipReason = "cooldown_credential_changed" //nolint:gosec

	SkipCooldownModel SkipReason = "cooldown_model_not_served"

	SkipCooldownUpstreamModel SkipReason = "cooldown_upstream_model_changed"

	SkipCooldownInvalid SkipReason = "cooldown_upstream_model_invalid"

	SkipQuotaUnknownAccount SkipReason = "quota_unknown_account"
	SkipQuotaTemplate       SkipReason = "quota_template_account"
	SkipQuotaNotObserved    SkipReason = "quota_not_observed"

	SkipQuotaInvalid SkipReason = "quota_invalid"

	SkipAffinityIncomplete SkipReason = "affinity_incomplete"
	SkipAffinityExpired    SkipReason = "affinity_expired"
)

type Restored struct {
	Placed int

	Skipped map[SkipReason]int
}

func (t *Table) Restore(s contract.State, now time.Time) Restored {
	t.mu.Lock()
	defer t.mu.Unlock()
	res := Restored{Skipped: map[SkipReason]int{}}
	changed := false
	done := func(skip SkipReason, did bool) {
		if skip != "" {
			res.Skipped[skip]++
			return
		}
		res.Placed++
		changed = changed || did
	}
	for _, modelLevel := range []bool{true, false} {
		for _, c := range s.Cooldowns {
			if (c.Model != "") == modelLevel {
				done(t.restoreCooldown(c, now))
			}
		}
	}
	for _, q := range s.Quotas {
		done(t.restoreQuota(q))
	}
	for _, a := range s.Affinities {
		switch {
		case a.Session == "" || a.AccountID == "":
			done(SkipAffinityIncomplete, false)
		case now.Sub(a.At) > affinityKeep:
			done(SkipAffinityExpired, false)
		default:

			rec := a
			rec.Session = affinityKey(a.Session, a.Model)
			old, held := t.affinities[rec.Session]
			if held && !old.rec.At.Before(rec.At) {
				done("", false)
				continue
			}
			t.putAffinity(rec)
			done("", true)
		}
	}
	if changed {
		t.notify()
	}
	return res
}

func affinityKey(session, model string) string {
	if model == "" {
		return session
	}
	key := modelkey.Key(model)
	if strings.HasPrefix(session, key+"|") {
		return session
	}
	if rest, ok := strings.CutPrefix(session, model+"|"); ok {
		return key + "|" + rest
	}
	return session
}

func (t *Table) restoreCooldown(c contract.CooldownRecord, now time.Time) (SkipReason, bool) {
	if c.AccountID == "" {
		return SkipCooldownNoAccountID, false
	}
	e, ok := t.byID[c.AccountID]
	if !ok {
		return SkipCooldownUnknownAccount, false
	}
	if e.acct.Template {
		return SkipCooldownTemplate, false
	}
	account := c.Model == ""
	lock := account && c.UntilCredentialChange
	switch {
	case !lock && !c.Until.After(now):
		return SkipCooldownExpired, false
	case lock && e.version == "":
		return SkipCooldownCredential, false
	case account && (lock || c.AuthFailure) && c.CredentialVersion != e.version:
		return SkipCooldownCredential, false
	}
	if !account {
		own, served := e.modelIndex[modelkey.Key(c.Model)]
		if !served {
			return SkipCooldownModel, false
		}
		if c.UpstreamModel == "" {
			return SkipCooldownInvalid, false
		}
		if current := e.acct.upstreamName(own); c.UpstreamModel != current {
			return SkipCooldownUpstreamModel, false
		}
		return "", e.coolModel(own, c.Until)
	}
	if c.UpstreamModel != "" {
		return SkipCooldownInvalid, false
	}
	if lock {
		return "", e.lockCredential()
	}
	m := coolMark{}
	switch {
	case c.AuthFailure:
		m = coolMark{kind: markAuth, version: c.CredentialVersion}
	case c.RateLimit:
		m = coolMark{kind: markRate, rateN: c.RateCount}
	}
	changed := e.coolAccount(c.Until, m)
	if changed {
		e.reason = ""
		if m.kind == markRate {
			e.reason = "rate_limit"
		}
		if m.kind == markAuth {
			e.reason = "source_dead"
		}
	}
	return "", changed
}

func (t *Table) restoreQuota(q contract.QuotaRecord) (SkipReason, bool) {
	e, ok := t.byID[q.AccountID]
	switch {
	case !ok:
		return SkipQuotaUnknownAccount, false
	case e.acct.Template:
		return SkipQuotaTemplate, false
	case q.ObservedAt.IsZero():
		return SkipQuotaNotObserved, false
	}
	changed, err := e.applyQuota(contract.QuotaSignal{Windows: q.Windows, Balances: q.Balances, ObservedAt: q.ObservedAt, Complete: true})
	if err != nil {
		return SkipQuotaInvalid, false
	}
	return "", changed
}
