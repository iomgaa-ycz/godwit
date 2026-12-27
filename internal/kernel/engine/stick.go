package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	cacheWorth = 1024
	cacheCold  = 5 * time.Minute

	maxSessionBytes = 256

	spentShare        = 98
	spentShareInOrder = 100

	inOrderStrategy = "ordered"
)

func (c *run) stickKey(session string) string {
	switch {
	case c.direct() || session == "":
		return ""
	case len(session) > maxSessionBytes:
		c.e.count(EventSessionTooLong)
		c.e.log.Warn("the session identifier is too long to keep the session on an account; the session is not kept",
			"call", c.id, "ingress", c.in.PluginID, "bytes", len(session), "session", mark(session))
		return ""
	}
	return c.modelKey + "|" + session
}

func mark(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

func (c *run) stick(order []account.Candidate) ([]account.Candidate, string) {
	if c.direct() {
		return order, ""
	}
	if c.own.session == "" {
		return c.unstuck(order, "no_session", ""), ""
	}
	pol := c.opts.modelPolicy(c.model)
	if pol.Affinity == AffinityOff {
		return c.unstuck(order, "off", ""), ""
	}
	now := time.Now()
	rec, ok := c.e.accounts.Affinity(c.own.session, now)
	if !ok {
		return c.unstuck(order, "no_record", ""), ""
	}

	wanted := modelkey.Key(rec.Model)
	at := slices.IndexFunc(order, func(cand account.Candidate) bool {
		return cand.Account.ID == rec.AccountID && modelkey.Key(cand.Model) == wanted
	})
	if at < 0 {
		at = slices.IndexFunc(order, func(cand account.Candidate) bool { return cand.Account.ID == rec.AccountID })
	}
	if at < 0 {
		return c.unstuck(order, "unavailable", rec.AccountID), ""
	}
	why, keep := c.judge(pol, rec, order[at], at, now)
	if !keep {
		return c.unstuck(order, why, rec.AccountID), ""
	}
	c.e.count(EventAffinityKept)
	c.e.log.Debug("the session is kept on the account that answered it last",
		"call", c.id, "policy", c.own.policyName, "account", rec.AccountID, "reason", why, "session", mark(c.own.session))
	return slices.Concat([]account.Candidate{order[at]}, order[:at], order[at+1:]), rec.AccountID
}

func (c *run) unstuck(order []account.Candidate, why, accountID string) []account.Candidate {
	c.e.count(EventAffinitySkipped)
	c.e.log.Debug("the session is not kept on an account",
		"call", c.id, "policy", c.own.policyName, "reason", why, "account", accountID, "session", mark(c.own.session))
	return order
}

func (c *run) judge(pol ModelPolicy, rec contract.AffinityRecord, cand account.Candidate, at int, now time.Time) (why string, keep bool) {
	switch {
	case at > 0 && spent(cand.Info.Quota, spentShareOf(c.opts.modelPolicy(cand.Model).Strategy)):

		return "spent", false
	case pol.Affinity == AffinitySession:
		return "session", true
	case c.own.within:
		return "turn", true
	case pol.Affinity == AffinityTurn:
		return "new_turn", false
	case rec.CacheRead+rec.CacheWrite < cacheWorth:

		return "no_cache", false
	case now.Sub(rec.At) > cacheCold:
		return "cold", false
	}
	return "cache", true
}

func spentShareOf(strategy string) float64 {
	if strategy == "" || strategy == inOrderStrategy {
		return spentShareInOrder
	}
	return spentShare
}

func spent(ws []contract.QuotaWindow, share float64) bool {
	return slices.ContainsFunc(ws, func(w contract.QuotaWindow) bool { return w.Used >= share })
}

func (c *run) recordSession(at *attempt, u contract.Usage, now time.Time) {
	if c.own.session == "" || c.opts.modelPolicy(c.model).Affinity == AffinityOff {
		return
	}
	read, wrote := c.tokensOf(u, contract.RoleCacheRead), c.tokensOf(u, contract.RoleCacheWrite)
	if read == 0 && wrote == 0 {
		wrote = c.tokensOf(u, contract.RoleInput)
	}
	c.e.accounts.PutAffinity(contract.AffinityRecord{
		Session: c.own.session, AccountID: at.acct.ID, Model: at.candidateModel, Turn: c.own.turn,
		CacheRead: read, CacheWrite: wrote, At: now,
	}, now)
	c.e.count(EventAffinityRecorded)
	c.e.log.Debug("the session is kept on the account that answered it",
		"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "turn", c.own.turn, "cache_read", read, "cache_write", wrote,
		"session", mark(c.own.session))
}

func (c *run) forgetSession(at *attempt) {
	if c.own.session != "" && c.e.accounts.DropAffinity(c.own.session, at.acct.ID) {
		c.e.count(EventAffinityDropped)
		c.e.log.Info("the session is no longer kept on the account: its reply was cut off after the caller was given part of it",
			"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "session", mark(c.own.session))
	}
}

func (c *run) sessionAfter(at *attempt, v hook.Verdict, u contract.Usage, now time.Time) {
	switch {
	case c.own.session == "":
	case v.Kind == hook.VerdictOK:
		if at.try.Sub {
			c.subAnswered = true
			c.recordSession(at, u, now)
		}
	case c.released && cutOff(v):
		c.forgetSession(at)
	}
}

func cutOff(v hook.Verdict) bool {
	switch v.Kind {
	case hook.VerdictFailure, hook.VerdictAttemptStopped:
		return true
	case hook.VerdictStopped:
		return v.Reason != contract.StopCallerGone
	}
	return false
}

func (c *run) tokensOf(u contract.Usage, role contract.Role) int64 {
	var sum float64
	for _, m := range c.measures {
		if m.Role == role {
			sum += u[m.Name].Value
		}
	}
	return int64(sum)
}
