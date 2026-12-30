package ledger

import (
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func bucketWidth(span time.Duration) time.Duration {
	switch {
	case span >= 365*24*time.Hour:
		return 30 * 24 * time.Hour
	case span >= 90*24*time.Hour:
		return 7 * 24 * time.Hour
	case span > 31*24*time.Hour:
		return 3 * 24 * time.Hour
	case span >= 7*24*time.Hour:
		return 24 * time.Hour
	case span >= 3*24*time.Hour:
		return 8 * time.Hour
	case span >= 24*time.Hour:
		return time.Hour
	case span >= 2*time.Hour:
		return 10 * time.Minute
	default:
		return time.Minute
	}
}

var segmentNames = ledgerapi.SegmentNames()

type segmentCounts [5]int

func (c *segmentCounts) add(segment string) {
	for i, name := range segmentNames {
		if name == segment {
			c[i]++
			return
		}
	}
}

func (c segmentCounts) named() map[string]int {
	out := make(map[string]int, len(segmentNames))
	for i, name := range segmentNames {
		out[name] = c[i]
	}
	return out
}

type keyed[T any] struct {
	items map[string]*T
	memo  [16]keyedSlot[T]
}

type keyedSlot[T any] struct {
	f   *callFacts
	idx uint32
	p   *T
}

func newKeyed[T any]() keyed[T] {
	return keyed[T]{items: map[string]*T{}}
}

func (k *keyed[T]) at(v callView, idx uint32) *T {
	slot := &k.memo[idx%uint32(len(k.memo))]
	if slot.p == nil || slot.f != v.f || slot.idx != idx {
		*slot = keyedSlot[T]{f: v.f, idx: idx, p: k.of(v.s(idx))}
	}
	return slot.p
}

func (k *keyed[T]) of(key string) *T {
	p := k.items[key]
	if p == nil {
		p = new(T)
		k.items[key] = p
	}
	return p
}

func counts(k keyed[int]) map[string]int {
	out := make(map[string]int, len(k.items))
	for key, n := range k.items {
		out[key] = *n
	}
	return out
}

type sessionTable struct {
	ids     map[string]int
	f       *callFacts
	known   []int
	current int
}

func newSessionTable() *sessionTable { return &sessionTable{ids: map[string]int{}} }

func (t *sessionTable) load(v callView) {
	if t.f != v.f {
		t.f, t.known = v.f, slices.Grow(t.known[:0], len(v.f.strs))[:len(v.f.strs)]
		clear(t.known)
	}
	at := v.r.session
	if t.known[at] == 0 && v.s(at) != "" {
		id, ok := t.ids[v.s(at)]
		if !ok {
			id = len(t.ids) + 1
			t.ids[strings.Clone(v.s(at))] = id
		}
		t.known[at] = id
	}
	t.current = t.known[at]
}

type sessionSet struct {
	few   map[int]struct{}
	bits  []uint64
	count int
}

func (s *sessionSet) add(id, known int) {
	if s.bits == nil {
		if s.few == nil {
			s.few = map[int]struct{}{}
		}
		s.few[id] = struct{}{}
		s.count = len(s.few)
		if s.count*64 < known {
			return
		}
		s.bits, s.count = make([]uint64, known/64+1), 0
		for id := range s.few {
			s.mark(id)
		}
		s.few = nil
		return
	}
	s.mark(id)
}

func (s *sessionSet) mark(id int) {
	word, bit := id/64, uint64(1)<<(id%64)
	if word >= len(s.bits) {
		s.bits = append(s.bits, make([]uint64, word+1-len(s.bits))...)
	}
	if s.bits[word]&bit == 0 {
		s.bits[word] |= bit
		s.count++
	}
}

type usageSum struct {
	q        contract.Quantity
	kinds    map[string]bool
	lastKind string
}

func (sum *usageSum) add(q contract.Quantity, kind string) {
	if sum.kinds == nil {
		sum.q, sum.kinds, sum.lastKind = q, map[string]bool{kind: true}, kind
		return
	}
	previous := sum.q
	switch {
	case previous.Source == contract.SourceEstimated || q.Source == contract.SourceEstimated:
		q.Source = contract.SourceEstimated
	case previous.Source == contract.SourceMeasured || q.Source == contract.SourceMeasured:
		q.Source = contract.SourceMeasured
	default:
		q.Source = contract.SourceUnavailable
	}
	q.Value += previous.Value
	sum.q = q
	if kind != sum.lastKind {
		sum.kinds[kind] = true
		sum.lastKind = kind
	}
}

type slot struct {
	calls      int
	segments   segmentCounts
	cost, list pricingapi.Amount
}

type waitSum struct {
	samples []time.Duration
	count   int
	total   time.Duration
	max     time.Duration
}

func (w *waitSum) add(count int, totalNS, maxNS int64) {
	w.count += count
	w.total += time.Duration(totalNS)
	w.max = max(w.max, time.Duration(maxNS))
}

func (w *waitSum) sample(d time.Duration) {
	if len(w.samples) == cap(w.samples) {
		w.samples = slices.Grow(w.samples, max(len(w.samples), 64))
	}
	w.samples = append(w.samples, d)
	w.add(1, int64(d), int64(d))
}

type aggregate struct {
	group                    ledgerapi.Group
	spelling                 string
	spelled                  bool
	segments                 segmentCounts
	outcomes, codes, blocked keyed[int]
	sessions                 sessionSet
	usage                    keyed[usageSum]
	attemptUsage             keyed[float64]
	waits                    keyed[waitSum]
	slots                    map[time.Time]*slot
	lastSlot                 *slot
	lastSlotAt               time.Time
}

func newAggregate(m member, s scope) *aggregate {
	a := &aggregate{
		group:    ledgerapi.Group{Key: m.id, KeyNull: m.null, Waits: map[string]ledgerapi.WaitStats{}},
		outcomes: newKeyed[int](), codes: newKeyed[int](), blocked: newKeyed[int](),
		usage: newKeyed[usageSum](), attemptUsage: newKeyed[float64](), waits: newKeyed[waitSum](), slots: map[time.Time]*slot{},
	}
	if s.costs != nil {
		a.group.Cost = &pricingapi.Totals{}
	}
	return a
}

func (a *aggregate) show(spelling string) {
	if spelling != "" && (!a.spelled || spelling < a.spelling) {
		a.spelling, a.spelled = spelling, true
	}
}

type member struct {
	id       string
	spelling string
	null     bool
	whole    bool
	attempts []*callAttempt
	buckets  []contract.AttemptBucket
}

type groupID struct {
	id   string
	null bool
}

type waitScope int

const (
	waitsAll waitScope = iota
	waitsAccount
	waitsRound
	waitsNone
)

func scopeOf(dimension string) waitScope {
	switch dimension {
	case "account":
		return waitsAccount
	case "wait_account":
		return waitsRound
	case "adapter", "category":
		return waitsNone
	}
	return waitsAll
}

func attemptLevel(dimension string) bool {
	return dimension == "account" || dimension == "adapter" || dimension == "category" || dimension == "candidate_model"
}

func withNone(value string) member {
	if value == "" {
		value = "none"
	}
	return member{id: value, whole: true}
}

func optional(value string) member {
	return member{id: value, null: value == "", whole: true}
}

type memberList struct {
	items  []member
	models keyed[string]
}

func (l *memberList) whole(v callView, dimension string) member {
	r, c := v.r, v.c
	switch dimension {
	case "project":
		return withNone(v.s(c.project))
	case "declared_project":
		return withNone(v.s(c.declared))
	case "model":
		key := l.models.at(v, c.model)
		if *key == "" {
			*key = modelkey.Key(v.s(c.model))
		}
		m := optional(*key)
		m.spelling = v.s(c.model)
		return m
	case "key_id":
		return optional(v.s(c.key))
	case "policy":
		return optional(v.s(c.policy))
	case "policy_source":
		return optional(v.s(c.policySource))
	case "outcome":
		return optional(v.s(c.outcome))
	case "code":
		return optional(v.s(c.code))
	case "session":
		return optional(v.s(r.session))
	}
	return member{whole: true}
}

func attemptDimension(dimension string, account, adapter, model string, category contract.Category) (id, spelling string) {
	switch dimension {
	case "account":
		return account, account
	case "adapter":
		return adapter, adapter
	case "category":
		return string(category), string(category)
	}
	return modelkey.Key(model), model
}

func (l *memberList) take(id, spelling string) *member {
	for i := range l.items {
		if m := &l.items[i]; m.id == id {
			if spelling != "" && (m.spelling == "" || spelling < m.spelling) {
				m.spelling = spelling
			}
			return m
		}
	}
	n := len(l.items)
	l.items = slices.Grow(l.items, 1)[:n+1]
	m := &l.items[n]
	*m = member{id: id, null: id == "", spelling: spelling, attempts: m.attempts[:0], buckets: m.buckets[:0]}
	return m
}

func (l *memberList) attempts(v callView, dimension string, costs *costReader) {
	attempts := v.attemptList()
	for k := range attempts {
		a := &attempts[k]
		try := v.try(a)
		m := l.take(attemptDimension(dimension, v.s(try.account), v.s(try.adapter), v.s(try.model), contract.Category(v.s(try.category))))
		m.attempts = append(m.attempts, a)
	}
	if buckets := v.buckets(); buckets != nil {
		for _, b := range buckets.Attempts.Buckets {
			m := l.take(attemptDimension(dimension, b.Account, b.Adapter, b.Model, b.Category))
			m.buckets = append(m.buckets, b)
		}
	}
	if costs != nil && (dimension == pricingapi.ByAccount || dimension == pricingapi.ByAdapter) {
		for _, o := range v.omittedCosts() {
			l.take(attemptDimension(dimension, v.s(o.account), v.s(o.adapter), "", ""))
		}
	}
}

func (l *memberList) waitAccounts(v callView) {
	for _, w := range v.waitList() {
		l.take(v.s(w.account), "").whole = true
	}
	if buckets := v.buckets(); buckets != nil {
		for _, b := range buckets.Waits.Buckets {
			l.take(b.Account, "").whole = true
		}
	}
}

func (l *memberList) of(v callView, dimension string, costs *costReader) []member {
	l.items = l.items[:0]
	switch {
	case attemptLevel(dimension):
		l.attempts(v, dimension, costs)
	case dimension == "wait_account":
		l.waitAccounts(v)
	default:
		l.items = append(l.items, l.whole(v, dimension))
	}
	return l.items
}

type scope struct {
	dimension string
	window    ledgerapi.Window
	width     time.Duration
	full      string
	costs     *costReader
	sessions  *sessionTable
}

func (s scope) load(v callView) {
	s.costs.load(v)
	if s.sessions != nil {
		s.sessions.load(v)
	}
}

func (s scope) subset(m member) pricingapi.Subset {
	switch s.dimension {
	case pricingapi.ByAccount, pricingapi.ByAdapter, pricingapi.ByCategory:
		return pricingapi.Subset{By: s.dimension, Key: m.id}
	}
	return pricingapi.Subset{}
}

func (a *aggregate) addCost(e pricingapi.Evaluation) {
	total := a.group.Cost
	total.Add(e)
	total.Capped = total.Capped || e.Capped
	a.lastSlot.cost, _ = a.lastSlot.cost.Plus(e.Cost)
	a.lastSlot.list, _ = a.lastSlot.list.Plus(e.ListCost)
}

func (a *aggregate) add(v callView, m member, s scope) {
	r, c, g := v.r, v.c, &a.group
	g.Calls++
	segment := v.segment()
	a.segments.add(segment)
	*a.outcomes.at(v, c.outcome)++
	if v.s(c.code) != "" {
		*a.codes.at(v, c.code)++
	}
	g.Switches += int(c.switches)
	if v.flag(callSwitched) {
		g.SwitchedCalls++
	}
	if r.queuedNS/int64(time.Millisecond) > 0 {
		g.QueuedCalls++
	}
	if r.waitedNS/int64(time.Millisecond) > 0 {
		g.WaitedCalls++
	}
	if s.sessions != nil && s.sessions.current != 0 {
		a.sessions.add(s.sessions.current, len(s.sessions.ids))
	}
	end := v.at()
	g.CallHours += hours(v.start(), end, s.window)
	kind := v.s(c.kind)
	for _, u := range v.usageList() {
		a.usage.at(v, u.name).add(contract.Quantity{Value: u.value, Source: contract.Source(v.s(u.source))}, kind)
	}
	if end.After(g.LastCallAt) {
		g.LastCallAt = end
	}
	if since := end.Sub(a.lastSlotAt); a.lastSlot == nil || since < 0 || since >= s.width {
		at := end.Truncate(s.width).UTC()
		if a.lastSlot = a.slots[at]; a.lastSlot == nil {
			a.lastSlot = &slot{}
			a.slots[at] = a.lastSlot
		}
		a.lastSlotAt = at
	}
	a.lastSlot.calls++
	a.lastSlot.segments.add(segment)
	if s.costs != nil {
		a.addCost(s.costs.evaluate(s.subset(m)))
	}
	if m.whole {
		a.addWhole(v)
	} else {
		a.addAttempts(v, m)
	}
	a.addWaits(v, m, scopeOf(s.dimension), s.full)
}

func hours(start, end time.Time, w ledgerapi.Window) float64 {
	if !w.From.IsZero() && start.Before(w.From) {
		start = w.From
	}
	if !w.Until.IsZero() && end.After(w.Until) {
		end = w.Until
	}
	if !end.After(start) {
		return 0
	}
	return end.Sub(start).Hours()
}

func (a *aggregate) addWhole(v callView) {
	g := &a.group
	g.Attempts += int(v.c.attempts)
	g.FailedAttempts += int(v.c.failed)
	g.BlockedFailures += int(v.c.blocked)
	attempts := v.attemptList()
	for k := range attempts {
		try := &attempts[k]
		if v.recovered(try) {
			*a.blocked.at(v, v.try(try).category)++
		}
		for _, u := range v.attemptUsage(try) {
			*a.attemptUsage.at(v, u.name) += u.value
		}
	}
	if v.outcome() != contract.OutcomeSuccess {
		return
	}
	if buckets := v.buckets(); buckets != nil {
		for _, b := range buckets.Attempts.Buckets {
			if b.Category != "" {
				*a.blocked.of(string(b.Category)) += b.Count
			}
		}
	}
}

func (a *aggregate) addAttempts(v callView, m member) {
	g := &a.group
	g.Attempts += len(m.attempts)
	for _, try := range m.attempts {
		if v.s(v.try(try).category) != "" {
			g.FailedAttempts++
		}
		if v.recovered(try) {
			g.BlockedFailures++
			*a.blocked.at(v, v.try(try).category)++
		}
		for _, u := range v.attemptUsage(try) {
			*a.attemptUsage.at(v, u.name) += u.value
		}
	}
	for _, b := range m.buckets {
		g.Attempts += b.Count
		if b.Category == "" {
			continue
		}
		g.FailedAttempts += b.Count
		if v.outcome() == contract.OutcomeSuccess {
			g.BlockedFailures += b.Count
			*a.blocked.of(string(b.Category)) += b.Count
		}
	}
}

func waitsOf(s waitScope, m member, account string) bool {
	switch s {
	case waitsAll:
		return true
	case waitsAccount:
		return !m.null && account == m.id
	case waitsRound:
		return account == m.id
	}
	return false
}

func admissionStage(v callView, w *callWait) bool {
	stage := contract.WaitStage(v.s(w.stage))
	return stage == contract.WaitAdmission || stage == contract.WaitRPM
}

func listsProject(v callView, w *callWait, project string) bool {
	return slices.ContainsFunc(v.full(w), func(i uint32) bool { return v.s(i) == project })
}

func fullOf(v callView, w *callWait, project string) bool {
	return admissionStage(v, w) && listsProject(v, w, project)
}

func truncatedWithout(v callView, w *callWait, project string) bool {
	return admissionStage(v, w) && w.truncated && !listsProject(v, w, project)
}

func anyWait(v callView, ok func(*callWait) bool) bool {
	waits := v.waitList()
	for k := range waits {
		if ok(&waits[k]) {
			return true
		}
	}
	return false
}

const (
	callHit = iota
	callRest
	callDropped
)

func fullClass(r callView, project string) int {
	switch {
	case project == "":
		return callHit
	case r.s(r.c.project) == project:
		return callDropped
	case anyWait(r, func(w *callWait) bool { return fullOf(r, w, project) }):
		return callHit
	}
	return callRest
}

func (a *aggregate) addWaits(v callView, m member, s waitScope, full string) {
	if s == waitsNone {
		return
	}
	buckets := v.buckets()
	waits := v.waitList()
	for k := range waits {
		w := &waits[k]
		if waitsOf(s, m, v.s(w.account)) && (full == "" || fullOf(v, w, full)) {
			a.waits.at(v, w.stage).sample(time.Duration(w.duration))
		}
	}
	partial := false
	switch s {
	case waitsAll:
		partial = v.c.omittedWaits > 0
	default:
		partial = buckets == nil && v.c.omittedWaits > 0
	}
	if buckets != nil {
		for _, b := range buckets.Waits.Buckets {
			matched := waitsOf(s, m, b.Account)
			if matched && full == "" {
				a.waits.of(string(b.Stage)).add(b.Count, b.TotalNS, b.MaxNS)
			}
			partial = partial || b.Truncated || (s != waitsAll && matched)
		}
		if s != waitsAll {
			partial = partial || len(buckets.Waits.Overflow.Stages) > 0
		} else if full == "" {
			for _, stage := range buckets.Waits.Overflow.Stages {
				a.waits.of(string(stage.Stage)).add(stage.Count, stage.TotalNS, stage.MaxNS)
			}
		}
	}
	if full != "" {
		partial = partial || s == waitsAll && buckets != nil && (len(buckets.Waits.Buckets) > 0 || len(buckets.Waits.Overflow.Stages) > 0) ||
			anyWait(v, func(w *callWait) bool { return waitsOf(s, m, v.s(w.account)) && truncatedWithout(v, w, full) })
	}
	if s == waitsAccount && m.null {
		partial = false
	}
	a.group.WaitsPartial = a.group.WaitsPartial || partial
}

func (a *aggregate) finish() ledgerapi.Group {
	g := a.group
	if a.spelled {
		g.Key = a.spelling
	}
	g.Segments, g.Outcomes, g.Codes, g.BlockedByCategory = a.segments.named(), counts(a.outcomes), counts(a.codes), counts(a.blocked)
	g.Sessions = a.sessions.count
	g.Usage = make(contract.Usage, len(a.usage.items))
	g.UsageKinds = make(map[string][]string, len(a.usage.items))
	for name, sum := range a.usage.items {
		g.Usage[name] = sum.q
		g.UsageKinds[name] = slices.Sorted(maps.Keys(sum.kinds))
	}
	g.AttemptUsage = make(map[string]float64, len(a.attemptUsage.items))
	for name, sum := range a.attemptUsage.items {
		g.AttemptUsage[name] = *sum
	}
	for stage, w := range a.waits.items {
		stats := waitStats(w.samples)
		stats.Count, stats.Total, stats.Max = w.count, w.total, w.max
		g.Waits[stage] = stats
	}
	g.Buckets = make([]ledgerapi.Bucket, 0, len(a.slots))
	for at, sl := range a.slots {
		g.Buckets = append(g.Buckets, ledgerapi.Bucket{At: at, Calls: sl.calls, Segments: sl.segments.named(), Cost: sl.cost, ListCost: sl.list})
	}
	slices.SortFunc(g.Buckets, func(x, y ledgerapi.Bucket) int { return x.At.Compare(y.At) })
	return g
}

func compareGroups(a, b ledgerapi.Group) int {
	switch {
	case a.KeyNull && !b.KeyNull:
		return -1
	case !a.KeyNull && b.KeyNull:
		return 1
	}
	return strings.Compare(a.Key, b.Key)
}

func statistics(rows iter.Seq[callView], dimension string, w ledgerapi.Window, full, currency string, spare func() (func(), bool)) (int, ledgerapi.Group, []ledgerapi.Group, time.Duration) {
	until := w.Until
	if until.IsZero() {
		for r := range rows {
			if at := r.at(); fullClass(r, full) == callHit && at.After(until) {
				until = at
			}
		}
	}
	var span time.Duration
	if !w.From.IsZero() {
		span = until.Sub(w.From)
	}
	s := scope{dimension: dimension, window: w, width: bucketWidth(span), full: full, costs: newCostReader(currency), sessions: newSessionTable()}
	var groups []ledgerapi.Group
	var groupPanic any
	var wg sync.WaitGroup
	parallel := false
	if dimension != "" {
		if leave, ok := spare(); ok {
			parallel = true
			wg.Go(func() {
				defer leave()
				defer func() { groupPanic = recover() }()
				groups = groupStatistics(rows, s)
			})
		}
	}
	total := 0
	whole := scope{window: w, width: s.width, full: full, costs: newCostReader(currency)}
	if dimension == "" {
		whole.sessions = s.sessions
	}
	overall := newAggregate(member{}, whole)
	for r := range rows {
		total++
		if fullClass(r, full) == callHit {
			whole.load(r)
			overall.add(r, member{whole: true}, whole)
		}
	}
	if full != "" {
		for r := range rows {
			if fullClass(r, full) == callRest {
				overall.addWaits(r, member{whole: true}, waitsAll, full)
			}
		}
	}
	sum := overall.finish()
	wg.Wait()
	if groupPanic != nil {
		panic(groupPanic)
	}
	if dimension != "" && !parallel {
		groups = groupStatistics(rows, s)
	}
	sum.Sessions = len(s.sessions.ids)
	return total, sum, groups, s.width
}

func groupStatistics(rows iter.Seq[callView], s scope) []ledgerapi.Group {
	groups := map[groupID]*aggregate{}
	var last *aggregate
	var lastID groupID
	group := func(m member) *aggregate {
		key := groupID{id: m.id, null: m.null}
		if last != nil && key == lastID {
			return last
		}
		a := groups[key]
		if a == nil {
			a = newAggregate(m, s)
			groups[key] = a
		}
		last, lastID = a, key
		return a
	}
	members := memberList{models: newKeyed[string]()}
	for r := range rows {
		if fullClass(r, s.full) != callHit {
			continue
		}
		s.load(r)
		for _, m := range members.of(r, s.dimension, s.costs) {
			a := group(m)
			a.show(m.spelling)
			a.add(r, m, s)
		}
	}
	if s.full != "" {
		for r := range rows {
			if fullClass(r, s.full) != callRest {
				continue
			}
			for _, m := range members.of(r, s.dimension, s.costs) {
				if a := groups[groupID{id: m.id, null: m.null}]; a != nil {
					a.addWaits(r, m, scopeOf(s.dimension), s.full)
				}
			}
		}
	}
	out := make([]ledgerapi.Group, 0, len(groups))
	for _, a := range groups {
		out = append(out, a.finish())
	}
	slices.SortFunc(out, compareGroups)
	return out
}

func waitStats(values []time.Duration) ledgerapi.WaitStats {
	out := ledgerapi.WaitStats{Count: len(values), Samples: len(values)}
	n := len(values)
	if n == 0 {
		return out
	}
	for _, v := range values {
		out.Total += v
		out.Max = max(out.Max, v)
	}
	half := n / 2
	out.Median = nth(values, half)
	out.P95 = nth(values[half:], (95*n+99)/100-1-half)
	if n%2 == 0 {
		below := nth(values[:half], half-1)
		out.Median = below + (out.Median-below)/2
	}
	return out
}

func nth(values []time.Duration, k int) time.Duration {
	lo, hi := 0, len(values)-1
	for lo < hi {
		pivot := median3(values[lo], values[lo+(hi-lo)/2], values[hi])
		lt, i, gt := lo, lo, hi
		for i <= gt {
			switch {
			case values[i] < pivot:
				values[lt], values[i] = values[i], values[lt]
				lt++
				i++
			case values[i] > pivot:
				values[i], values[gt] = values[gt], values[i]
				gt--
			default:
				i++
			}
		}
		switch {
		case k < lt:
			hi = lt - 1
		case k > gt:
			lo = gt + 1
		default:
			return pivot
		}
	}
	return values[k]
}

func median3(a, b, c time.Duration) time.Duration {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b = c
	}
	return max(a, b)
}
