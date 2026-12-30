package ledger

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

var (
	errLeaderLeft     = errors.New("ledger: query leader left before computing")
	errLeaderPanicked = errors.New("ledger: query leader panicked")
)

type flight struct {
	done chan struct{}
	data []byte
	err  error
}

func (s *store) Query(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
	if err := ctx.Err(); err != nil {
		return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", err)
	}
	if err := validateQuery(q); err != nil {
		return ledgerapi.Result{}, err
	}
	if q.Filter.KeyIDs != nil && *q.Filter.KeyIDs == nil {
		q.Filter.KeyIDs = &[]string{}
	}
	if qctx.EventConfig != nil {
		if err := qctx.EventConfig.Validate(); err != nil {
			return ledgerapi.Result{}, fmt.Errorf("ledger: %w", err)
		}
	}
	if q.WithEvents || slices.Contains(poolKinds, q.Kind) {
		if q.WithEvents {
			return s.poolFilter(ctx, qctx, q)
		}
		return s.poolQuery(ctx, qctx, q)
	}
	if qctx.Bypass() {
		return s.bypass(ctx, q)
	}
	keyData, err := json.Marshal(q)
	if err != nil {
		return ledgerapi.Result{}, fmt.Errorf("ledger: encode query: %w", err)
	}
	snap, err := s.barrier(ctx, false, false)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	key := strconv.FormatUint(snap.version, 10) + string(keyData)
	s.mu.Lock()
	if data, ok := s.cache[key]; ok && q.Kind != "status" {
		s.mu.Unlock()
		return s.decodeOverlay(data)
	}
	if f := s.flights[key]; f != nil {
		s.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", ctx.Err())
		}
		if err := ctx.Err(); err != nil {
			return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", err)
		}
		if errors.Is(f.err, errLeaderLeft) {
			return s.Query(ctx, qctx, q)
		}
		if f.err != nil {
			return ledgerapi.Result{}, f.err
		}
		return s.decodeOverlay(f.data)
	}
	f := &flight{done: make(chan struct{})}
	s.flights[key] = f
	s.mu.Unlock()
	data, err := s.lead(ctx, q, snap, key, f)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", err)
	}
	return s.decodeOverlay(data)
}

func (s *store) lead(ctx context.Context, q ledgerapi.Request, snap snapshot, key string, f *flight) ([]byte, error) {
	f.err = errLeaderPanicked
	defer func() {
		s.mu.Lock()
		if f.err == nil && s.cacheVersion == snap.version && q.Kind != "status" {
			if len(s.cache) >= 16 {
				clear(s.cache)
			}
			s.cache[key] = f.data
		}
		delete(s.flights, key)
		close(f.done)
		s.mu.Unlock()
	}()
	leave, err := s.enter(ctx)
	if err != nil {
		f.err = errLeaderLeft
		return nil, err
	}
	defer leave()
	f.data, f.err = s.encoded(q, snap)
	return f.data, f.err
}

func (s *store) bypass(ctx context.Context, q ledgerapi.Request) (ledgerapi.Result, error) {
	snap, err := s.barrier(ctx, false, false)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	data, err := s.encodedInSlot(ctx, q, snap)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", err)
	}
	return s.decodeOverlay(data)
}

func (s *store) encodedInSlot(ctx context.Context, q ledgerapi.Request, snap snapshot) ([]byte, error) {
	leave, err := s.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	return s.encoded(q, snap)
}

func (s *store) enter(ctx context.Context) (func(), error) {
	select {
	case s.gate <- struct{}{}:
		return func() { <-s.gate }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("ledger: query: %w", ctx.Err())
	}
}

func (s *store) spare() (func(), bool) {
	select {
	case s.gate <- struct{}{}:
		return func() { <-s.gate }, true
	default:
		return nil, false
	}
}

