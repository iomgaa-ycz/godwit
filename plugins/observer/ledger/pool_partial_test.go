package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func (v *poolView) poolPartialAt(from, until time.Duration) bool {
	return v.poolList(ledgerapi.Request{Window: ledgerapi.Window{From: poolTAt(from), Until: poolTAt(until)}}, ledgerapi.EventQuery{}).Partial
}

func (v *poolView) poolDetailPartial(t *testing.T, e *poolEvent) bool {
	t.Helper()
	out, err := v.poolDetail(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	return out.Partial
}

func TestPoolPartialCallIndexTrim(t *testing.T) {
	trim := func(floor time.Duration) func(*snapshot) {
		return func(v *snapshot) { v.status.CallsTrimmed, v.floor = true, poolTAt(floor) }
	}
	f := poolWorldFix(t)
	f.tweak = trim(5 * poolMin)
	v := f.poolViewOf()
	for _, c := range []struct {
		name       string
		from, till time.Duration
		want       bool
	}{{"range starts before the floor", 2 * poolMin, 45 * poolMin, true}, {"range starts after the floor", 20 * poolMin, 45 * poolMin, false}} {
		if got := v.poolPartialAt(c.from, c.till); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	g := poolWorldFix(t)
	g.tweak = trim(8 * poolMin)
	gv := g.poolViewOf()
	if !gv.poolPartialAt(12*poolMin, 45*poolMin) || gv.poolPartialAt(20*poolMin, 45*poolMin) {
		t.Fatal("a floor inside the merge_gap extension must mark the answer, and none beyond it")
	}
	h := poolWorldFix(t)
	h.tweak = trim(40 * poolMin)
	hv := h.poolViewOf()
	if !hv.poolDetailPartial(t, hv.poolOnly(t, ledgerapi.PoolEventQuota)) {
		t.Fatal("an ended event wholly before the floor must be partial")
	}
	unbounded := h.poolViewOf().poolList(ledgerapi.Request{}, ledgerapi.EventQuery{})
	if !unbounded.Partial {
		t.Fatal("period=all with a trimmed call index must be partial")
	}
}

func TestPoolPartialHotTrim(t *testing.T) {
	trim := func(day time.Duration) func(*snapshot) {
		return func(v *snapshot) {
			v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(day)}, true
		}
	}
	f := poolWorldFix(t)
	f.tweak = trim(time.Minute)
	v := f.poolViewOf()
	if !v.poolPartialAt(20*poolMin, 45*poolMin) || !v.poolPartialAt(1000*time.Hour, 1001*time.Hour) {
		t.Fatal("a hot trim marks every answer, whatever the range")
	}
	g := poolWorldFix(t)
	g.tweak = trim(-72 * time.Hour)
	if g.poolViewOf().poolPartialAt(20*poolMin, 45*poolMin) {
		t.Fatal("a floor whose day was deleted by retention is not a trim")
	}
	h := poolNewFix(t)
	h.tweak = trim(time.Minute)
	hv := h.poolViewOf()
	if got := hv.poolList(ledgerapi.Request{}, ledgerapi.EventQuery{}); !got.Partial || got.Total != 0 {
		t.Fatalf("a trimmed lock record must leave a partial answer without the event: %+v", got)
	}
}

func TestPoolPartialCounterSources(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*snapshot)
		qctx  func(*ledgerapi.QueryContext)
		store func(*store)
	}{
		{"skipped lines", func(v *snapshot) { v.status.SkippedLines = 1 }, nil, nil},
		{"write failures", nil, nil, func(s *store) { s.writeFailures = 1 }},
		{"maintenance failures", nil, nil, func(s *store) { s.maintenanceFailures = 1 }},
		{"observer queue dropped", nil, func(q *ledgerapi.QueryContext) { q.Evidence.ObserverRecordsDropped = true }, nil},
		{"records dropped", nil, func(q *ledgerapi.QueryContext) { q.Evidence.RecordDropped = 1 }, nil},
		{"stop records dropped", nil, func(q *ledgerapi.QueryContext) { q.Evidence.RecordStopDropped = 1 }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolWorldFix(t)
			f.tweak = c.tweak
			q := f.poolQctx()
			if c.qctx != nil {
				c.qctx(&q)
			}
			s := &store{cfg: config{RetentionDays: 30}}
			if c.store != nil {
				c.store(s)
			}
			snap := f.poolSnap()
			mem, err := s.deriveMembership(t.Context(), snap, q)
			if err != nil {
				t.Fatal(err)
			}
			v := &poolView{snap: snap, mem: mem, now: factsNS(f.now), gap: int64(f.cfg.MergeGap)}
			if !v.poolPartialAt(20*poolMin, 45*poolMin) || !v.poolPartialAt(1000*time.Hour, 1001*time.Hour) {
				t.Fatal("not partial for both ranges")
			}
		})
	}
	clean := poolWorldFix(t)
	if clean.poolViewOf().poolPartialAt(20*poolMin, 45*poolMin) {
		t.Fatal("a clean ledger is partial")
	}
}

