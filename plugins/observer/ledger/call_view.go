package ledger

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type callFacts struct {
	strs     []string
	versions []dayVersion
	shapes   []callShape
	tries    []tryShape
	ids      []byte
	rows     []callRow
	attempts []callAttempt
	usage    []callUsage
	waits    []callWait
	spans    []span
	refs     []uint32
	briefs   []*contract.CallSummaries
	costs    *callCosts
}

type callRow struct {
	at, start, offset, queuedNS, waitedNS int64
	idStart, idLen, usageStart, usageEnd  uint32
	attemptEnd, waitEnd, skips            uint32
	session, shape, brief                 uint32
}

type callShape struct {
	process                                           int64
	status, attempts, failed, blocked, switches       int64
	omittedAttempts, omittedWaits                     int64
	version, project, declared, key, model, kind      uint32
	protocol, ingress, policy, policySource, deadline uint32
	outcome, reason, code, stop                       uint32
	flags                                             uint8
}

const (
	callStream uint8 = 1 << iota
	callCacheHit
	callDirectKey
	callSwitched
	callExact
	callHasCost
)

type tryShape struct {
	status                                       int64
	account, adapter, model, category, admission uint32
	cost                                         uint32
}

type callAttempt struct {
	shape, usageStart, usageEnd, marks uint32
}

type callUsage struct {
	value        float64
	name, source uint32
}

type callWait struct {
	duration       int64
	stage, account uint32
	full           uint32
	truncated      bool
}

type span struct{ start, end uint32 }

type callBuilder struct {
	f      *callFacts
	strs   map[string]uint32
	vers   map[dayVersion]uint32
	shapes map[callShape]uint32
	tries  map[tryShape]uint32
	tags   map[costTag]uint32
	sealed bool
	err    error
}

var errCallRange = errors.New("ledger: call facts index out of range")

func (b *callBuilder) place(n int) uint32 {
	if n < 0 || n > math.MaxUint32 {
		b.err = errCallRange
		return 0
	}
	return uint32(n)
}

func jsonText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return string([]rune(s))
}

func (b *callBuilder) str(s string) uint32 {
	if b.sealed {
		s = jsonText(s)
	}
	if i, ok := b.strs[s]; ok {
		return i
	}
	i := b.place(len(b.f.strs))
	b.f.strs = append(b.f.strs, strings.Clone(s))
	b.strs[s] = i
	return i
}

func intern[K comparable](b *callBuilder, m map[K]uint32, list *[]K, k K) uint32 {
	if i, ok := m[k]; ok {
		return i
	}
	i := b.place(len(*list))
	*list = append(*list, k)
	m[k] = i
	return i
}

func (b *callBuilder) span(items []string) uint32 {
	if len(items) == 0 {
		return 0
	}
	start := b.place(len(b.f.refs))
	for _, s := range items {
		b.f.refs = append(b.f.refs, b.str(s))
	}
	b.f.spans = append(b.f.spans, span{start, b.place(len(b.f.refs))})
	return b.place(len(b.f.spans) - 1)
}

func (b *callBuilder) usage(u contract.Usage) (start, end uint32) {
	start = b.place(len(b.f.usage))
	for _, name := range slices.Sorted(maps.Keys(u)) {
		q := u[name]
		b.f.usage = append(b.f.usage, callUsage{value: q.Value, name: b.str(name), source: b.str(string(q.Source))})
	}
	return start, b.place(len(b.f.usage))
}

func (b *callBuilder) brief(sm *contract.CallSummaries) *contract.CallSummaries {
	if !b.sealed {
		return sm
	}
	data, err := json.Marshal(sm)
	if err != nil {
		return sm
	}
	var out contract.CallSummaries
	if json.Unmarshal(data, &out) != nil {
		return sm
	}
	return &out
}

func flagIf(on bool, f uint8) uint8 {
	if on {
		return f
	}
	return 0
}

func texts[T ~string](xs []T) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = string(x)
	}
	return out
}

