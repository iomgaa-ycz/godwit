package ledger

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type poolGroupKey struct{ project, impact, policy, code int32 }

type poolEvent struct {
	ledgerapi.PoolEvent
	frags             []*poolFrag
	accounts          map[string]struct{}
	models            map[string]string
	projects          map[int32]struct{}
	policies          map[int32]struct{}
	noProject         bool
	counts            [len(poolImpactNames)]int
	tally             map[poolGroupKey]int
	groups            map[ledgerapi.ImpactGroup]int
	finished, running map[string]int
}

func poolFind(parent []int, i int) int {
	for parent[i] != i {
		parent[i] = parent[parent[i]]
		i = parent[i]
	}
	return i
}

func poolConnected(a, b *poolFrag) bool {
	if len(a.models) == 0 || len(b.models) == 0 {
		return a.account == b.account
	}
	small, large := a.models, b.models
	if len(small) > len(large) {
		small, large = large, small
	}
	for model := range small {
		if _, ok := large[model]; ok {
			return true
		}
	}
	return false
}

func poolLink(m *poolMeter, frags []*poolFrag, parent []int, gap int64) error {
	byKind := map[string][]*poolFrag{}
	for _, f := range frags {
		byKind[f.kind] = append(byKind[f.kind], f)
	}
	for _, kind := range slices.Sorted(maps.Keys(byKind)) {
		list := byKind[kind]
		slices.SortStableFunc(list, poolFragCompare)
		var active []*poolFrag
		for _, f := range list {
			if err := m.poolTick(); err != nil {
				return err
			}
			kept := active[:0]
			for _, g := range active {
				if err := m.poolTick(); err != nil {
					return err
				}
				if f.start-g.end > gap {
					continue
				}
				kept = append(kept, g)
				if err := m.poolCharge("edges", &m.edges, 1, m.budget.Edges); err != nil {
					return err
				}
				if poolConnected(f, g) {
					parent[poolFind(parent, f.index)] = poolFind(parent, g.index)
				}
			}
			active = append(kept, f)
		}
	}
	return nil
}

func poolGroup(m *poolMeter, frags []*poolFrag, now int64, gap time.Duration, spare func() (func(), bool)) ([]*poolEvent, error) {
	parent := make([]int, len(frags))
	for i, f := range frags {
		f.index, parent[i] = i, i
	}
	if gap > 0 {
		if err := poolLink(m, frags, parent, int64(gap)); err != nil {
			return nil, err
		}
	}
	byRoot := map[int]*poolEvent{}
	var events []*poolEvent
	for i, f := range frags {
		if err := m.poolTick(); err != nil {
			return nil, err
		}
		root := poolFind(parent, i)
		ev := byRoot[root]
		if ev == nil {
			ev = &poolEvent{accounts: map[string]struct{}{}, models: map[string]string{}, projects: map[int32]struct{}{}, policies: map[int32]struct{}{}, tally: map[poolGroupKey]int{}}
			byRoot[root] = ev
			events = append(events, ev)
		}
		ev.frags = append(ev.frags, f)
	}
	for i, ev := range events {
		if err := m.poolTick(); err != nil {
			return nil, err
		}
		for _, f := range ev.frags {
			f.event = i
		}
	}
	poolEach(spare, len(events), func() struct{} { return struct{}{} }, func(_ struct{}, i int) bool {
		events[i].poolSeal()
		events[i].poolRecovery(now)
		return true
	})
	ids := make(map[string]struct{}, len(events))
	for _, ev := range events {
		if _, dup := ids[ev.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate event id", errPoolInternal)
		}
		ids[ev.ID] = struct{}{}
	}
	return events, nil
}

