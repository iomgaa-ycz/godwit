package ledger

import (
	"bytes"
	"cmp"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"maps"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type dayVersion struct {
	day        string
	generation uint64
	segment    int
}

type sourceSpan struct {
	first       time.Time
	firstOffset int64
	lastOffset  int64
}

type block struct {
	data        []byte
	count       int
	first, last time.Time
	firstByDay  map[dayVersion]sourceSpan
	facts       *blockFacts
	calls       *callFacts
	ends        []uint32
}

type snapshot struct {
	blocks  []*block
	tail    []ledgerapi.Summary
	events  eventView
	days    map[string]dayState
	floor   time.Time
	status  ledgerapi.Status
	version uint64
	applied uint64
}

func cloneDates(dates map[string]dayState) map[string]dayState {
	out := make(map[string]dayState, len(dates))
	for day, state := range dates {
		state.bases = maps.Clone(state.bases)
		out[day] = state
	}
	return out
}

func cloneStats(s *contract.CallStats) *contract.CallStats {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func cloneSummaries(s *contract.CallSummaries) *contract.CallSummaries {
	if s == nil {
		return nil
	}
	v := *s
	v.Attempts.Buckets = slices.Clone(s.Attempts.Buckets)
	v.Attempts.Triggers = slices.Clone(s.Attempts.Triggers)
	v.Attempts.Slowest = slices.Clone(s.Attempts.Slowest)
	v.Attempts.Watchdog = slices.Clone(s.Attempts.Watchdog)
	v.Skips.Buckets = slices.Clone(s.Skips.Buckets)
	v.Waits.Buckets = slices.Clone(s.Waits.Buckets)
	v.Waits.Overflow.Stages = slices.Clone(s.Waits.Overflow.Stages)
	return &v
}

func queuedStage(stage contract.WaitStage) bool {
	return stage == contract.WaitAdmission || stage == contract.WaitRPM || stage == contract.WaitProject
}

func summarize(r contract.Record, loc ledgerapi.Summary) ledgerapi.Summary {
	c := *r.Call
	c.Message = ""
	c.SentHeaders = nil
	c.Attempts = slices.Clone(c.Attempts)
	c.Waits = slices.Clone(c.Waits)
	c.Skips = slices.Clone(c.Skips)
	c.Stats = cloneStats(c.Stats)
	c.Summaries = cloneSummaries(c.Summaries)
	r.Usage = cloneUsage(r.Usage)
	loc.Attempts = len(c.Attempts) + c.OmittedAttempts
	exact := c.Stats != nil && c.Stats.Version == 1 && (c.Summaries == nil || c.Summaries.Version == 1)
	unknown := (c.Stats != nil && c.Stats.Version != 1) || (c.Summaries != nil && c.Summaries.Version != 1)
	if !exact {
		c.Stats, c.Summaries = nil, nil
	}
	loc.Exact, loc.UnknownVersion = exact, unknown
	if exact {
		loc.FailedAttempts = c.Stats.FailedAttempts
		loc.BlockedFailures = c.Stats.BlockedFailures
		loc.Switches = c.Stats.Switches
		loc.Switched = c.Stats.Switches > 0
		loc.QueuedNS = c.Stats.QueuedNS
		loc.WaitedNS = c.Stats.WaitedNS
	} else {
		var previous string
		for i := range c.Attempts {
			a := &c.Attempts[i]
			if a.Category != "" {
				loc.FailedAttempts++
				if r.Outcome == contract.OutcomeSuccess {
					loc.BlockedFailures++
				}
			}
			if a.Account == "" {
				continue
			}
			if previous != "" && previous != a.Account {
				loc.Switches++
			}
			previous = a.Account
		}
		loc.Switched = loc.Switches > 0
		for _, w := range c.Waits {
			if queuedStage(w.Stage) {
				loc.QueuedNS += int64(w.Duration)
				continue
			}
			loc.WaitedNS += int64(w.Duration)
		}
	}
	for i := range c.Attempts {
		a := &c.Attempts[i]
		a.Error = ""
		a.RequestID = ""
		a.Marks = slices.Clone(a.Marks)
		a.Usage = cloneUsage(a.Usage)
		if a.Cooled != nil {
			v := *a.Cooled
			a.Cooled = &v
		}
	}
	if r.AccountChange != nil {
		v := *r.AccountChange
		r.AccountChange = &v
	}
	if r.Process != nil {
		v := *r.Process
		r.Process = &v
	}
	r.Call = &c
	loc.Record = r
	cloneRecordStrings(&loc.Record)
	cloneCallStrings(loc.Record.Call)
	return loc
}

func cloneUsage(u contract.Usage) contract.Usage {
	if u == nil {
		return nil
	}
	out := make(contract.Usage, len(u))
	for key, quantity := range u {
		quantity.Source = contract.Source(strings.Clone(string(quantity.Source)))
		out[strings.Clone(key)] = quantity
	}
	return out
}

func cloneRecordStrings(r *contract.Record) {
	r.Kind = contract.RecordKind(strings.Clone(string(r.Kind)))
	r.CallID = strings.Clone(r.CallID)
	r.AccountID = strings.Clone(r.AccountID)
	r.Category = contract.Category(strings.Clone(string(r.Category)))
	r.Outcome = contract.OutcomeKind(strings.Clone(string(r.Outcome)))
	if r.AccountChange != nil {
		r.AccountChange.Transition = contract.Transition(strings.Clone(string(r.AccountChange.Transition)))
		r.AccountChange.Model = strings.Clone(r.AccountChange.Model)
		r.AccountChange.Reason = strings.Clone(r.AccountChange.Reason)
		r.AccountChange.Cause = contract.ChangeCause(strings.Clone(string(r.AccountChange.Cause)))
	}
	if r.Process != nil {
		r.Process.Phase = contract.ProcessPhase(strings.Clone(string(r.Process.Phase)))
		r.Process.Version = strings.Clone(r.Process.Version)
	}
}

func cloneCallStrings(c *contract.CallRecord) {
	c.Project = strings.Clone(c.Project)
	c.DeclaredProject = strings.Clone(c.DeclaredProject)
	c.KeyID = strings.Clone(c.KeyID)
	c.Session = strings.Clone(c.Session)
	c.Model = strings.Clone(c.Model)
	c.CallKind = strings.Clone(c.CallKind)
	c.Protocol = strings.Clone(c.Protocol)
	c.Ingress = strings.Clone(c.Ingress)
	c.Policy = strings.Clone(c.Policy)
	c.PolicySource = contract.PolicySource(strings.Clone(string(c.PolicySource)))
	c.DeadlineSource = contract.DeadlineSource(strings.Clone(string(c.DeadlineSource)))
	c.Reason = contract.ExhaustedReason(strings.Clone(string(c.Reason)))
	c.Code = strings.Clone(c.Code)
	c.Stop = contract.CallStop(strings.Clone(string(c.Stop)))
	for i := range c.Attempts {
		cloneAttemptStrings(&c.Attempts[i])
	}
	for i := range c.Waits {
		c.Waits[i].Stage = contract.WaitStage(strings.Clone(string(c.Waits[i].Stage)))
		c.Waits[i].Account = strings.Clone(c.Waits[i].Account)
		c.Waits[i].Full = slices.Clone(c.Waits[i].Full)
		for j, name := range c.Waits[i].Full {
			c.Waits[i].Full[j] = strings.Clone(name)
		}
	}
	for i := range c.Skips {
		c.Skips[i].Account = strings.Clone(c.Skips[i].Account)
		c.Skips[i].Model = strings.Clone(c.Skips[i].Model)
		c.Skips[i].Reason = contract.SkipReason(strings.Clone(string(c.Skips[i].Reason)))
		c.Skips[i].Cause = strings.Clone(c.Skips[i].Cause)
	}
	if c.Summaries != nil {
		cloneSummariesStrings(c.Summaries)
	}
}

func cloneAttemptStrings(a *contract.AttemptRecord) {
	a.Account = strings.Clone(a.Account)
	a.Adapter = strings.Clone(a.Adapter)
	a.Model = strings.Clone(a.Model)
	a.UpstreamModel = strings.Clone(a.UpstreamModel)
	a.Admission = contract.AdmissionMode(strings.Clone(string(a.Admission)))
	a.End = contract.AttemptEnd(strings.Clone(string(a.End)))
	a.StopReason = contract.StopReason(strings.Clone(string(a.StopReason)))
	a.Category = contract.Category(strings.Clone(string(a.Category)))
	for i, mark := range a.Marks {
		a.Marks[i] = contract.FailureMark(strings.Clone(string(mark)))
	}
	a.Breaker = contract.BreakerChange(strings.Clone(string(a.Breaker)))
	a.Next = contract.NextStep(strings.Clone(string(a.Next)))
	a.Judge = strings.Clone(a.Judge)
	if a.Cooled != nil {
		a.Cooled.Scope = contract.CooldownScope(strings.Clone(string(a.Cooled.Scope)))
		a.Cooled.Model = strings.Clone(a.Cooled.Model)
		a.Cooled.Reason = strings.Clone(a.Cooled.Reason)
	}
}

func cloneSummariesStrings(s *contract.CallSummaries) {
	for i := range s.Attempts.Buckets {
		b := &s.Attempts.Buckets[i]
		b.Account = strings.Clone(b.Account)
		b.Adapter = strings.Clone(b.Adapter)
		b.Model = strings.Clone(b.Model)
		b.Category = contract.Category(strings.Clone(string(b.Category)))
		b.Admission = contract.AdmissionMode(strings.Clone(string(b.Admission)))
		b.End = contract.AttemptEnd(strings.Clone(string(b.End)))
		b.StopReason = contract.StopReason(strings.Clone(string(b.StopReason)))
	}
	for i := range s.Attempts.Triggers {
		s.Attempts.Triggers[i].Account = strings.Clone(s.Attempts.Triggers[i].Account)
		s.Attempts.Triggers[i].Model = strings.Clone(s.Attempts.Triggers[i].Model)
	}
	for i := range s.Attempts.Slowest {
		cloneSlowCandidate(&s.Attempts.Slowest[i])
	}
	for i := range s.Attempts.Watchdog {
		cloneSlowCandidate(&s.Attempts.Watchdog[i])
	}
	for i := range s.Skips.Buckets {
		b := &s.Skips.Buckets[i]
		b.Account = strings.Clone(b.Account)
		b.Reason = contract.SkipReason(strings.Clone(string(b.Reason)))
		b.Cause = strings.Clone(b.Cause)
	}
	for i := range s.Waits.Buckets {
		b := &s.Waits.Buckets[i]
		b.Stage = contract.WaitStage(strings.Clone(string(b.Stage)))
		b.Account = strings.Clone(b.Account)
	}
	for i := range s.Waits.Overflow.Stages {
		s.Waits.Overflow.Stages[i].Stage = contract.WaitStage(strings.Clone(string(s.Waits.Overflow.Stages[i].Stage)))
	}
}

func cloneSlowCandidate(c *contract.SlowCandidate) {
	c.Account = strings.Clone(c.Account)
	c.Model = strings.Clone(c.Model)
	c.End = contract.AttemptEnd(strings.Clone(string(c.End)))
	c.StopReason = contract.StopReason(strings.Clone(string(c.StopReason)))
}

func deriveDetached(r contract.Record, cost *pricingapi.CallCost) *item {
	it := &item{kind: itemEntry}
	if r.Kind == contract.RecordCallEnd {
		summary := summarize(r, ledgerapi.Summary{Cost: cost})
		it.summary = &summary
		return it
	}
	if r.AccountChange != nil {
		c := *r.AccountChange
		r.AccountChange = &c
	}
	if r.Process != nil {
		p := *r.Process
		r.Process = &p
	}
	if r.Call != nil {
		r.Call = nil
	}
	r.Usage = cloneUsage(r.Usage)
	cloneRecordStrings(&r)
	it.event = &indexedEvent{Record: r}
	return it
}

func (it *item) place(loc ledgerapi.Summary, state dayState) {
	it.day, it.state = loc.Day, state
	if it.summary != nil {
		it.summary.Day, it.summary.Offset = loc.Day, loc.Offset
		it.summary.Segment, it.summary.DayGeneration = loc.Segment, loc.DayGeneration
		return
	}
	it.event.day, it.event.generation = loc.Day, loc.DayGeneration
	it.event.segment, it.event.offset = loc.Segment, loc.Offset
}

func deriveEntry(r contract.Record, loc ledgerapi.Summary, state dayState) *item {
	it := deriveDetached(r, loc.Cost)
	it.place(loc, state)
	return it
}

func pack(rows []ledgerapi.Summary) (*block, error) {
	b := shellBlock(rows)
	if err := b.fill(rows); err != nil {
		return nil, err
	}
	return b, nil
}

func shellBlock(rows []ledgerapi.Summary) *block {
	b := &block{count: len(rows), firstByDay: map[dayVersion]sourceSpan{}}
	for _, r := range rows {
		at := r.Record.At
		if b.first.IsZero() || at.Before(b.first) {
			b.first = at
		}
		if b.last.IsZero() || at.After(b.last) {
			b.last = at
		}
		version := dayVersion{r.Day, r.DayGeneration, r.Segment}
		span, ok := b.firstByDay[version]
		if !ok {
			span = sourceSpan{first: at, firstOffset: r.Offset, lastOffset: r.Offset}
		} else {
			if at.Before(span.first) {
				span.first = at
			}
			span.firstOffset = min(span.firstOffset, r.Offset)
			span.lastOffset = max(span.lastOffset, r.Offset)
		}
		b.firstByDay[version] = span
	}
	return b
}

func (b *block) fill(rows []ledgerapi.Summary) error {
	data, ends, err := encodeRows(rows)
	if err != nil {
		return err
	}
	calls, err := projectCalls(rows, true)
	if err != nil {
		return err
	}
	b.data, b.ends, b.calls = data, ends, calls
	var perr error
	if b.facts, perr = project(rows); perr != nil {
		slog.Warn("ledger: block stored without event projection", "rows", len(rows), "err", perr)
	}
	return nil
}

func encodeRows(rows []ledgerapi.Summary) ([]byte, []uint32, error) {
	var data bytes.Buffer
	data.WriteByte('[')
	enc := json.NewEncoder(&data)
	ends := make([]uint32, len(rows))
	var row ledgerapi.Summary
	for i := range rows {
		row = rows[i]
		row.Cost = nil
		if err := enc.Encode(&row); err != nil {
			return nil, nil, fmt.Errorf("ledger: encode index block: %w", err)
		}
		n := data.Len() - 1
		if n < 0 || n > math.MaxUint32 {
			return nil, nil, errors.New("ledger: encode index block: over 4 GiB")
		}
		ends[i] = uint32(n)
		data.Bytes()[n] = ','
	}
	if len(rows) == 0 {
		data.WriteByte(']')
	} else {
		data.Bytes()[data.Len()-1] = ']'
	}
	var out bytes.Buffer
	w, err := borrowFlate()
	if err != nil {
		return nil, nil, fmt.Errorf("ledger: create index compressor: %w", err)
	}
	w.Reset(&out)
	_, err = w.Write(data.Bytes())
	if err = errorsJoinClose(err, w); err != nil {
		return nil, nil, err
	}
	returnFlate(w)
	return out.Bytes(), ends, nil
}

func errorsJoinClose(err error, c io.Closer) error {
	cerr := c.Close()
	if err != nil {
		return fmt.Errorf("ledger: write compressed index: %w", err)
	}
	if cerr != nil {
		return fmt.Errorf("ledger: close compressed index: %w", cerr)
	}
	return nil
}

var errNoCallFacts = errors.New("ledger: index block packed without call facts")

func (b *block) callFacts() (*callFacts, error) {
	if b.calls == nil {
		return nil, errNoCallFacts
	}
	return b.calls, nil
}

func (b *block) rowsAt(ords []int) ([]ledgerapi.Summary, error) {
	if b.ends == nil {
		return nil, errNoCallFacts
	}
	need := uint32(0)
	for _, o := range ords {
		need = max(need, b.ends[o])
	}
	r := flate.NewReader(bytes.NewReader(b.data))
	buf := make([]byte, need)
	_, err := io.ReadFull(r, buf)
	if err = errorsJoinClose(err, r); err != nil {
		return nil, fmt.Errorf("ledger: decode index block: %w", err)
	}
	out := make([]ledgerapi.Summary, len(ords))
	for k, o := range ords {
		start := uint32(1)
		if o > 0 {
			start = b.ends[o-1] + 1
		}
		if err := json.Unmarshal(buf[start:b.ends[o]], &out[k]); err != nil {
			return nil, fmt.Errorf("ledger: decode index row: %w", err)
		}
	}
	return out, nil
}

type indexState struct {
	blocks            []*block
	tail              []ledgerapi.Summary
	event             *eventIndex
	dates             map[string]dayState
	callFloor         time.Time
	calls             int
	callsTrimmed      bool
	callsTrimmedCount uint64
	skippedLines      uint64
	indexMaxCalls     int
	indexMaxMiB       int
	ready, poisoned   bool
	failures, warns   uint64
	panicDetail       string
	dirty             bool
	last              *snapshot
	version           uint64
	packer            *replayPool
}

func newIndexState(c config, dates map[string]dayState) *indexState {
	x := &indexState{dates: dates, indexMaxCalls: c.IndexMaxCalls, indexMaxMiB: c.IndexMaxMiB, dirty: true}
	x.event = newEventIndex(c, x.fail)
	return x
}

func historyDefect(h *indexState) error {
	if h.event.defect {
		return errEventHistoryDefect
	}
	return nil
}

func (x *indexState) fail(warn bool) {
	x.failures++
	if warn {
		x.warns++
	}
}

func (x *indexState) warning() *warnNote {
	if x.warns == 0 {
		return nil
	}
	return &warnNote{operation: "maintenance", failures: x.warns}
}

func (x *indexState) poison() {
	x.poisoned, x.ready, x.dirty = true, false, true
	x.fail(true)
}

func (x *indexState) apply(it *item) error {
	x.event.origin = originActive
	var err error
	switch it.kind {
	case itemEntry:
		x.applyEntry(it)
	case itemDay:
		x.applyDay(it)
	case itemHot:
		x.indexMaxCalls, x.indexMaxMiB = it.cfg.IndexMaxCalls, it.cfg.IndexMaxMiB
		x.trim()
		x.event.hot(it.cfg.IndexMaxEventsMiB)
		x.dirty = true
	case itemReset:
		x.reset()
	case itemInstall:
		err = x.install(it)
	}
	if x.event.defect && !x.poisoned {
		x.poison()
		return errEventDefectCounted
	}
	return err
}

func (x *indexState) applyEntry(it *item) {
	if current, ok := x.dates[it.day]; !ok || current.generation != it.state.generation {
		x.dates[it.day] = it.state
	}
	if it.summary != nil {
		x.tail = append(x.tail, *it.summary)
		x.calls++
		if len(x.tail) == 512 && x.packer != nil {
			x.blocks = append(x.blocks, x.packer.pack(x.tail))
			x.tail = nil
		} else if len(x.tail) == 512 {
			b, err := pack(x.tail)
			if err != nil {
				x.ready = false
				x.fail(false)
			} else {
				x.blocks = append(x.blocks, b)
				x.tail = nil
			}
		}
	} else if !x.poisoned {
		x.event.add(it.event)
	}
	x.trim()
	x.dirty = true
}

func (x *indexState) applyDay(it *item) {
	if it.drop {
		delete(x.dates, it.day)
	} else {
		x.dates[it.day] = it.state
	}
	x.prune()
}

func (x *indexState) reset() {
	x.blocks, x.tail = nil, nil
	x.event.reset()
	x.calls, x.skippedLines = 0, 0
	x.callsTrimmed, x.callsTrimmedCount = false, 0
	x.callFloor = time.Time{}
	x.dates = map[string]dayState{}
	x.ready = false
	x.poisoned = false
	x.panicDetail = ""
	x.dirty = true
}

func (x *indexState) install(it *item) error {
	if x.poisoned {
		return errors.New("ledger: index is poisoned")
	}
	h := it.history
	if err := historyDefect(h); err != nil {
		return err
	}
	rows := append(slices.Clone(h.tail), x.tail...)
	slices.SortStableFunc(rows, func(a, b ledgerapi.Summary) int { return a.Record.At.Compare(b.Record.At) })
	if len(rows) >= 512 {
		b, err := pack(rows[:512])
		if err != nil {
			return fmt.Errorf("ledger: encode merged index block: %w", err)
		}
		h.blocks = append(h.blocks, b)
		rows = rows[512:]
	}
	x.blocks = append(x.blocks, h.blocks...)
	x.tail = slices.Clone(rows)
	x.calls += h.calls
	x.event.install(h.event)
	x.skippedLines += h.skippedLines
	x.failures += h.failures
	x.callsTrimmedCount += h.callsTrimmedCount
	x.callsTrimmed = x.callsTrimmed || h.callsTrimmed || x.callsTrimmedCount > 0
	x.callFloor = maxTime(x.callFloor, h.callFloor)
	for day, state := range it.dates {
		x.dates[day] = state
	}
	x.trim()
	x.ready = true
	x.dirty = true
	return nil
}

func scanLine(b []byte, day string, off int64, segment int, state dayState) *item {
	var e envelope
	if json.Unmarshal(b, &e) != nil || e.Version != 1 || !validRecord(e.Record) {
		return nil
	}
	loc := ledgerapi.Summary{Day: day, Offset: off, Segment: segment, DayGeneration: state.generation, Cost: e.Cost.callCost(e.Record)}
	return deriveEntry(e.Record, loc, state)
}

func consumeReplay(x *indexState, r *replayRun) (results []replayResult, err error) {
	defer func() {
		if ferr := r.finish(); err == nil {
			err = ferr
		}
		if err != nil {
			results = nil
		}
	}()
	return applyReplay(x, r)
}

func applyReplay(x *indexState, r *replayRun) ([]replayResult, error) {
	if x.indexMaxMiB == 0 {
		x.packer = r.pool
	}
	defer func() { x.packer = nil }()
	results := make([]replayResult, 0, len(r.days))
	for i, d := range r.days {
		r.advance(i, x.dates)
		packed := false
		for step := range r.feeds[i] {
			if b := step.batch; b != nil {
				<-b.done
				if b.panicked != nil {
					return nil, replayPanic{b.panicked}
				}
				for _, it := range b.items {
					if it == nil {
						x.skippedLines++
					} else {
						x.applyEntry(it)
					}
				}
				continue
			}
			e := step.end
			if e.panicked != nil {
				return nil, replayPanic{e.panicked}
			}
			err := e.err
			if err == nil {
				err = historyDefect(x)
			}
			if err != nil {
				return nil, err
			}
			if e.packed {
				packed = true
				results = append(results, replayResult{day: d.day, unpackedSize: e.unpacked, marker: e.marker})
			}
		}
		if err := r.ctx.Err(); err != nil || !packed {
			return nil, fmt.Errorf("ledger: scan cancelled: %w", cmp.Or(err, context.Canceled))
		}
	}
	return results, nil
}

func (x *indexState) trim() {
	if x.calls > x.indexMaxCalls {
		slices.SortStableFunc(x.blocks, func(a, b *block) int { return a.last.Compare(b.last) })
		for x.calls > x.indexMaxCalls {
			if len(x.blocks) == 0 {
				for _, r := range x.tail {
					x.advanceFloor(r.Record.At)
				}
				x.dropCalls(len(x.tail))
				x.tail = nil
				break
			}
			if len(x.tail) > 0 {
				latest := x.tail[0].Record.At
				for _, r := range x.tail {
					if r.Record.At.After(latest) {
						latest = r.Record.At
					}
				}
				if latest.Before(x.blocks[0].last) {
					x.advanceFloor(latest)
					x.dropCalls(len(x.tail))
					x.tail = nil
					continue
				}
			}
			x.advanceFloor(x.blocks[0].last)
			x.dropCalls(x.blocks[0].count)
			x.blocks = x.blocks[1:]
		}
	}
	if x.indexMaxMiB > 0 {
		maxBytes := int64(x.indexMaxMiB) << 20
		var total int64
		for _, b := range x.blocks {
			total += int64(len(b.data))
		}
		if total > maxBytes {
			slices.SortStableFunc(x.blocks, func(a, b *block) int { return a.last.Compare(b.last) })
			for total > maxBytes && len(x.blocks) > 0 {
				b := x.blocks[0]
				if int64(len(b.data)) > maxBytes {
					x.fail(true)
				}
				x.advanceFloor(b.last)
				x.dropCalls(b.count)
				total -= int64(len(b.data))
				x.blocks = x.blocks[1:]
			}
		}
	}
}

func (x *indexState) prune() {
	v := snapshot{days: x.dates, floor: x.callFloor}
	x.blocks = slices.DeleteFunc(x.blocks, func(b *block) bool {
		for version, span := range b.firstByDay {
			if v.retained(version.day, version.generation, version.segment, span.lastOffset) {
				return false
			}
		}
		x.calls -= b.count
		return true
	})
	before := len(x.tail)
	x.tail = slices.DeleteFunc(x.tail, func(r ledgerapi.Summary) bool { return !v.visible(r) })
	x.calls -= before - len(x.tail)
	x.event.prune(v.retained)
	x.dirty = true
}

func (x *indexState) dropCalls(n int) {
	if n <= 0 {
		return
	}
	x.calls -= n
	x.callsTrimmed = true
	x.callsTrimmedCount += uint64(n)
}

func (x *indexState) advanceFloor(at time.Time) {
	if next := at.Add(time.Nanosecond); next.After(x.callFloor) {
		x.callFloor = next
	}
}

func panicDiagnostic(r any) string {
	var pcs [32]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs[:])])
	panicking := false
	for {
		frame, more := frames.Next()
		if panicking && !strings.HasPrefix(frame.Function, "runtime.") {
			return fmt.Sprintf("%T at %s", r, frame.Function)
		}
		panicking = panicking || frame.Function == "runtime.gopanic"
		if !more {
			return fmt.Sprintf("%T", r)
		}
	}
}

