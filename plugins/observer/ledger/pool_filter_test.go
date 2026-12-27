package ledger

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func filterInstall(s *store, snap snapshot) {
	s.mu.Lock()
	snap.version = s.cacheVersion + 1
	snap.status.Ready = true
	s.cacheVersion = snap.version
	clear(s.cache)
	s.mu.Unlock()
	s.pipe.published.Store(&snap)
}

func filterRun(t *testing.T, f *poolFix, req ledgerapi.Request) (ledgerapi.Result, error) {
	t.Helper()
	prev := f.tweak
	f.tweak = func(v *snapshot) {
		if prev != nil {
			prev(v)
		}
		v.status.Ready = true
	}
	defer func() { f.tweak = prev }()
	return new(store).poolFilterOn(t.Context(), f.poolQctx(), req, *f.poolSnap())
}

func filterCalls(t *testing.T, f *poolFix, flt ledgerapi.Filter) ledgerapi.Result {
	t.Helper()
	res, err := filterRun(t, f, ledgerapi.Request{Kind: "calls", Filter: flt, WithEvents: true, Limit: 100})
	if err != nil {
		t.Fatalf("%+v: %v", flt, err)
	}
	return res
}

func filterIDs(res ledgerapi.Result) []string {
	var ids []string
	for _, c := range res.Calls {
		ids = append(ids, c.Record.CallID)
	}
	slices.Sort(ids)
	return ids
}

func filterLive(f *poolFix) ledgerapi.Result {
	return f.poolViewOf().poolCalls(ledgerapi.EventQuery{})
}

func filterEventsOf(res ledgerapi.Result, id string) ([]ledgerapi.CallEvent, bool) {
	for _, c := range res.CallEvents {
		if c.Key.CallID == id {
			return c.Events, true
		}
	}
	return nil, false
}

func filterTwoEventStore(t *testing.T) (*store, ledgerapi.QueryContext, time.Time) {
	t.Helper()
	s := newStore(t, t.TempDir(), 1000)
	now := time.Now().Truncate(time.Second)
	proc := now.Add(-time.Hour)
	call := func(id string, accounts ...string) contract.Record {
		r := recordAt(id, now.Add(-5*time.Minute))
		r.ProcessStart, r.Call.Start, r.Call.Attempts = proc, now.Add(-25*time.Minute), nil
		for i, a := range accounts {
			r.Call.Attempts = append(r.Call.Attempts, contract.AttemptRecord{Seq: i + 1, Account: a, Model: "m1", Start: now.Add(-20*time.Minute + time.Duration(i)*time.Second), End: contract.AttemptSuccess, FirstEvent: time.Second})
		}
		return r
	}
	cool := func(account, reason string, order uint64) contract.Record {
		return contract.Record{Kind: contract.RecordAccountChange, At: now.Add(-30 * time.Minute), AccountID: account, ProcessStart: proc, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Order: order, Reason: reason, Until: now.Add(-10 * time.Minute)}}
	}
	nopolicy := call("nopolicy", "a1")
	nopolicy.Call.Policy = ""
	for _, r := range []contract.Record{processAt(proc, proc, contract.ProcessStarted), cool("a1", "quota", 1), cool("a2", "rate_limit", 2), call("both", "a1", "a2"), call("one", "a1"), call("free", "a9"), nopolicy} {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	qctx := poolStoreContext(now)
	qctx.Inflight = &ledgerapi.InflightSnapshot{Calls: []ledgerapi.AdminCallDetail{{
		Detail:   true,
		Call:     ledgerapi.AdminCall{ID: "live", ProcessStart: proc, Start: now.Add(-25 * time.Minute), Project: "alpha", Policy: "standard", Model: "m1", Phase: ledgerapi.PhaseAttempting, Stats: &contract.CallStats{Version: 1}},
		Attempts: []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "m1", Start: now.Add(-20 * time.Minute)}, {Seq: 2, Account: "a2", Model: "m1", Start: now.Add(-19 * time.Minute)}},
	}}}
	return s, qctx, now
}

