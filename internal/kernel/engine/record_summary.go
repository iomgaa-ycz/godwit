package engine

import (
	"fmt"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const (
	DefaultDetailLimit = 64
	MinDetailLimit     = 2
	MaxDetailLimit     = 96
)

const (
	summaryBucketLimit = 32
	triggerRefLimit    = 16
	slowestLimit       = 16
	watchdogLimit      = 8
	summaryTextLimit   = 256
	summaryCauseLimit  = 128
)

func normalizeDetailLimit(n int) (int, error) {
	if n == 0 {
		return DefaultDetailLimit, nil
	}
	if n < MinDetailLimit || n > MaxDetailLimit || n%2 != 0 {
		return 0, fmt.Errorf("engine: records.detail_limit %d must be an even number from %d to %d", n, MinDetailLimit, MaxDetailLimit)
	}
	return n, nil
}

func (c *run) detailLimit() int {
	if n, err := normalizeDetailLimit(c.opts.DetailLimit); err == nil {
		return n
	}
	return DefaultDetailLimit
}

type attemptState struct {
	failedCounted   bool
	triggered       bool
	triggerRecorded bool
	omitted         bool
}

func (at *attempt) state() *attemptState {
	if at.flags == nil {
		at.flags = &attemptState{}
	}
	return at.flags
}

type callCounters struct {
	failed      int
	switches    int
	queuedNS    int64
	waitedNS    int64
	started     bool
	lastAccount string
}

func (n *callCounters) noteAttempt(account string) {
	if account == "" {
		return
	}
	if n.started && n.lastAccount != account {
		n.switches++
	}
	n.started, n.lastAccount = true, account
}

func (n *callCounters) noteVerdict(st *attemptState, failed bool) {
	if st.failedCounted == failed {
		return
	}
	st.failedCounted = failed
	if failed {
		n.failed++
		return
	}
	n.failed--
}

func (n *callCounters) noteWait(stage contract.WaitStage, d time.Duration) {
	switch stage {
	case contract.WaitAdmission, contract.WaitRPM, contract.WaitProject:
		n.queuedNS += int64(d)
	case contract.WaitRound, contract.WaitQuotaRestore, contract.WaitContinuation:
		n.waitedNS += int64(d)
	}
}

func clipText(s string, limit int) (string, bool) {
	out := redact.Text(s, limit)
	return out, out != s
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func later(a, b time.Time) time.Time {
	if a.IsZero() || b.After(a) {
		return b
	}
	return a
}

func marksBits(marks []contract.FailureMark) uint8 {
	var bits uint8
	for _, mark := range marks {
		switch mark {
		case contract.MarkPushback:
			bits |= contract.MarkBitPushback
		case contract.MarkUnreached:
			bits |= contract.MarkBitUnreached
		case contract.MarkSkipAdapter:
			bits |= contract.MarkBitSkipAdapter
		case contract.MarkEmptyReply:
			bits |= contract.MarkBitEmptyReply
		case contract.MarkRefused:
			bits |= contract.MarkBitRefused
		}
	}
	return bits
}

type callSummaries struct {
	attempts attemptSummarizer
	skips    skipSummarizer
	waits    waitSummarizer
}

func (s *callSummaries) export() contract.CallSummaries {
	return contract.CallSummaries{
		Version:  1,
		Attempts: s.attempts.export(),
		Skips:    s.skips.export(),
		Waits:    s.waits.export(),
	}
}

type attemptBucketKey struct {
	account, adapter, model string
	category                contract.Category
	admission               contract.AdmissionMode
	end                     contract.AttemptEnd
	stopReason              contract.StopReason
	marks                   uint8
	status                  int
}

func attemptKeyOf(b contract.AttemptBucket) attemptBucketKey {
	return attemptBucketKey{
		account: b.Account, adapter: b.Adapter, model: b.Model,
		category: b.Category, admission: b.Admission, end: b.End, stopReason: b.StopReason,
		marks: b.Marks, status: b.Status,
	}
}

type attemptSummarizer struct {
	buckets             []contract.AttemptBucket
	overflow            contract.AttemptOverflow
	triggers            []contract.TriggerRef
	triggerOverflow     int
	slowest             []contract.SlowCandidate
	slowestOverflow     int
	slowestDroppedMaxNS int64
	watchdog            []contract.SlowCandidate
	watchdogOverflow    int
}

func (s *attemptSummarizer) add(r contract.AttemptRecord) {
	account, cutAccount := clipText(r.Account, summaryTextLimit)
	adapter, cutAdapter := clipText(r.Adapter, summaryTextLimit)
	model, cutModel := clipText(r.Model, summaryTextLimit)
	truncated := cutAccount || cutAdapter || cutModel
	key := attemptBucketKey{
		account: account, adapter: adapter, model: model,
		category: r.Category, admission: r.Admission, end: r.End, stopReason: r.StopReason,
		marks: marksBits(r.Marks), status: r.Status,
	}
	if i := slices.IndexFunc(s.buckets, func(b contract.AttemptBucket) bool { return attemptKeyOf(b) == key }); i >= 0 {
		b := &s.buckets[i]
		b.Count++
		b.FirstSeq = min(b.FirstSeq, r.Seq)
		b.LastSeq = max(b.LastSeq, r.Seq)
		b.FirstAt = earlier(b.FirstAt, r.Start)
		b.LastAt = later(b.LastAt, r.Start)
		b.Truncated = b.Truncated || truncated
	} else if len(s.buckets) < summaryBucketLimit {
		s.buckets = append(s.buckets, contract.AttemptBucket{
			Account: account, Adapter: adapter, Model: model,
			Category: r.Category, Admission: r.Admission, End: r.End, StopReason: r.StopReason,
			Marks: key.marks, Status: r.Status, Count: 1,
			FirstSeq: r.Seq, LastSeq: r.Seq, FirstAt: r.Start, LastAt: r.Start, Truncated: truncated,
		})
	} else {
		s.overflow.Count++
		if r.Category != "" {
			s.overflow.Failed++
		}
		s.overflow.FirstAt = earlier(s.overflow.FirstAt, r.Start)
		s.overflow.LastAt = later(s.overflow.LastAt, r.Start)
	}
	candidate := contract.SlowCandidate{
		Seq: r.Seq, Account: account, Model: model, Start: r.Start, Truncated: truncated,
		FirstEventNS: int64(r.FirstEvent), End: r.End, StopReason: r.StopReason,
	}
	if r.FirstEvent > 0 {
		s.addSlowest(candidate)
		return
	}
	if r.FirstEvent == 0 && r.End == contract.AttemptStopped && r.StopReason == contract.StopWatchdog {
		s.addWatchdog(candidate)
	}
}

func (s *attemptSummarizer) addSlowest(c contract.SlowCandidate) {
	s.slowest = append(s.slowest, c)
	slices.SortStableFunc(s.slowest, func(a, b contract.SlowCandidate) int {
		if a.FirstEventNS != b.FirstEventNS {
			if a.FirstEventNS > b.FirstEventNS {
				return -1
			}
			return 1
		}
		return a.Seq - b.Seq
	})
	if len(s.slowest) > slowestLimit {
		dropped := s.slowest[len(s.slowest)-1]
		s.slowest = s.slowest[:slowestLimit]
		s.slowestOverflow++
		s.slowestDroppedMaxNS = max(s.slowestDroppedMaxNS, dropped.FirstEventNS)
	}
}

func (s *attemptSummarizer) addWatchdog(c contract.SlowCandidate) {
	s.watchdog = append(s.watchdog, c)
	slices.SortStableFunc(s.watchdog, func(a, b contract.SlowCandidate) int { return a.Seq - b.Seq })
	if len(s.watchdog) > watchdogLimit {
		s.watchdog = s.watchdog[:watchdogLimit]
		s.watchdogOverflow++
	}
}

func (s *attemptSummarizer) addTrigger(r contract.AttemptRecord) {
	account, cutAccount := clipText(r.Account, summaryTextLimit)
	model, cutModel := clipText(r.Model, summaryTextLimit)
	s.triggers = append(s.triggers, contract.TriggerRef{
		Seq: r.Seq, Account: account, Model: model, Start: r.Start, Truncated: cutAccount || cutModel,
	})
	slices.SortStableFunc(s.triggers, func(a, b contract.TriggerRef) int { return a.Seq - b.Seq })
	if len(s.triggers) > triggerRefLimit {
		s.triggers = s.triggers[:triggerRefLimit]
		s.triggerOverflow++
	}
}

func (s *attemptSummarizer) export() contract.AttemptSummary {
	return contract.AttemptSummary{
		Buckets:             slices.Clone(s.buckets),
		Overflow:            s.overflow,
		Triggers:            slices.Clone(s.triggers),
		TriggerOverflow:     s.triggerOverflow,
		Slowest:             slices.Clone(s.slowest),
		SlowestOverflow:     s.slowestOverflow,
		SlowestDroppedMaxNS: s.slowestDroppedMaxNS,
		Watchdog:            slices.Clone(s.watchdog),
		WatchdogOverflow:    s.watchdogOverflow,
	}
}

type skipBucketKey struct {
	round   int
	account string
	reason  contract.SkipReason
	cause   string
}

func skipKeyOf(b contract.SkipBucket) skipBucketKey {
	return skipBucketKey{round: b.Round, account: b.Account, reason: b.Reason, cause: b.Cause}
}

type skipSummarizer struct {
	buckets  []contract.SkipBucket
	overflow contract.SkipOverflow
}

func (s *skipSummarizer) add(round int, account string, reason contract.SkipReason, cause string, untilMin, untilMax time.Time, n int) {
	acc, cutAccount := clipText(account, summaryTextLimit)
	cau, cutCause := clipText(cause, summaryCauseLimit)
	truncated := cutAccount || cutCause
	key := skipBucketKey{round: round, account: acc, reason: reason, cause: cau}
	if i := slices.IndexFunc(s.buckets, func(b contract.SkipBucket) bool { return skipKeyOf(b) == key }); i >= 0 {
		b := &s.buckets[i]
		b.Count += n
		b.UntilMin = earlier(b.UntilMin, untilMin)
		b.UntilMax = later(b.UntilMax, untilMax)
		b.Truncated = b.Truncated || truncated
		return
	}
	if len(s.buckets) < summaryBucketLimit {
		s.buckets = append(s.buckets, contract.SkipBucket{
			Round: round, Account: acc, Reason: reason, Cause: cau, Count: n,
			UntilMin: untilMin, UntilMax: untilMax, Truncated: truncated,
		})
		return
	}
	s.overflow.Count += n
	s.overflow.UntilMin = earlier(s.overflow.UntilMin, untilMin)
	s.overflow.UntilMax = later(s.overflow.UntilMax, untilMax)
}

func (s *skipSummarizer) addOverflow(o contract.SkipOverflow) {
	s.overflow.Count += o.Count
	s.overflow.UntilMin = earlier(s.overflow.UntilMin, o.UntilMin)
	s.overflow.UntilMax = later(s.overflow.UntilMax, o.UntilMax)
}

func (s *skipSummarizer) export() contract.SkipSummary {
	return contract.SkipSummary{Buckets: slices.Clone(s.buckets), Overflow: s.overflow}
}

type viewSkipKey struct {
	account string
	reason  contract.SkipReason
	cause   string
}

type viewSkipBucket struct {
	account, cause     string
	reason             contract.SkipReason
	count              int
	untilMin, untilMax time.Time
}

type viewSkipSummary struct {
	buckets  []viewSkipBucket
	overflow contract.SkipOverflow
}

func (v *viewSkipSummary) add(r contract.SkipRecord) {
	key := viewSkipKey{account: r.Account, reason: r.Reason, cause: r.Cause}
	if i := slices.IndexFunc(v.buckets, func(b viewSkipBucket) bool {
		return viewSkipKey{account: b.account, reason: b.reason, cause: b.cause} == key
	}); i >= 0 {
		b := &v.buckets[i]
		b.count++
		b.untilMin = earlier(b.untilMin, r.Until)
		b.untilMax = later(b.untilMax, r.Until)
		return
	}
	if len(v.buckets) < summaryBucketLimit {
		v.buckets = append(v.buckets, viewSkipBucket{
			account: r.Account, cause: r.Cause, reason: r.Reason, count: 1,
			untilMin: r.Until, untilMax: r.Until,
		})
		return
	}
	v.overflow.Count++
	v.overflow.UntilMin = earlier(v.overflow.UntilMin, r.Until)
	v.overflow.UntilMax = later(v.overflow.UntilMax, r.Until)
}

func (v *viewSkipSummary) mergeInto(s *skipSummarizer, round int) {
	for _, b := range v.buckets {
		s.add(round, b.account, b.reason, b.cause, b.untilMin, b.untilMax, b.count)
	}
	s.addOverflow(v.overflow)
}

type waitSummarizer struct {
	buckets  []contract.WaitBucket
	overflow []contract.WaitStageTotal
}

func (s *waitSummarizer) add(r contract.WaitRecord) {
	account, truncated := clipText(r.Account, summaryTextLimit)
	if i := slices.IndexFunc(s.buckets, func(b contract.WaitBucket) bool {
		return b.Stage == r.Stage && b.Account == account
	}); i >= 0 {
		b := &s.buckets[i]
		b.Count++
		b.TotalNS += int64(r.Duration)
		b.MaxNS = max(b.MaxNS, int64(r.Duration))
		b.FirstAt = earlier(b.FirstAt, r.Start)
		b.LastAt = later(b.LastAt, r.Start)
		b.Truncated = b.Truncated || truncated
		return
	}
	if len(s.buckets) < summaryBucketLimit {
		s.buckets = append(s.buckets, contract.WaitBucket{
			Stage: r.Stage, Account: account, Count: 1,
			TotalNS: int64(r.Duration), MaxNS: int64(r.Duration),
			FirstAt: r.Start, LastAt: r.Start, Truncated: truncated,
		})
		return
	}
	s.addOverflow(r.Stage, 1, int64(r.Duration), int64(r.Duration))
}

func (s *waitSummarizer) addOverflow(stage contract.WaitStage, count int, totalNS, maxNS int64) {
	if i := slices.IndexFunc(s.overflow, func(t contract.WaitStageTotal) bool { return t.Stage == stage }); i >= 0 {
		t := &s.overflow[i]
		t.Count += count
		t.TotalNS += totalNS
		t.MaxNS = max(t.MaxNS, maxNS)
		return
	}
	s.overflow = append(s.overflow, contract.WaitStageTotal{Stage: stage, Count: count, TotalNS: totalNS, MaxNS: maxNS})
}

func (s *waitSummarizer) export() contract.WaitSummary {
	return contract.WaitSummary{Buckets: slices.Clone(s.buckets), Overflow: contract.WaitOverflow{Stages: slices.Clone(s.overflow)}}
}
