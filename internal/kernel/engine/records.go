package engine

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

type attemptRef struct {
	flags *attemptState
	rec   *contract.AttemptRecord
}

type callTrace struct {
	message            string
	lastFailureMessage string
	unsupportedMessage string
	record             contract.CallRecord
	subStart           bool
	attempts           []attemptRef
	last               *contract.AttemptRecord
	summaries          callSummaries
}

func retain[T any](items []T, value T, omitted *int, limit int, evicted func(T)) []T {
	if len(items) < limit {
		return append(items, value)
	}
	half := limit / 2
	if evicted != nil {
		evicted(items[half])
	}
	copy(items[half:], items[half+1:])
	items[limit-1] = value
	*omitted++
	return items
}

func (t *callTrace) retainAttempt(flags *attemptState, rec *contract.AttemptRecord, limit int) {
	if len(t.attempts) < limit {
		t.attempts = append(t.attempts, attemptRef{flags: flags, rec: rec})
		return
	}
	half := limit / 2
	gone := t.attempts[half]
	copy(t.attempts[half:], t.attempts[half+1:])
	t.attempts[limit-1] = attemptRef{flags: flags, rec: rec}
	t.record.OmittedAttempts++
	gone.flags.omitted = true
	t.summaries.attempts.add(*gone.rec)
	if gone.flags.triggered && !gone.flags.triggerRecorded {
		gone.flags.triggerRecorded = true
		t.summaries.attempts.addTrigger(*gone.rec)
	}
}

func (at *attempt) noteTrigger() {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	st := at.state()
	st.triggered = true
	if at.c.trace == nil || !st.omitted || st.triggerRecorded || at.detail == nil {
		return
	}
	st.triggerRecorded = true
	at.c.trace.summaries.attempts.addTrigger(*at.detail)
}

func (at *attempt) marking(target account.ReportTarget) account.ReportTarget {
	if target.Receive == nil {
		return target
	}
	receive := target.Receive
	target.Receive = func(records []contract.Record) {
		at.noteTrigger()
		receive(records)
	}
	return target
}

func (c *run) recordStop(stop contract.CallStop) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil {
		c.trace.record.Stop = stop
	}
}

func (c *run) recordWait(stage contract.WaitStage, account string, seq int, start time.Time) {
	c.recordWaitFor(stage, account, seq, start, time.Since(start))
}

func (c *run) recordWaitFor(stage contract.WaitStage, account string, seq int, start time.Time, d time.Duration) {
	c.keepWait(contract.WaitRecord{Stage: stage, Account: account, Seq: seq, Start: start, Duration: d})
}

func (c *run) keepWait(wait contract.WaitRecord) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.counters.noteWait(wait.Stage, wait.Duration)
	c.live.leaveWait(time.Now())
	if c.trace == nil {
		return
	}
	r := &c.trace.record
	r.Waits = retain(r.Waits, wait, &r.OmittedWaits, c.detailLimit(), func(gone contract.WaitRecord) {
		c.trace.summaries.waits.add(gone)
	})
}

const fullLimit = 512

type fullSample struct {
	names     []string
	truncated bool
}

func sampleFull(names []string) fullSample {
	size := 1
	for i, name := range names {
		text, _ := json.Marshal(name)
		size += len(text) + 1
		if size > fullLimit {
			if i == 0 {
				return fullSample{truncated: true}
			}
			return fullSample{names: names[:i:i], truncated: true}
		}
	}
	return fullSample{names: names}
}

func (c *run) recordedPause(d time.Duration, stage contract.WaitStage, account string, seq int) hook.Verdict {
	start := time.Now()
	c.enterWait(stage, account, start, start.Add(d))
	v := c.pause(d)
	if v.Kind != hook.VerdictOK {
		seq = 0
	}
	c.recordWait(stage, account, seq, start)
	return v
}

func (c *run) recordSkip(account, model string, reason contract.SkipReason, cause string) {
	c.addSkip(contract.SkipRecord{Account: account, Model: model, Reason: reason, Cause: cause}, c.led.rounds)
}

func (c *run) addSkip(skip contract.SkipRecord, round int) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.addSkipLocked(skip, round)
}

func (c *run) addSkipLocked(skip contract.SkipRecord, round int) {
	if c.trace == nil {
		return
	}
	skip.Round = round
	r := &c.trace.record
	r.Skips = retain(r.Skips, skip, &r.OmittedSkips, c.detailLimit(), func(gone contract.SkipRecord) {
		c.trace.summaries.skips.add(gone.Round, gone.Account, gone.Reason, gone.Cause, gone.Until, gone.Until, 1)
	})
}

