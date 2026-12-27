package ledger

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var poolBase = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func poolTAt(d time.Duration) time.Time { return poolBase.Add(d) }

type poolFix struct {
	t       *testing.T
	proc    time.Time
	now     time.Time
	cfg     ledgerapi.EventConfig
	recs    []contract.Record
	rows    []ledgerapi.Summary
	running []ledgerapi.AdminCallDetail
	chunk   int
	order   uint64
	offset  int64
	tweak   func(*snapshot)
}

func poolNewFix(t *testing.T) *poolFix {
	t.Helper()
	f := &poolFix{t: t, proc: poolBase, now: poolTAt(2 * time.Hour), cfg: ledgerapi.DefaultEventConfig()}
	f.recs = append(f.recs, processAt(f.proc, f.proc, contract.ProcessStarted))
	return f
}

func poolTReason(r string) func(*contract.Record) {
	return func(rec *contract.Record) { rec.AccountChange.Reason = r }
}

func poolTUntil(d time.Duration) func(*contract.Record) {
	return func(rec *contract.Record) { rec.AccountChange.Until = poolTAt(d) }
}

func poolTCause(c contract.ChangeCause) func(*contract.Record) {
	return func(rec *contract.Record) { rec.AccountChange.Cause = c }
}

func poolTTrigger(id string, seq int) func(*contract.Record) {
	return func(rec *contract.Record) { rec.CallID, rec.Seq = id, seq }
}

func poolTIn(p time.Time) func(*contract.Record) {
	return func(rec *contract.Record) { rec.ProcessStart = p }
}

func (f *poolFix) poolChange(d time.Duration, account string, tr contract.Transition, mut ...func(*contract.Record)) {
	f.order++
	rec := contract.Record{Kind: contract.RecordAccountChange, At: poolTAt(d), AccountID: account, ProcessStart: f.proc, AccountChange: &contract.AccountChange{Transition: tr, Order: f.order}}
	for _, m := range mut {
		m(&rec)
	}
	f.recs = append(f.recs, rec)
}

func (f *poolFix) poolCool(d time.Duration, account, reason string, until time.Duration, mut ...func(*contract.Record)) {
	f.poolChange(d, account, contract.TransitionCooldown, append([]func(*contract.Record){poolTReason(reason), poolTUntil(until)}, mut...)...)
}

func (f *poolFix) poolRecordProcess(p time.Time, phase contract.ProcessPhase, d time.Duration) {
	f.recs = append(f.recs, processAt(poolTAt(d), p, phase))
}

func (f *poolFix) poolCall(id string, start, end time.Duration, mut ...func(*ledgerapi.Summary)) {
	f.offset += 10
	s := ledgerapi.Summary{
		Record: contract.Record{
			Kind: contract.RecordCallEnd, At: poolTAt(end), CallID: id, ProcessStart: f.proc, Outcome: contract.OutcomeSuccess, Status: 200,
			Call: &contract.CallRecord{Start: poolTAt(start), Project: "p1", Policy: "standard", Model: "M1"},
		},
		Day: dayOf(poolTAt(end)), DayGeneration: 1, Offset: f.offset, Exact: true,
	}
	for _, m := range mut {
		m(&s)
	}
	f.rows = append(f.rows, s)
}

func poolTAttempt(account, model string, start, firstEvent time.Duration) func(*ledgerapi.Summary) {
	return func(s *ledgerapi.Summary) {
		c := s.Record.Call
		c.Attempts = append(c.Attempts, contract.AttemptRecord{Seq: len(c.Attempts) + 1, Account: account, Model: model, Start: poolTAt(start), FirstEvent: firstEvent, End: contract.AttemptSuccess})
	}
}

func poolTSkip(account string, reason contract.SkipReason, cause string, until time.Duration) func(*ledgerapi.Summary) {
	return func(s *ledgerapi.Summary) {
		x := contract.SkipRecord{Account: account, Reason: reason, Cause: cause}
		if until != 0 {
			x.Until = poolTAt(until)
		}
		s.Record.Call.Skips = append(s.Record.Call.Skips, x)
	}
}

func poolTWait(account string, start, dur time.Duration) func(*ledgerapi.Summary) {
	return func(s *ledgerapi.Summary) {
		s.Record.Call.Waits = append(s.Record.Call.Waits, contract.WaitRecord{Stage: contract.WaitQuotaRestore, Account: account, Start: poolTAt(start), Duration: dur})
	}
}