func (x *indexState) degrade(detail string) snapshot {
	x.panicDetail = detail
	x.blocks, x.tail = nil, nil
	x.event.clear()
	x.calls, x.skippedLines = 0, 0
	x.dates = map[string]dayState{}
	x.poison()
	x.version++
	snap := snapshot{version: x.version, status: ledgerapi.Status{Ready: false}}
	x.last, x.dirty = &snap, false
	return snap
}

func (x *indexState) freeze() (snap snapshot) {
	defer func() {
		if r := recover(); r != nil {
			snap = x.degrade(panicDiagnostic(r))
		}
	}()
	if x.last != nil && !x.dirty {
		return *x.last
	}
	x.version++
	snap = snapshot{blocks: slices.Clone(x.blocks), tail: slices.Clone(x.tail), days: cloneDates(x.dates), floor: x.callFloor, version: x.version}
	events, err := x.event.view(snap.retained)
	if err != nil {
		return x.degrade("event block decode")
	}
	snap.events = events
	snap.status = ledgerapi.Status{Ready: x.ready, Calls: x.calls, Events: x.event.count(), SkippedLines: x.skippedLines, CallsTrimmed: x.callsTrimmed, CallsTrimmedCount: x.callsTrimmedCount, EventsTrimmed: x.event.trimmed, EventsTrimmedCount: x.event.trimmedCount, EventIndexBytes: x.event.bytes(), EventFloor: x.event.floor.at}
	for day := range x.dates {
		if snap.status.FirstDay == "" || day < snap.status.FirstDay {
			snap.status.FirstDay = day
		}
		if day > snap.status.LastDay {
			snap.status.LastDay = day
		}
	}
	for _, b := range snap.blocks {
		snap.status.IndexBytes += len(b.data)
	}
	x.last, x.dirty = &snap, false
	return snap
}

