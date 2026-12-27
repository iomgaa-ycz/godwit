package account

import (
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

type coolingState struct {
	until   time.Time
	reason  string
	locked  bool
	models  map[string]time.Time
	reasons map[string]string
}

func (e *entry) coolingState() coolingState {
	return coolingState{until: e.until, reason: e.reason, locked: e.locked(), models: maps.Clone(e.models), reasons: maps.Clone(e.modelReasons)}
}

type ReportTarget struct {
	Receive func([]contract.Record)
	Release func()
}

func (r ReportTarget) finish(records []contract.Record) {
	if r.Release != nil {
		defer r.Release()
	}
	if r.Receive != nil && len(records) > 0 {
		r.Receive(records)
	}
}

func (t *Table) reporter(target *ReportTarget) ReportTarget {
	if target != nil {
		return *target
	}
	if t.selectTarget != nil {
		return t.selectTarget()
	}
	return ReportTarget{Receive: t.receive}
}

func (t *Table) SetReporter(next func() uint64, receive func([]contract.Record), selectTarget ...func() ReportTarget) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.next, t.receive = next, receive
	t.selectTarget = nil
	if len(selectTarget) > 0 {
		t.selectTarget = selectTarget[0]
	}
}

var fallbackOrder atomic.Uint64

func (t *Table) change(e *entry, transition contract.Transition, model string, until time.Time, reason string) contract.Record {
	next := t.next
	if next == nil {
		next = func() uint64 { return fallbackOrder.Add(1) }
	}
	return contract.Record{
		Kind: contract.RecordAccountChange, At: time.Now(), AccountID: e.acct.ID,
		AccountChange: &contract.AccountChange{Transition: transition, Order: next(), Model: model, Until: until, Reason: redact.Text(reason, 64), Generation: t.gens[e.acct.ID]},
	}
}

func (t *Table) coolingChanges(e *entry, before coolingState, now time.Time) []contract.Record {
	if e.acct.Template {
		return nil
	}
	var out []contract.Record
	add := func(tr contract.Transition, model string, until time.Time, reason string) {
		out = append(out, t.change(e, tr, model, until, reason))
	}
	if e.until.After(before.until) {
		add(contract.TransitionCooldown, "", e.until, e.reason)
	}
	if before.until.After(now) && e.until.IsZero() {
		add(contract.TransitionCooldownCleared, "", before.until, before.reason)
	}
	for _, model := range slices.Sorted(maps.Keys(e.models)) {
		if e.models[model].After(before.models[model]) {
			add(contract.TransitionModelCooldown, model, e.models[model], e.modelReasons[model])
		}
	}
	for _, model := range slices.Sorted(maps.Keys(before.models)) {
		if before.models[model].After(now) && e.models[model].IsZero() {
			add(contract.TransitionModelCooldownCleared, model, before.models[model], before.reasons[model])
		}
	}
	if e.locked() != before.locked {
		tr := contract.TransitionCredentialLocked
		if before.locked {
			tr = contract.TransitionCredentialUnlocked
		}
		add(tr, "", time.Time{}, "")
	}
	return out
}

func (t *Table) restoredChanges() []contract.Record {
	now := time.Now()
	var out []contract.Record
	for _, e := range t.entries {
		if e.acct.Template {
			continue
		}
		if e.until.After(now) {
			out = append(out, t.change(e, contract.TransitionCooldown, "", e.until, e.reason))
		}
		for _, model := range e.servedNames() {
			if e.models[model].After(now) {
				out = append(out, t.change(e, contract.TransitionModelCooldown, model, e.models[model], e.modelReasons[model]))
			}
		}
		if e.locked() {
			out = append(out, t.change(e, contract.TransitionCredentialLocked, "", time.Time{}, ""))
		}
	}
	return out
}

func (t *Table) ReportRestored() {
	t.mu.Lock()
	target := t.reporter(nil)
	var records []contract.Record
	if target.Receive != nil {
		records = t.restoredChanges()
	}
	for _, rec := range records {
		rec.AccountChange.Cause = contract.CauseRestored
	}
	t.mu.Unlock()
	target.finish(records)
}
