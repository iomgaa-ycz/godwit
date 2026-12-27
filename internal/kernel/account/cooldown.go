package account

import (
	"errors"
	"fmt"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const (
	sourceDeadRest = 30 * time.Minute

	rateBase = time.Minute

	longestRateRest = 30 * time.Minute

	rateForget = 30 * time.Minute

	longestWait = time.Hour
)

func (t *Table) Fail(accountID string, gen uint64, model string, f *contract.Failure, modelOnly bool, now time.Time) error {
	_, err := t.FailChanges(accountID, gen, model, f, modelOnly, now, nil)
	return err
}

func (t *Table) FailChanges(accountID string, gen uint64, model string, f *contract.Failure, modelOnly bool, now time.Time, target *ReportTarget) (cooled *contract.Cooldown, err error) {
	return t.FailChangesFor(accountID, gen, model, "", f, modelOnly, now, target)
}

func (t *Table) FailChangesFor(accountID string, gen uint64, model, upstreamModel string, f *contract.Failure, modelOnly bool, now time.Time, target *ReportTarget) (cooled *contract.Cooldown, err error) {
	if f == nil {
		if target != nil {
			target.finish(nil)
		}
		return nil, fmt.Errorf("failure for account %q: %w", accountID, errNilFailure)
	}
	if err := f.Validate(); err != nil {
		if target != nil {
			target.finish(nil)
		}
		return nil, fmt.Errorf("failure for account %q: %w", accountID, err)
	}
	t.mu.Lock()
	var records []contract.Record
	report := t.reporter(target)
	defer func() { t.mu.Unlock(); report.finish(records) }()
	e, ok := t.byID[accountID]
	if !ok {
		return nil, fmt.Errorf("failure for account %q: %w", accountID, ErrUnknownAccount)
	}
	if gen != t.gens[accountID] {
		return nil, fmt.Errorf("failure for account %q: %w", accountID, ErrStaleAccount)
	}
	if e.acct.Template {
		return nil, fmt.Errorf("failure for account %q: %w", accountID, ErrTemplateAccount)
	}

	name, advised, ok := modelToCool(f, model, modelOnly)
	own, candidateServed := e.modelIndex[modelkey.Key(model)]
	cool := name
	if ok {
		if advised && name != upstreamModel {
			if _, found := e.byUpstream[name]; !found {
				return nil, fmt.Errorf("failure for account %q: model %q: %w", accountID, name, ErrUnknownModel)
			}
		}
		switch {
		case !candidateServed:
			if upstreamModel == "" {
				return nil, fmt.Errorf("failure for account %q: model %q: %w", accountID, model, ErrUnknownModel)
			}
			return nil, fmt.Errorf("failure for account %q: model %q: %w", accountID, model, ErrModelLeftServed)
		case advised:
			resolved, found := e.byUpstream[name]
			if !found {
				if upstreamModel != "" && name == upstreamModel {
					return nil, fmt.Errorf("failure for account %q: model %q: %w", accountID, name, ErrModelLeftServed)
				}
				return nil, fmt.Errorf("failure for account %q: model %q: %w", accountID, name, ErrUnknownModel)
			}
			cool = resolved
		default:
			cool = own
		}
	}
	var before coolingState
	if report.Receive != nil {
		before = e.coolingState()
	}
	previousUntil, previousModel, previousCool := e.until, e.models[own], e.models[cool]
	var changed bool
	switch {
	case f.Unreached:
	case f.SkipAdapter:
	case f.Cooldown != nil:
		c := *f.Cooldown
		if c.Scope == contract.CooldownModel {
			c.Model = cool
		}
		changed = e.advise(c, now)
	case f.Category == contract.Transient && f.Pushback:
		changed = e.rateLimited(f.RetryAfter, now)
	case f.Category == contract.SourceDead && modelOnly:
		changed = e.coolModel(cool, now.Add(sourceDeadRest))
	case f.Category == contract.SourceDead:

		changed = e.coolAccount(now.Add(sourceDeadRest), coolMark{kind: markAuth, version: e.version})
	}
	if changed {
		reason := ""
		switch {
		case f.Cooldown != nil:
			reason = f.Cooldown.Reason
		case f.Pushback:
			reason = "rate_limit"
		case modelOnly:
			reason = "translation"
		case f.Category == contract.SourceDead:
			reason = "source_dead"
		}
		if e.until.After(previousUntil) {
			e.reason = redact.Text(reason, 64)
		}
		if e.models[own].After(previousModel) {
			e.modelReasons[own] = redact.Text(reason, 64)
		}
		if cool != own && e.models[cool].After(previousCool) {
			e.modelReasons[cool] = redact.Text(reason, 64)
		}
		if report.Receive != nil {
			records = t.coolingChanges(e, before, now)
		}
		for _, rec := range records {
			change := rec.AccountChange
			cd := &contract.Cooldown{Until: change.Until, Reason: change.Reason}
			switch change.Transition {
			case contract.TransitionCooldown:
				cd.Scope = contract.CooldownAccount
			case contract.TransitionModelCooldown:
				cd.Scope, cd.Model = contract.CooldownModel, change.Model
			case contract.TransitionCredentialLocked:
				cd.Scope = contract.CooldownUntilCredentialChange
				if f.Cooldown != nil {
					cd.Reason = redact.Text(f.Cooldown.Reason, 64)
				}
			default:
				continue
			}
			cooled = cd
		}
		t.notify()
	}
	return cooled, nil
}

var errNilFailure = errors.New("nil failure")

var ErrUnknownModel = errors.New("model not served by the account")

func modelToCool(f *contract.Failure, model string, modelOnly bool) (name string, advised, ok bool) {
	switch {
	case f.Unreached, f.SkipAdapter:
		return "", false, false
	case f.Cooldown != nil:
		return f.Cooldown.Model, true, f.Cooldown.Scope == contract.CooldownModel
	case f.Category == contract.Transient && f.Pushback:
		return "", false, false
	}
	return model, false, f.Category == contract.SourceDead && modelOnly
}

func (e *entry) advise(c contract.Cooldown, now time.Time) bool {
	switch c.Scope {
	case contract.CooldownUntilCredentialChange:
		changed := e.lockCredential()

		if e.mark.kind == markRate {
			e.mark, changed = coolMark{}, true
		}
		return changed
	case contract.CooldownAccount:
		return c.Until.After(now) && e.coolAccount(c.Until, coolMark{})
	case contract.CooldownModel:
		return c.Until.After(now) && e.coolModel(c.Model, c.Until)
	}
	return false
}

func (e *entry) lockCredential() bool {
	if e.locked() {
		return false
	}
	e.hasLock, e.lockVer = true, e.version
	return true
}

type markKind uint8

const (
	markRate markKind = iota + 1

	markAuth
)

type coolMark struct {
	kind markKind

	rateN int

	version contract.CredentialVersion
}

func (e *entry) coolAccount(until time.Time, m coolMark) bool {
	if !until.After(e.until) {
		return false
	}
	e.until, e.mark = until, m
	return true
}

func (e *entry) coolModel(model string, until time.Time) bool {
	if !until.After(e.models[model]) {
		return false
	}
	e.models[model] = until
	return true
}

func (e *entry) rateLimited(retryAfter time.Duration, now time.Time) bool {
	n := 1
	if e.mark.kind == markRate && e.mark.rateN > 0 {
		switch {
		case now.Before(e.until):
			n = e.mark.rateN
		case now.Sub(e.until) < rateForget:
			n = e.mark.rateN + 1
		}
	}
	d := longestRateRest

	if n-1 < 10 {
		d = min(rateBase<<(n-1), longestRateRest)
	}
	if said := min(retryAfter, longestWait); said > 0 && said >= d {
		d = said
	}

	return e.coolAccount(now.Add(d), coolMark{kind: markRate, rateN: n})
}