func TestPoolFilterRowsCarryEveryEventOfTheCall(t *testing.T) {
	s, qctx, _ := filterTwoEventStore(t)
	q := func(req ledgerapi.Request) ledgerapi.Result {
		t.Helper()
		res, err := s.Query(t.Context(), qctx, req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		return res
	}
	listed := q(ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
	if len(listed.PoolEvents) != 2 {
		t.Fatalf("events %+v", listed.PoolEvents)
	}
	ids := []string{listed.PoolEvents[0].ID, listed.PoolEvents[1].ID}
	slices.Sort(ids)
	detail := q(ledgerapi.Request{Kind: "call", CallID: "both", ProcessStart: qctx.ProcessStart, ProcessGiven: true, WithEvents: true})
	if len(detail.Calls) != 1 || len(detail.CallEvents) != 1 || detail.CallEvents[0].Key.CallID != "both" || !detail.CallEvents[0].Key.ProcessStart.Equal(qctx.ProcessStart) {
		t.Fatalf("call request %+v", detail.CallEvents)
	}
	want := detail.CallEvents[0].Events
	if len(want) != 2 || want[0].ID != ids[0] || want[1].ID != ids[1] {
		t.Fatalf("both belongs to %+v, want %v in order", want, ids)
	}
	for _, f := range []ledgerapi.Filter{{Event: ids[0]}, {Event: ids[1]}, {Event: ids[0], EventImpact: want[0].Impact}, {EventImpact: want[0].Impact}} {
		res := q(ledgerapi.Request{Kind: "calls", Filter: f, WithEvents: true, Limit: 100})
		if len(res.CallEvents) != len(res.Calls) {
			t.Fatalf("%+v: %d events for %d rows", f, len(res.CallEvents), len(res.Calls))
		}
		seen := map[string]bool{}
		for _, c := range res.Calls {
			if seen[c.Record.CallID] {
				t.Errorf("%+v lists %s twice", f, c.Record.CallID)
			}
			seen[c.Record.CallID] = true
		}
		if res.Total != len(res.Calls) {
			t.Errorf("%+v: total %d for %d rows", f, res.Total, len(res.Calls))
		}
		for i, c := range res.Calls {
			if k := res.CallEvents[i].Key; k.CallID != c.Record.CallID || !k.ProcessStart.Equal(c.Record.ProcessStart) {
				t.Fatalf("%+v: row %d is %s but its events are for %+v", f, i, c.Record.CallID, k)
			}
		}
		if got, ok := filterEventsOf(res, "both"); !ok || !slices.Equal(got, want) {
			t.Errorf("%+v: both has %+v, want %+v", f, got, want)
		}
	}
	live, ok := filterEventsOf(q(ledgerapi.Request{Kind: ledgerapi.KindCallEvents, Event: &ledgerapi.EventQuery{}}), "live")
	if !ok || len(live) != 2 || live[0].ID != ids[0] || live[1].ID != ids[1] {
		t.Errorf("call_events for the call in flight: %v %+v", ok, live)
	}
	stats := q(ledgerapi.Request{Kind: "stats", Filter: ledgerapi.Filter{Event: ids[0]}, WithEvents: true})
	if stats.CallEvents != nil || stats.Overall.Calls == 0 {
		t.Fatalf("stats %+v", stats)
	}
}

func TestPoolFilterAnswersDoNotShareState(t *testing.T) {
	s, qctx, _ := filterTwoEventStore(t)
	req := ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{EventImpact: ledgerapi.ImpactWaited}, WithEvents: true, Limit: 100}
	first, err := s.Query(t.Context(), qctx, req)
	if err != nil || len(first.Calls) == 0 {
		t.Fatalf("first: %v %d", err, len(first.Calls))
	}
	if first.Calls[0].Record.Call == nil || len(first.Calls[0].Record.Call.Attempts) == 0 {
		t.Fatalf("the first row carries no attempts: %+v", first.Calls[0].Record)
	}
	was := first.Calls[0].Record.Call.Attempts[0].Account
	first.Calls[0].Record.Call.Attempts[0].Account = "changed"
	first.CallEvents[0].Events[0].ID = "changed"
	again, err := s.Query(t.Context(), qctx, req)
	if err != nil || again.Calls[0].Record.Call.Attempts[0].Account != was || again.CallEvents[0].Events[0].ID == "changed" {
		t.Fatalf("a second answer saw the first answer's changes: %v %+v", err, again.CallEvents)
	}
}

func TestPoolFilterNoneExcludesUndeterminedCalls(t *testing.T) {
	f := poolQuotaFix(t)
	touch := poolTAttempt("a1", "M1", 20*poolMin, time.Second)
	f.poolCall("member", 20*poolMin, 21*poolMin, touch)
	f.poolCall("bad", 22*poolMin, 23*poolMin, touch, poolTProject("p1", ""))
	f.poolCall("free", 30*poolMin, 31*poolMin, poolTAttempt("a8", "M8", 30*poolMin, time.Second))
	f.poolFlight("hidden", 25*poolMin, false)
	none := filterCalls(t, f, ledgerapi.Filter{Event: "none"})
	if ids := filterIDs(none); !slices.Equal(ids, []string{"free"}) || none.CallEvents[0].Events == nil || len(none.CallEvents[0].Events) != 0 {
		t.Fatalf("none: %v %+v", ids, none.CallEvents)
	}
	id := f.poolViewOf().poolOne(t).ID
	for _, flt := range []ledgerapi.Filter{{Event: id}, {EventImpact: ledgerapi.ImpactWaited}, {EventImpact: ledgerapi.ImpactUnsaved}, {EventImpact: ledgerapi.ImpactOther}} {
		if ids := filterIDs(filterCalls(t, f, flt)); slices.Contains(ids, "bad") {
			t.Errorf("%+v lists the call without a policy: %v", flt, ids)
		}
	}
	if ids := filterIDs(filterCalls(t, f, ledgerapi.Filter{Event: id})); !slices.Equal(ids, []string{"member"}) {
		t.Errorf("the event lists %v, want only the member", ids)
	}
	live := filterLive(f)
	if len(live.CallEvents) != 1 || live.CallEvents[0].Key.CallID != "hidden" || !live.CallEvents[0].Undetermined || len(live.CallEvents[0].Events) != 0 {
		t.Errorf("the call in flight without detail: %+v", live.CallEvents)
	}
}

func TestPoolFilterCallWithoutPolicyIsUndetermined(t *testing.T) {
	s, qctx, _ := filterTwoEventStore(t)
	q := func(req ledgerapi.Request) ledgerapi.Result {
		t.Helper()
		res, err := s.Query(t.Context(), qctx, req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		return res
	}
	detail := q(ledgerapi.Request{Kind: "call", CallID: "nopolicy", ProcessStart: qctx.ProcessStart, ProcessGiven: true, WithEvents: true})
	if len(detail.CallEvents) != 1 || !detail.CallEvents[0].Undetermined || len(detail.CallEvents[0].Events) != 0 {
		t.Fatalf("call: %+v", detail.CallEvents)
	}
	one := q(ledgerapi.Request{Kind: "call", CallID: "one", ProcessStart: qctx.ProcessStart, ProcessGiven: true, WithEvents: true})
	if len(one.CallEvents) != 1 || one.CallEvents[0].Undetermined || len(one.CallEvents[0].Events) != 1 {
		t.Fatalf("a call with a policy: %+v", one.CallEvents)
	}
	free := q(ledgerapi.Request{Kind: "call", CallID: "free", ProcessStart: qctx.ProcessStart, ProcessGiven: true, WithEvents: true})
	if len(free.CallEvents) != 1 || free.CallEvents[0].Undetermined || free.CallEvents[0].Events == nil || len(free.CallEvents[0].Events) != 0 {
		t.Fatalf("a call that belongs to no event: %+v", free.CallEvents)
	}
	for _, flt := range []ledgerapi.Filter{{Event: "none"}, {EventImpact: ledgerapi.ImpactWaited}, {EventImpact: ledgerapi.ImpactUnsaved}, {EventImpact: ledgerapi.ImpactOther}, {EventImpact: ledgerapi.ImpactAbsorbed}} {
		if _, ok := filterEventsOf(q(ledgerapi.Request{Kind: "calls", Filter: flt, WithEvents: true, Limit: 100}), "nopolicy"); ok {
			t.Errorf("%+v lists the call without a policy", flt)
		}
	}
	for _, e := range q(ledgerapi.Request{Kind: ledgerapi.KindPoolEvents}).PoolEvents {
		if _, ok := filterEventsOf(q(ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: e.ID}, WithEvents: true, Limit: 100}), "nopolicy"); ok {
			t.Errorf("%s lists the call without a policy", e.ID)
		}
	}
}