func (s *store) encoded(q ledgerapi.Request, snap snapshot) ([]byte, error) {
	result, err := s.compute(q, snap)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("ledger: encode query result: %w", err)
	}
	return data, nil
}

func (s *store) decodeOverlay(data []byte) (ledgerapi.Result, error) {
	out, err := decodeResult(data)
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	out.Status.WriteFailures = s.writeFailures
	out.Status.MaintenanceFailures = s.maintenanceFailures
	s.mu.Unlock()
	return out, nil
}

func decodeResult(data []byte) (ledgerapi.Result, error) {
	var out ledgerapi.Result
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("ledger: decode query result: %w", err)
	}
	return out, nil
}

func validateQuery(q ledgerapi.Request) error {
	if !slices.Contains(slices.Concat([]string{"calls", "call", "stats", "events", "status"}, poolKinds), q.Kind) {
		return errors.New("ledger: unknown query kind")
	}
	if q.Offset < 0 || q.Limit < 0 {
		return errors.New("ledger: negative pagination")
	}
	if !q.Window.From.IsZero() && !q.Window.Until.IsZero() && q.Window.From.After(q.Window.Until) {
		return errors.New("ledger: inverted time window")
	}
	if !slices.Contains([]string{"", "start", "end", "id", "duration", "attempts", "status", "project", "model", "usage", ledgerapi.SortCost, ledgerapi.SortListCost}, q.Sort) {
		return errors.New("ledger: unsupported sort field")
	}
	if (q.Sort == "usage") != (q.Measure != "") {
		return errors.New("ledger: usage sort and measure must be given together")
	}
	if !slices.Contains([]string{"", "project", "declared_project", "key_id", "session", "model", "policy", "policy_source", "outcome", "code", "account", "adapter", "category", "candidate_model", "wait_account"}, q.Dimension) {
		return errors.New("ledger: unsupported grouping dimension")
	}
	if q.Kind == "call" && q.CallID == "" {
		return errors.New("ledger: call ID is required")
	}
	if !q.WithEvents && (q.Filter.Event != "" || q.Filter.EventImpact != "") {
		return errors.New("ledger: event filters need event derivation")
	}
	if ids := q.Filter.KeyIDs; ids != nil {
		if q.Kind != "calls" && q.Kind != "stats" {
			return errors.New("ledger: a key set filters only calls and stats")
		}
		if !slices.IsSorted(*ids) {
			return errors.New("ledger: key set is not sorted")
		}
	}
	return nil
}

func (s *store) compute(q ledgerapi.Request, v snapshot) (ledgerapi.Result, error) {
	return s.computeFrom(q, v, v.callRefs)
}

type callSource func(ledgerapi.Window) (iter.Seq[callView], error)

