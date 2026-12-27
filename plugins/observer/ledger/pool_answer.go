package ledger

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	poolDefaultLimit = 100
	poolMaxLimit     = 500
	poolMaxCallKeys  = 500
	poolMaxKinds     = 5
)

var (
	poolKinds     = []string{ledgerapi.KindPoolEvents, ledgerapi.KindEventImpact, ledgerapi.KindCallEvents}
	poolIDPattern = regexp.MustCompile(`^ev-[a-z_]+-[0-9]{13}-[0-9a-f]{32}$`)
)

type poolView struct {
	snap *snapshot
	mem  *membership
	now  int64
	gap  int64
}

func poolValidID(id string) bool {
	return poolIDPattern.MatchString(id) && slices.Contains(ledgerapi.PoolEventKinds(), strings.Split(id, "-")[1])
}

func poolRequest(q ledgerapi.Request) (ledgerapi.EventQuery, error) {
	var ev ledgerapi.EventQuery
	if q.Event != nil {
		ev = *q.Event
	}
	if len(ev.Kinds) > poolMaxKinds {
		return ev, ledgerapi.ErrBadKind
	}
	for _, kind := range ev.Kinds {
		if !slices.Contains(ledgerapi.PoolEventKinds(), kind) {
			return ev, ledgerapi.ErrBadKind
		}
	}
	if len(ev.CallKeys) > poolMaxCallKeys {
		return ev, errors.New("ledger: too many call keys")
	}
	if q.Kind == ledgerapi.KindEventImpact && !poolValidID(ev.ID) {
		return ev, ledgerapi.ErrBadEventID
	}
	if q.Kind == ledgerapi.KindPoolEvents && q.Sort != "" && q.Sort != "start" && q.Sort != "end" {
		return ev, errors.New("ledger: unsupported sort field")
	}
	return ev, nil
}

func (s *store) poolQuery(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
	ev, err := poolRequest(q)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	snap, err := s.barrier(ctx, false, false)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	leave, err := s.enter(ctx)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	defer leave()
	if !snap.status.Ready {
		return ledgerapi.Result{}, ledgerapi.ErrNotReady
	}
	mem, err := s.deriveMembership(ctx, &snap, qctx)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	view := &poolView{snap: &snap, mem: mem, now: factsNS(qctx.Now), gap: int64(qctx.EventConfig.MergeGap)}
	var out ledgerapi.Result
	switch q.Kind {
	case ledgerapi.KindPoolEvents:
		out = view.poolList(q, ev)
	case ledgerapi.KindEventImpact:
		out, err = view.poolDetail(ev.ID)
	default:
		out = view.poolCalls(ev)
	}
	if err == nil {
		if cerr := ctx.Err(); cerr != nil {
			return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", cerr)
		}
	}
	return out, err
}

func (s *store) deriveMembership(ctx context.Context, snap *snapshot, qctx ledgerapi.QueryContext) (*membership, error) {
	mem, err := eventMembership(ctx, snap, qctx, s.spare)
	if err != nil {
		if errors.Is(err, errPoolDecode) {
			s.failure(true)
		}
		return nil, err
	}
	s.mu.Lock()
	writes, maintenance, retention := s.writeFailures, s.maintenanceFailures, s.cfg.RetentionDays
	warn := mem.emptyPolicy > 0 && (s.lastPolicyWarn.IsZero() || time.Since(s.lastPolicyWarn) >= 10*time.Minute)
	if warn {
		s.lastPolicyWarn = time.Now()
	}
	s.mu.Unlock()
	oldest := qctx.Now.Local().AddDate(0, 0, -retention+1).Format(dayLayout)
	if writes > 0 || maintenance > 0 || (mem.startMissing && qctx.ProcessStart.Local().Format(dayLayout) >= oldest) {
		mem.partial = true
	}
	if warn {
		slog.Warn("ledger event derivation skipped calls without policy", "count", mem.emptyPolicy)
	}
	return mem, nil
}

func (v *poolView) poolEnd(e *poolEvent) int64 {
	if e.End.IsZero() {
		return v.now
	}
	return factsNS(e.End)
}

func (v *poolView) poolMatches(e *poolEvent, q ledgerapi.Request, ev ledgerapi.EventQuery, from, to int64) bool {
	if end := v.poolEnd(e); factsNS(e.Start) >= end || factsNS(e.Start) >= to || from >= end {
		return false
	}
	f := q.Filter
	switch {
	case len(ev.Kinds) > 0 && !slices.Contains(ev.Kinds, e.Kind):
		return false
	case ev.Ongoing != nil && *ev.Ongoing != e.End.IsZero():
		return false
	case f.Account != "" && !slices.Contains(e.Accounts, f.Account):
		return false
	case f.ProjectNone && !e.noProject:
		return false
	case !f.ProjectNone && f.Project != "" && !slices.Contains(e.Projects, f.Project):
		return false
	}
	if f.Model != "" {
		if _, ok := e.models[modelkey.Key(f.Model)]; !ok {
			return false
		}
	}
	return true
}

