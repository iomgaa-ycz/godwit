package engine

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

type failureInfo struct {
	state    *attemptState
	account  string
	model    string
	status   int
	category contract.Category
	marks    []contract.FailureMark
	at       time.Time
}

type liveState struct {
	callKind        string
	protocol        string
	session         string
	model           string
	policy          string
	project         string
	keyID           string
	declaredProject string
	stream          bool
	directKey       bool
	deadline        time.Duration
	deadlineSource  contract.DeadlineSource
	policySource    contract.PolicySource
	stage           contract.WaitStage
	account         string
	phaseStart      time.Time
	nextAttemptAt   time.Time
	attempts        int
	active          bool
	servedModel     string
	attemptAccount  string
	usage           contract.Usage
	last, prev      *failureInfo
	released        bool
}

func (l *liveState) currentAccount() string {
	switch {
	case l.stage != "":
		return l.account
	case l.active:
		return l.attemptAccount
	}
	return ""
}

func (l *liveState) route(account string) LiveRoute {
	return LiveRoute{Project: l.project, KeyID: l.keyID, Model: l.model, Account: account}
}

func (l *liveState) leaveWait(now time.Time) {
	l.stage, l.account, l.nextAttemptAt, l.phaseStart = "", "", time.Time{}, now
}

func (l *liveState) noteFailure(at *attempt, view verdictView) {
	st := at.state()
	if view.category == "" {
		if l.last != nil && l.last.state == st {
			l.last, l.prev = l.prev, nil
		}
		return
	}
	if l.last != nil && l.last.state != st {
		l.prev = l.last
	}
	l.last = &failureInfo{
		state: st, account: at.acct.ID, model: at.candidateModel, status: view.status,
		category: view.category, marks: slices.Clone(view.marks), at: time.Now(),
	}
}

func (c *run) traced() bool { return c.trace != nil }

func (c *run) enterWait(stage contract.WaitStage, account string, start, next time.Time) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.stage, c.live.account, c.live.phaseStart, c.live.nextAttemptAt = stage, account, start, next
}

func (c *run) setKind(kind string) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.callKind, c.live.directKey = kind, c.direct()
}

func (c *run) setDeadline(d time.Duration, source contract.DeadlineSource) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.deadline, c.live.deadlineSource = d, source
}

func (c *run) setProtocol(protocol string) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.protocol = protocol
}

func (c *run) setSession(session string) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.session = session
}

func (c *run) setModel(model string, stream bool) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.model, c.live.stream = redact.Text(model, 256), stream
}

func (c *run) setPolicy(name string, source contract.PolicySource) {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.live.policy, c.live.policySource = name, source
}

func (at *attempt) begin(sub bool) {
	c := at.c
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	c.counters.noteAttempt(at.acct.ID)
	c.live.attempts = c.seq
	c.live.active, c.live.servedModel, c.live.attemptAccount = true, at.candidateModel, at.acct.ID
	at.startRecordLocked(sub)
	at.flushAdmissionLocked(c.seq)
}

type flightTable struct {
	mu    sync.Mutex
	calls map[string]*run
}

func (t *flightTable) add(c *run) {
	c.itemMu.Lock()
	c.live.phaseStart = c.started
	c.itemMu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.calls == nil {
		t.calls = map[string]*run{}
	}
	t.calls[c.id] = c
}

func (t *flightTable) remove(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.calls, id)
}

func (t *flightTable) list() []*run {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Collect(maps.Values(t.calls))
}

func (t *flightTable) runs(now time.Time) []*run {
	out := slices.DeleteFunc(t.list(), func(c *run) bool { return c.started.After(now) })
	slices.SortFunc(out, func(a, b *run) int {
		if d := a.started.Compare(b.started); d != 0 {
			return d
		}
		switch {
		case a.id < b.id:
			return -1
		case a.id > b.id:
			return 1
		}
		return 0
	})
	return out
}

func (c *run) unregister() {
	if c.e != nil {
		c.e.flight.remove(c.id)
	}
}

func (e *Engine) ProcessStart() time.Time { return e.processStart }

func (e *Engine) HostEvidence() ledgerapi.HostEvidence {
	var out ledgerapi.HostEvidence
	for key, n := range e.g.Counts() {
		if key.Slot != hook.SlotObserver {
			continue
		}
		switch key.Event {
		case hook.EventRecordDropped:
			out.RecordDropped += n
		case hook.EventRecordStopDropped:
			out.RecordStopDropped += n
		}
	}
	out.ObserverRecordsDropped = out.RecordDropped > 0 || out.RecordStopDropped > 0
	return out
}

func (e *Engine) AdminCalls(ctx context.Context, now time.Time) ([]ledgerapi.AdminCall, error) {
	return collectFlight(ctx, e, now, (*run).adminCall)
}

func (e *Engine) AdminCallDetails(ctx context.Context, now time.Time) ([]ledgerapi.AdminCallDetail, error) {
	return collectFlight(ctx, e, now, (*run).adminDetail)
}

func collectFlight[T any](ctx context.Context, e *Engine, now time.Time, build func(*run) T) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	runs := e.flight.runs(now)
	out := make([]T, 0, len(runs))
	for _, c := range runs {
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck
		}
		out = append(out, build(c))
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	return out, nil
}