func TestPoolPartialTruncationIgnoresTheRange(t *testing.T) {
	f, p1, _ := poolTCross(t)
	f.poolCool(5*poolMin, "a1", "quota", 100*poolMin, poolTIn(p1))
	v := f.poolViewOf()
	if !v.poolPartialAt(5000*time.Hour, 5001*time.Hour) {
		t.Fatal("a truncation without restore evidence marks answers far from it")
	}
}

func TestPoolPartialRowFlagsFollowTheRange(t *testing.T) {
	flag := func(m func(*ledgerapi.Summary)) []func(*ledgerapi.Summary) {
		return []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", 20*poolMin, time.Second), m}
	}
	sums := func(m func(*contract.CallSummaries)) []func(*ledgerapi.Summary) {
		return flag(poolTBrief(m))
	}
	cases := []struct {
		name string
		mut  []func(*ledgerapi.Summary)
		slow bool
		want bool
	}{
		{"unknown version", flag(func(s *ledgerapi.Summary) { s.UnknownVersion = true }), true, true},
		{"omitted without exact", flag(func(s *ledgerapi.Summary) { s.Exact, s.Record.Call.OmittedAttempts = false, 1 }), true, true},
		{"omitted but exact", flag(func(s *ledgerapi.Summary) { s.Record.Call.OmittedSkips = 1 }), true, false},
		{"attempt overflow", sums(func(s *contract.CallSummaries) { s.Attempts.Overflow.Count = 1 }), true, true},
		{"skip overflow", sums(func(s *contract.CallSummaries) { s.Skips.Overflow.Count = 1 }), true, true},
		{"wait overflow", sums(func(s *contract.CallSummaries) {
			s.Waits.Overflow.Stages = []contract.WaitStageTotal{{Stage: contract.WaitRound, Count: 1}}
		}), true, true},
		{"trigger overflow", sums(func(s *contract.CallSummaries) { s.Attempts.TriggerOverflow = 1 }), true, true},
		{"truncated bucket", sums(func(s *contract.CallSummaries) {
			s.Attempts.Buckets = []contract.AttemptBucket{{Account: "a9", Truncated: true}}
		}), true, true},
		{"slowest overflow over the threshold", sums(func(s *contract.CallSummaries) {
			s.Attempts.SlowestOverflow, s.Attempts.SlowestDroppedMaxNS = 1, int64(poolThreshold)
		}), true, true},
		{"slowest overflow under the threshold", sums(func(s *contract.CallSummaries) {
			s.Attempts.SlowestOverflow, s.Attempts.SlowestDroppedMaxNS = 1, int64(poolThreshold)-1
		}), true, false},
		{"slowest overflow with the switch off", sums(func(s *contract.CallSummaries) {
			s.Attempts.SlowestOverflow, s.Attempts.SlowestDroppedMaxNS = 1, int64(poolThreshold)
		}), false, false},
		{"watchdog overflow", sums(func(s *contract.CallSummaries) { s.Attempts.WatchdogOverflow = 1 }), true, true},
		{"truncated slow item", sums(func(s *contract.CallSummaries) {
			s.Attempts.Slowest = []contract.SlowCandidate{{Seq: 9, Account: "a9", Truncated: true}}
		}), true, true},
		{"truncated slow item with the switch off", sums(func(s *contract.CallSummaries) {
			s.Attempts.Slowest = []contract.SlowCandidate{{Seq: 9, Account: "a9", Truncated: true}}
		}), false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolQuotaFix(t)
			f.cfg.SlowFirstToken.Enabled = c.slow
			f.poolCall("x", 20*poolMin, 21*poolMin, c.mut...)
			v := f.poolViewOf()
			e := v.poolOnly(t, ledgerapi.PoolEventQuota)
			if got := v.poolDetailPartial(t, e); got != c.want {
				t.Fatalf("detail partial %v, want %v", got, c.want)
			}
			if v.poolPartialAt(5000*time.Hour, 5001*time.Hour) {
				t.Fatal("a flagged row 5000 hours away marks today's answer")
			}
		})
	}
}