func (v *poolView) poolList(q ledgerapi.Request, ev ledgerapi.EventQuery) ledgerapi.Result {
	unbounded := q.Window.From.IsZero()
	asked, to := int64(math.MinInt64), v.now
	if !unbounded {
		asked = factsNS(q.Window.From)
	}
	if !q.Window.Until.IsZero() {
		to = factsNS(q.Window.Until)
	}
	floor, trimmed := v.poolFloor()
	from := asked
	if !unbounded && trimmed {
		from = max(asked, floor)
	}
	var picked []*poolEvent
	earliest := v.now
	for _, e := range v.mem.events {
		earliest = min(earliest, factsNS(e.Start))
		if from < to && v.poolMatches(e, q, ev, from, to) {
			picked = append(picked, e)
		}
	}
	key := func(e *poolEvent) int64 {
		if q.Sort == "end" {
			return v.poolEnd(e)
		}
		return factsNS(e.Start)
	}
	slices.SortFunc(picked, func(a, b *poolEvent) int {
		c := cmp.Or(cmp.Compare(key(a), key(b)), strings.Compare(a.ID, b.ID))
		if q.Desc {
			return -c
		}
		return c
	})
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if !unbounded {
		lo, hi = asked, to
		for _, e := range picked {
			lo, hi = min(lo, factsNS(e.Start)), max(hi, v.poolEnd(e))
		}
		lo, hi = poolWiden(lo, hi, v.gap)
		to = max(to, asked)
		if asked >= to {
			lo, hi = math.MaxInt64, math.MinInt64
		}
	}
	until := q.Window.Until
	if until.IsZero() {
		until = factsTime(v.now)
	}
	if !unbounded && q.Window.From.After(until) {
		until = q.Window.From
	}
	out := ledgerapi.Result{Total: len(picked), Window: ledgerapi.Window{From: q.Window.From, Until: until}, PoolEvents: []ledgerapi.PoolEvent{}}
	if unbounded {
		out.Window.From = factsTime(earliest)
	} else if from != asked {
		out.Window.From = factsTime(from)
	}
	limit := q.Limit
	if limit == 0 {
		limit = poolDefaultLimit
	}
	start := min(q.Offset, len(picked))
	for _, e := range picked[start : start+min(min(limit, poolMaxLimit), len(picked)-start)] {
		out.PoolEvents = append(out.PoolEvents, e.PoolEvent)
	}
	out.Partial, out.Clipped = v.poolPartial(lo, hi), trimmed && (unbounded || from > asked)
	return out
}

func (v *poolView) poolDetail(id string) (ledgerapi.Result, error) {
	var found *poolEvent
	for _, e := range v.mem.events {
		if e.ID == id {
			found = e
		}
	}
	if found == nil {
		return ledgerapi.Result{}, ledgerapi.ErrEventNotFound
	}
	impact := &ledgerapi.EventImpact{Event: found.PoolEvent, Finished: maps.Clone(found.finished), Running: maps.Clone(found.running)}
	for g, n := range found.groups {
		g.Calls = n
		impact.Groups = append(impact.Groups, g)
	}
	impact.Groups = poolNonNil(impact.Groups)
	slices.SortFunc(impact.Groups, func(a, b ledgerapi.ImpactGroup) int {
		return cmp.Or(strings.Compare(a.Project, b.Project), strings.Compare(a.Impact, b.Impact), strings.Compare(a.Code, b.Code), strings.Compare(a.Policy, b.Policy))
	})
	out := ledgerapi.Result{EventImpact: impact, Window: ledgerapi.Window{From: found.Start, Until: factsTime(v.now)}}
	out.Partial = v.poolPartial(poolWiden(factsNS(found.Start), v.poolEnd(found), v.gap))
	floor, trimmed := v.poolFloor()
	out.Clipped = trimmed && floor > factsNS(found.Start)
	return out, nil
}

func (v *poolView) poolCalls(ev ledgerapi.EventQuery) ledgerapi.Result {
	keys := map[callKey]struct{}{}
	for _, k := range v.mem.running {
		keys[k] = struct{}{}
	}
	asked := make([]callKey, 0, len(ev.CallKeys))
	for _, k := range ev.CallKeys {
		asked = append(asked, poolCallKey(k.ProcessStart, k.CallID))
	}
	refs := v.mem.callsFor(slices.Concat(asked, v.mem.running))
	for _, key := range asked {
		_, known := refs[key]
		_, bad := v.mem.undetermined[key]
		if known || bad {
			keys[key] = struct{}{}
		}
	}
	sorted := slices.SortedFunc(maps.Keys(keys), func(a, b callKey) int {
		return cmp.Or(a.processStart.Compare(b.processStart), strings.Compare(a.callID, b.callID))
	})
	out := ledgerapi.Result{CallEvents: make([]ledgerapi.CallEvents, 0, len(sorted))}
	for _, key := range sorted {
		out.CallEvents = append(out.CallEvents, poolRowEvents(v.mem, refs, key))
	}
	return out
}

func poolNonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func poolWiden(lo, hi, gap int64) (int64, int64) {
	if lo < math.MinInt64+gap {
		lo = math.MinInt64
	} else {
		lo -= gap
	}
	if hi > math.MaxInt64-gap {
		hi = math.MaxInt64
	} else {
		hi += gap
	}
	return lo, hi
}

func (v *poolView) poolPartial(lo, hi int64) bool {
	if v.mem.partial {
		return true
	}
	if !v.snap.floor.IsZero() && v.snap.status.CallsTrimmed && lo < factsNS(v.snap.floor) {
		return true
	}
	return slices.ContainsFunc(v.mem.badSpans, func(s poolSpan) bool { return s.from <= hi && lo <= s.to })
}

func (v *poolView) poolFloor() (int64, bool) {
	floor, trimmed := int64(math.MinInt64), false
	if v.snap.eventCoverage().Partial && v.snap.events.hasFloor {
		floor, trimmed = factsNS(v.snap.events.floor.at)+1, true
	}
	if v.snap.status.CallsTrimmed && !v.snap.floor.IsZero() {
		floor, trimmed = max(floor, factsNS(v.snap.floor)), true
	}
	return floor, trimmed
}
