package admin

import (
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

const (
	balanceWindow  = "balance"
	tightPercent   = 80
	exhaustPercent = 100
)

type accountState struct {
	State       string
	Reason      *string
	RecoversAt  *time.Time
	NeedsPerson bool
	Quota       *contract.QuotaRecord
}

func normalizeQuota(q *contract.QuotaRecord, now time.Time) *contract.QuotaRecord {
	if q == nil {
		return nil
	}
	out := *q
	out.Windows = slices.Clone(q.Windows)
	for i := range out.Windows {
		if !out.Windows[i].Resets.IsZero() && !out.Windows[i].Resets.After(now) {
			out.Windows[i].Used, out.Windows[i].Resets = 0, time.Time{}
		}
	}
	out.Balances = slices.Clone(q.Balances)
	return &out
}

func balanceSpent(q *contract.QuotaRecord) bool {
	if q == nil {
		return false
	}
	for _, w := range q.Windows {
		if w.Name == balanceWindow && w.Used >= exhaustPercent {
			return true
		}
	}
	for _, b := range q.Balances {
		if total, ok := decimal(b.Total); ok && total.Sign() <= 0 {
			return true
		}
	}
	return false
}

func balanceLow(q *contract.QuotaRecord, p *preset) bool {
	if q == nil || p == nil || p.LowBalance == nil {
		return false
	}
	threshold, ok := decimal(p.LowBalance.Amount)
	if !ok {
		return false
	}
	for _, b := range q.Balances {
		if b.Currency != p.LowBalance.Currency {
			continue
		}
		if total, ok := decimal(b.Total); ok && total.Cmp(threshold) < 0 {
			return true
		}
	}
	return false
}

func quotaWindows(q *contract.QuotaRecord) []contract.QuotaWindow {
	if q == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(q.Windows), func(w contract.QuotaWindow) bool { return w.Name == balanceWindow })
}

func cooldownReasonWord(reason string) *string {
	word := account.CooldownReasonClass(reason)
	return &word
}

func deriveState(a engine.AdminAccount, matched *preset, now time.Time) accountState {
	q := normalizeQuota(a.Quota, now)
	out := accountState{Quota: q}
	word := func(s string) *string { return &s }
	spent := balanceSpent(q)
	low := balanceLow(q, matched)
	out.NeedsPerson = a.CredentialLocked || spent || low
	windows := quotaWindows(q)
	var exhausted []contract.QuotaWindow
	tight := false
	for _, w := range windows {
		switch {
		case w.Used >= exhaustPercent:
			exhausted = append(exhausted, w)
		case w.Used >= tightPercent:
			tight = true
		}
	}
	cooling := !a.CooldownUntil.IsZero()
	switch {
	case a.CredentialLocked:
		out.State, out.Reason = "locked", word("credential_locked")
	case spent:
		out.State, out.Reason = "balance_exhausted", word("balance_exhausted")
	case cooling && a.CooldownReason == "quota", len(exhausted) > 0:
		out.State = "quota_exhausted"
		if cooling && a.CooldownReason == "quota" {
			out.Reason, out.RecoversAt = word("quota"), &a.CooldownUntil
			break
		}
		out.Reason = word("quota_window")
		for _, w := range exhausted {
			if !w.Resets.IsZero() && w.Resets.After(now) && (out.RecoversAt == nil || w.Resets.Before(*out.RecoversAt)) {
				resets := w.Resets
				out.RecoversAt = &resets
			}
		}
	case a.Breaker != nil && a.Breaker.State == breaker.Open && now.Before(a.Breaker.Until):
		until := a.Breaker.Until
		out.State, out.Reason, out.RecoversAt = "breaker_open", word("breaker"), &until
	case a.Breaker != nil && (a.Breaker.State == breaker.HalfOpen || a.Breaker.State == breaker.Open):
		out.State, out.Reason = "half_open", word("breaker")
	case cooling:
		out.State, out.Reason, out.RecoversAt = "cooling", cooldownReasonWord(a.CooldownReason), &a.CooldownUntil
	case low:
		out.State, out.Reason = "low_balance", word("balance_low")
	case tight:
		out.State, out.Reason = "quota_tight", word("quota_tight")
	default:
		out.State = "normal"
	}
	return out
}