func (e *Engine) AdminMeasures() []ledgerapi.AdminCallKindMeasures {
	set, release := e.rt.Acquire()
	defer release()
	kinds := set.Kinds()
	out := make([]ledgerapi.AdminCallKindMeasures, 0, len(kinds))
	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		part := kinds[name]
		var measures []contract.Measure
		key := hook.Key{Slot: hook.SlotKind, PluginID: part.PluginID, Event: hook.EventPanic}
		if err := e.g.Call(key, func() error {
			measures = append([]contract.Measure{}, part.Impl.Measures()...)
			return nil
		}); err != nil {
			continue
		}
		out = append(out, ledgerapi.AdminCallKindMeasures{CallKind: name, Measures: measures})
	}
	return out
}

func (c *run) adminCall() ledgerapi.AdminCall {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	return c.callLocked()
}

func (c *run) callLocked() ledgerapi.AdminCall {
	l := &c.live
	call := ledgerapi.AdminCall{
		ID: c.id, ProcessStart: c.e.processStart, Start: c.started, Ingress: c.in.PluginID,
		CallKind: l.callKind, DirectKey: l.directKey, Stream: l.stream,
		Deadline: l.deadline, DeadlineSource: l.deadlineSource,
		Project: l.project, KeyID: l.keyID, Protocol: l.protocol, Session: l.session, Model: l.model,
		Policy: l.policy, PolicySource: l.policySource,
		Phase: ledgerapi.PhaseOf(l.stage), Stage: l.stage, PhaseStart: l.phaseStart, NextAttemptAt: l.nextAttemptAt,
		Attempts: l.attempts, Usage: maps.Clone(l.usage),
		Stats: &contract.CallStats{
			Version: 1, FailedAttempts: c.counters.failed, Switches: c.counters.switches,
			QueuedNS: c.counters.queuedNS, WaitedNS: c.counters.waitedNS,
		},
	}
	if call.Usage == nil {
		call.Usage = contract.Usage{}
	}
	call.Account = l.currentAccount()
	if l.stage == "" && l.active {
		call.ServedModel = l.servedModel
	}
	if f := l.last; f != nil {
		call.LastFailure = &ledgerapi.AdminLastFailure{
			Account: f.account, Model: f.model, Status: f.status, Category: f.category,
			Marks: append([]contract.FailureMark{}, f.marks...), At: f.at,
		}
	}
	return call
}

func (c *run) adminDetail() ledgerapi.AdminCallDetail {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	detail := ledgerapi.AdminCallDetail{Call: c.callLocked()}
	if c.trace == nil {
		return detail
	}
	t := c.trace
	r := &t.record
	detail.Detail = true
	detail.Attempts = make([]ledgerapi.AdminAttempt, 0, len(t.attempts))
	for _, ref := range t.attempts {
		detail.Attempts = append(detail.Attempts, adminAttempt(*ref.rec, ref.rec == t.last))
	}
	waits := slices.Clone(r.Waits)
	slices.SortStableFunc(waits, func(a, b contract.WaitRecord) int { return a.Start.Compare(b.Start) })
	detail.Waits = make([]ledgerapi.AdminWait, 0, len(waits)+1)
	for _, w := range waits {
		d := w.Duration
		detail.Waits = append(detail.Waits, ledgerapi.AdminWait{Stage: w.Stage, Account: w.Account, Seq: w.Seq, Start: w.Start, Duration: &d})
	}
	if c.live.stage != "" {
		detail.Waits = append(detail.Waits, ledgerapi.AdminWait{Stage: c.live.stage, Account: c.live.account, Start: c.live.phaseStart})
	}
	detail.Skips = make([]ledgerapi.AdminSkip, 0, len(r.Skips))
	for _, s := range r.Skips {
		detail.Skips = append(detail.Skips, ledgerapi.AdminSkip{Round: s.Round, Account: s.Account, Model: s.Model, Reason: s.Reason, Cause: s.Cause, Until: s.Until})
	}
	detail.OmittedAttempts, detail.OmittedWaits, detail.OmittedSkips = r.OmittedAttempts, r.OmittedWaits, r.OmittedSkips
	if r.OmittedAttempts > 0 || r.OmittedWaits > 0 || r.OmittedSkips > 0 {
		summaries := t.summaries.export()
		detail.Summaries = &summaries
	}
	return detail
}

func adminAttempt(rec contract.AttemptRecord, last bool) ledgerapi.AdminAttempt {
	a := ledgerapi.AdminAttempt{
		Seq: rec.Seq, Round: rec.Round, Continues: rec.Continues, Reasks: rec.Reasks,
		Sub: rec.Sub, Sent: rec.Sent, Probe: rec.Probe,
		Account: rec.Account, Adapter: rec.Adapter, Model: rec.Model, UpstreamModel: rec.UpstreamModel,
		Admission: rec.Admission, StopReason: rec.StopReason, Category: rec.Category, Breaker: rec.Breaker,
		Judge: rec.Judge, Status: rec.Status, Start: rec.Start, End: rec.End,
		Marks: append([]contract.FailureMark{}, rec.Marks...), Usage: maps.Clone(rec.Usage),
		AdmissionWait: rec.AdmissionWait, Generation: rec.Generation,
	}
	if a.Usage == nil {
		a.Usage = contract.Usage{}
	}
	if rec.Cooled != nil {
		cooled := *rec.Cooled
		a.Cooled = &cooled
	}
	if rec.FirstEvent > 0 {
		first := rec.FirstEvent
		a.FirstEvent = &first
	}
	if rec.End != "" && (!last || rec.Next != contract.NextEnded) {
		next := rec.Next
		a.Next = &next
	}
	return a
}
