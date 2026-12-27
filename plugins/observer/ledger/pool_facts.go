package ledger

import (
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	factAttemptBucket uint8 = iota + 1
	factTrigger
	factSkipBucket
	factWaitBucket
	factSlowest
	factWatchdog
)

const (
	rowIncomplete uint8 = 1 << iota
	rowSlowOverflow
	rowWatchdogOverflow
	rowSlowTruncated
)

var errFactRange = errors.New("ledger: block projection value out of range")

type factRow struct {
	at, start, offset, slowDropped int64
	idStart, idHash                uint32
	blocked                        uint32
	attemptEnd, skipEnd, waitEnd   uint32
	extEnd                         uint32
	idLen, ord, version, process   uint16
	project, policy, code, outcome uint16
	flags                          uint8
}

type factAttempt struct {
	start, firstEvent int64
	seq               uint32
	account, model    uint16
	watchdogStop      bool
}

type factSkip struct {
	until                  int64
	account, reason, cause uint16
}

type factWait struct {
	start, duration int64
	account         uint16
}

type factExt struct {
	from, to, value               int64
	seq                           uint32
	account, model, reason, cause uint16
	kind                          uint8
	truncated                     bool
}

type blockFacts struct {
	lo, hi    int64
	strs      []string
	processes []time.Time
	versions  []dayVersion
	ids       []byte
	rows      []factRow
	attempts  []factAttempt
	skips     []factSkip
	waits     []factWait
	exts      []factExt
}

type factBuilder struct {
	f         *blockFacts
	strs      map[string]uint16
	processes map[int64]uint16
	versions  map[dayVersion]uint16
	err       error
}

func (b *factBuilder) factsIdx(n int) uint16 {
	if n < 0 || n > math.MaxUint16 {
		b.err = errFactRange
		return 0
	}
	return uint16(n)
}

func (b *factBuilder) factsCount(n int) uint32 {
	if n < 0 || int64(n) > math.MaxUint32 {
		b.err = errFactRange
		return 0
	}
	return uint32(n)
}

func (b *factBuilder) factsStr(s string) uint16 {
	if i, ok := b.strs[s]; ok {
		return i
	}
	i := b.factsIdx(len(b.f.strs))
	b.f.strs = append(b.f.strs, strings.Clone(s))
	b.strs[s] = i
	return i
}

func (b *factBuilder) factsProcess(t time.Time) uint16 {
	key := callNS(t)
	if i, ok := b.processes[key]; ok {
		return i
	}
	i := b.factsIdx(len(b.f.processes))
	b.f.processes = append(b.f.processes, t.Round(0))
	b.processes[key] = i
	return i
}

func (b *factBuilder) factsVersion(v dayVersion) uint16 {
	if i, ok := b.versions[v]; ok {
		return i
	}
	i := b.factsIdx(len(b.f.versions))
	b.f.versions = append(b.f.versions, v)
	b.versions[v] = i
	return i
}

var factsLow, factsHigh = time.Unix(0, math.MinInt64), time.Unix(0, math.MaxInt64)

func factsNS(t time.Time) int64 {
	switch {
	case t.IsZero():
		return 0
	case t.Before(factsLow):
		return math.MinInt64
	case t.After(factsHigh):
		return math.MaxInt64
	}
	return t.UnixNano()
}

