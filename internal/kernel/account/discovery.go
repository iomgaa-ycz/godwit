package account

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	MaxListedNames   = 4096
	MaxListedNameLen = 256

	undeterminedAttempts = 3
	undeterminedWindow   = 5 * time.Minute
)

var (
	ErrModelsRequired    = errors.New("models: required")
	ErrExcludeNeedsAuto  = errors.New("exclude_models: requires auto_models")
	ErrAutoOnTemplate    = errors.New("auto_models: forbidden for template")
	ErrExcludeOnTemplate = errors.New("exclude_models: forbidden for template")
	ErrExcludeInvalid    = errors.New("exclude_models: invalid")
	ErrAutoUnsupported   = errors.New("auto_models: unsupported by adapter")
	ErrStaleListIdentity = errors.New("the list identity of the account has changed")
	ErrModelLeftServed   = errors.New("the model left the set the account serves after the attempt was sent")
)

type Excluder struct {
	res []*regexp.Regexp
}

func CompileExcludes(patterns []string) (*Excluder, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(patterns))
	out := &Excluder{}
	for _, p := range patterns {
		if p == "" || strings.TrimSpace(p) != p {
			return nil, ErrExcludeInvalid
		}
		if _, dup := seen[p]; dup {
			return nil, ErrExcludeInvalid
		}
		seen[p] = struct{}{}
		var re *regexp.Regexp
		var err error
		if rest, ok := strings.CutPrefix(p, "re:"); ok {
			if rest == "" {
				return nil, ErrExcludeInvalid
			}
			re, err = regexp.Compile("(?i)^(?:" + rest + ")$")
		} else {
			re, err = regexp.Compile("(?is)^" + globPattern(p) + "$")
		}
		if err != nil {
			return nil, ErrExcludeInvalid
		}
		out.res = append(out.res, re)
	}
	return out, nil
}