func (c *run) recordView(view roundView, round int) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace == nil {
		return
	}
	c.trace.record.OmittedSkips += view.omittedSkips
	if view.skipSummary != nil {
		view.skipSummary.mergeInto(&c.trace.summaries.skips, round)
	}
	for _, skip := range view.skips {
		c.addSkipLocked(skip, round)
	}
}

func (at *attempt) startRecord(sub bool) {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	at.startRecordLocked(sub)
}

func (at *attempt) startRecordLocked(sub bool) {
	c := at.c
	if c.trace == nil {
		return
	}
	r := &contract.AttemptRecord{
		Seq: c.seq, Round: c.led.rounds, Sub: sub, Continues: at.continues,
		Account: at.acct.ID, Adapter: at.up.PluginID, Model: at.candidateModel, UpstreamModel: at.model,
		Admission: at.admission, AdmissionWait: at.admissionWait, Start: time.Now(), Next: contract.NextEnded,
	}
	if at.ticket != nil {
		r.Probe = at.ticket.Probe
	}
	if r.Admission == "" {
		r.Admission = contract.AdmissionNone
	}
	if c.trace.last != nil {
		next := contract.NextCandidate
		switch {
		case at.continues > 0:
			next = contract.NextContinued
		case sub && c.trace.subStart:
			next = contract.NextSubAttempt
			c.trace.subStart = false
		case c.trace.last.Round != r.Round:
			next = contract.NextRound
		}
		c.trace.last.Next = next
	}
	c.trace.last, at.detail = r, r
	c.trace.retainAttempt(at.state(), r, c.detailLimit())
}

type verdictView struct {
	end      contract.AttemptEnd
	stop     contract.StopReason
	status   int
	category contract.Category
	marks    []contract.FailureMark
	judge    string
}

func viewOfVerdict(v hook.Verdict) verdictView {
	view := verdictView{end: contract.AttemptSuccess}
	switch v.Kind {
	case hook.VerdictStopped, hook.VerdictAttemptStopped:
		view.end, view.stop = contract.AttemptStopped, v.Reason
	case hook.VerdictInternal:
		view.end = contract.AttemptInternal
	case hook.VerdictUnsupported:
		view.end, view.judge = contract.AttemptUnsupported, v.Judge
	case hook.VerdictFailure:
		view.end, view.judge = contract.AttemptFailure, v.Judge
	}
	if f := v.Failure; f != nil && (v.Kind == hook.VerdictFailure || v.Kind == hook.VerdictAttemptStopped) {
		view.category, view.status = f.Category, f.Status
		for _, mark := range []struct {
			set  bool
			mark contract.FailureMark
		}{
			{f.Pushback, contract.MarkPushback}, {f.Unreached, contract.MarkUnreached}, {f.SkipAdapter, contract.MarkSkipAdapter}, {f.EmptyReply, contract.MarkEmptyReply}, {f.Refused, contract.MarkRefused},
		} {
			if mark.set {
				view.marks = append(view.marks, mark.mark)
			}
		}
	}
	return view
}

func (at *attempt) verdictText(v hook.Verdict) (message, errText string) {
	if o, ok := v.Outcome(); ok {
		message = at.errorText(o.Message, 500)
	}
	switch v.Kind {
	case hook.VerdictInternal:
		errText = at.errorText(v.InternalMessage, 500)
	case hook.VerdictUnsupported:
		message = at.errorText(v.Unsupported.Error(), 500)
	}
	if f := v.Failure; f != nil && (v.Kind == hook.VerdictFailure || v.Kind == hook.VerdictAttemptStopped) {
		message = at.errorText(f.Message, 500)
		if v.Kind == hook.VerdictFailure {
			text := f.Message
			if len(f.Raw) > 0 {
				text = string(f.Raw)
			}
			errText = at.errorText(text, 500)
		}
	}
	return message, errText
}

func (at *attempt) recordVerdict(v hook.Verdict) {
	c := at.c
	view := viewOfVerdict(v)
	var message, errText string
	if c.traced() {
		message, errText = at.verdictText(v)
	}
	c.itemMu.Lock()
	wrote := at.applyVerdictLocked(view, message, errText)
	c.itemMu.Unlock()
	if wrote {
		at.message = message
		c.lastMessage = message
	}
}

