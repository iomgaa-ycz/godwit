package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

type AdminAccount struct {
	account.AdminStatus
	Breaker         *breaker.Status
	Admission       admission.Status
	Callable        bool
	CanRestoreQuota bool
}

func (e *Engine) AdminAccounts(now time.Time) []AdminAccount {
	return e.adminAccounts(e.accounts.AdminStatusesAt(now), now)
}

func (e *Engine) AdminAccount(id string, now time.Time) (AdminAccount, error) {
	status, err := e.accounts.AdminStatusAt(id, now)
	if err != nil {
		return AdminAccount{}, fmt.Errorf("admin account %q: %w", id, err)
	}
	return e.adminAccounts([]account.AdminStatus{status}, now)[0], nil
}

func (e *Engine) adminAccounts(accts []account.AdminStatus, now time.Time) []AdminAccount {
	set, release := e.rt.Acquire()
	lists := lister(set)
	restorable := make([]bool, len(accts))
	for i := range accts {
		restorable[i] = restorer(set, accts[i].Adapter)
	}
	release()
	for i := range accts {
		if !lists(accts[i].Adapter) {
			accts[i].Discovery = nil
		}
	}
	breakers := e.breakers.Snapshot(now)
	admitted := e.admit.Snapshot()
	byID := make(map[string]breaker.Status, len(breakers))
	for _, b := range breakers {
		byID[b.ID] = b
	}
	out := make([]AdminAccount, 0, len(accts))
	for i, a := range accts {
		shut, _ := e.breakers.Look(a.ID, a.Generation, now)
		s := AdminAccount{AdminStatus: a, Admission: admitted[a.ID], Callable: len(a.Servable) > 0 && !shut, CanRestoreQuota: restorable[i]}
		if b, ok := byID[a.ID]; ok && b.Generation == a.Generation {
			s.Breaker = &b
		}
		out = append(out, s)
	}
	return out
}

func restorer(set *pluginrt.Set, adapter string) bool {
	up, ok := set.Upstream(adapter)
	if !ok {
		return false
	}
	_, ok = up.Impl.(contract.QuotaRestorer)
	return ok
}

func (e *Engine) AdminCounters() map[hook.Key]uint64 { return e.g.Counts() }

func (e *Engine) ClearCooldown(id string) (account.ClearedCooldown, *breaker.Status, error) {
	v, err := e.accounts.AdminAccount(id)
	if err != nil {
		return account.ClearedCooldown{}, nil, fmt.Errorf("manual cooldown clear: %w", err)
	}
	target := e.changeTarget(nil, contract.CauseManualClear, "", 0)
	r, err := e.accounts.ClearCooldownsTo(id, v.Generation, &target)
	if err != nil {
		return account.ClearedCooldown{}, nil, fmt.Errorf("manual cooldown clear: %w", err)
	}
	var remaining *breaker.Status
	for _, b := range e.breakers.Snapshot(time.Now()) {
		if b.ID == id && b.Generation == v.Generation {
			remaining = &b
			break
		}
	}
	e.count("manual_cooldown_cleared")
	e.log.Info("account cooldown manually cleared", "account", id, "cooldown_until", r.Until, "model_cooldowns", r.Models)
	return r, remaining, nil
}

func (e *Engine) ResetBreaker(id string) (reset bool, current *breaker.Status, err error) {
	v, err := e.accounts.AdminAccount(id)
	if err != nil {
		return false, nil, fmt.Errorf("manual breaker reset: %w", err)
	}
	reset, current = e.breakers.Reset(id, v.Generation, time.Now())
	return reset, current, nil
}

var ErrAdapterUnavailable = errors.New("adapter is not enabled")

func (e *Engine) ListsModels(adapter string) bool {
	set, release := e.rt.Acquire()
	defer release()
	return lister(set)(adapter)
}

func (e *Engine) ValidateAccountSettings(adapter string, settings json.RawMessage) error {
	set, release := e.rt.Acquire()
	defer release()
	up, ok := set.Upstream(adapter)
	if !ok {
		return ErrAdapterUnavailable
	}
	site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}
	parsed, err := hook.Do(e.g, site, func() (any, error) {
		defer func() {
			if recover() != nil {
				panic("account settings parser panicked")
			}
		}()
		return up.Impl.ParseAccount(settings)
	})
	if err != nil {
		return fmt.Errorf("validate account settings: %w", err)
	}
	if parsed == nil {
		return errors.New("account settings parser gave no result and no error")
	}
	return nil
}
