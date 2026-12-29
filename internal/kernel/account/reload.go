package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type ParseFunc func(adapter string, settings json.RawMessage) (any, error)

type ListsFunc func(adapter string) bool

type Plan struct {
	items []planned
}

type planned struct {
	acct     Account
	version  contract.CredentialVersion
	settings any
	identity string
	excludes *Excluder
}

func NewPlan(accts []Account, parse ParseFunc, lists ...ListsFunc) (*Plan, error) {
	if parse == nil {
		return nil, errors.New("plan accounts: no parse function")
	}
	return newPlan(accts, parse, lists...)
}

func newPlan(accts []Account, parse ParseFunc, lists ...ListsFunc) (*Plan, error) {
	if err := check(accts); err != nil {
		return nil, err
	}
	var listsModels ListsFunc
	if len(lists) > 0 {
		listsModels = lists[0]
	}
	p := &Plan{items: make([]planned, len(accts))}
	var errs []error
	for i, a := range accts {
		a = a.clone()
		version := credentialVersion(a.Credential)
		it := planned{acct: a, version: version, identity: ListIdentity(a.Adapter, version, a.Settings)}
		ex, err := CompileExcludes(a.ExcludeModels)
		if err != nil {
			errs = append(errs, fmt.Errorf("account %q: %w", a.ID, err))
			continue
		}
		it.excludes = ex
		if parse != nil {
			v, err := parse(a.Adapter, slices.Clone(a.Settings))
			if err != nil {
				errs = append(errs, fmt.Errorf("account %q: %w", a.ID, err))
				continue
			}
			it.settings = v
		}
		if a.AutoModels && listsModels != nil && !listsModels(a.Adapter) {
			errs = append(errs, fmt.Errorf("account %q: %w", a.ID, ErrAutoUnsupported))
			continue
		}
		p.items[i] = it
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("parse accounts: %w", errors.Join(errs...))
	}
	return p, nil
}