func (at *attempt) applyVerdictLocked(view verdictView, message, errText string) bool {
	c := at.c
	failed := view.category != ""
	c.counters.noteVerdict(at.state(), failed)
	c.live.noteFailure(at, view)
	if at.detail == nil {
		return false
	}
	r := at.detail
	r.End, r.StopReason, r.Status, r.Category, r.Marks, r.Error, r.Judge = view.end, view.stop, view.status, view.category, slices.Clone(view.marks), errText, view.judge
	c.trace.message = message
	return true
}

func (at *attempt) errorText(text string, limit int) string {
	if text == "" {
		return ""
	}
	var proxies []*url.URL
	if at.acct.Proxy != "" && at.acct.Proxy != "direct" {
		if proxy, err := url.Parse(at.acct.Proxy); err == nil {
			proxies = append(proxies, proxy)
		}
	}
	forms := redact.Forms([]contract.Credential{at.acct.Credential}, proxies, true)
	for _, proxy := range proxies {
		forms = append(forms, redact.KeyForms(contract.NewCredential([]byte(proxy.Host)))...)
	}
	return redact.ErrorText(text, forms, limit)
}

func (at *attempt) requestID() string {
	for _, name := range slices.Sorted(maps.Keys(at.header)) {
		lower := strings.ToLower(name)
		if (lower == "request-id" || strings.HasSuffix(lower, "-request-id")) && !strings.HasPrefix(lower, "x-godwit-") && !contract.SensitiveHeader(name) {
			if value := at.header.Get(name); value != "" {
				return at.errorText(value, 128)
			}
		}
	}
	return ""
}

func (at *attempt) finishRecord(v hook.Verdict, rec contract.Record) {
	c := at.c
	view := viewOfVerdict(v)
	var message, errText, requestID string
	if c.traced() {
		message, errText = at.verdictText(v)
		requestID = at.requestID()
	}
	c.itemMu.Lock()
	wrote := at.applyVerdictLocked(view, message, errText)
	if len(rec.Usage) > 0 {
		c.live.usage = hook.AddUsage(c.live.usage, rec.Usage)
	}
	c.live.active = false
	if wrote {
		r := at.detail
		r.FirstEvent, r.Generation, r.Usage, r.RequestID = rec.FirstEvent, rec.Generation, maps.Clone(rec.Usage), requestID
	}
	c.itemMu.Unlock()
	if wrote {
		at.message = message
		c.lastMessage = message
	}
}

func callStop(outcome contract.Outcome) contract.CallStop {
	switch outcome.Kind {
	case contract.OutcomeSuccess:
		return contract.CallStopAnswered
	case contract.OutcomeRefused:
		return contract.CallStopRefused
	case contract.OutcomeDeadline:
		return contract.CallStopDeadline
	case contract.OutcomeStalled:
		return contract.CallStopStalled
	case contract.OutcomeCanceled:
		return contract.CallStopCallerGone
	case contract.OutcomeInternal:
		return contract.CallStopInternal
	default:
		return contract.CallStopFinalFailure
	}
}

func recordCode(o contract.Outcome) string {
	switch o.Kind {
	case contract.OutcomeResultInvalid:
		return "result_invalid"
	case contract.OutcomeExhausted:
		if o.Reason == contract.ReasonRetryExhausted {
			return "retry_exhausted"
		}
		return "no_sources"
	case contract.OutcomeDeadline:
		return "deadline_exceeded"
	case contract.OutcomeStalled:
		return "stalled"
	case contract.OutcomeInternal:
		return "internal_error"
	case contract.OutcomeRefused:
		return o.Code
	}
	return ""
}

func (c *run) emitCallEnd(o contract.Outcome, now time.Time, seq int) {
	if !c.traced() {
		return
	}
	var headers map[string]string
	var account string
	var bodyWritten bool
	if c.wr != nil {
		headers, account = c.wr.RecordHeaders()
		bodyWritten = c.wr.FailureWritten()
	}
	rec := c.callEndRecord(o, now, seq, headers, account, bodyWritten)
	c.observe(rec)
}