func projectCalls(rows []ledgerapi.Summary, sealed bool) (*callFacts, error) {
	b := &callBuilder{f: &callFacts{rows: make([]callRow, 0, len(rows)), spans: []span{{}}}, strs: map[string]uint32{}, vers: map[dayVersion]uint32{}, shapes: map[callShape]uint32{}, tries: map[tryShape]uint32{}, sealed: sealed}
	f := b.f
	for i := range rows {
		s := &rows[i]
		r, c := &s.Record, s.Record.Call
		var costs pricingapi.CallFacts
		if s.Cost != nil {
			costs = pricingapi.FactsOf(*r, s.Cost)
		}
		shape := callShape{
			process: callNS(r.ProcessStart), status: int64(r.Status), attempts: int64(s.Attempts), failed: int64(s.FailedAttempts), blocked: int64(s.BlockedFailures),
			switches: int64(s.Switches), omittedAttempts: int64(c.OmittedAttempts), omittedWaits: int64(c.OmittedWaits),
			version: intern(b, b.vers, &f.versions, dayVersion{s.Day, s.DayGeneration, s.Segment}),
			project: b.str(c.Project), declared: b.str(c.DeclaredProject), key: b.str(c.KeyID), model: b.str(c.Model), kind: b.str(c.CallKind),
			protocol: b.str(c.Protocol), ingress: b.str(c.Ingress), policy: b.str(c.Policy), policySource: b.str(string(c.PolicySource)), deadline: b.str(string(c.DeadlineSource)),
			outcome: b.str(string(r.Outcome)), reason: b.str(string(c.Reason)), code: b.str(c.Code), stop: b.str(string(c.Stop)),
			flags: flagIf(c.Stream, callStream) | flagIf(c.CacheHit, callCacheHit) | flagIf(r.DirectKey, callDirectKey) | flagIf(s.Switched, callSwitched) | flagIf(s.Exact, callExact) | flagIf(hasCost(&costs), callHasCost),
		}
		id := r.CallID
		if sealed {
			id = jsonText(id)
		}
		row := callRow{at: callNS(r.At), start: callNS(c.Start), offset: s.Offset, queuedNS: s.QueuedNS, waitedNS: s.WaitedNS, idStart: b.place(len(f.ids)), idLen: b.place(len(id)), session: b.str(c.Session), shape: intern(b, b.shapes, &f.shapes, shape)}
		f.ids = append(f.ids, id...)
		row.usageStart, row.usageEnd = b.usage(r.Usage)
		for k := range c.Attempts {
			a := &c.Attempts[k]
			try := tryShape{status: int64(a.Status), account: b.str(a.Account), adapter: b.str(a.Adapter), model: b.str(a.Model), category: b.str(string(a.Category)), admission: b.str(string(a.Admission))}
			if s.Cost != nil {
				try.cost = b.attemptCost(&costs, &costs.Attempts[k])
			}
			x := callAttempt{shape: intern(b, b.tries, &f.tries, try), marks: b.span(texts(a.Marks))}
			if maps.Equal(a.Usage, r.Usage) {
				x.usageStart, x.usageEnd = row.usageStart, row.usageEnd
			} else {
				x.usageStart, x.usageEnd = b.usage(a.Usage)
			}
			f.attempts = append(f.attempts, x)
		}
		b.omittedCosts(i, &costs)
		for k := range c.Waits {
			w := &c.Waits[k]
			f.waits = append(f.waits, callWait{duration: int64(w.Duration), stage: b.str(string(w.Stage)), account: b.str(w.Account), truncated: w.FullTruncated, full: b.span(w.Full)})
		}
		skips := make([]string, len(c.Skips))
		for k := range c.Skips {
			skips[k] = string(c.Skips[k].Reason)
		}
		row.skips = b.span(skips)
		row.attemptEnd, row.waitEnd = b.place(len(f.attempts)), b.place(len(f.waits))
		if c.Summaries != nil {
			f.briefs = append(f.briefs, b.brief(c.Summaries))
			row.brief = b.place(len(f.briefs))
		}
		f.rows = append(f.rows, row)
	}
	f.strs, f.versions, f.shapes, f.tries, f.ids = slices.Clone(f.strs), slices.Clone(f.versions), slices.Clone(f.shapes), slices.Clone(f.tries), slices.Clone(f.ids)
	f.attempts, f.usage, f.waits = slices.Clone(f.attempts), slices.Clone(f.usage), slices.Clone(f.waits)
	f.spans, f.refs, f.briefs, f.costs = slices.Clone(f.spans), slices.Clone(f.refs), slices.Clone(f.briefs), f.costs.clipped()
	if b.err != nil {
		return nil, b.err
	}
	return f, nil
}