func (e *poolEvent) poolSeal() {
	slices.SortFunc(e.frags, poolFragCompare)
	first := e.frags[0]
	e.Kind, e.Start = first.kind, factsTime(first.start)
	ended := true
	var end int64
	for _, f := range e.frags {
		e.accounts[f.account] = struct{}{}
		for key, spelling := range f.models {
			if old, ok := e.models[key]; !ok || spelling < old {
				e.models[key] = spelling
			}
		}
		ended = ended && !f.open
		end = max(end, f.end)
		if f.channel != "" {
			span := ledgerapi.AccountSpan{Account: f.account, Channel: f.channel, Start: factsTime(f.start)}
			if !f.open {
				span.End = factsTime(f.end)
			}
			e.AccountSpans = append(e.AccountSpans, span)
		}
	}
	if ended {
		e.End, e.Recovery = factsTime(end), ledgerapi.RecoveryOver
	}
	e.Accounts, e.Models = slices.Sorted(maps.Keys(e.accounts)), poolNonNil(slices.Sorted(maps.Values(e.models)))
	e.AccountSpans = poolNonNil(e.AccountSpans)
	slices.SortFunc(e.AccountSpans, func(a, b ledgerapi.AccountSpan) int {
		return cmp.Or(strings.Compare(a.Account, b.Account), a.Start.Compare(b.Start), strings.Compare(a.Channel, b.Channel))
	})
	sum := sha256.Sum256([]byte(first.canonical()))
	e.ID = fmt.Sprintf("ev-%s-%013d-%s", e.Kind, first.start/int64(time.Millisecond), hex.EncodeToString(sum[:16]))
}

func (e *poolEvent) poolRecovery(now int64) {
	if !e.End.IsZero() {
		return
	}
	e.Recovery = ledgerapi.RecoveryOpen
	var latest int64
	for _, f := range e.frags {
		if f.channel == ledgerapi.ChannelCredential && f.open {
			e.Recovery = ledgerapi.RecoveryPerson
		}
		if f.channel == ledgerapi.ChannelCooldown && f.open {
			latest = max(latest, f.raws[len(f.raws)-1].until)
		}
	}
	if e.Recovery == ledgerapi.RecoveryOpen && latest > now {
		e.RecoversAt = factsTime(latest)
	}
}

func (e *poolEvent) poolCount(s *poolScan, project, policy, code int32, impact uint8, n int) error {
	e.AffectedCalls += n
	e.counts[impact] += n
	if s.names[project] == "" {
		project, e.noProject = s.none, true
	} else {
		e.projects[project] = struct{}{}
	}
	e.policies[policy] = struct{}{}
	key := poolGroupKey{project: project, impact: int32(impact), policy: policy, code: -1}
	if impact == impactUnsaved {
		key.code = code
	}
	if _, ok := e.tally[key]; !ok {
		if err := s.m.poolCharge("groups", &s.m.groups, 1, s.m.budget.Groups); err != nil {
			return err
		}
	}
	e.tally[key] += n
	return nil
}

func poolNames(ids map[int32]struct{}, names []string) []string {
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, names[id])
	}
	slices.Sort(out)
	return out
}

func (e *poolEvent) poolDone(names []string) {
	e.Projects, e.Policies = poolNames(e.projects, names), poolNames(e.policies, names)
	c := &e.counts
	e.finished = map[string]int{ledgerapi.ImpactAbsorbed: c[impactAbsorbed], ledgerapi.ImpactWaited: c[impactWaited], ledgerapi.ImpactUnsaved: c[impactUnsaved], ledgerapi.ImpactOther: c[impactOther]}
	e.running = map[string]int{ledgerapi.ImpactMoved: c[impactMoved], ledgerapi.ImpactStillWaiting: c[impactStillWaiting]}
	e.groups = make(map[ledgerapi.ImpactGroup]int, len(e.tally))
	for k, n := range e.tally {
		g := ledgerapi.ImpactGroup{Project: names[k.project], Impact: poolImpactNames[k.impact], Policy: names[k.policy]}
		if k.code >= 0 {
			g.Code = names[k.code]
		}
		e.groups[g] = n
	}
}