func (s *store) computeFrom(q ledgerapi.Request, v snapshot, source callSource) (ledgerapi.Result, error) {
	out := ledgerapi.Result{Status: v.status}
	first, err := v.callEarliest()
	if err != nil {
		return out, err
	}
	eventFirst := v.events.earliest()
	out.Status.Earliest = first
	if out.Status.Earliest.IsZero() || (!eventFirst.IsZero() && eventFirst.Before(out.Status.Earliest)) {
		out.Status.Earliest = eventFirst
	}
	if q.Kind == "status" {
		return out, nil
	}
	if !v.status.Ready {
		return out, ledgerapi.ErrNotReady
	}
	if q.Kind == "events" {
		out.Window = clipWindow(q.Window, eventFirst)
		events, err := v.readEvents(out.Window, q.Filter.Account)
		if err != nil {
			s.failure(true)
			return out, err
		}
		out.Events = events
		slices.SortStableFunc(out.Events, func(a, b contract.Record) int {
			c := a.At.Compare(b.At)
			if c == 0 && a.AccountChange != nil && b.AccountChange != nil {
				return compareUint(a.AccountChange.Order, b.AccountChange.Order)
			}
			return c
		})
		out.Total = len(out.Events)
		return out, nil
	}
	out.Window = clipWindow(q.Window, maxTime(first, v.floor))
	searchWindow := out.Window
	if q.Kind == "call" {
		searchWindow = ledgerapi.Window{}
	}
	rows, err := source(searchWindow)
	if err != nil {
		return out, err
	}
	if q.Kind == "call" {
		if chosen := chooseCall(rows, q); chosen != nil {
			calls, err := v.materialize(chosen)
			if err != nil {
				return out, err
			}
			line, err := s.readFull(calls[0])
			if err != nil {
				return out, err
			}
			out.Record, out.Cost = &line.Record, line.Cost.callCost(line.Record)
			out.Calls = calls
		}
		return out, nil
	}
	rows = matchCalls(rows, q)
	if q.Kind == "stats" {
		out.Total, out.Overall, out.Groups, out.BucketWidth = statistics(rows, q.Dimension, out.Window, q.Filter.WhileFull, q.Currency, s.spare)
		if out.Overall.Cost != nil && out.Overall.Cost.Capped {
			s.countCost(&s.costTotalsCapped, "ledger: cost total capped at the highest amount")
		}
		return out, nil
	}
	total, page := pageCalls(rows, q)
	out.Total = total
	calls, err := v.materialize(page)
	if err != nil {
		return out, err
	}
	out.Calls = calls
	return out, nil
}

func matchCalls(rows iter.Seq[callView], q ledgerapi.Request) iter.Seq[callView] {
	cut := q.UntilGiven && q.Window.Until.IsZero()
	return func(yield func(callView) bool) {
		costs := newCostReader(q.Currency)
		for r := range rows {
			if cut && !r.at().Before(q.Window.Until) || !matches(r, q.Filter, costs) {
				continue
			}
			if !yield(r) {
				return
			}
		}
	}
}

type pageItem struct {
	v    callView
	seq  int
	key  int64
	use  float64
	null bool
}

func pageKey(r callView, field string) int64 {
	switch field {
	case "start":
		return r.r.start
	case "duration":
		return int64(r.at().Sub(r.start()))
	case "attempts":
		return r.c.attempts
	case "status":
		return r.c.status
	}
	return r.r.at
}

func costKey(a pricingapi.Amount) (key int64, null bool) { return a.Micros, !a.Known }

func pageCalls(rows iter.Seq[callView], q ledgerapi.Request) (int, []callView) {
	limit := q.Limit
	if limit == 0 {
		limit = 100
	}
	limit = min(limit, 500)
	keep := limit
	if q.Offset > 0 {
		keep = q.Offset + min(limit, math.MaxInt-q.Offset)
	}
	before := func(a, b *pageItem) bool {
		if a.null != b.null {
			return b.null
		}
		c := comparePage(a, b, q.Sort)
		if c == 0 {
			c = cmp.Compare(a.v.c.process, b.v.c.process)
			if c == 0 {
				c = bytes.Compare(a.v.id(), b.v.id())
			}
		}
		if q.Desc {
			c = -c
		}
		return c < 0 || c == 0 && a.seq < b.seq
	}
	var kept []pageItem
	total := 0
	costs := newCostReader(q.Currency)
	for r := range rows {
		item := pageItem{v: r, seq: total, key: pageKey(r, q.Sort)}
		total++
		switch q.Sort {
		case "usage":
			item.use = r.usageValue(q.Measure)
		case ledgerapi.SortCost:
			item.key, item.null = costKey(costs.whole(r).Cost)
		case ledgerapi.SortListCost:
			item.key, item.null = costKey(costs.whole(r).ListCost)
		}
		if len(kept) < keep {
			kept = append(kept, item)
			for k := len(kept) - 1; k > 0; {
				up := (k - 1) / 2
				if !before(&kept[up], &kept[k]) {
					break
				}
				kept[up], kept[k] = kept[k], kept[up]
				k = up
			}
			continue
		}
		if keep == 0 || !before(&item, &kept[0]) {
			continue
		}
		kept[0] = item
		for k := 0; ; {
			worst, l, r := k, 2*k+1, 2*k+2
			if l < len(kept) && before(&kept[worst], &kept[l]) {
				worst = l
			}
			if r < len(kept) && before(&kept[worst], &kept[r]) {
				worst = r
			}
			if worst == k {
				break
			}
			kept[k], kept[worst] = kept[worst], kept[k]
			k = worst
		}
	}
	slices.SortFunc(kept, func(a, b pageItem) int {
		if before(&a, &b) {
			return -1
		}
		return 1
	})
	page := make([]callView, 0, max(0, len(kept)-q.Offset))
	for _, item := range kept[min(q.Offset, len(kept)):] {
		page = append(page, item.v)
	}
	return total, page
}