func TestPoolFilterDecodesOnlyTheBlocksWithMembers(t *testing.T) {
	build := func() *poolFix {
		f := poolQuotaFix(t)
		for i := range 40 {
			f.poolCall(fmt.Sprintf("x%02d", i), 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
		}
		for i := range 40 {
			f.poolCall(fmt.Sprintf("y%02d", i), 100*poolMin, 101*poolMin, poolTAttempt("a8", "M8", 100*poolMin, time.Second))
		}
		f.chunk = 16
		f.tweak = func(v *snapshot) {
			for _, b := range v.blocks[3:] {
				b.data = []byte("not a compressed block")
			}
		}
		return f
	}
	id := build().poolViewOf().poolOne(t).ID
	for _, flt := range []ledgerapi.Filter{{Event: id}, {EventImpact: ledgerapi.ImpactWaited}, {Event: id, EventImpact: ledgerapi.ImpactWaited}} {
		res, err := filterRun(t, build(), ledgerapi.Request{Kind: "calls", Filter: flt, WithEvents: true, Limit: 100})
		if err != nil || res.Total != 40 {
			t.Errorf("%+v: %v %d", flt, err, res.Total)
		}
	}
	if _, err := filterRun(t, build(), ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: "none"}, WithEvents: true}); err == nil {
		t.Error("none must read every block")
	}
}