type callView struct {
	f      *callFacts
	r      *callRow
	c      *callShape
	i, blk int
}

func (f *callFacts) view(i, blk int) callView {
	r := &f.rows[i]
	return callView{f: f, r: r, c: &f.shapes[r.shape], i: i, blk: blk}
}

func (v callView) s(i uint32) string             { return v.f.strs[i] }
func (v callView) at() time.Time                 { return callTime(v.r.at) }
func (v callView) start() time.Time              { return callTime(v.r.start) }
func (v callView) process() time.Time            { return callTime(v.c.process) }
func (v callView) flag(f uint8) bool             { return v.c.flags&f != 0 }
func (v callView) id() []byte                    { return v.f.ids[v.r.idStart : v.r.idStart+v.r.idLen] }
func (v callView) idIs(id string) bool           { return string(v.id()) == id }
func (v callView) outcome() contract.OutcomeKind { return contract.OutcomeKind(v.s(v.c.outcome)) }
func (v callView) refs(i uint32) []uint32        { return v.f.refs[v.f.spans[i].start:v.f.spans[i].end] }
func (v callView) try(a *callAttempt) *tryShape  { return &v.f.tries[a.shape] }

func (v callView) firstOf(end func(*callRow) uint32) uint32 {
	if v.i == 0 {
		return 0
	}
	return end(&v.f.rows[v.i-1])
}

func (v callView) attemptList() []callAttempt {
	return v.f.attempts[v.firstOf(func(r *callRow) uint32 { return r.attemptEnd }):v.r.attemptEnd]
}

func (v callView) waitList() []callWait {
	return v.f.waits[v.firstOf(func(r *callRow) uint32 { return r.waitEnd }):v.r.waitEnd]
}

func (v callView) usageList() []callUsage { return v.f.usage[v.r.usageStart:v.r.usageEnd] }

func (v callView) attemptUsage(a *callAttempt) []callUsage { return v.f.usage[a.usageStart:a.usageEnd] }

func (v callView) marks(a *callAttempt) []uint32 { return v.refs(a.marks) }

func (v callView) full(w *callWait) []uint32 { return v.refs(w.full) }

func (v callView) skipReasons() []uint32 { return v.refs(v.r.skips) }

func (v callView) usageValue(name string) float64 {
	for _, u := range v.usageList() {
		if v.s(u.name) == name {
			return u.value
		}
	}
	return 0
}

func (v callView) buckets() *contract.CallSummaries {
	if !v.flag(callExact) || v.r.brief == 0 {
		return nil
	}
	return v.f.briefs[v.r.brief-1]
}

func (v callView) segment() string {
	return ledgerapi.SegmentFor(v.outcome(), true, v.flag(callExact), int(v.c.blocked), int(v.c.failed), int(v.c.omittedAttempts))
}

func (v callView) recovered(a *callAttempt) bool {
	return v.outcome() == contract.OutcomeSuccess && v.s(v.try(a).category) != ""
}

func (v snapshot) viewVisible(c callView) bool {
	ver := c.f.versions[c.c.version]
	return v.retained(ver.day, ver.generation, ver.segment, c.r.offset) && !c.at().Before(v.floor)
}

func callNS(t time.Time) int64 {
	if t.IsZero() {
		return math.MinInt64
	}
	return max(factsNS(t), math.MinInt64+1)
}

func callTime(ns int64) time.Time {
	if ns == math.MinInt64 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}