func TestPoolPartialRangeEdgesUseMergeGap(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 100*poolMin, 101*poolMin, poolTAttempt("a9", "M9", 100*poolMin, time.Second), func(s *ledgerapi.Summary) { s.UnknownVersion = true })
	v := f.poolViewOf()
	if !v.poolPartialAt(95*poolMin, 99*poolMin) || !v.poolPartialAt(103*poolMin, 106*poolMin) {
		t.Fatal("a bad row within merge_gap of the range must mark the answer")
	}
	if v.poolPartialAt(20*poolMin, 40*poolMin) || v.poolPartialAt(120*poolMin, 130*poolMin) {
		t.Fatal("a bad row beyond merge_gap marked the answer")
	}
	all := v.poolList(ledgerapi.Request{}, ledgerapi.EventQuery{})
	if !all.Partial {
		t.Fatal("period=all must see every row, even one earlier than the earliest event")
	}
}

func TestPoolPartialPeriodAllSeesRowsBeforeTheEarliestEvent(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("old", 2*poolMin, 3*poolMin, poolTAttempt("a9", "M9", 2*poolMin, time.Second), func(s *ledgerapi.Summary) { s.UnknownVersion = true })
	v := f.poolViewOf()
	if !v.poolList(ledgerapi.Request{}, ledgerapi.EventQuery{}).Partial || v.poolPartialAt(20*poolMin, 40*poolMin) {
		t.Fatal("period=all must reach back past the earliest event; a bounded window must not")
	}
}

func TestPoolPartialEmptyPolicyAndRunningEvidence(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("bad", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second), poolTProject("p1", ""))
	v := f.poolViewOf()
	if !v.poolDetailPartial(t, v.poolOne(t)) || v.poolPartialAt(5000*time.Hour, 5001*time.Hour) {
		t.Fatal("an empty policy marks only answers whose range meets the call")
	}
	g := poolQuotaFix(t)
	g.poolFlight("dark", 20*poolMin, false)
	gv := g.poolViewOf()
	if !gv.poolPartialAt(5000*time.Hour, 5001*time.Hour) || !gv.poolDetailPartial(t, gv.poolOne(t)) {
		t.Fatal("an in-flight call without detail marks every answer")
	}
	h := poolQuotaFix(t)
	h.poolFlight("live", 20*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(20 * poolMin)}}
		d.Summaries = &contract.CallSummaries{Version: 1, Attempts: contract.AttemptSummary{Buckets: []contract.AttemptBucket{{Account: "a9", Truncated: true}}}}
		d.Call.Stats = &contract.CallStats{Version: 1}
	})
	hv := h.poolViewOf()
	if !hv.poolDetailPartial(t, hv.poolOne(t)) || hv.poolPartialAt(5000*time.Hour, 5001*time.Hour) {
		t.Fatal("a truncated bucket on a running call follows the range")
	}
}