func TestPoolFilterRefusesWhatItCannotAnswer(t *testing.T) {
	s, qctx, _ := filterTwoEventStore(t)
	id := ""
	for _, e := range func() []ledgerapi.PoolEvent {
		res, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
		if err != nil {
			t.Fatal(err)
		}
		return res.PoolEvents
	}() {
		id = e.ID
	}
	for _, tc := range []struct {
		name string
		req  ledgerapi.Request
	}{
		{"kind", ledgerapi.Request{Kind: "events", WithEvents: true}},
		{"malformed id", ledgerapi.Request{Kind: "calls", WithEvents: true, Filter: ledgerapi.Filter{Event: "ev-rate_limited-1"}}},
		{"unknown impact", ledgerapi.Request{Kind: "calls", WithEvents: true, Filter: ledgerapi.Filter{EventImpact: "lost"}}},
		{"none with an impact", ledgerapi.Request{Kind: "calls", WithEvents: true, Filter: ledgerapi.Filter{Event: "none", EventImpact: ledgerapi.ImpactWaited}}},
		{"a call lookup with a filter", ledgerapi.Request{Kind: "call", CallID: "one", ProcessStart: qctx.ProcessStart, ProcessGiven: true, WithEvents: true, Filter: ledgerapi.Filter{Event: id}}},
	} {
		if _, err := s.Query(t.Context(), qctx, tc.req); !errors.Is(err, errPoolFilter) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if _, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: "none"}}); err == nil {
		t.Error("an event filter without WithEvents must be refused")
	}
	if _, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: "none"}, WithEvents: true}); err == nil {
		t.Error("an event answer without an event configuration must be refused")
	}
	zero := qctx
	zero.EventConfig = &ledgerapi.EventConfig{}
	if _, err := s.Query(t.Context(), zero, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: "none"}, WithEvents: true}); err == nil || !strings.Contains(err.Error(), "slow_first_token.threshold") {
		t.Errorf("a zero event configuration: %v", err)
	}
	f := poolQuotaFix(t)
	f.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
	if _, err := new(store).poolFilterOn(t.Context(), f.poolQctx(), ledgerapi.Request{Kind: "calls", WithEvents: true}, *f.poolSnap()); !errors.Is(err, ledgerapi.ErrNotReady) {
		t.Errorf("a snapshot that is not ready: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := new(store).poolFilterOn(ctx, f.poolQctx(), ledgerapi.Request{Kind: "calls", WithEvents: true, Filter: ledgerapi.Filter{EventImpact: ledgerapi.ImpactWaited}}, *readySnap(f)); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled request: %v", err)
	}
}

type filterTrip struct {
	context.Context
	calls, at int
}

func (c *filterTrip) Err() error {
	c.calls++
	if c.at > 0 && c.calls >= c.at {
		return context.Canceled
	}
	return nil
}

func TestPoolFilterObservesCancelAtEachStep(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
	mem, snap := f.poolDerive()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := poolMemberRows(ctx, snap, mem, ledgerapi.Filter{Event: mem.events[0].ID}, ledgerapi.Window{}); !errors.Is(err, context.Canceled) {
		t.Errorf("before a member block: %v", err)
	}
	req := ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: "none"}, WithEvents: true, Limit: 100}
	count := &filterTrip{Context: t.Context()}
	if _, err := new(store).poolFilterOn(count, f.poolQctx(), req, *readySnap(f)); err != nil {
		t.Fatal(err)
	}
	trip := &filterTrip{Context: t.Context(), at: count.calls}
	if _, err := new(store).poolFilterOn(trip, f.poolQctx(), req, *readySnap(f)); !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "ledger: query: ") {
		t.Errorf("after encoding: %v", err)
	}
}