func globPattern(p string) string {
	parts := strings.Split(p, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return strings.Join(parts, ".*")
}

func (x *Excluder) Match(name string) bool {
	if x == nil {
		return false
	}
	for _, re := range x.res {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

func ValidateNames(names []string) (kept []string, dropped int) {
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		switch {
		case name == "":
		case strings.TrimSpace(name) != name:
		case utf8.RuneCountInString(name) > MaxListedNameLen:
		case hasControl(name):
		default:
			if _, dup := seen[name]; dup {
				dropped++
				continue
			}
			seen[name] = struct{}{}
			kept = append(kept, name)
			continue
		}
		dropped++
	}
	return kept, dropped
}

func hasControl(name string) bool {
	for _, r := range name {
		if unicode.Is(unicode.Cc, r) {
			return true
		}
	}
	return false
}

func ListIdentity(adapter string, version contract.CredentialVersion, settings json.RawMessage) string {
	h := sha256.New()
	h.Write([]byte(adapter))
	h.Write([]byte{0})
	h.Write([]byte(version))
	h.Write([]byte{0})
	h.Write(canonicalSettings(settings))
	return hex.EncodeToString(h.Sum(nil))
}

func canonicalSettings(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return nil
	}
	v := jsontext.Value(slices.Clone(raw))
	if err := v.Canonicalize(jsontext.AllowInvalidUTF8(true), jsontext.CanonicalizeRawInts(false)); err != nil {
		return raw
	}
	return v
}

type Shadow struct {
	Written string
	Listed  string
}

type autoResult struct {
	names   []string
	dropped int
	shadows []Shadow
}

func (e *entry) computeAuto() autoResult {
	var out autoResult
	if !e.acct.AutoModels || len(e.good) == 0 {
		return out
	}
	handKeys := make(map[string]string, len(e.acct.Models))
	handUp := make(map[string]struct{}, len(e.acct.Models))
	for _, m := range e.acct.Models {
		handKeys[modelkey.Key(m)] = m
		handUp[e.acct.upstreamName(m)] = struct{}{}
	}
	kept := make(map[string]struct{}, len(e.good))
	for _, name := range e.good {
		if e.excludes.Match(name) {
			continue
		}
		key := modelkey.Key(name)
		if hand, ok := handKeys[key]; ok {
			if hand != name {
				out.shadows = append(out.shadows, Shadow{Written: hand, Listed: name})
			}
			continue
		}
		if _, ok := handUp[name]; ok {
			continue
		}
		if _, ok := kept[key]; ok {
			out.dropped++
			continue
		}
		kept[key] = struct{}{}
		out.names = append(out.names, name)
	}
	return out
}

func (e *entry) reindex() {
	idx := modelKeys(e.acct.Models)
	by := upstreamIndex(e.acct)
	for _, name := range e.auto {
		key := modelkey.Key(name)
		if _, dup := idx[key]; dup {
			continue
		}
		idx[key] = name
		by[name] = name
	}
	e.modelIndex, e.byUpstream = idx, by
}

func (e *entry) servedNames() []string {
	if len(e.auto) == 0 {
		return e.acct.Models
	}
	return append(slices.Clone(e.acct.Models), e.auto...)
}

func (e *entry) pruneCooldowns(t *Table) []contract.Record {
	now := time.Now()
	served := make(map[string]struct{}, len(e.modelIndex))
	for _, own := range e.modelIndex {
		served[own] = struct{}{}
	}
	var records []contract.Record
	for _, name := range slices.Sorted(maps.Keys(e.models)) {
		if _, ok := served[name]; ok {
			continue
		}
		until, reason := e.models[name], e.modelReasons[name]
		delete(e.models, name)
		delete(e.modelReasons, name)
		if until.After(now) {
			records = append(records, t.change(e, contract.TransitionModelCooldownCleared, name, until, reason))
		}
	}
	return records
}

type ListChange struct {
	Added   int
	Removed int
	Dropped int
	Shadows []Shadow
}

func (e *entry) applyAuto(t *Table) (ListChange, []contract.Record) {
	var change ListChange
	if !e.acct.AutoModels {
		if len(e.auto) > 0 {
			change.Removed = len(e.auto)
			e.auto = nil
			e.reindex()
			return change, e.pruneCooldowns(t)
		}
		e.reindex()
		return change, nil
	}
	res := e.computeAuto()
	change.Dropped, change.Shadows = res.dropped, res.shadows
	before := make(map[string]struct{}, len(e.auto))
	for _, name := range e.auto {
		before[name] = struct{}{}
	}
	after := make(map[string]struct{}, len(res.names))
	for _, name := range res.names {
		after[name] = struct{}{}
	}
	for name := range before {
		if _, kept := after[name]; !kept {
			change.Removed++
		}
	}
	for name := range after {
		if _, had := before[name]; !had {
			change.Added++
		}
	}
	e.auto = res.names
	e.reindex()
	return change, e.pruneCooldowns(t)
}

type ListSink func(id, identity string, names []string, fetchedAt time.Time)

type DiscoveryAccount struct {
	Account          contract.UpstreamAccount
	Identity         string
	Generation       uint64
	AutoModels       bool
	HasGood          bool
	Ended            int
	IdentityStarted  time.Time
	FetchedAt        time.Time
	AttemptedAt      time.Time
	LastError        string
	LastErrorStatus  int
	CredentialLocked bool
}

func (t *Table) SetListSink(s ListSink) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.listSink = s
}

func (t *Table) ListSink() ListSink {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.listSink
}

func (t *Table) DiscoveryAccounts() []DiscoveryAccount {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]DiscoveryAccount, 0, len(t.entries))
	for _, e := range t.entries {
		if e.acct.Template {
			continue
		}
		out = append(out, DiscoveryAccount{
			Account: contract.UpstreamAccount{
				ID:         e.acct.ID,
				Adapter:    e.acct.Adapter,
				Credential: e.acct.Credential,
				Settings:   e.settings,
				Proxy:      e.acct.Proxy,
			},
			Identity:         e.identity,
			Generation:       t.gens[e.acct.ID],
			AutoModels:       e.acct.AutoModels,
			HasGood:          len(e.good) > 0,
			Ended:            e.ended,
			IdentityStarted:  e.identityStarted,
			FetchedAt:        e.fetchedAt,
			AttemptedAt:      e.attemptedAt,
			LastError:        e.lastErr,
			LastErrorStatus:  e.lastErrStatus,
			CredentialLocked: e.locked(),
		})
	}
	return out
}

type ListState struct {
	Identity  string
	Names     []string
	FetchedAt time.Time
}

func (s ListState) Same(other ListState) bool {
	return s.Identity == other.Identity && s.FetchedAt.Equal(other.FetchedAt) && slices.Equal(s.Names, other.Names)
}