func TestPoolPartialMissingStartRecord(t *testing.T) {
	cases := []struct {
		name      string
		start     bool
		now       time.Duration
		retention int
		want      bool
	}{
		{"missing and recent", false, 2 * time.Hour, 30, true},
		{"present", true, 2 * time.Hour, 30, false},
		{"missing and older than retention", false, 40 * 24 * time.Hour, 30, false},
		{"retention raised after the fact", false, 40 * 24 * time.Hour, 60, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolNewFix(t)
			if !c.start {
				f.recs = nil
			}
			f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
			f.now = poolTAt(c.now)
			s := &store{cfg: config{RetentionDays: c.retention}}
			mem, err := s.deriveMembership(t.Context(), f.poolSnap(), f.poolQctx())
			if err != nil {
				t.Fatal(err)
			}
			if mem.partial != c.want {
				t.Fatalf("partial %v want %v", mem.partial, c.want)
			}
		})
	}
}

func TestPoolHotDecodeFailureCountsAndErrors(t *testing.T) {
	f := poolNewFix(t)
	for i := range 3 * eventBlockSize {
		f.poolCool(time.Duration(i)*time.Second, "a1", "quota", time.Duration(i)*time.Second+poolMin)
	}
	f.tweak = func(v *snapshot) {
		if len(v.events.blocks) == 0 {
			t.Fatal("the fixture sealed no event block")
		}
		v.events.blocks[0] = &eventBlock{data: []byte("not a block"), count: v.events.blocks[0].count, first: v.events.blocks[0].first, last: v.events.blocks[0].last, spans: v.events.blocks[0].spans, meter: v.events.blocks[0].meter}
	}
	s := &store{cfg: config{RetentionDays: 30}}
	mem, err := s.deriveMembership(t.Context(), f.poolSnap(), f.poolQctx())
	if err == nil || mem != nil || !errors.Is(err, errPoolDecode) || s.maintenanceFailures != 1 {
		t.Fatalf("err %v maintenance %d", err, s.maintenanceFailures)
	}
}

func TestPoolClipped(t *testing.T) {
	cases := []struct {
		name  string
		tweak func(*snapshot)
		from  time.Duration
		want  bool
	}{
		{"hot floor after the request start", func(v *snapshot) { v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(30 * poolMin)}, true }, 10 * poolMin, true},
		{"hot floor before the request start", func(v *snapshot) { v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(5 * poolMin)}, true }, 10 * poolMin, false},
		{"hot floor day deleted", func(v *snapshot) { v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(-72 * time.Hour)}, true }, -100 * time.Hour, false},
		{"no floor at all", func(*snapshot) {}, 10 * poolMin, false},
		{"call floor after the request start", func(v *snapshot) { v.status.CallsTrimmed, v.floor = true, poolTAt(30*poolMin) }, 10 * poolMin, true},
		{"call floor before the request start", func(v *snapshot) { v.status.CallsTrimmed, v.floor = true, poolTAt(5*poolMin) }, 10 * poolMin, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolWorldFix(t)
			f.tweak = c.tweak
			got := f.poolViewOf().poolList(ledgerapi.Request{Window: ledgerapi.Window{From: poolTAt(c.from)}}, ledgerapi.EventQuery{})
			if got.Clipped != c.want {
				t.Fatalf("clipped %v", got.Clipped)
			}
		})
	}
	f := poolWorldFix(t)
	f.tweak = func(v *snapshot) { v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(30 * poolMin)}, true }
	if !f.poolViewOf().poolList(ledgerapi.Request{}, ledgerapi.EventQuery{}).Clipped {
		t.Fatal("period=all is pushed later by a floor")
	}
}

type countdownCtx struct {
	context.Context
	left int
}

func (c *countdownCtx) Err() error {
	c.left--
	if c.left < 0 {
		return context.Canceled
	}
	return nil
}