func readySnap(f *poolFix) *snapshot {
	snap := f.poolSnap()
	snap.status.Ready = true
	return snap
}

func filterGroupFilter(id string, g ledgerapi.ImpactGroup) ledgerapi.Filter {
	f := ledgerapi.Filter{Event: id, EventImpact: g.Impact, Policy: g.Policy}
	if g.Project == "none" {
		f.ProjectNone = true
	} else {
		f.Project = g.Project
	}
	if g.Impact == ledgerapi.ImpactUnsaved {
		if g.Code == "" {
			missing := true
			f.CodeMissing = &missing
		} else {
			f.Code = g.Code
		}
	}
	return f
}

func TestPoolFilterTotalsEqualTheImpactGroups(t *testing.T) {
	f := poolQuotaFix(t)
	touch := poolTAttempt("a1", "M1", 20*poolMin, time.Second)
	f.poolCall("ok1", 20*poolMin, 21*poolMin, touch)
	f.poolCall("ok2", 21*poolMin, 22*poolMin, touch)
	f.poolCall("lost", 22*poolMin, 23*poolMin, touch, poolTOutcome(contract.OutcomeExhausted, ""))
	f.poolCall("lost2", 23*poolMin, 24*poolMin, touch, poolTOutcome(contract.OutcomeExhausted, "upstream_unavailable"))
	f.poolCall("rejected", 24*poolMin, 25*poolMin, touch, poolTOutcome(contract.OutcomeRequestRejected, "request_rejected"), poolTProject("p2", "strict"))
	f.poolCall("loose", 25*poolMin, 26*poolMin, touch, poolTProject("", "standard"))
	f.poolFlight("r1", 30*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(30 * poolMin)}}
	})
	f.poolFlight("r2", 31*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
		d.Call.Phase, d.Call.Stage, d.Call.Account = ledgerapi.PhaseWaiting, contract.WaitQuotaRestore, "a1"
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(31 * poolMin)}}
	})
	v := f.poolViewOf()
	e := v.poolOne(t)
	detail, err := v.poolDetail(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	finished, impacts, codeGroups := 0, map[string]bool{}, 0
	for _, g := range detail.EventImpact.Groups {
		if g.Impact == ledgerapi.ImpactMoved || g.Impact == ledgerapi.ImpactStillWaiting {
			live := filterLive(f)
			n := 0
			for _, c := range live.CallEvents {
				if slices.ContainsFunc(c.Events, func(x ledgerapi.CallEvent) bool { return x.ID == e.ID && x.Impact == g.Impact }) {
					n++
				}
			}
			if n != g.Calls {
				t.Errorf("%+v: %d in flight", g, n)
			}
			continue
		}
		impacts[g.Impact] = true
		if g.Impact == ledgerapi.ImpactUnsaved && g.Code != "" {
			codeGroups++
		}
		finished += g.Calls
		if res := filterCalls(t, f, filterGroupFilter(e.ID, g)); res.Total != g.Calls {
			t.Errorf("%+v: %d calls", g, res.Total)
		}
	}
	if got := filterCalls(t, f, ledgerapi.Filter{Event: e.ID}).Total; got != finished {
		t.Errorf("the event lists %d calls, its finished groups hold %d", got, finished)
	}
	if !impacts[ledgerapi.ImpactWaited] || !impacts[ledgerapi.ImpactUnsaved] || !impacts[ledgerapi.ImpactOther] || codeGroups == 0 {
		t.Fatalf("the world is too thin: %v, %d coded groups, groups %+v", impacts, codeGroups, detail.EventImpact.Groups)
	}
}