func (t *Table) ListState(id string) (ListState, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[id]
	if !ok {
		return ListState{}, false
	}
	if e.acct.Template {
		return ListState{Identity: e.identity}, true
	}
	return ListState{Identity: e.identity, Names: slices.Clone(e.good), FetchedAt: e.fetchedAt}, true
}

func (t *Table) LoadModelList(id, identity string, names []string, fetchedAt time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[id]
	if !ok {
		return ErrUnknownAccount
	}
	if e.acct.Template {
		return ErrTemplateAccount
	}
	if e.identity != identity {
		return ErrStaleListIdentity
	}
	if len(names) == 0 || len(names) > MaxListedNames {
		return fmt.Errorf("the model list of account %q has %d names", id, len(names))
	}
	kept, dropped := ValidateNames(names)
	if dropped > 0 || len(kept) == 0 {
		return fmt.Errorf("the model list of account %q has names that do not pass validation", id)
	}
	e.good, e.fetchedAt = slices.Clone(kept), fetchedAt
	e.applyAuto(t)
	return nil
}

func (t *Table) RecordDiscoveryEnd(id, identity string, at time.Time, category string, status int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[id]
	if !ok {
		return ErrUnknownAccount
	}
	if e.acct.Template {
		return ErrTemplateAccount
	}
	if e.identity != identity {
		return ErrStaleListIdentity
	}
	e.ended++
	e.attemptedAt = at
	e.lastErr, e.lastErrStatus = category, status
	return nil
}

func (t *Table) SetGoodList(id, identity string, names []string, at time.Time, target *ReportTarget) (ListChange, error) {
	t.mu.Lock()
	var records []contract.Record
	var sinks []func()
	report := t.reporter(target)
	defer func() {
		t.mu.Unlock()
		report.finish(records)
		for _, f := range sinks {
			f()
		}
	}()
	e, ok := t.byID[id]
	if !ok {
		return ListChange{}, ErrUnknownAccount
	}
	if e.acct.Template {
		return ListChange{}, ErrTemplateAccount
	}
	if e.identity != identity {
		return ListChange{}, ErrStaleListIdentity
	}
	sameGood := slices.Equal(e.good, names)
	e.good, e.fetchedAt = slices.Clone(names), at
	e.ended++
	e.attemptedAt = at
	e.lastErr, e.lastErrStatus = "", 0
	change, cleared := e.applyAuto(t)
	if sameGood {
		change.Dropped, change.Shadows = 0, nil
	}
	for i := range cleared {
		if cleared[i].AccountChange != nil {
			cleared[i].AccountChange.Cause = contract.CauseDiscovery
		}
	}
	records = append(records, cleared...)
	if len(records) > 0 {
		t.notify()
	}
	if s := t.listSink; s != nil {
		sinks = append(sinks, func() { s(id, identity, slices.Clone(names), at) })
	}
	return change, nil
}

func (t *Table) ServesOrUndetermined(names []string, scope *Scope, lists ListsFunc, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range t.entries {
		if !scope.Admits(e.acct.ID, e.acct.Adapter) {
			continue
		}
		for _, name := range names {
			if _, serves := e.modelIndex[modelkey.Key(name)]; serves {
				return true
			}
		}
	}
	for _, e := range t.entries {
		if !e.acct.AutoModels || e.acct.Template || e.locked() || len(e.good) > 0 || !scope.Admits(e.acct.ID, e.acct.Adapter) {
			continue
		}
		if e.ended >= undeterminedAttempts {
			continue
		}
		if now.Sub(e.identityStarted) >= undeterminedWindow {
			continue
		}
		if lists == nil || !lists(e.acct.Adapter) {
			continue
		}
		return true
	}
	return false
}

func (t *Table) ServedKeys() map[string]struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]struct{})
	for _, e := range t.entries {
		for key := range e.modelIndex {
			out[key] = struct{}{}
		}
	}
	return out
}

type ServedAccount struct {
	ID         string
	Adapter    string
	Template   bool
	Configured []string
	Auto       []string
}

func (t *Table) ServedAccounts() []ServedAccount {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]ServedAccount, 0, len(t.entries))
	for _, e := range t.entries {
		out = append(out, ServedAccount{
			ID:         e.acct.ID,
			Adapter:    e.acct.Adapter,
			Template:   e.acct.Template,
			Configured: slices.Clone(e.acct.Models),
			Auto:       slices.Clone(e.auto),
		})
	}
	return out
}