func poolBudgetFix(t *testing.T) *poolFix {
	t.Helper()
	f := poolNewFix(t)
	for i, a := range []string{"a1", "a2", "a3"} {
		f.poolCool(time.Duration(10+i)*poolMin, a, "quota", 30*poolMin)
		f.poolCall("c"+a, time.Duration(10+i)*poolMin, 40*poolMin, poolTAttempt(a, "M1", time.Duration(10+i)*poolMin, time.Second), poolTProject("p"+a, "standard"), poolTSkip(a, contract.SkipCooling, "quota", 30*poolMin))
	}
	for _, id := range []string{"r1", "r2"} {
		f.poolFlight(id, 12*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
			d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(12 * poolMin)}}
		})
	}
	return f
}

func TestPoolBudgetsAndCancel(t *testing.T) {
	if err := poolBudgetFix(t).poolDeriveErr(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	keys := map[string]func(*ledgerapi.EventBudget){
		"records":      func(b *ledgerapi.EventBudget) { b.Records = 1 },
		"fragments":    func(b *ledgerapi.EventBudget) { b.Fragments = 1 },
		"associations": func(b *ledgerapi.EventBudget) { b.Associations = 1 },
		"summaries":    func(b *ledgerapi.EventBudget) { b.Summaries = 1 },
		"inflight":     func(b *ledgerapi.EventBudget) { b.Inflight = 1 },
		"detail_items": func(b *ledgerapi.EventBudget) { b.DetailItems = 1 },
		"edges":        func(b *ledgerapi.EventBudget) { b.Edges = 1 },
		"hits":         func(b *ledgerapi.EventBudget) { b.Hits = 1 },
		"groups":       func(b *ledgerapi.EventBudget) { b.Groups = 1 },
	}
	for name, set := range keys {
		t.Run(name, func(t *testing.T) {
			f := poolBudgetFix(t)
			set(&f.cfg.Budget)
			s := &store{cfg: config{RetentionDays: 30}}
			mem, err := s.deriveMembership(t.Context(), f.poolSnap(), f.poolQctx())
			if !errors.Is(err, errPoolBudget) || mem != nil || s.maintenanceFailures != 0 || s.writeFailures != 0 {
				t.Fatalf("err %v maintenance %d", err, s.maintenanceFailures)
			}
		})
	}
	out := poolBudgetFix(t)
	out.cfg.Budget.OutputBytes = 1
	if err := out.poolDeriveErr(); err != nil {
		t.Fatalf("output_bytes is judged by the HTTP layer: %v", err)
	}
}

func TestPoolCancelBeatsBudgetAndIsPrompt(t *testing.T) {
	f := poolBudgetFix(t)
	f.cfg.Budget.Records = 1
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := &store{cfg: config{RetentionDays: 30}}
	if _, err := s.deriveMembership(ctx, f.poolSnap(), f.poolQctx()); !errors.Is(err, context.Canceled) || errors.Is(err, errPoolBudget) || s.maintenanceFailures != 0 {
		t.Fatalf("canceled with a budget of one: %v", err)
	}
	g := poolBudgetFix(t)
	g.chunk = 1
	canceled, finished := 0, 0
	for n := range 80 {
		_, err := eventMembership(&countdownCtx{Context: t.Context(), left: n}, g.poolSnap(), g.poolQctx(), nil)
		switch {
		case err == nil:
			finished++
		case errors.Is(err, context.Canceled) && !errors.Is(err, errPoolBudget):
			canceled++
		default:
			t.Fatalf("cancel after %d checks: %v", n, err)
		}
	}
	if canceled < 5 || finished == 0 {
		t.Fatalf("canceled %d finished %d", canceled, finished)
	}
	next, err := s.deriveMembership(t.Context(), g.poolSnap(), g.poolQctx())
	if err != nil || next.partial {
		t.Fatalf("the next derivation after a canceled one: %v partial %v", err, next != nil && next.partial)
	}
}