func check(accts []Account) error {
	seen := make(map[string]struct{}, len(accts))
	var errs []error
	for i, a := range accts {
		err := a.check(i)
		if err == nil {
			if _, dup := seen[a.ID]; dup {
				err = fmt.Errorf("account %q: duplicate ID", a.ID)
			}
			seen[a.ID] = struct{}{}
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a Account) check(i int) error {
	switch {
	case a.ID == "":
		return fmt.Errorf("account %d: empty ID", i)
	case a.Adapter == "":
		return fmt.Errorf("account %q: empty adapter", a.ID)
	case a.Template && !a.Credential.IsZero():
		return fmt.Errorf("account %q: a template account must not carry a credential", a.ID)
	case a.Template && a.AutoModelsSet:
		return fmt.Errorf("account %q: %w", a.ID, ErrAutoOnTemplate)
	case a.Template && a.ExcludeModelsSet:
		return fmt.Errorf("account %q: %w", a.ID, ErrExcludeOnTemplate)
	case !a.AutoModels && len(a.Models) == 0:
		return fmt.Errorf("account %q: %w", a.ID, ErrModelsRequired)
	case !a.AutoModels && len(a.ExcludeModels) > 0:
		return fmt.Errorf("account %q: %w", a.ID, ErrExcludeNeedsAuto)
	}
	if _, err := CompileExcludes(a.ExcludeModels); err != nil {
		return fmt.Errorf("account %q: %w", a.ID, err)
	}
	if err := CheckProxy(a.Proxy); err != nil {
		return fmt.Errorf("account %q: %w", a.ID, err)
	}
	seen := make(map[string]struct{}, len(a.Models))
	exact := make(map[string]struct{}, len(a.Models))
	for _, m := range a.Models {
		key := modelkey.Key(m)
		if key == "" {
			return fmt.Errorf("account %q: empty model name", a.ID)
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("account %q: duplicate model %q", a.ID, m)
		}
		seen[key] = struct{}{}
		exact[m] = struct{}{}
	}
	for _, m := range slices.Sorted(maps.Keys(a.UpstreamNames)) {
		if _, served := exact[m]; !served {
			return fmt.Errorf("account %q: upstream name for model %q, which it does not serve", a.ID, m)
		}
		if a.UpstreamNames[m] == "" {
			return fmt.Errorf("account %q: empty upstream name for model %q", a.ID, m)
		}
	}

	upstream := make(map[string]string, len(a.Models))
	for _, m := range a.Models {
		u := a.upstreamName(m)
		if other, dup := upstream[u]; dup {
			return fmt.Errorf("account %q: models %q and %q are both %q at the upstream", a.ID, other, m, u)
		}
		upstream[u] = m
	}
	return nil
}

func (a Account) upstreamName(model string) string {
	if u, ok := a.UpstreamNames[model]; ok {
		return u
	}
	return model
}

func (a Account) clone() Account {
	a.Models = slices.Clone(a.Models)
	a.UpstreamNames = maps.Clone(a.UpstreamNames)
	a.Settings = slices.Clone(a.Settings)
	a.ExcludeModels = slices.Clone(a.ExcludeModels)
	a.SourceTags = slices.Clone(a.SourceTags)
	return a
}

func (t *Table) Accounts() []Account {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Account, len(t.entries))
	for i, e := range t.entries {
		out[i] = e.acct.clone()
	}
	return out
}

func (t *Table) Apply(p *Plan) {
	t.mu.Lock()
	var records []contract.Record
	var sinks []func()
	report := t.reporter(nil)
	defer func() {
		t.mu.Unlock()
		report.finish(records)
		for _, f := range sinks {
			f()
		}
	}()
	entries := make([]*entry, 0, len(p.items))
	byID := make(map[string]*entry, len(p.items))
	touched := false
	for _, it := range p.items {
		id := it.acct.ID
		e, had := t.byID[id]
		switch {
		case !had:
			e = &entry{acct: it.acct, version: it.version, models: map[string]time.Time{}, modelReasons: map[string]string{}, settings: it.settings, identity: it.identity, excludes: it.excludes}
			e.reindex()
			t.gens[id]++
			e.generationStarted = time.Now()
			e.identityStarted = time.Now()
			if report.Receive != nil && !e.acct.Template {
				records = append(records, t.change(e, contract.TransitionAccountAdded, "", time.Time{}, ""))
			}
		case e.sameContent(it):
			e.settings, e.acct.Limits, e.acct.Watchdog = it.settings, it.acct.Limits, it.acct.Watchdog
			e.acct.Weight, e.acct.Priority = it.acct.Weight, it.acct.Priority
			e.acct.SourceTags = it.acct.SourceTags
			e.acct.AutoModelsSet, e.acct.ExcludeModelsSet = it.acct.AutoModelsSet, it.acct.ExcludeModelsSet
			e.acct.ExcludeModels = slices.Clone(it.acct.ExcludeModels)
		default:
			var before coolingState
			if report.Receive != nil {
				before = e.coolingState()
			}
			invalidated := e.change(it)
			t.gens[id]++
			e.generationStarted = time.Now()
			if report.Receive != nil && !e.acct.Template {
				records = append(records, t.change(e, contract.TransitionAccountChanged, "", time.Time{}, ""))
				records = append(records, t.coolingChanges(e, before, time.Now())...)
			}
			if invalidated {
				if s := t.listSink; s != nil {
					sinks = append(sinks, func() { s(id, it.identity, nil, time.Time{}) })
				}
			}
			touched = true
		}
		entries = append(entries, e)
		byID[id] = e
	}
	for id := range t.byID {
		if _, kept := byID[id]; !kept {
			t.gens[id]++
			if e := t.byID[id]; report.Receive != nil && !e.acct.Template {
				records = append(records, t.change(e, contract.TransitionAccountRemoved, "", time.Time{}, ""))
			}
			touched = true
		}
	}
	t.entries, t.byID = entries, byID
	t.publishSourceTags()
	if touched {
		t.notify()
	}
}

func (e *entry) sameContent(it planned) bool {
	return e.acct.Adapter == it.acct.Adapter &&
		slices.Equal(e.acct.Models, it.acct.Models) &&
		maps.Equal(e.acct.UpstreamNames, it.acct.UpstreamNames) &&
		e.version == it.version &&
		e.acct.Template == it.acct.Template &&
		slices.Equal(e.acct.Settings, it.acct.Settings) &&
		e.acct.Proxy == it.acct.Proxy &&
		e.acct.AutoModels == it.acct.AutoModels &&
		slices.Equal(e.acct.ExcludeModels, it.acct.ExcludeModels)
}

func (e *entry) change(it planned) bool {
	old := e.acct
	oldVersion := e.version
	invalidated := e.identity != it.identity || it.acct.Template
	if invalidated {
		e.good, e.fetchedAt = nil, time.Time{}
		e.attemptedAt, e.lastErr, e.lastErrStatus = time.Time{}, "", 0
		e.ended = 0
		e.identityStarted = time.Now()
	} else if old.Template != it.acct.Template {
		e.identityStarted = time.Now()
	}
	e.identity, e.excludes = it.identity, it.excludes
	e.acct, e.version, e.settings = it.acct, it.version, it.settings
	e.auto = e.computeAuto().names
	e.reindex()

	keptModels := make(map[string]time.Time, len(e.models))
	keptReasons := make(map[string]string, len(e.modelReasons))
	for m, until := range e.models {
		own, kept := e.modelIndex[modelkey.Key(m)]
		if !kept || old.upstreamName(m) != it.acct.upstreamName(own) {
			continue
		}
		keptModels[own] = until
		if reason, said := e.modelReasons[m]; said {
			keptReasons[own] = reason
		}
	}
	e.models, e.modelReasons = keptModels, keptReasons

	if it.version != oldVersion && e.mark.kind == markAuth {
		e.until, e.mark, e.reason = time.Time{}, coolMark{}, ""
	}
	return invalidated
}

func modelKeys(models []string) map[string]string {
	idx := make(map[string]string, len(models))
	for _, m := range models {
		idx[modelkey.Key(m)] = m
	}
	return idx
}

func upstreamIndex(a Account) map[string]string {
	idx := make(map[string]string, len(a.Models))
	for _, m := range a.Models {
		idx[a.upstreamName(m)] = m
	}
	return idx
}
