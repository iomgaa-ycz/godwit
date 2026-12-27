package ledger

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	impactAbsorbed uint8 = iota + 1
	impactWaited
	impactUnsaved
	impactOther
	impactMoved
	impactStillWaiting
)

var poolImpactNames = [...]string{"", ledgerapi.ImpactAbsorbed, ledgerapi.ImpactWaited, ledgerapi.ImpactUnsaved, ledgerapi.ImpactOther, ledgerapi.ImpactMoved, ledgerapi.ImpactStillWaiting}

type callKey struct {
	processStart time.Time
	callID       string
}

type memberRef struct {
	block  int32
	row    uint16
	impact uint8
}

type callEventRef struct {
	eventID string
	impact  uint8
}

type poolSpan struct{ from, to int64 }

type membership struct {
	ended        map[string][]memberRef
	byCall       map[callKey][]callEventRef
	undetermined map[callKey]struct{}
	partial      bool
	badSpans     []poolSpan
	startMissing bool
	events       []*poolEvent
	running      []callKey
	emptyPolicy  int
	outs         []*poolOut
}

type poolRef struct {
	hit    *poolHit
	event  int32
	impact uint8
}

type poolMeter struct {
	ctx                                                                        context.Context
	budget                                                                     ledgerapi.EventBudget
	steps                                                                      int
	fragments, associations, summaries, inflight, details, edges, hits, groups int
}

type poolKey struct {
	process int64
	seq     int
	running bool
	frag    *poolFrag
}

type poolHit struct {
	out                   *poolOut
	start, end            int64
	row, block            int32
	lo, hi                uint32
	running               int32
	project, policy, code uint16
	ord                   uint16
	class                 uint8
}

type poolVis struct {
	ok          bool
	base, first int64
}

type poolSkipSeen struct {
	account, reason, cause uint16
	any                    bool
	from, to               int64
}

type poolScan struct {
	m         *poolMeter
	snap      *snapshot
	cfg       ledgerapi.EventConfig
	now       int64
	floor     int64
	raws      map[string][]*poolRaw
	reach     map[string][]int64
	keys      map[string][]poolKey
	threshold int64
	slowOn    bool
	frags     []*poolFrag
	outs      []*poolOut
	spare     func() (func(), bool)
	bad       []poolSpan
	partial   bool
	calls     []ledgerapi.AdminCallDetail
	running   []callKey
	undeter   map[callKey]struct{}
	filter    []uint64
	names     []string
	ids       map[string]int32
	none      int32
}

type poolBlock struct {
	s       *poolScan
	m       *poolMeter
	f       *blockFacts
	out     *poolOut
	procs   []int64
	raws    [][]*poolRaw
	reach   [][]int64
	mk      []string
	mkDone  []bool
	touched []*poolFrag
	seen    []uint32
	skips   []poolSkipSeen
	vis     []poolVis
	live    []int8
	rmask   []int16
	evSeen  [][]*poolFrag
	evIndex map[poolEvKey]int
	keys    []poolKey
	blind   bool
	slowed  bool
	proc    int64
	id      []byte
}

func spend(n *int, add, limit int) error {
	*n += add
	if *n > limit {
		return errPoolBudget
	}
	return nil
}

func (m *poolMeter) poolAlive() error {
	if err := m.ctx.Err(); err != nil {
		return fmt.Errorf("ledger: derive events: %w", err)
	}
	return nil
}

func (m *poolMeter) poolTick() error {
	m.steps++
	if m.steps%1024 == 0 {
		return m.poolAlive()
	}
	return nil
}