func (c *run) callEndRecord(o contract.Outcome, now time.Time, seq int, headers map[string]string, account string, bodyWritten bool) contract.Record {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	t := c.trace
	r := t.record
	r.CallKind, r.Protocol, r.Session, r.Deadline, r.DeadlineSource = c.live.callKind, c.live.protocol, c.live.session, c.live.deadline, c.live.deadlineSource
	r.KeyID, r.DeclaredProject, r.Project, r.PolicySource = c.live.keyID, c.live.declaredProject, c.live.project, c.live.policySource
	if r.Stop == "" || o.Kind == contract.OutcomeSuccess || o.Kind == contract.OutcomeDeadline || o.Kind == contract.OutcomeStalled || o.Kind == contract.OutcomeCanceled || o.Kind == contract.OutcomeInternal {
		r.Stop = callStop(o)
	}
	if c.hit && o.Kind == contract.OutcomeSuccess {
		r.Stop = contract.CallStopCacheHit
	}
	r.Start, r.Ingress, r.Model, r.Stream, r.CacheHit = c.started, c.in.PluginID, redact.Text(c.model, 256), c.own.stream, c.hit
	r.Policy, r.Reason, r.Code, r.RetryAfter = c.own.policyName, o.Reason, redact.Text(recordCode(o), 128), o.RetryAfter
	if !c.safetyRefusalEnded {
		r.Message = redact.ErrorText(o.Message, nil, 500)
		if c.latest != nil && o.Message != "" && !c.deadlineWait {
			r.Message = t.message
		}
	}
	usage := maps.Clone(c.live.usage)
	if c.hit {
		usage = maps.Clone(c.hitUsage)
	}
	r.Attempts = make([]contract.AttemptRecord, 0, len(t.attempts))
	for _, attempt := range t.attempts {
		copied := *attempt.rec
		copied.Marks, copied.Usage = slices.Clone(copied.Marks), maps.Clone(copied.Usage)
		if copied.Cooled != nil {
			cooled := *copied.Cooled
			copied.Cooled = &cooled
		}
		r.Attempts = append(r.Attempts, copied)
	}
	r.Waits = slices.Clone(r.Waits)
	r.Skips = slices.Clone(r.Skips)
	for i := range r.Skips {
		r.Skips[i].Cause = redact.Text(r.Skips[i].Cause, summaryCauseLimit)
	}
	r.SentHeaders = headers
	r.UpstreamErrorBody = bodyWritten && len(o.Raw) > 0 && o.Protocol == c.own.protocol && o.Kind != contract.OutcomeSuccess
	if t.last != nil && o.Kind == contract.OutcomeSuccess && !c.hit && len(r.Attempts) > 0 {
		r.Attempts[len(r.Attempts)-1].Next = contract.NextAnswered
	}
	slices.SortStableFunc(r.Waits, func(a, b contract.WaitRecord) int { return a.Start.Compare(b.Start) })
	stats := &contract.CallStats{
		Version: 1, FailedAttempts: c.counters.failed, Switches: c.counters.switches,
		QueuedNS: c.counters.queuedNS, WaitedNS: c.counters.waitedNS,
	}
	if o.Kind == contract.OutcomeSuccess {
		stats.BlockedFailures = stats.FailedAttempts
	}
	r.Stats = stats
	if r.OmittedAttempts > 0 || r.OmittedWaits > 0 || r.OmittedSkips > 0 {
		summaries := t.summaries.export()
		r.Summaries = &summaries
	}
	return contract.Record{
		Kind: contract.RecordCallEnd, At: now, ProcessStart: c.e.processStart, CallID: c.id, Seq: seq,
		AccountID: account, DirectKey: c.direct(), Outcome: o.Kind, Status: o.StatusCode(), Usage: usage, Call: &r,
	}
}

func (e *Engine) emitChanges(set *pluginrt.Set, records []contract.Record, cause contract.ChangeCause, call string, seq int) {
	if len(records) == 0 {
		return
	}
	if set == nil {
		var release func()
		set, release = e.rt.Acquire()
		defer release()
	}
	if len(set.Observers()) == 0 {
		return
	}
	for _, rec := range records {
		rec.ProcessStart, rec.CallID, rec.Seq = e.processStart, call, seq
		if rec.AccountChange.Cause == "" {
			rec.AccountChange.Cause = cause
		}
		for _, q := range set.Observers() {
			q.Impl.Record(rec)
		}
	}
}

func (c *run) attemptChanges(records []contract.Record, seq int) {
	c.e.emitChanges(c.set, records, contract.CauseAttempt, c.id, seq)
}

func (e *Engine) ProcessRecord(phase contract.ProcessPhase, version string, drained bool) {
	set, release := e.rt.Acquire()
	defer release()
	if len(set.Observers()) == 0 {
		return
	}
	rec := contract.Record{Kind: contract.RecordProcess, At: time.Now(), ProcessStart: e.processStart, Process: &contract.ProcessRecord{Phase: phase, Version: version, Drained: drained}}
	for _, q := range set.Observers() {
		q.Impl.Record(rec)
	}
}