func TestPoolFilterTotalsEqualTheImpactGroupsAtScale(t *testing.T) {
	t.Parallel()
	w := poolBenchWorld(t, 10_000, benchDists[0], 6*time.Second)
	s, _, err := acquire(config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	filterInstall(s, w.snap)
	version := s.pipe.published.Load().version
	qctx := w.poolQctx()
	q := func(req ledgerapi.Request) ledgerapi.Result {
		t.Helper()
		res, err := s.Query(t.Context(), qctx, req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		return res
	}
	groups := 0
	for _, e := range q(ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Limit: 500}).PoolEvents {
		sum := 0
		for _, g := range q(ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: e.ID}}).EventImpact.Groups {
			if g.Impact == ledgerapi.ImpactMoved || g.Impact == ledgerapi.ImpactStillWaiting {
				continue
			}
			groups++
			sum += g.Calls
			if got := q(ledgerapi.Request{Kind: "calls", Filter: filterGroupFilter(e.ID, g), WithEvents: true, Limit: 1}).Total; got != g.Calls {
				t.Errorf("%s %+v: calls %d, group %d", e.ID, g, got, g.Calls)
			}
		}
		if got := q(ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: e.ID}, WithEvents: true, Limit: 1}).Total; got != sum {
			t.Errorf("%s: event lists %d calls, groups hold %d", e.ID, got, sum)
		}
	}
	if groups == 0 || s.pipe.published.Load().version != version {
		t.Fatalf("groups %d, version %d to %d", groups, version, s.pipe.published.Load().version)
	}
}

func TestPoolFilterStatsAgreeWithTheListAcrossWindows(t *testing.T) {
	f := poolNewFix(t)
	old := poolTAt(-12 * 24 * time.Hour)
	f.proc = old
	f.recs = nil
	f.poolRecordProcess(old, contract.ProcessStarted, -12*24*time.Hour)
	day := 24 * time.Hour
	f.poolCool(-10*day, "a1", "quota", -10*day+30*poolMin)
	f.poolCall("old1", -10*day+5*poolMin, -10*day+6*poolMin, poolTAttempt("a1", "M1", -10*day+5*poolMin, time.Second))
	f.poolCool(-time.Hour, "a2", "rate_limit", -time.Hour+30*poolMin)
	f.poolCall("new1", -time.Hour+5*poolMin, -time.Hour+6*poolMin, poolTAttempt("a2", "M2", -time.Hour+5*poolMin, time.Second))
	f.poolCall("new2", -time.Hour+7*poolMin, -time.Hour+8*poolMin, poolTAttempt("a2", "M2", -time.Hour+7*poolMin, time.Second))
	f.poolCall("free", -2*time.Hour, -2*time.Hour+poolMin, poolTAttempt("a9", "M9", -2*time.Hour, time.Second))
	events := map[string]string{}
	for _, e := range f.poolViewOf().mem.events {
		events[e.Kind] = e.ID
	}
	if len(events) != 2 {
		t.Fatalf("events %v", events)
	}
	windows := map[string]ledgerapi.Window{"period=all": {}, "7 days": {From: f.now.Add(-7 * day), Until: f.now}}
	filters := []ledgerapi.Filter{
		{Event: events[ledgerapi.PoolEventQuota]},
		{Event: events[ledgerapi.PoolEventRateLimit]},
		{Event: "none"},
		{EventImpact: ledgerapi.ImpactWaited},
		{EventImpact: ledgerapi.ImpactOther},
		{Event: "ev-rate_limited-1700000000000-ffffffffffffffffffffffffffffffff"},
	}
	want := map[string][2]int{"period=all": {}, "7 days": {}}
	for name, w := range windows {
		for _, flt := range filters {
			list, err := filterRun(t, f, ledgerapi.Request{Kind: "calls", Window: w, Filter: flt, WithEvents: true, Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			stats, err := filterRun(t, f, ledgerapi.Request{Kind: "stats", Window: w, Filter: flt, WithEvents: true})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Overall.Calls != list.Total || stats.Total != list.Total {
				t.Errorf("%s %+v: stats %d (total %d), list %d", name, flt, stats.Overall.Calls, stats.Total, list.Total)
			}
			if flt.Event == events[ledgerapi.PoolEventQuota] {
				want[name] = [2]int{list.Total, len(list.Calls)}
			}
		}
	}
	if want["period=all"][0] != 1 || want["7 days"][0] != 0 {
		t.Errorf("the ten-day-old event: %v", want)
	}
	paged, err := filterRun(t, f, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Event: events[ledgerapi.PoolEventRateLimit]}, WithEvents: true, Offset: 50, Limit: 10})
	if err != nil || paged.Total != 2 || len(paged.Calls) != 0 || len(paged.CallEvents) != 0 {
		t.Errorf("offset beyond the total: %v %d %d", err, paged.Total, len(paged.Calls))
	}
}