func chooseCall(rows iter.Seq[callView], q ledgerapi.Request) []callView {
	var chosen []callView
	for r := range rows {
		if !r.idIs(q.CallID) || ((q.ProcessGiven || !q.ProcessStart.IsZero()) && !r.process().Equal(q.ProcessStart)) {
			continue
		}
		if chosen == nil || r.process().After(chosen[0].process()) {
			chosen = []callView{r}
		}
	}
	return chosen
}

func clipWindow(w ledgerapi.Window, first time.Time) ledgerapi.Window {
	if !first.IsZero() && (w.From.IsZero() || w.From.Before(first)) {
		w.From = first
	}
	return w
}

func (v snapshot) callEarliest() (time.Time, error) {
	var first time.Time
	note := func(t time.Time) {
		if !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	for _, b := range v.blocks {
		partial := false
		for version, span := range b.firstByDay {
			if !v.retained(version.day, version.generation, version.segment, span.lastOffset) || b.last.Before(v.floor) {
				continue
			}
			if v.retained(version.day, version.generation, version.segment, span.firstOffset) && !span.first.Before(v.floor) {
				note(span.first)
			} else {
				partial = true
			}
		}
		if partial {
			f, err := b.callFacts()
			if err != nil {
				return time.Time{}, err
			}
			for i := range f.rows {
				if c := f.view(i, 0); v.viewVisible(c) {
					note(c.at())
				}
			}
		}
	}
	for _, r := range v.tail {
		if v.visible(r) {
			note(r.Record.At)
		}
	}
	return first, nil
}

func compareUint(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func compareInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func comparePage(a, b *pageItem, field string) int {
	switch field {
	case "id":
		return bytes.Compare(a.v.id(), b.v.id())
	case "project":
		return strings.Compare(a.v.s(a.v.c.project), b.v.s(b.v.c.project))
	case "model":
		return strings.Compare(a.v.s(a.v.c.model), b.v.s(b.v.c.model))
	case "usage":
		return cmp.Compare(a.use, b.use)
	}
	return cmp.Compare(a.key, b.key)
}

func same(want, got string) bool        { return want == "" || want == got }
func boolean(want *bool, got bool) bool { return want == nil || *want == got }

func sameModel(want, got string) bool {
	return want == "" || modelkey.Key(want) == modelkey.Key(got)
}

func markBit(name string) uint8 {
	switch contract.FailureMark(name) {
	case contract.MarkPushback:
		return contract.MarkBitPushback
	case contract.MarkUnreached:
		return contract.MarkBitUnreached
	case contract.MarkSkipAdapter:
		return contract.MarkBitSkipAdapter
	case contract.MarkEmptyReply:
		return contract.MarkBitEmptyReply
	case contract.MarkRefused:
		return contract.MarkBitRefused
	}
	return 0
}

func attemptMatches(f ledgerapi.Filter, v callView, a *callAttempt) bool {
	return same(f.Account, v.s(v.try(a).account)) && same(f.Adapter, v.s(v.try(a).adapter)) && sameModel(f.CandidateModel, v.s(v.try(a).model)) && same(f.Category, v.s(v.try(a).category)) && same(f.Admission, v.s(v.try(a).admission)) && (f.UpstreamStatus == 0 || f.UpstreamStatus == int(v.try(a).status)) && (f.Mark == "" || slices.ContainsFunc(v.marks(a), func(i uint32) bool { return v.s(i) == f.Mark }))
}

func anyAttempt(v callView, ok func(*callAttempt) bool) bool {
	attempts := v.attemptList()
	for k := range attempts {
		if ok(&attempts[k]) {
			return true
		}
	}
	return false
}

func bucketMatches(f ledgerapi.Filter, b contract.AttemptBucket) bool {
	return same(f.Account, b.Account) && same(f.Adapter, b.Adapter) && sameModel(f.CandidateModel, b.Model) && same(f.Category, string(b.Category)) && same(f.Admission, string(b.Admission)) && (f.UpstreamStatus == 0 || f.UpstreamStatus == b.Status) && (f.Mark == "" || b.Marks&markBit(f.Mark) != 0)
}

func missingOr(none bool, want, got string) bool {
	if none {
		return got == "" || got == "none"
	}
	return same(want, got)
}

func inKeySet(ids *[]string, key string) bool {
	if ids == nil {
		return true
	}
	_, found := slices.BinarySearch(*ids, key)
	return found
}

func omittedMatches(v callView, f ledgerapi.Filter) bool {
	if f.CandidateModel != "" || f.Category != "" || f.Mark != "" || f.Admission != "" || f.UpstreamStatus != 0 {
		return false
	}
	return slices.ContainsFunc(v.omittedCosts(), func(o omittedCost) bool { return same(f.Account, v.s(o.account)) && same(f.Adapter, v.s(o.adapter)) })
}

func matches(v callView, f ledgerapi.Filter, costs *costReader) bool {
	r, c := v.r, v.c
	if !missingOr(f.ProjectNone, f.Project, v.s(c.project)) || !missingOr(f.DeclaredProjectNone, f.DeclaredProject, v.s(c.declared)) || !same(f.KeyID, v.s(c.key)) || !inKeySet(f.KeyIDs, v.s(c.key)) || !same(f.Session, v.s(r.session)) || !sameModel(f.Model, v.s(c.model)) || !same(f.Policy, v.s(c.policy)) || !same(f.PolicySource, v.s(c.policySource)) || !same(f.DeadlineSource, v.s(c.deadline)) || !same(f.CallKind, v.s(c.kind)) || !same(f.Protocol, v.s(c.protocol)) || !same(f.Ingress, v.s(c.ingress)) || !same(f.Outcome, v.s(c.outcome)) || !same(f.Reason, v.s(c.reason)) || !same(f.Code, v.s(c.code)) || !same(f.Stop, v.s(c.stop)) || (f.CallID != "" && !v.idIs(f.CallID)) || (f.Status != 0 && f.Status != int(c.status)) || !boolean(f.Stream, v.flag(callStream)) || !boolean(f.CacheHit, v.flag(callCacheHit)) || !boolean(f.DirectKey, v.flag(callDirectKey)) || !boolean(f.Switched, v.flag(callSwitched)) || !boolean(f.CodeMissing, v.s(c.code) == "") {
		return false
	}
	if !boolean(f.FailedAttempts, c.failed > 0) || !boolean(f.Queued, r.queuedNS/int64(time.Millisecond) > 0) || !boolean(f.Waited, r.waitedNS/int64(time.Millisecond) > 0) {
		return false
	}
	if f.Segment != "" && f.Segment != v.segment() {
		return false
	}
	buckets := v.buckets()
	if f.SkipReason != "" && !slices.ContainsFunc(v.skipReasons(), func(i uint32) bool { return v.s(i) == f.SkipReason }) {
		if buckets == nil || !slices.ContainsFunc(buckets.Skips.Buckets, func(b contract.SkipBucket) bool { return string(b.Reason) == f.SkipReason }) {
			return false
		}
	}
	if f.Account != "" || f.Adapter != "" || f.CandidateModel != "" || f.Category != "" || f.Mark != "" || f.Admission != "" || f.UpstreamStatus != 0 {
		if !anyAttempt(v, func(a *callAttempt) bool { return attemptMatches(f, v, a) }) && (costs == nil || !omittedMatches(v, f)) {
			if buckets == nil || !slices.ContainsFunc(buckets.Attempts.Buckets, func(b contract.AttemptBucket) bool { return bucketMatches(f, b) }) {
				return false
			}
		}
	}
	if f.PricingStatus == "" && f.CostMissing == nil && f.ListUnpriced == nil {
		return true
	}
	return costs.whole(v).Matches(f.PricingStatus, f.CostMissing, f.ListUnpriced)
}

func (s *store) readFull(loc ledgerapi.Summary) (out envelope, err error) {
	s.diskMu.RLock()
	defer s.diskMu.RUnlock()
	s.ioMu.Lock()
	d := s.days[loc.Day]
	if d == nil || d.incarnation != loc.DayGeneration {
		s.ioMu.Unlock()
		return envelope{}, fmt.Errorf("ledger: record date: %w", ledgerapi.ErrRecordRemoved)
	}
	offset := loc.Offset
	if loc.Segment >= 0 {
		offset += d.bases[loc.Segment]
	}
	if offset < d.archiveBase {
		s.ioMu.Unlock()
		return envelope{}, fmt.Errorf("ledger: record file: %w", ledgerapi.ErrRecordRemoved)
	}
	path := filepath.Join(s.dir, loc.Day+".jsonl")
	packed := offset < d.unpackedSize
	if packed {
		path += ".gz"
		offset -= d.archiveBase
	} else if offset < d.unpackedSize+d.pendingSize() {
		path = filepath.Join(s.dir, d.source)
		offset -= d.unpackedSize
	} else {
		offset -= d.unpackedSize + d.pendingSize()
	}
	s.ioMu.Unlock()
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		return envelope{}, fmt.Errorf("ledger: open full record: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	var line []byte
	if packed {
		line, err = packedLine(f, offset)
	} else if _, err = f.Seek(offset, io.SeekStart); err == nil {
		line, err = bufio.NewReader(f).ReadBytes('\n')
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return envelope{}, fmt.Errorf("ledger: read full record: %w", err)
	}
	var e envelope
	if err := json.Unmarshal(line, &e); err != nil {
		return envelope{}, fmt.Errorf("ledger: decode full record: %w", err)
	}
	if e.Version != 1 || !validRecord(e.Record) || e.Record.CallID != loc.Record.CallID || !e.Record.ProcessStart.Equal(loc.Record.ProcessStart) {
		return envelope{}, errors.New("ledger: full record does not match index")
	}
	return e, nil
}

func packedLine(input io.Reader, offset int64) ([]byte, error) {
	rd := bufio.NewReader(input)
	for {
		z, err := gzip.NewReader(rd)
		if err != nil {
			return nil, fmt.Errorf("ledger: read compressed member: %w", err)
		}
		z.Multistream(false)
		n, err := io.CopyN(io.Discard, z, offset)
		offset -= n
		if errors.Is(err, io.EOF) {
			if err := z.Close(); err != nil {
				return nil, fmt.Errorf("ledger: close compressed member: %w", err)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("ledger: seek compressed member: %w", errors.Join(err, z.Close()))
		}
		line, err := bufio.NewReader(z).ReadBytes('\n')
		cerr := z.Close()
		if cerr != nil {
			return nil, fmt.Errorf("ledger: close compressed member: %w", cerr)
		}
		if len(line) == 0 && errors.Is(err, io.EOF) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("ledger: read compressed line: %w", err)
		}
		return line, nil
	}
}