func factsTime(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func factsIncomplete(s *ledgerapi.Summary) (flags uint8) {
	c := s.Record.Call
	if s.UnknownVersion || (!s.Exact && (c.OmittedAttempts > 0 || c.OmittedWaits > 0 || c.OmittedSkips > 0)) {
		flags |= rowIncomplete
	}
	sm := c.Summaries
	if sm == nil {
		return flags
	}
	if sm.Attempts.Overflow.Count > 0 || sm.Skips.Overflow.Count > 0 || len(sm.Waits.Overflow.Stages) > 0 || sm.Attempts.TriggerOverflow > 0 {
		flags |= rowIncomplete
	}
	for _, x := range sm.Attempts.Buckets {
		if x.Truncated {
			flags |= rowIncomplete
		}
	}
	for _, x := range sm.Attempts.Triggers {
		if x.Truncated {
			flags |= rowIncomplete
		}
	}
	for _, x := range sm.Skips.Buckets {
		if x.Truncated {
			flags |= rowIncomplete
		}
	}
	for _, x := range sm.Waits.Buckets {
		if x.Truncated {
			flags |= rowIncomplete
		}
	}
	for _, x := range slices.Concat(sm.Attempts.Slowest, sm.Attempts.Watchdog) {
		if x.Truncated {
			flags |= rowSlowTruncated
		}
	}
	if sm.Attempts.SlowestOverflow > 0 {
		flags |= rowSlowOverflow
	}
	if sm.Attempts.WatchdogOverflow > 0 {
		flags |= rowWatchdogOverflow
	}
	return flags
}

func factsItems(c *contract.CallRecord) int {
	n := len(c.Attempts) + len(c.Skips)
	for _, w := range c.Waits {
		if w.Stage == contract.WaitQuotaRestore {
			n++
		}
	}
	if sm := c.Summaries; sm != nil {
		n += len(sm.Attempts.Buckets) + len(sm.Attempts.Triggers) + len(sm.Skips.Buckets) + len(sm.Attempts.Slowest) + len(sm.Attempts.Watchdog)
		for _, w := range sm.Waits.Buckets {
			if w.Stage == contract.WaitQuotaRestore {
				n++
			}
		}
	}
	return n
}

func factsIDHash(id string) uint32 {
	h := uint32(2166136261)
	for i := range len(id) {
		h = (h ^ uint32(id[i])) * 16777619
	}
	return h
}

func (f *blockFacts) factsBound(r *factRow, a0, s0, w0, e0 uint32) {
	bound := func(from, to int64) { f.lo, f.hi = min(f.lo, from), max(f.hi, to) }
	for _, a := range f.attempts[a0:r.attemptEnd] {
		bound(a.start, a.start)
	}
	if r.skipEnd > s0 {
		bound(r.start, r.at)
	}
	for _, w := range f.waits[w0:r.waitEnd] {
		bound(w.start, w.start+w.duration)
	}
	for _, x := range f.exts[e0:r.extEnd] {
		switch x.kind {
		case factAttemptBucket:
			bound(x.from, x.to)
		case factSkipBucket:
			bound(r.start, r.at)
		case factWaitBucket:
			bound(x.from, x.to+x.value)
		}
	}
}

func project(rows []ledgerapi.Summary) (*blockFacts, error) {
	b := &factBuilder{f: &blockFacts{lo: math.MaxInt64, hi: math.MinInt64}, strs: map[string]uint16{}, processes: map[int64]uint16{}, versions: map[dayVersion]uint16{}}
	f := b.f
	for i := range rows {
		s := &rows[i]
		r, c := &s.Record, s.Record.Call
		if c == nil || c.CacheHit || r.DirectKey {
			continue
		}
		flags := factsIncomplete(s)
		if factsItems(c) == 0 && flags == 0 {
			continue
		}
		row := factRow{
			at: factsNS(r.At), start: factsNS(c.Start), offset: s.Offset, flags: flags,
			idStart: b.factsCount(len(f.ids)), idHash: factsIDHash(r.CallID), idLen: b.factsIdx(len(r.CallID)), ord: b.factsIdx(i),
			version: b.factsVersion(dayVersion{s.Day, s.DayGeneration, s.Segment}), process: b.factsProcess(r.ProcessStart),
			project: b.factsStr(c.Project), policy: b.factsStr(c.Policy), code: b.factsStr(c.Code), outcome: b.factsStr(string(r.Outcome)),
			blocked: b.factsCount(s.BlockedFailures),
		}
		f.ids = append(f.ids, r.CallID...)
		a0, s0, w0, e0 := uint32(len(f.attempts)), uint32(len(f.skips)), uint32(len(f.waits)), uint32(len(f.exts)) //nolint:gosec
		b.factsDetails(c)
		if sm := c.Summaries; sm != nil {
			b.factsBriefing(sm)
			if sm.Attempts.SlowestOverflow > 0 {
				row.slowDropped = sm.Attempts.SlowestDroppedMaxNS
			}
		}
		row.attemptEnd, row.skipEnd, row.waitEnd, row.extEnd = b.factsCount(len(f.attempts)), b.factsCount(len(f.skips)), b.factsCount(len(f.waits)), b.factsCount(len(f.exts))
		f.factsBound(&row, a0, s0, w0, e0)
		f.rows = append(f.rows, row)
		if b.err != nil {
			return nil, b.err
		}
	}
	f.rows, f.attempts, f.skips, f.waits, f.exts = slices.Clone(f.rows), slices.Clone(f.attempts), slices.Clone(f.skips), slices.Clone(f.waits), slices.Clone(f.exts)
	f.ids, f.strs, f.processes, f.versions = slices.Clone(f.ids), slices.Clone(f.strs), slices.Clone(f.processes), slices.Clone(f.versions)
	return f, b.err
}

func (b *factBuilder) factsDetails(c *contract.CallRecord) {
	f := b.f
	for k := range c.Attempts {
		a := &c.Attempts[k]
		f.attempts = append(f.attempts, factAttempt{
			start: factsNS(a.Start), firstEvent: int64(a.FirstEvent), seq: b.factsCount(a.Seq), account: b.factsStr(a.Account), model: b.factsStr(a.Model),
			watchdogStop: a.FirstEvent == 0 && a.End == contract.AttemptStopped && a.StopReason == contract.StopWatchdog,
		})
	}
	for k := range c.Skips {
		x := &c.Skips[k]
		f.skips = append(f.skips, factSkip{until: factsNS(x.Until), account: b.factsStr(x.Account), reason: b.factsStr(string(x.Reason)), cause: b.factsStr(x.Cause)})
	}
	for k := range c.Waits {
		if w := &c.Waits[k]; w.Stage == contract.WaitQuotaRestore {
			f.waits = append(f.waits, factWait{start: factsNS(w.Start), duration: int64(w.Duration), account: b.factsStr(w.Account)})
		}
	}
}

func (b *factBuilder) factsBriefing(sm *contract.CallSummaries) {
	add := func(e factExt) { b.f.exts = append(b.f.exts, e) }
	for k := range sm.Attempts.Buckets {
		x := &sm.Attempts.Buckets[k]
		add(factExt{kind: factAttemptBucket, account: b.factsStr(x.Account), model: b.factsStr(x.Model), from: factsNS(x.FirstAt), to: factsNS(x.LastAt), truncated: x.Truncated})
	}
	for k := range sm.Attempts.Triggers {
		x := &sm.Attempts.Triggers[k]
		add(factExt{kind: factTrigger, seq: b.factsCount(x.Seq), account: b.factsStr(x.Account), model: b.factsStr(x.Model), truncated: x.Truncated})
	}
	for k := range sm.Skips.Buckets {
		x := &sm.Skips.Buckets[k]
		add(factExt{kind: factSkipBucket, account: b.factsStr(x.Account), reason: b.factsStr(string(x.Reason)), cause: b.factsStr(x.Cause), from: factsNS(x.UntilMin), to: factsNS(x.UntilMax), truncated: x.Truncated})
	}
	for k := range sm.Waits.Buckets {
		if x := &sm.Waits.Buckets[k]; x.Stage == contract.WaitQuotaRestore {
			add(factExt{kind: factWaitBucket, account: b.factsStr(x.Account), from: factsNS(x.FirstAt), to: factsNS(x.LastAt), value: x.MaxNS, truncated: x.Truncated})
		}
	}
	for k := range sm.Attempts.Slowest {
		x := &sm.Attempts.Slowest[k]
		add(factExt{kind: factSlowest, seq: b.factsCount(x.Seq), account: b.factsStr(x.Account), model: b.factsStr(x.Model), from: factsNS(x.Start), value: x.FirstEventNS, truncated: x.Truncated})
	}
	for k := range sm.Attempts.Watchdog {
		x := &sm.Attempts.Watchdog[k]
		add(factExt{kind: factWatchdog, seq: b.factsCount(x.Seq), account: b.factsStr(x.Account), model: b.factsStr(x.Model), from: factsNS(x.Start), truncated: x.Truncated})
	}
}
