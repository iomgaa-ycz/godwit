package account

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

var ErrUnknownAccount = errors.New("unknown account")

var ErrStaleAccount = errors.New("account changed since the attempt began")

var ErrTemplateAccount = errors.New("template accounts are not cooled and keep no quota")

type WatchdogWaits struct {
	FirstEvent time.Duration
	EventGap   time.Duration
}

type Account struct {
	ID      string
	Adapter string

	Models []string

	UpstreamNames map[string]string
	Credential    contract.Credential

	Settings json.RawMessage

	Template bool

	Proxy string

	Limits admission.Limits

	Watchdog WatchdogWaits

	Weight   int
	Priority int

	SourceTags []string

	AutoModels bool

	AutoModelsSet bool

	ExcludeModels []string

	ExcludeModelsSet bool
}

type Candidate struct {
	Model string

	Own string

	Account contract.UpstreamAccount

	Info contract.Candidate

	Priority int

	UpstreamModel string

	Generation uint64

	Limits admission.Limits

	Watchdog WatchdogWaits
}

type entry struct {
	acct Account

	generationStarted time.Time

	version contract.CredentialVersion

	until time.Time
	mark  coolMark

	hasLock bool
	lockVer contract.CredentialVersion

	models       map[string]time.Time
	reason       string
	modelReasons map[string]string

	balances   []contract.QuotaBalance
	quota      []contract.QuotaWindow
	quotaAt    time.Time
	modelIndex map[string]string

	byUpstream map[string]string

	settings any

	excludes *Excluder

	identity        string
	identityStarted time.Time

	good          []string
	fetchedAt     time.Time
	attemptedAt   time.Time
	lastErr       string
	lastErrStatus int
	ended         int
	auto          []string
}

func (e *entry) locked() bool { return e.hasLock && e.lockVer == e.version }

func credentialVersion(c contract.Credential) contract.CredentialVersion {
	if c.IsZero() {
		return ""
	}
	b := c.Reveal()
	defer clear(b)
	sum := sha256.Sum256(b)
	return contract.CredentialVersion(hex.EncodeToString(sum[:]))
}

type Table struct {
	mu      sync.Mutex
	entries []*entry
	byID    map[string]*entry

	gens map[string]uint64

	affinities map[string]affinityEntry

	affinitySeq uint64

	changed      chan struct{}
	next         func() uint64
	receive      func([]contract.Record)
	selectTarget func() ReportTarget
	listSink     ListSink

	sourceTags atomic.Pointer[SourceTags]
}

func New(accts []Account, lists ...ListsFunc) (*Table, error) {
	p, err := newPlan(accts, nil, lists...)
	if err != nil {
		return nil, err
	}
	t := &Table{
		byID: map[string]*entry{}, gens: map[string]uint64{}, affinities: map[string]affinityEntry{},
		changed: make(chan struct{}, 1),
	}
	t.Apply(p)
	return t, nil
}

type CandidateKey struct {
	Account string
	Model   string
}

func ExcludedKey(accountID, model string) CandidateKey {
	return CandidateKey{Account: accountID, Model: modelkey.Key(model)}
}

func (t *Table) Candidates(model string, now time.Time, excluded map[CandidateKey]struct{}, scope *Scope, skipped ...func(contract.SkipRecord)) (cands []Candidate, soonest time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := modelkey.Key(model)
	for _, e := range t.entries {
		if _, skip := excluded[CandidateKey{Account: e.acct.ID, Model: key}]; skip || !scope.Admits(e.acct.ID, e.acct.Adapter) {
			continue
		}
		own, serves := e.modelIndex[key]
		if !serves || e.acct.Template {
			continue
		}
		addSkip := func(reason contract.SkipReason, cause string, until time.Time) {
			if len(skipped) > 0 {
				skipped[0](contract.SkipRecord{Account: e.acct.ID, Model: model, Reason: reason, Cause: cause, Until: until})
			}
		}
		if h, held := e.held(own, now); held {
			addSkip(h.reason, h.cause, h.until)
			if !h.until.IsZero() && (soonest.IsZero() || h.until.Before(soonest)) {
				soonest = h.until
			}
			continue
		}
		c := t.candidate(e, model, own)
		emptyPast(c.Info.Quota, now)
		cands = append(cands, c)
	}
	return cands, soonest
}