func (e *Engine) RestoredRecords() { e.accounts.ReportRestored() }

func (c *run) authRecord(caller *contract.Caller, v hook.Verdict) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.keyID, c.live.declaredProject = v.KeyID, v.DeclaredProject
	if caller != nil {
		c.live.project = strings.ToValidUTF8(caller.Tags[contract.TagProject], "�")
	}
}

func (c *run) releaseRecord() {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.released = true
	if c.trace != nil && c.trace.record.Released.IsZero() {
		c.trace.record.Released = time.Now()
	}
}

func (c *run) latestAccount() string {
	if c.latest != nil {
		return c.latest.acct.ID
	}
	return ""
}

func (at *attempt) flushAdmission(seq int) {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	at.flushAdmissionLocked(seq)
}

func (at *attempt) flushAdmissionLocked(seq int) {
	c := at.c
	if c.trace != nil && seq != 0 {
		waits := c.trace.record.Waits
		for _, mine := range at.admissionWaits {
			for i := len(waits) - 1; i >= 0; i-- {
				w := waits[i]
				if w.Seq == 0 && w.Stage == mine.Stage && w.Account == mine.Account && w.Start.Equal(mine.Start) && w.Duration == mine.Duration {
					waits[i].Seq = seq
					break
				}
			}
		}
	}
	at.admissionWaits = nil
}

func (e *Engine) changeTarget(set *pluginrt.Set, cause contract.ChangeCause, call string, seq int) account.ReportTarget {
	var release func()
	if set == nil {
		set, release = e.rt.Acquire()
	}
	if len(set.Observers()) == 0 {
		if release != nil {
			release()
		}
		return account.ReportTarget{}
	}
	return account.ReportTarget{Receive: func(records []contract.Record) { e.emitChanges(set, records, cause, call, seq) }, Release: release}
}

func (at *attempt) markSent() {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	if at.detail != nil {
		at.detail.Sent = true
	}
}

func (at *attempt) setCooled(cooled *contract.Cooldown) {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	if at.detail != nil {
		at.detail.Cooled = cooled
	}
}

func (at *attempt) setBreaker(transition contract.Transition) {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	if at.detail == nil {
		return
	}
	switch transition {
	case contract.TransitionBreakerOpened:
		at.detail.Breaker = contract.BreakerOpened
	case contract.TransitionBreakerClosed:
		at.detail.Breaker = contract.BreakerClosed
	case contract.TransitionBreakerProbeReturned:
		at.detail.Breaker = contract.BreakerProbeReturned
	}
}

func (at *attempt) addReask() {
	at.c.itemMu.Lock()
	defer at.c.itemMu.Unlock()
	if at.detail != nil {
		at.detail.Reasks++
	}
}

func (c *run) setTraceMessage(message string) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil {
		c.trace.message = message
	}
}

func (c *run) useUnsupportedMessage() {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil {
		c.trace.message = c.trace.unsupportedMessage
	}
}

func (c *run) setUnsupportedMessage(message string) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil {
		c.trace.unsupportedMessage = message
	}
}

func (c *run) setLastFailureMessage(message string) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil {
		c.trace.lastFailureMessage = message
	}
}

func (c *run) noteRoundNext() {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil && c.trace.last != nil && !c.trace.subStart {
		c.trace.last.Next = contract.NextRound
	}
}

func (c *run) beginSubAttempt() bool {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace == nil || c.trace.last == nil {
		return false
	}
	c.trace.last.Next = contract.NextSubAttempt
	c.trace.subStart = true
	return true
}

func (c *run) endSubAttempt() {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.trace.subStart = false
}

func (c *run) clearContinuationSeq() {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace == nil {
		return
	}
	waits := c.trace.record.Waits
	if len(waits) > 0 && waits[len(waits)-1].Stage == contract.WaitContinuation {
		waits[len(waits)-1].Seq = 0
	}
}

func (c *run) noteKeepalive() {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace != nil {
		c.trace.record.Keepalives++
	}
}

func (c *run) noteSafetyMessage(last bool) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	if c.trace == nil {
		return
	}
	c.trace.record.Message = c.trace.message
	if last {
		c.trace.record.Message = c.trace.lastFailureMessage
	}
}