func poolTOutcome(o contract.OutcomeKind, code string) func(*ledgerapi.Summary) {
	return func(s *ledgerapi.Summary) { s.Record.Outcome, s.Record.Call.Code = o, code }
}

func poolTProject(project, policy string) func(*ledgerapi.Summary) {
	return func(s *ledgerapi.Summary) { s.Record.Call.Project, s.Record.Call.Policy = project, policy }
}

func poolTBrief(mut func(*contract.CallSummaries)) func(*ledgerapi.Summary) {
	return func(s *ledgerapi.Summary) {
		if s.Record.Call.Summaries == nil {
			s.Record.Call.Summaries = &contract.CallSummaries{Version: 1}
		}
		mut(s.Record.Call.Summaries)
	}
}

func (f *poolFix) poolFlight(id string, start time.Duration, detail bool, mut ...func(*ledgerapi.AdminCallDetail)) {
	d := ledgerapi.AdminCallDetail{Call: ledgerapi.AdminCall{ID: id, ProcessStart: f.proc, Start: poolTAt(start), Project: "p1", Policy: "standard", Model: "M1", Phase: ledgerapi.PhaseAttempting, Stats: &contract.CallStats{Version: 1}}, Detail: detail}
	for _, m := range mut {
		m(&d)
	}
	f.running = append(f.running, d)
}

func (f *poolFix) poolSnap() *snapshot {
	f.t.Helper()
	g := newRig(f.t, 64)
	for _, r := range f.recs {
		g.add(r)
	}
	v := g.snap()
	for _, r := range f.rows {
		v.days[r.Day] = dayState{generation: 1, bases: map[int]int64{0: 0}}
	}
	rows := f.rows
	for f.chunk > 0 && len(rows) >= f.chunk {
		b, err := pack(rows[:f.chunk])
		if err != nil {
			f.t.Fatal(err)
		}
		v.blocks, rows = append(v.blocks, b), rows[f.chunk:]
	}
	v.tail = rows
	if f.tweak != nil {
		f.tweak(&v)
	}
	return &v
}

func (f *poolFix) poolQctx() ledgerapi.QueryContext {
	cfg := f.cfg
	return ledgerapi.QueryContext{Now: f.now, Inflight: &ledgerapi.InflightSnapshot{Calls: f.running}, EventConfig: &cfg, ProcessStart: f.proc}
}

func (f *poolFix) poolDerive() (*membership, *snapshot) {
	f.t.Helper()
	snap := f.poolSnap()
	mem, err := eventMembership(context.Background(), snap, f.poolQctx(), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return mem, snap
}

func (f *poolFix) poolDeriveErr() error {
	_, err := eventMembership(context.Background(), f.poolSnap(), f.poolQctx(), nil)
	return err
}

func (f *poolFix) poolViewOf() *poolView {
	f.t.Helper()
	mem, snap := f.poolDerive()
	return &poolView{snap: snap, mem: mem, now: factsNS(f.now), gap: int64(f.cfg.MergeGap)}
}

func (v *poolView) poolKindList() []string {
	var out []string
	for _, e := range v.mem.events {
		out = append(out, e.Kind)
	}
	slices.Sort(out)
	return out
}

func (v *poolView) poolOne(t *testing.T) *poolEvent {
	t.Helper()
	if len(v.mem.events) != 1 {
		t.Fatalf("want one event, got %v", v.poolKindList())
	}
	return v.mem.events[0]
}

func (v *poolView) poolOnly(t *testing.T, kind string) *poolEvent {
	t.Helper()
	var found *poolEvent
	for _, e := range v.mem.events {
		if e.Kind == kind {
			if found != nil {
				t.Fatalf("two %s events", kind)
			}
			found = e
		}
	}
	if found == nil {
		t.Fatalf("no %s event among %v", kind, v.poolKindList())
	}
	return found
}

func (v *poolView) poolImpactOf(t *testing.T, id string, call string) string {
	t.Helper()
	for key, refs := range v.mem.calls() {
		if key.callID != call {
			continue
		}
		for _, ref := range refs {
			if ref.eventID == id {
				return poolImpactNames[ref.impact]
			}
		}
	}
	return ""
}

func (v *poolView) poolMembers(id string) []string {
	var out []string
	for key, refs := range v.mem.calls() {
		for _, ref := range refs {
			if ref.eventID == id {
				out = append(out, key.callID)
			}
		}
	}
	slices.Sort(out)
	return out
}

func poolTJoin(items []string) string { return strings.Join(items, ",") }
