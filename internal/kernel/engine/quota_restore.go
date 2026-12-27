package engine

import (
	"context"
	"errors"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const (
	EventQuotaRestoreFailed      = "quota_restore_failed"
	EventQuotaRestoreDiscarded   = "quota_restore_discarded"
	EventQuotaRestoreDisabled    = "quota_restore_disabled"
	EventQuotaRestoreSucceeded   = "quota_restore_succeeded"
	EventQuotaRestoreStopTimeout = "quota_restore_stop_timeout"
	quotaRestoreCallTimeout      = 20 * time.Second
	quotaRestoreTimeout          = 2 * time.Minute
	quotaRestoreStartup          = 3 * time.Minute
)

func (c *run) restoreQuota(view roundView) bool {
	if c.restoreAsked || c.direct() || len(view.cands) != 0 || view.shut {
		return false
	}
	now := time.Now()
	views := c.e.accounts.RestorationAccounts(c.models(c.own.policy.Fallback), c.excluded, c.pool, now)

	for _, v := range views {
		if shut, until := c.e.breakers.Look(v.Account.ID, v.Generation, now); shut && until.IsZero() {
			return false
		}
	}
	for _, view := range views {
		if !view.AccountCooling {
			continue
		}
		v := view.QuotaAccount
		up, ok := c.set.Upstream(v.Account.Adapter)
		if !ok {
			continue
		}
		restorer, ok := up.Impl.(contract.QuotaRestorer)
		if !ok {
			continue
		}
		if _, stopped := c.stopped(); stopped {
			return false
		}
		c.restoreAsked = true
		site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}

		settings, err := parseAccount(c.set, c.g)(v.Account.Adapter, v.RawSettings)
		if err != nil {
			c.e.restoreFailed(v, err)
			continue
		}
		v.Account.Settings = settings
		if v.Account.Proxy == "" {
			v.Account.Proxy = c.opts.Proxy
		}
		ctx, cancel := context.WithTimeout(c.scope.Ctx(), quotaRestoreCallTimeout)
		began := time.Now()
		c.enterWait(contract.WaitQuotaRestore, v.Account.ID, began, began.Add(quotaRestoreCallTimeout))
		r, err := hook.Do(c.g, site, func() (contract.RestoreResult, error) {
			return restorer.RestoreQuota(ctx, v.Account, contract.RestoreNoCandidate)
		})
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		cancel()
		c.recordWait(contract.WaitQuotaRestore, v.Account.ID, 0, began)
		if err != nil {
			c.e.restoreFailed(v, err)
			continue
		}
		if r.Restored {
			return c.e.applyRestoration(v, r, contract.RestoreNoCandidate, c.id, c.set)
		}
	}
	return false
}

func (e *Engine) applyRestoration(v account.QuotaAccount, r contract.RestoreResult, cause contract.RestoreCause, callID string, sets ...*pluginrt.Set) bool {
	restored, _ := e.applyRestorationReading(v, r, cause, callID, sets...)
	return restored
}

func (e *Engine) applyRestorationReading(v account.QuotaAccount, r contract.RestoreResult, cause contract.RestoreCause, callID string, sets ...*pluginrt.Set) (bool, *contract.QuotaRecord) {
	if !r.Restored {
		return false, nil
	}
	changeCause := contract.CauseRestoreScheduled
	if cause == contract.RestoreNoCandidate {
		changeCause = contract.CauseRestoreCall
	}
	if cause == contract.RestoreManual {
		changeCause = contract.CauseRestoreManual
	}
	var set *pluginrt.Set
	if len(sets) > 0 {
		set = sets[0]
	}
	target := e.changeTarget(set, changeCause, callID, 0)
	if err := e.accounts.ClearAccountCooldownTo(v.Account.ID, v.Generation, &target); err != nil {
		if errors.Is(err, account.ErrStaleAccount) || errors.Is(err, account.ErrUnknownAccount) {
			e.restoreDiscarded(v, "account removed or changed")
		} else {
			e.restoreFailed(v, err)
		}
		return false, nil
	}
	var reading *contract.QuotaRecord
	if r.Quota != nil {
		var err error
		reading, err = e.accounts.QuotaReading(v.Account.ID, v.Generation, *r.Quota)
		if err != nil {
			if errors.Is(err, account.ErrStaleAccount) || errors.Is(err, account.ErrUnknownAccount) {
				e.restoreDiscarded(v, "account removed or changed")
				return false, nil
			}
			e.restoreFailed(v, err)
		}
	}
	e.count(EventQuotaRestoreSucceeded)
	e.log.Info("quota restored", "call", callID, "account", v.Account.ID, "adapter", v.Account.Adapter, "cause", cause)
	return true, reading
}

func (e *Engine) restoreFailed(v account.QuotaAccount, err error) {
	e.count(EventQuotaRestoreFailed)
	e.log.Warn("quota restoration failed", "account", v.Account.ID, "adapter", v.Account.Adapter, "err", err)
}

func (e *Engine) restoreDiscarded(v account.QuotaAccount, reason string) {
	e.count(EventQuotaRestoreDiscarded)
	e.log.Info("quota restoration result discarded", "account", v.Account.ID, "adapter", v.Account.Adapter, "reason", reason)
}
