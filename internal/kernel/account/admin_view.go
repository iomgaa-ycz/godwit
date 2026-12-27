package account

import (
	"encoding/json"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type hold struct {
	reason contract.SkipReason
	cause  string
	until  time.Time
}

func (e *entry) held(own string, now time.Time) (hold, bool) {
	if e.locked() {
		return hold{reason: contract.SkipCredentialLocked}, true
	}
	var back time.Time
	if e.until.After(now) {
		back = e.until
	}
	if mu := e.models[own]; mu.After(now) && mu.After(back) {
		back = mu
	}
	if back.IsZero() {
		return hold{}, false
	}
	h := hold{reason: contract.SkipCooling, cause: e.reason, until: back}
	if back.Equal(e.models[own]) && back.After(e.until) {
		h.reason, h.cause = contract.SkipModelCooling, e.modelReasons[own]
	}
	return h, true
}

func (e *entry) servable(now time.Time) []string {
	var out []string
	for _, name := range e.servedNames() {
		own, serves := e.modelIndex[modelkey.Key(name)]
		if !serves {
			continue
		}
		if _, held := e.held(own, now); !held {
			out = append(out, name)
		}
	}
	return out
}

type adminSettings struct {
	Limits         admission.Limits
	Weight         int
	Priority       int
	Settings       json.RawMessage
	ProxySet       bool
	CooldownReason string
	Servable       []string
}

func (e *entry) adminSettings(now time.Time) adminSettings {
	s := adminSettings{
		Limits: e.acct.Limits, Weight: max(e.acct.Weight, 1), Priority: e.acct.Priority,
		Settings: append(json.RawMessage(nil), e.acct.Settings...), ProxySet: e.acct.Proxy != "",
		Servable: e.servable(now),
	}
	if s.Servable == nil {
		s.Servable = []string{}
	}
	if e.until.After(now) {
		s.CooldownReason = e.reason
	}
	return s
}

func (t *Table) AdminStatusesAt(now time.Time) []AdminStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]AdminStatus, 0, len(t.entries))
	for _, e := range t.entries {
		if e.acct.Template {
			continue
		}
		out = append(out, t.adminStatus(e, now))
	}
	return out
}

func (t *Table) AdminStatusAt(id string, now time.Time) (AdminStatus, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byID[id]
	switch {
	case !ok:
		return AdminStatus{}, ErrUnknownAccount
	case e.acct.Template:
		return AdminStatus{}, ErrTemplateAccount
	}
	return t.adminStatus(e, now), nil
}

func (t *Table) AdminStatuses() []AdminStatus { return t.AdminStatusesAt(time.Now()) }

func (s *AdminStatus) fill(v adminSettings) {
	s.Limits, s.Weight, s.Priority, s.Settings = v.Limits, v.Weight, v.Priority, v.Settings
	s.ProxySet, s.CooldownReason, s.Servable = v.ProxySet, v.CooldownReason, v.Servable
}