func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

func (v snapshot) retained(day string, generation uint64, segment int, offset int64) bool {
	current, ok := v.days[day]
	if segment >= 0 {
		offset += current.bases[segment]
	}
	return ok && current.generation == generation && offset >= current.first
}

func (v snapshot) visible(r ledgerapi.Summary) bool {
	return v.retained(r.Day, r.DayGeneration, r.Segment, r.Offset) && !r.Record.At.Before(v.floor)
}

func inWindow(at time.Time, w ledgerapi.Window) bool {
	return (w.From.IsZero() || !at.Before(w.From)) && (w.Until.IsZero() || at.Before(w.Until))
}

type callPart struct {
	f     *callFacts
	blk   int
	gates []int64
}

func (v snapshot) callRefs(w ledgerapi.Window) (iter.Seq[callView], error) {
	var parts []callPart
	for bi, b := range v.blocks {
		if (!w.From.IsZero() && b.last.Before(w.From)) || (!w.Until.IsZero() && !b.first.Before(w.Until)) {
			continue
		}
		f, err := b.callFacts()
		if err != nil {
			return nil, err
		}
		parts = append(parts, callPart{f: f, blk: bi, gates: v.gates(f)})
	}
	tail, err := projectCalls(v.tail, false)
	if err != nil {
		return nil, err
	}
	parts = append(parts, callPart{f: tail, blk: -1, gates: v.gates(tail)})
	return func(yield func(callView) bool) {
		for _, p := range parts {
			for i := range p.f.rows {
				r := &p.f.rows[i]
				if r.offset < p.gates[p.f.shapes[r.shape].version] {
					continue
				}
				if c := p.f.view(i, p.blk); !c.at().Before(v.floor) && inWindow(c.at(), w) && !yield(c) {
					return
				}
			}
		}
	}, nil
}

