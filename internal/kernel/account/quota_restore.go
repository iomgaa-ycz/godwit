package account

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type RestorationAccount struct {
	QuotaAccount
	AccountCooling bool
}

func (t *Table) RestorationAccounts(models []string, excluded map[CandidateKey]struct{}, scope *Scope, now time.Time) []RestorationAccount {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []RestorationAccount
	for _, e := range t.entries {
		if e.acct.Template || !scope.Admits(e.acct.ID, e.acct.Adapter) {
			continue
		}
		for _, model := range models {
			key := modelkey.Key(model)
			if _, skip := excluded[CandidateKey{Account: e.acct.ID, Model: key}]; skip {
				continue
			}
			own, serves := e.modelIndex[key]
			if !serves {
				continue
			}
			out = append(out, RestorationAccount{QuotaAccount: QuotaAccount{
				Account:    t.candidate(e, model, own).Account,
				Generation: t.gens[e.acct.ID], GenerationStarted: e.generationStarted, RawSettings: e.acct.Settings,
			}, AccountCooling: e.until.After(now)})
			break
		}
	}
	return out
}

func (t *Table) ClearAccountCooldown(id string, gen uint64) error {
	return t.ClearAccountCooldownTo(id, gen, nil)
}

func (t *Table) ClearAccountCooldownTo(id string, gen uint64, target *ReportTarget) error {
	t.mu.Lock()
	var records []contract.Record
	report := t.reporter(target)
	defer func() { t.mu.Unlock(); report.finish(records) }()
	e, ok := t.byID[id]
	if !ok {
		return fmt.Errorf("clear cooldown for account %q: %w", id, ErrUnknownAccount)
	}
	if gen != t.gens[id] {
		return fmt.Errorf("clear cooldown for account %q: %w", id, ErrStaleAccount)
	}
	if e.acct.Template {
		return fmt.Errorf("clear cooldown for account %q: %w", id, ErrTemplateAccount)
	}
	if !e.until.IsZero() || e.mark != (coolMark{}) {
		var before coolingState
		if report.Receive != nil {
			before = e.coolingState()
		}
		e.until, e.mark, e.reason = time.Time{}, coolMark{}, ""
		if report.Receive != nil {
			records = t.coolingChanges(e, before, time.Now())
		}
		t.notify()
	}
	return nil
}

type DiscoveryStatus struct {
	Models          []string
	FetchedAt       time.Time
	AttemptedAt     time.Time
	LastError       string
	LastErrorStatus int
}

type AdminStatus struct {
	ID, Adapter      string
	Models           []string
	ConfiguredModels []string
	UpstreamNames    map[string]string
	AutoModels       bool
	ExcludeModels    []string
	Generation       uint64
	CooldownUntil    time.Time
	CredentialLocked bool
	ModelCooldowns   map[string]time.Time
	Quota            *contract.QuotaRecord
	Discovery        *DiscoveryStatus
	Limits           admission.Limits
	Weight, Priority int
	Settings         json.RawMessage
	ProxySet         bool
	CooldownReason   string
	Servable         []string
}

func (t *Table) adminStatus(e *entry, now time.Time) AdminStatus {
	s := AdminStatus{
		ID: e.acct.ID, Adapter: e.acct.Adapter,
		Models:           slices.Clone(e.servedNames()),
		ConfiguredModels: slices.Clone(e.acct.Models),
		UpstreamNames:    maps.Clone(e.acct.UpstreamNames),
		AutoModels:       e.acct.AutoModels,
		ExcludeModels:    slices.Clone(e.acct.ExcludeModels),
		Generation:       t.gens[e.acct.ID], CredentialLocked: e.locked(),
		ModelCooldowns: make(map[string]time.Time, len(e.models)),
	}
	if s.Models == nil {
		s.Models = []string{}
	}
	if s.ConfiguredModels == nil {
		s.ConfiguredModels = []string{}
	}
	if s.ExcludeModels == nil {
		s.ExcludeModels = []string{}
	}
	if e.until.After(now) {
		s.CooldownUntil = e.until
	}
	for m, until := range e.models {
		if until.After(now) {
			s.ModelCooldowns[m] = until
		}
	}
	if !e.quotaAt.IsZero() || len(e.quota) > 0 {
		s.Quota = &contract.QuotaRecord{AccountID: e.acct.ID, ObservedAt: e.quotaAt, Windows: slices.Clone(e.quota), Balances: slices.Clone(e.balances)}
	}
	s.Discovery = &DiscoveryStatus{
		Models: slices.Clone(e.good), FetchedAt: e.fetchedAt, AttemptedAt: e.attemptedAt,
		LastError: e.lastErr, LastErrorStatus: e.lastErrStatus,
	}
	s.fill(e.adminSettings(now))
	return s
}

func (t *Table) AdminAccount(id string) (QuotaAccount, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[id]
	if !ok {
		return QuotaAccount{}, ErrUnknownAccount
	}
	if e.acct.Template {
		return QuotaAccount{}, ErrTemplateAccount
	}
	return QuotaAccount{Account: contract.UpstreamAccount{ID: id, Adapter: e.acct.Adapter, Credential: e.acct.Credential, Settings: e.settings, Proxy: e.acct.Proxy}, Generation: t.gens[id], GenerationStarted: e.generationStarted, RawSettings: slices.Clone(e.acct.Settings)}, nil
}

type ClearedCooldown struct {
	Until            time.Time
	Models           int
	CredentialLocked bool
}

func (t *Table) ClearCooldowns(id string, gen uint64) (ClearedCooldown, error) {
	return t.ClearCooldownsTo(id, gen, nil)
}

func (t *Table) ClearCooldownsTo(id string, gen uint64, target *ReportTarget) (ClearedCooldown, error) {
	t.mu.Lock()
	var records []contract.Record
	report := t.reporter(target)
	defer func() { t.mu.Unlock(); report.finish(records) }()
	e, ok := t.byID[id]
	if !ok {
		return ClearedCooldown{}, ErrUnknownAccount
	}
	if t.gens[id] != gen {
		return ClearedCooldown{}, ErrStaleAccount
	}
	if e.acct.Template {
		return ClearedCooldown{}, ErrTemplateAccount
	}
	now := time.Now()
	r := ClearedCooldown{CredentialLocked: e.locked()}
	if e.until.After(now) {
		r.Until = e.until
	}
	for _, until := range e.models {
		if until.After(now) {
			r.Models++
		}
	}
	var before coolingState
	if report.Receive != nil {
		before = e.coolingState()
	}
	changed := !e.until.IsZero() || e.mark != (coolMark{}) || len(e.models) > 0
	e.until, e.mark, e.reason = time.Time{}, coolMark{}, ""
	clear(e.models)
	clear(e.modelReasons)
	if report.Receive != nil {
		records = t.coolingChanges(e, before, now)
	}
	if changed {
		t.notify()
	}
	return r, nil
}