func (m *poolMeter) poolCharge(name string, n *int, add, limit int) error {
	err := spend(n, add, limit)
	if err != nil {
		if cerr := m.poolAlive(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("%w: %s", err, name)
	}
	return nil
}

func poolCallKey(process time.Time, id string) callKey {
	return callKey{processStart: callTime(callNS(process)).UTC(), callID: id}
}

func poolClass(outcome string, blocked uint32) uint8 {
	switch contract.OutcomeKind(outcome) {
	case contract.OutcomeSuccess:
		if blocked > 0 {
			return impactAbsorbed
		}
		return impactWaited
	case contract.OutcomeExhausted, contract.OutcomeStalled, contract.OutcomeDeadline:
		return impactUnsaved
	}
	return impactOther
}

func (s *poolScan) poolEvidence(frag *poolFrag, key, spelling string) error {
	if key == "" {
		return nil
	}
	if old, ok := frag.models[key]; ok {
		if spelling < old {
			frag.models[key] = spelling
		}
		return nil
	}
	frag.models[key] = spelling
	return s.m.poolCharge("associations", &s.m.associations, 1, s.m.budget.Associations)
}

func (b *poolBlock) poolModel(idx uint16) string {
	if !b.mkDone[idx] {
		b.mk[idx], b.mkDone[idx] = modelkey.Key(b.f.strs[idx]), true
	}
	return b.mk[idx]
}

func (b *poolBlock) poolTouch(frag *poolFrag, model uint16, withModel bool) {
	if !slices.Contains(b.touched, frag) {
		b.touched = append(b.touched, frag)
	}
	if withModel {
		b.poolEvidence(frag, model)
	}
}

const (
	poolBitLocked uint8 = 1 << iota
	poolBitBreaker
	poolBitDown
	poolBitQuota
	poolBitRate
)

func poolFragBit(frag *poolFrag) uint8 {
	switch frag.kind {
	case ledgerapi.PoolEventLocked:
		return poolBitLocked
	case ledgerapi.PoolEventDown:
		if frag.channel == ledgerapi.ChannelBreaker {
			return poolBitBreaker
		}
		return poolBitDown
	case ledgerapi.PoolEventQuota:
		return poolBitQuota
	case ledgerapi.PoolEventRateLimit:
		return poolBitRate
	}
	return 0
}

func poolSkipMask(reason, cause string) uint8 {
	unusable := reason == string(contract.SkipUnusable)
	cooling := reason == string(contract.SkipCooling)
	var m uint8
	if reason == string(contract.SkipCredentialLocked) || (unusable && cause == "locked") {
		m |= poolBitLocked
	}
	if reason == string(contract.SkipBreakerOpen) || reason == string(contract.SkipBreakerProbing) || reason == string(contract.SkipBreakerGate) {
		m |= poolBitBreaker
	}
	if (cooling && cause == "source_dead") || (unusable && cause == "cooling") {
		m |= poolBitDown
	}
	if (cooling && cause == "quota") || (unusable && cause == "cooling") {
		m |= poolBitQuota
	}
	if (cooling && cause == "rate_limit") || (unusable && cause == "cooling") {
		m |= poolBitRate
	}
	return m
}

func poolFirst(reach []int64, from int64) int {
	lo, hi := 0, len(reach)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if reach[mid] < from {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (b *poolBlock) poolDead(account uint16) bool {
	v := b.live[account]
	return v == 2 || (v == 0 && !b.poolLive(account))
}

func (b *poolBlock) poolLive(account uint16) bool {
	str := b.f.strs[account]
	list, reach := b.s.raws[str], b.s.reach[str]
	b.raws[account], b.reach[account] = list, reach
	i := poolFirst(reach, b.f.lo)
	b.live[account] = 2
	if i < len(list) && list[i].start <= b.f.hi {
		b.live[account] = 1
	}
	return b.live[account] == 1
}

func (b *poolBlock) poolOverlap(account uint16, from, to int64, model uint16, withModel bool) error {
	list := b.raws[account]
	for i := poolFirst(b.reach[account], from); i < len(list) && list[i].start <= to; i++ {
		raw := list[i]
		if err := b.m.poolTick(); err != nil {
			return err
		}
		if raw.process != b.proc || raw.end < from {
			continue
		}
		b.poolTouch(raw.frag, model, withModel)
	}
	return nil
}

func poolUntilIn(raw *poolRaw, from, to int64) bool {
	return slices.ContainsFunc(raw.untils, func(u int64) bool { return u >= from && u <= to })
}

func (b *poolBlock) poolMask(reason, cause uint16) uint8 {
	if v := b.rmask[reason]; v > 0 {
		return uint8(v - 1) //nolint:gosec
	}
	return b.poolMaskOf(reason, cause)
}

func (b *poolBlock) poolMaskOf(reason, cause uint16) uint8 {
	if b.rmask[reason] == 0 {
		str := b.f.strs[reason]
		b.rmask[reason] = int16(poolSkipMask(str, "")) + 1
		if str == string(contract.SkipUnusable) || str == string(contract.SkipCooling) {
			b.rmask[reason] = -1
		}
	}
	if v := b.rmask[reason]; v > 0 {
		return uint8(v - 1) //nolint:gosec
	}
	return poolSkipMask(b.f.strs[reason], b.f.strs[cause])
}

func (b *poolBlock) poolOverlapSkip(r *factRow, x poolSkipSeen) error {
	if b.poolDead(x.account) {
		return nil
	}
	mask := b.poolMask(x.reason, x.cause)
	if mask == 0 || slices.Contains(b.skips, x) {
		return nil
	}
	b.skips = append(b.skips, x)
	list := b.raws[x.account]
	for i := poolFirst(b.reach[x.account], r.start); i < len(list) && list[i].start <= r.at; i++ {
		raw := list[i]
		if err := b.m.poolTick(); err != nil {
			return err
		}
		if raw.process != b.proc || raw.end < r.start || mask&raw.frag.bit == 0 || (!x.any && !poolUntilIn(raw, x.from, x.to)) {
			continue
		}
		b.poolTouch(raw.frag, 0, false)
	}
	return nil
}

func (b *poolBlock) poolMatch(r *factRow, attempts []factAttempt, skips []factSkip, waits []factWait, exts []factExt) error {
	b.skips = b.skips[:0]
	for i := range attempts {
		a := &attempts[i]
		if b.poolDead(a.account) {
			continue
		}
		if err := b.poolOverlap(a.account, a.start, a.start, a.model, true); err != nil {
			return err
		}
	}
	for i := range skips {
		x := &skips[i]
		if b.poolDead(x.account) || b.poolMask(x.reason, x.cause) == 0 {
			continue
		}
		if err := b.poolOverlapSkip(r, poolSkipSeen{account: x.account, reason: x.reason, cause: x.cause, any: x.until == 0, from: x.until, to: x.until}); err != nil {
			return err
		}
	}
	for i := range waits {
		w := &waits[i]
		if b.poolDead(w.account) {
			continue
		}
		if err := b.poolOverlap(w.account, w.start, w.start+w.duration, 0, false); err != nil {
			return err
		}
	}
	for i := range exts {
		if x := &exts[i]; !x.truncated {
			if err := b.poolMatchExt(r, x); err != nil {
				return err
			}
		}
	}
	b.poolMatchTriggers(attempts, exts)
	return nil
}

func (b *poolBlock) poolMatchExt(r *factRow, x *factExt) error {
	switch x.kind {
	case factAttemptBucket:
		if b.poolDead(x.account) {
			return nil
		}
		return b.poolOverlap(x.account, x.from, x.to, x.model, true)
	case factSkipBucket:
		return b.poolOverlapSkip(r, poolSkipSeen{account: x.account, reason: x.reason, cause: x.cause, any: x.from == 0 && x.to == 0, from: x.from, to: x.to})
	case factWaitBucket:
		if b.poolDead(x.account) {
			return nil
		}
		return b.poolOverlap(x.account, x.from, x.to+x.value, 0, false)
	}
	return nil
}

func (b *poolBlock) poolMatchTriggers(attempts []factAttempt, exts []factExt) {
	for _, k := range b.keys {
		if k.running || k.process != b.proc {
			continue
		}
		for i := range attempts {
			if a := &attempts[i]; int(a.seq) == k.seq {
				b.poolTouch(k.frag, a.model, true)
			}
		}
		for i := range exts {
			if x := &exts[i]; x.kind == factTrigger && !x.truncated && int(x.seq) == k.seq {
				b.poolTouch(k.frag, x.model, true)
			}
		}
	}
}

func (s *poolScan) poolIncomplete(r *factRow) bool {
	if r.flags&rowIncomplete != 0 {
		return true
	}
	if !s.slowOn {
		return false
	}
	return r.flags&(rowSlowTruncated|rowWatchdogOverflow) != 0 || (r.flags&rowSlowOverflow != 0 && r.slowDropped >= s.threshold)
}

func (s *poolScan) poolAddSpan(from, to int64) {
	if n := len(s.bad); n > 0 && s.bad[n-1].from <= to && from <= s.bad[n-1].to {
		s.bad[n-1].from, s.bad[n-1].to = min(s.bad[n-1].from, from), max(s.bad[n-1].to, to)
		return
	}
	s.bad = append(s.bad, poolSpan{from, to})
}

func poolCovered(keys []poolKey, process int64) bool {
	for _, k := range keys {
		if k.running && k.process == process {
			return true
		}
	}
	return false
}

func (s *poolScan) poolName(name string) int32 {
	if id, ok := s.ids[name]; ok {
		return id
	}
	id := int32(len(s.names)) //nolint:gosec
	s.names = append(s.names, name)
	s.ids[name] = id
	return id
}

func (s *poolScan) poolGID(o *poolOut, idx uint16) int32 {
	if o.gid == nil {
		o.gid = make([]int32, len(o.f.strs))
		for i := range o.gid {
			o.gid[i] = -1
		}
	}
	if o.gid[idx] < 0 {
		o.gid[idx] = s.poolName(o.f.strs[idx])
	}
	return o.gid[idx]
}

func (s *poolScan) poolFilter() {
	size := 1 << 12
	for size < 64*len(s.keys) && size < 1<<24 {
		size <<= 1
	}
	s.filter = make([]uint64, size/64)
	for id := range s.keys {
		h := factsIDHash(id) & uint32(size-1) //nolint:gosec
		s.filter[h/64] |= 1 << (h % 64)
	}
}

func (s *poolScan) poolMaybeKey(h uint32) bool {
	h &= uint32(len(s.filter)*64 - 1) //nolint:gosec
	return s.filter[h/64]&(1<<(h%64)) != 0
}

func (b *poolBlock) poolVisible(r *factRow) bool {
	v := &b.vis[r.version]
	return v.ok && r.offset+v.base >= v.first
}

func poolSized[T any](x []T, n int) []T {
	if cap(x) < n {
		return make([]T, n)
	}
	x = x[:n]
	clear(x)
	return x
}

func (b *poolBlock) poolReset(f *blockFacts, out *poolOut) {
	s, n := b.s, len(f.strs)
	b.f, b.out = f, out
	b.procs, b.raws, b.reach = poolSized(b.procs, len(f.processes)), poolSized(b.raws, n), poolSized(b.reach, n)
	b.mk, b.mkDone, b.live, b.evSeen = poolSized(b.mk, n), poolSized(b.mkDone, n), poolSized(b.live, n), poolSized(b.evSeen, n)
	b.rmask = poolSized(b.rmask, n)
	b.vis = poolSized(b.vis, len(f.versions))
	if b.evIndex == nil {
		b.evIndex = map[poolEvKey]int{}
	}
	clear(b.evIndex)
	for i, p := range f.processes {
		b.procs[i] = callNS(p)
	}
	for i, v := range f.versions {
		current, ok := s.snap.days[v.day]
		vis := poolVis{ok: ok && current.generation == v.generation, first: current.first}
		if v.segment >= 0 {
			vis.base = current.bases[v.segment]
		}
		b.vis[i] = vis
	}
}

func (w *poolWorker) poolScanFacts(out *poolOut, details []int) error {
	s, f, b := w.s, out.f, &w.b
	b.poolReset(f, out)
	if details == nil {
		b.poolOp(poolOp{kind: opSummaries, n: len(f.rows)})
	}
	b.poolOp(poolOp{kind: opDetails, n: len(f.attempts) + len(f.skips) + len(f.waits) + len(f.exts)})
	hitFrom, touchFrom := len(w.hits.buf), len(w.touch.buf)
	defer func() {
		end := len(w.hits.buf)
		out.hits = w.hits.buf[hitFrom:end:end]
		end = len(w.touch.buf)
		out.touch = w.touch.buf[touchFrom:end:end]
	}()
	var a0, s0, w0, e0 uint32
	for ri := range f.rows {
		r := &f.rows[ri]
		attempts, skips, waits, exts := f.attempts[a0:r.attemptEnd], f.skips[s0:r.skipEnd], f.waits[w0:r.waitEnd], f.exts[e0:r.extEnd]
		a0, s0, w0, e0 = r.attemptEnd, r.skipEnd, r.waitEnd, r.extEnd
		if err := w.m.poolTick(); err != nil {
			return err
		}
		id := f.ids[r.idStart : r.idStart+uint32(r.idLen)]
		b.proc = b.procs[r.process]
		b.keys = nil
		if s.poolMaybeKey(r.idHash) {
			b.keys = s.keys[string(id)]
		}
		if details == nil && (!b.poolVisible(r) || r.at < s.floor || poolCovered(b.keys, b.proc)) {
			continue
		}
		if s.poolIncomplete(r) {
			b.poolOp(poolOp{kind: opSpan, from: r.start, to: r.at})
		}
		b.id, b.blind, b.slowed = id, f.strs[r.policy] == "", false
		b.touched = b.touched[:0]
		if err := b.poolMatch(r, attempts, skips, waits, exts); err != nil {
			return err
		}
		if details == nil && s.slowOn {
			b.poolSlowMembers(r, attempts, exts)
		}
		if len(b.touched) == 0 && !b.slowed {
			continue
		}
		if len(b.touched) > 0 {
			b.poolOp(poolOp{kind: opHits, n: len(b.touched)})
		}
		touchFrom = w.touch.add(touchFrom, b.touched...)
		hi := uint32(len(w.touch.buf) - touchFrom) //nolint:gosec
		lo := hi - uint32(len(b.touched))          //nolint:gosec
		hit := poolHit{
			out: out, row: int32(ri), block: out.block, ord: r.ord, lo: lo, hi: hi, running: -1,
			project: r.project, policy: r.policy, code: r.code, start: r.start, end: r.at,
		}
		if details != nil {
			hit.running = int32(details[r.ord]) //nolint:gosec
		} else {
			hit.class = poolClass(f.strs[r.outcome], r.blocked)
		}
		hitFrom = w.hits.add(hitFrom, hit)
	}
	return nil
}

func poolRunningSummary(d *ledgerapi.AdminCallDetail, now time.Time) ledgerapi.Summary {
	c := &contract.CallRecord{
		Start: d.Call.Start, Project: d.Call.Project, Policy: d.Call.Policy, Model: d.Call.Model,
		OmittedAttempts: d.OmittedAttempts, OmittedWaits: d.OmittedWaits, OmittedSkips: d.OmittedSkips,
	}
	for _, a := range d.Attempts {
		rec := contract.AttemptRecord{Seq: a.Seq, Account: a.Account, Model: a.Model, Start: a.Start, End: a.End, StopReason: a.StopReason}
		if a.FirstEvent != nil {
			rec.FirstEvent = *a.FirstEvent
		}
		c.Attempts = append(c.Attempts, rec)
	}
	for _, w := range d.Waits {
		rec := contract.WaitRecord{Stage: w.Stage, Account: w.Account, Seq: w.Seq, Start: w.Start, Duration: max(now.Sub(w.Start), 0)}
		if w.Duration != nil {
			rec.Duration = *w.Duration
		}
		c.Waits = append(c.Waits, rec)
	}
	for _, x := range d.Skips {
		c.Skips = append(c.Skips, contract.SkipRecord{Round: x.Round, Account: x.Account, Model: x.Model, Reason: x.Reason, Cause: x.Cause, Until: x.Until})
	}
	stats, sums := d.Call.Stats, d.Summaries
	known := stats != nil && stats.Version == 1 && (sums == nil || sums.Version == 1)
	unknown := (stats != nil && stats.Version != 1) || (sums != nil && sums.Version != 1)
	if known {
		c.Summaries = sums
	}
	return ledgerapi.Summary{
		Record: contract.Record{At: now, CallID: d.Call.ID, ProcessStart: d.Call.ProcessStart, Call: c},
		Exact:  known, UnknownVersion: unknown,
	}
}

func (s *poolScan) poolPrepareRunning(now time.Time) ([]ledgerapi.Summary, []int, error) {
	if !s.cfg.InFlight {
		return nil, nil, nil
	}
	if err := s.m.poolCharge("inflight", &s.m.inflight, len(s.calls), s.m.budget.Inflight); err != nil {
		return nil, nil, err
	}
	var rows []ledgerapi.Summary
	var index []int
	for i := range s.calls {
		d := &s.calls[i]
		if d.Call.Start.After(now) {
			continue
		}
		key := poolCallKey(d.Call.ProcessStart, d.Call.ID)
		s.running = append(s.running, key)
		s.keys[d.Call.ID] = append(s.keys[d.Call.ID], poolKey{process: callNS(d.Call.ProcessStart), running: true})
		switch {
		case d.Call.DirectKey:
		case !d.Detail:
			s.undeter[key] = struct{}{}
			s.partial = true
		default:
			rows = append(rows, poolRunningSummary(d, now))
			index = append(index, i)
		}
	}
	return rows, index, nil
}

func (h *poolHit) poolID() []byte {
	f := h.out.f
	r := &f.rows[h.row]
	return f.ids[r.idStart : r.idStart+uint32(r.idLen)]
}

func (h *poolHit) poolKey() callKey {
	f := h.out.f
	return poolCallKey(f.processes[f.rows[h.row].process], string(h.poolID()))
}

func poolEventsOf(hit *poolHit, out []int) []int {
	out = out[:0]
	for _, f := range hit.out.touch[hit.lo:hit.hi] {
		if !slices.Contains(out, f.event) {
			out = append(out, f.event)
		}
	}
	return out
}

func (s *poolScan) poolRunningImpact(hit *poolHit, ev *poolEvent) uint8 {
	c := s.calls[hit.running].Call
	if c.Phase != ledgerapi.PhaseQueued && c.Phase != ledgerapi.PhaseWaiting {
		return impactMoved
	}
	switch c.Stage {
	case contract.WaitRound:
		if _, ok := ev.models[modelkey.Key(c.Model)]; ok {
			return impactStillWaiting
		}
	case contract.WaitAdmission, contract.WaitRPM, contract.WaitQuotaRestore, contract.WaitContinuation:
		if _, ok := ev.accounts[c.Account]; ok {
			return impactStillWaiting
		}
	}
	return impactMoved
}

func (s *poolScan) poolAssemble(events []*poolEvent) (*membership, error) {
	out := &membership{undetermined: s.undeter, running: s.running, outs: s.outs}
	errs := make([]error, len(s.outs))
	fresh := func() *poolTally {
		return &poolTally{m: &poolMeter{ctx: s.m.ctx}, idx: map[poolAggKey]int{}}
	}
	poolEach(s.spare, len(s.outs), fresh, func(t *poolTally, i int) bool {
		errs[i] = s.poolTallyOut(t, s.outs[i], events)
		return errs[i] == nil
	})
	for i, o := range s.outs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		for _, h := range o.empty {
			hit := &o.hits[h]
			out.undetermined[hit.poolKey()] = struct{}{}
			out.emptyPolicy++
			s.poolAddSpan(hit.start, hit.end)
		}
		for _, a := range o.aggs {
			code := int32(-1)
			if a.impact == impactUnsaved {
				code = s.poolGID(o, a.code)
			}
			if err := events[a.event].poolCount(s, s.poolGID(o, a.project), s.poolGID(o, a.policy), code, a.impact, a.n); err != nil {
				return nil, err
			}
		}
	}
	out.events, out.partial, out.badSpans = events, s.partial, s.bad
	return out, nil
}

func (m *membership) poolCallsOf(want func(*poolHit) (callKey, bool)) map[callKey][]callEventRef {
	out := map[callKey][]callEventRef{}
	for _, o := range m.outs {
		for _, ref := range o.refs {
			if key, ok := want(ref.hit); ok {
				out[key] = append(out[key], callEventRef{m.events[ref.event].ID, ref.impact})
			}
		}
	}
	for _, refs := range out {
		slices.SortFunc(refs, func(a, b callEventRef) int { return strings.Compare(a.eventID, b.eventID) })
	}
	return out
}

func (m *membership) calls() map[callKey][]callEventRef {
	if m.byCall == nil {
		m.byCall = m.poolCallsOf(func(h *poolHit) (callKey, bool) { return h.poolKey(), true })
	}
	return m.byCall
}

func (m *membership) callsFor(keys []callKey) map[callKey][]callEventRef {
	if m.byCall != nil {
		return m.byCall
	}
	want := map[string][]callKey{}
	for _, k := range keys {
		want[k.callID] = append(want[k.callID], k)
	}
	return m.poolCallsOf(func(h *poolHit) (callKey, bool) {
		list, ok := want[string(h.poolID())]
		if !ok {
			return callKey{}, false
		}
		key := h.poolKey()
		return key, slices.Contains(list, key)
	})
}

func (m *membership) endedRefs() map[string][]memberRef {
	if m.ended == nil {
		m.ended = map[string][]memberRef{}
		for _, o := range m.outs {
			for _, ref := range o.refs {
				if hit := ref.hit; hit.running < 0 {
					id := m.events[ref.event].ID
					m.ended[id] = append(m.ended[id], memberRef{hit.block, hit.ord, ref.impact})
				}
			}
		}
	}
	return m.ended
}

func eventMembership(ctx context.Context, snap *snapshot, qctx ledgerapi.QueryContext, spare func() (func(), bool)) (*membership, error) {
	if qctx.EventConfig == nil || qctx.Inflight == nil || qctx.ProcessStart.IsZero() || qctx.Now.IsZero() {
		return nil, fmt.Errorf("%w: event derivation needs an event config, an in-flight snapshot and a process start", errPoolInternal)
	}
	cfg := *qctx.EventConfig
	m := &poolMeter{ctx: ctx, budget: cfg.Budget}
	s := &poolScan{
		m: m, snap: snap, cfg: cfg, now: factsNS(qctx.Now), floor: factsNS(snap.floor), threshold: int64(cfg.SlowFirstToken.Threshold), slowOn: cfg.SlowFirstToken.Enabled,
		raws: map[string][]*poolRaw{}, keys: map[string][]poolKey{}, undeter: map[callKey]struct{}{}, ids: map[string]int32{}, spare: spare,
	}
	s.none = s.poolName("none")
	s.calls = qctx.Inflight.Calls
	procs, err := poolReadProcesses(ctx, snap, cfg.Budget.Records)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(procs, func(p *poolProcess) bool { return p.ns == callNS(qctx.ProcessStart) }) {
		procs = append(procs, &poolProcess{ns: callNS(qctx.ProcessStart)})
		slices.SortStableFunc(procs, func(a, b *poolProcess) int { return cmp.Compare(a.ns, b.ns) })
	}
	fb := &poolFragBuilder{m: m, now: s.now, host: callNS(qctx.ProcessStart)}
	if err := fb.poolBuild(procs); err != nil {
		return nil, err
	}
	s.frags = fb.poolFinish()
	s.partial = fb.truncated || snap.eventCoverage().Partial || snap.status.SkippedLines > 0 || qctx.Evidence.ObserverRecordsDropped || qctx.Evidence.RecordDropped > 0 || qctx.Evidence.RecordStopDropped > 0
	for _, frag := range s.frags {
		for _, raw := range frag.raws {
			s.raws[frag.account] = append(s.raws[frag.account], raw)
			for _, t := range raw.triggers {
				s.keys[t.callID] = append(s.keys[t.callID], poolKey{process: raw.process, seq: t.seq, frag: frag})
			}
		}
		frag.models, frag.bit = map[string]string{}, poolFragBit(frag)
	}
	s.poolReach()
	rows, index, err := s.poolPrepareRunning(qctx.Now)
	if err != nil {
		return nil, err
	}
	s.poolFilter()
	if err := s.poolScanAll(rows, index); err != nil {
		return nil, err
	}
	events, err := poolGroup(m, s.frags, s.now, cfg.MergeGap, s.spare)
	if err != nil {
		return nil, err
	}
	out, err := s.poolAssemble(events)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		ev.poolDone(s.names)
	}
	host := callNS(qctx.ProcessStart)
	for _, p := range procs {
		if p.ns == host && !p.started {
			out.startMissing = true
		}
	}
	return out, nil
}

func (s *poolScan) poolReach() {
	s.reach = make(map[string][]int64, len(s.raws))
	for account, list := range s.raws {
		slices.SortStableFunc(list, func(a, b *poolRaw) int { return cmp.Compare(a.start, b.start) })
		reach := make([]int64, len(list))
		for i, raw := range list {
			reach[i] = raw.end
			if i > 0 {
				reach[i] = max(reach[i], reach[i-1])
			}
		}
		s.reach[account] = reach
	}
}