func emptyPast(ws []contract.QuotaWindow, now time.Time) {
	for i := range ws {
		if !ws[i].Resets.IsZero() && !ws[i].Resets.After(now) {
			ws[i].Used, ws[i].Resets = 0, time.Time{}
		}
	}
}

func (t *Table) Unusable(accountID string, gen uint64, model string, now time.Time) (why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[accountID]
	if !ok {
		return "removed"
	}
	if gen != t.gens[accountID] {
		return "changed"
	}
	own, serves := e.modelIndex[modelkey.Key(model)]
	switch {
	case !serves:
		return "unserved"
	case e.locked():
		return "locked"
	case e.until.After(now):
		return "cooling"
	case e.models[own].After(now):
		return "model cooling"
	}
	return ""
}

func (t *Table) Templates(model string) []Candidate {
	t.mu.Lock()
	defer t.mu.Unlock()
	var cands []Candidate
	key := modelkey.Key(model)
	for _, e := range t.entries {
		if own, serves := e.modelIndex[key]; serves && e.acct.Template {
			cands = append(cands, t.candidate(e, model, own))
		}
	}
	return cands
}

func (t *Table) candidate(e *entry, model, own string) Candidate {
	return Candidate{
		Model: model,
		Own:   own,
		Account: contract.UpstreamAccount{
			ID:         e.acct.ID,
			Adapter:    e.acct.Adapter,
			Credential: e.acct.Credential,
			Settings:   e.settings,
			Proxy:      e.acct.Proxy,
		},
		Info: contract.Candidate{
			Model:     model,
			AccountID: e.acct.ID,
			Weight:    max(e.acct.Weight, 1),
			Quota:     slices.Clone(e.quota),
		},
		Priority:      e.acct.Priority,
		UpstreamModel: e.acct.upstreamName(own),
		Generation:    t.gens[e.acct.ID],
		Limits:        e.acct.Limits,
		Watchdog:      e.acct.Watchdog,
	}
}

func (t *Table) Quota(accountID string, gen uint64, sig contract.QuotaSignal) error {
	_, err := t.QuotaReading(accountID, gen, sig)
	return err
}

func (t *Table) QuotaReading(accountID string, gen uint64, sig contract.QuotaSignal) (*contract.QuotaRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[accountID]
	if !ok {
		return nil, fmt.Errorf("quota for account %q: %w", accountID, ErrUnknownAccount)
	}
	if gen != t.gens[accountID] {
		return nil, fmt.Errorf("quota for account %q: %w", accountID, ErrStaleAccount)
	}
	if e.acct.Template {
		return nil, fmt.Errorf("quota for account %q: %w", accountID, ErrTemplateAccount)
	}
	changed, err := e.applyQuota(sig)
	if err != nil {
		return nil, fmt.Errorf("quota for account %q: %w", accountID, err)
	}
	if changed {
		t.notify()
	}
	if sig.ObservedAt.Before(e.quotaAt) {
		return nil, nil
	}
	return &contract.QuotaRecord{AccountID: accountID, ObservedAt: e.quotaAt, Windows: slices.Clone(e.quota), Balances: slices.Clone(e.balances)}, nil
}

func (e *entry) applyQuota(sig contract.QuotaSignal) (bool, error) {
	w, at, err := contract.ApplyQuota(e.quota, e.quotaAt, sig)
	if err != nil {
		return false, fmt.Errorf("apply quota: %w", err)
	}
	balances := e.balances
	if sig.Complete && !sig.ObservedAt.Before(e.quotaAt) {
		balances = slices.Clone(sig.Balances)
	}
	if at.Equal(e.quotaAt) && slices.Equal(w, e.quota) && slices.Equal(balances, e.balances) {
		return false, nil
	}
	e.quota, e.quotaAt, e.balances = w, at, balances
	return true, nil
}