func (v snapshot) gates(f *callFacts) []int64 {
	out := make([]int64, len(f.versions))
	for k, ver := range f.versions {
		out[k] = math.MaxInt64
		if current, ok := v.days[ver.day]; ok && current.generation == ver.generation {
			out[k] = current.first
			if ver.segment >= 0 {
				out[k] -= current.bases[ver.segment]
			}
		}
	}
	return out
}

func (v snapshot) materialize(calls []callView) ([]ledgerapi.Summary, error) {
	out := make([]ledgerapi.Summary, len(calls))
	byBlock := map[int][]int{}
	for k, c := range calls {
		if c.blk < 0 {
			out[k] = v.tail[c.i]
			continue
		}
		byBlock[c.blk] = append(byBlock[c.blk], k)
	}
	for blk, places := range byBlock {
		ords := make([]int, len(places))
		for j, k := range places {
			ords[j] = calls[k].i
		}
		rows, err := v.blocks[blk].rowsAt(ords)
		if err != nil {
			return nil, err
		}
		if m := v.events.meter; m != nil {
			m.callRows.Add(uint64(len(ords)))
		}
		for j, k := range places {
			out[k] = rows[j]
		}
	}
	for k, c := range calls {
		out[k].Cost = c.callCost(out[k].Record.Call.Attempts)
	}
	return out, nil
}
