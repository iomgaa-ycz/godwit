package ledger

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const poolMin = time.Minute

func poolWorldFix(t *testing.T) *poolFix {
	t.Helper()
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
	f.poolCall("c1", 10*poolMin, 11*poolMin, poolTAttempt("a1", "M1", 10*poolMin, time.Second))
	f.poolChange(30*poolMin, "a2", contract.TransitionCooldown, poolTReason("rate_limit"), poolTUntil(40*poolMin))
	f.poolCall("c2", 30*poolMin, 31*poolMin, poolTAttempt("a2", "M2", 30*poolMin, time.Second), poolTProject("", "standard"))
	f.poolChange(50*poolMin, "a3", contract.TransitionCredentialLocked)
	f.poolCall("c3", 55*poolMin, 56*poolMin, poolTAttempt("a3", "M3", 55*poolMin, time.Second))
	f.poolCall("c4", 70*poolMin, 72*poolMin, poolTAttempt("a9", "M9", 70*poolMin, 90*time.Second))
	return f
}

func poolKindsOf(r ledgerapi.Result) string {
	var out []string
	for _, e := range r.PoolEvents {
		out = append(out, e.Kind)
	}
	return poolTJoin(out)
}

func TestPoolListFilteringSortingAndPaging(t *testing.T) {
	yes, no := true, false
	win := func(from, until time.Duration) ledgerapi.Window {
		w := ledgerapi.Window{}
		if from != 0 {
			w.From = poolTAt(from)
		}
		if until != 0 {
			w.Until = poolTAt(until)
		}
		return w
	}
	const (
		q, r, c, s = "quota_exhausted", "rate_limited", "credential_locked", "slow_first_token"
	)
	cases := []struct {
		name string
		req  ledgerapi.Request
		ev   ledgerapi.EventQuery
		want string
		rows int
	}{
		{"all", ledgerapi.Request{}, ledgerapi.EventQuery{}, poolTJoin([]string{q, r, c, s}), 4},
		{"window inside one event", ledgerapi.Request{Window: win(25*poolMin, 45*poolMin)}, ledgerapi.EventQuery{}, r, 1},
		{"touching the end is not an intersection", ledgerapi.Request{Window: win(20*poolMin, 45*poolMin)}, ledgerapi.EventQuery{}, r, 1},
		{"touching the start is not an intersection", ledgerapi.Request{Window: win(1*poolMin, 10*poolMin)}, ledgerapi.EventQuery{}, "", 0},
		{"open event ends at now", ledgerapi.Request{Window: win(100*poolMin, 110*poolMin)}, ledgerapi.EventQuery{}, c, 1},
		{"ongoing", ledgerapi.Request{}, ledgerapi.EventQuery{Ongoing: &yes}, c, 1},
		{"finished", ledgerapi.Request{}, ledgerapi.EventQuery{Ongoing: &no}, poolTJoin([]string{q, r, s}), 3},
		{"account", ledgerapi.Request{Filter: ledgerapi.Filter{Account: "a2"}}, ledgerapi.EventQuery{}, r, 1},
		{"model in another case", ledgerapi.Request{Filter: ledgerapi.Filter{Model: "m1"}}, ledgerapi.EventQuery{}, q, 1},
		{"project", ledgerapi.Request{Filter: ledgerapi.Filter{Project: "p1"}}, ledgerapi.EventQuery{}, poolTJoin([]string{q, c, s}), 3},
		{"no project", ledgerapi.Request{Filter: ledgerapi.Filter{ProjectNone: true}}, ledgerapi.EventQuery{}, r, 1},
		{"kinds", ledgerapi.Request{}, ledgerapi.EventQuery{Kinds: []string{q, r, q}}, poolTJoin([]string{q, r}), 2},
		{"sort by end descending", ledgerapi.Request{Sort: "end", Desc: true}, ledgerapi.EventQuery{}, poolTJoin([]string{c, s, r, q}), 4},
		{"sort by start descending", ledgerapi.Request{Sort: "start", Desc: true}, ledgerapi.EventQuery{}, poolTJoin([]string{s, c, r, q}), 4},
		{"offset and limit", ledgerapi.Request{Offset: 1, Limit: 2}, ledgerapi.EventQuery{}, poolTJoin([]string{r, c}), 2},
		{"offset past the end", ledgerapi.Request{Offset: 9}, ledgerapi.EventQuery{}, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := poolWorldFix(t)
			got := f.poolViewOf().poolList(tc.req, tc.ev)
			if poolKindsOf(got) != tc.want || len(got.PoolEvents) != tc.rows {
				t.Fatalf("got %q, want %q", poolKindsOf(got), tc.want)
			}
			if tc.req.Offset == 0 && tc.req.Limit == 0 && got.Total != tc.rows {
				t.Fatalf("total %d, want %d", got.Total, tc.rows)
			}
		})
	}
}

func TestPoolListUnboundedWindowAndTotals(t *testing.T) {
	f := poolWorldFix(t)
	got := f.poolViewOf().poolList(ledgerapi.Request{Offset: 3, Limit: 1}, ledgerapi.EventQuery{})
	if got.Total != 4 || len(got.PoolEvents) != 1 || !got.Window.From.Equal(poolTAt(10*poolMin)) || !got.Window.Until.Equal(f.now) {
		t.Fatalf("total %d rows %d window %+v", got.Total, len(got.PoolEvents), got.Window)
	}
	empty := poolNewFix(t).poolViewOf().poolList(ledgerapi.Request{}, ledgerapi.EventQuery{})
	if empty.Total != 0 || empty.PoolEvents == nil || !empty.Window.From.Equal(poolNewFix(t).now) {
		t.Fatalf("empty %+v", empty)
	}
}

func TestPoolListTiesFollowTheIDAndLimitsClamp(t *testing.T) {
	f := poolNewFix(t)
	f.cfg.MergeGap = 0
	for i := range 600 {
		f.poolCool(10*poolMin, fmt.Sprintf("a%03d", i), "quota", 20*poolMin)
	}
	v := f.poolViewOf()
	asc := v.poolList(ledgerapi.Request{Limit: 1000}, ledgerapi.EventQuery{})
	desc := v.poolList(ledgerapi.Request{Limit: 1000, Desc: true}, ledgerapi.EventQuery{})
	ids := func(r ledgerapi.Result) []string {
		var out []string
		for _, e := range r.PoolEvents {
			out = append(out, e.ID)
		}
		return out
	}
	if len(asc.PoolEvents) != poolMaxLimit || asc.Total != 600 || !slices.IsSorted(ids(asc)) || ids(desc)[0] != slices.Max(ids(desc)) {
		t.Fatalf("rows %d total %d sorted %v", len(asc.PoolEvents), asc.Total, slices.IsSorted(ids(asc)))
	}
	if def := v.poolList(ledgerapi.Request{}, ledgerapi.EventQuery{}); len(def.PoolEvents) != poolDefaultLimit {
		t.Fatalf("default limit gave %d rows", len(def.PoolEvents))
	}
}

func TestPoolRequestValidation(t *testing.T) {
	long := []string{"quota_exhausted", "rate_limited", "upstream_down", "credential_locked", "slow_first_token"}
	cases := []struct {
		name string
		req  ledgerapi.Request
		want error
	}{
		{"five kinds", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Event: &ledgerapi.EventQuery{Kinds: long}}, nil},
		{"duplicates count", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Event: &ledgerapi.EventQuery{Kinds: append(slices.Clone(long), "rate_limited")}}, ledgerapi.ErrBadKind},
		{"empty item", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Event: &ledgerapi.EventQuery{Kinds: []string{""}}}, ledgerapi.ErrBadKind},
		{"unknown item", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Event: &ledgerapi.EventQuery{Kinds: []string{"nope"}}}, ledgerapi.ErrBadKind},
		{"space", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Event: &ledgerapi.EventQuery{Kinds: []string{" quota_exhausted"}}}, ledgerapi.ErrBadKind},
		{"nothing given", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents}, nil},
		{"bad id", ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: "ev-x"}}, ledgerapi.ErrBadEventID},
		{"missing id", ledgerapi.Request{Kind: ledgerapi.KindEventImpact}, ledgerapi.ErrBadEventID},
		{"long id", ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: "ev-quota_exhausted-1772366400000-00000000000000000000000000000000"}}, nil},
		{"too many keys", ledgerapi.Request{Kind: ledgerapi.KindCallEvents, Event: &ledgerapi.EventQuery{CallKeys: make([]ledgerapi.CallKey, 501)}}, errors.New("many")},
		{"bad sort", ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Sort: "id"}, errors.New("sort")},
	}
	for _, c := range cases {
		_, err := poolRequest(c.req)
		switch {
		case c.want == nil && err != nil, c.want != nil && err == nil:
			t.Errorf("%s: %v", c.name, err)
		case errors.Is(c.want, ledgerapi.ErrBadKind) != errors.Is(err, ledgerapi.ErrBadKind), errors.Is(c.want, ledgerapi.ErrBadEventID) != errors.Is(err, ledgerapi.ErrBadEventID):
			t.Errorf("%s: wrong sentinel %v", c.name, err)
		}
	}
}

func TestPoolDetailAndRecovery(t *testing.T) {
	f := poolWorldFix(t)
	f.poolCool(60*poolMin, "a5", "quota", 200*poolMin)
	f.poolCool(80*poolMin, "a6", "rate_limit", 300*poolMin)
	f.poolChange(100*poolMin, "a7", contract.TransitionBreakerOpened)
	f.cfg.MergeGap = 0
	v := f.poolViewOf()
	byKind := func(kind string) *poolEvent {
		var out *poolEvent
		for _, e := range v.mem.events {
			if e.Kind == kind && (out == nil || e.Start.After(out.Start)) {
				out = e
			}
		}
		return out
	}
	cases := []struct {
		name     string
		ev       *poolEvent
		recovery string
		recovers time.Duration
	}{
		{"over", byKind(ledgerapi.PoolEventQuota), ledgerapi.RecoveryOpen, 200 * poolMin},
		{"person", byKind(ledgerapi.PoolEventLocked), ledgerapi.RecoveryPerson, 0},
		{"breaker only", byKind(ledgerapi.PoolEventDown), ledgerapi.RecoveryOpen, 0},
		{"rate limited open", byKind(ledgerapi.PoolEventRateLimit), ledgerapi.RecoveryOpen, 300 * poolMin},
	}
	for _, c := range cases {
		got, err := v.poolDetail(c.ev.ID)
		if err != nil || got.EventImpact.Event.Recovery != c.recovery {
			t.Fatalf("%s: %v %+v", c.name, err, got.EventImpact)
		}
		want := time.Time{}
		if c.recovers != 0 {
			want = poolTAt(c.recovers)
		}
		if !got.EventImpact.Event.RecoversAt.Equal(want) {
			t.Errorf("%s: recovers at %v, want %v", c.name, got.EventImpact.Event.RecoversAt, want)
		}
	}
	finished := v.poolOnly(t, ledgerapi.PoolEventSlow)
	if got, _ := v.poolDetail(finished.ID); got.EventImpact.Event.Recovery != ledgerapi.RecoveryOver || !got.Window.From.Equal(finished.Start) || !got.Window.Until.Equal(f.now) {
		t.Fatalf("finished %+v window %+v", got.EventImpact.Event, got.Window)
	}
	if _, err := v.poolDetail("ev-quota_exhausted-1772366400000-" + "0123456789abcdef0123456789abcdef"); !errors.Is(err, ledgerapi.ErrEventNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestPoolAccountSpansPerAccount(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
	f.poolCall("c1", 10*poolMin, 11*poolMin, poolTAttempt("a1", "M1", 10*poolMin, time.Second))
	f.poolCool(18*poolMin, "a2", "quota", 40*poolMin)
	f.poolCall("c2", 18*poolMin, 19*poolMin, poolTAttempt("a2", "m1", 18*poolMin, time.Second))
	e := f.poolViewOf().poolOne(t)
	want := []ledgerapi.AccountSpan{
		{Account: "a1", Channel: "cooldown", Start: poolTAt(10 * poolMin), End: poolTAt(20 * poolMin)},
		{Account: "a2", Channel: "cooldown", Start: poolTAt(18 * poolMin), End: poolTAt(40 * poolMin)},
	}
	if len(e.AccountSpans) != 2 {
		t.Fatalf("spans %+v", e.AccountSpans)
	}
	for i, w := range want {
		g := e.AccountSpans[i]
		if g.Account != w.Account || g.Channel != w.Channel || !g.Start.Equal(w.Start) || !g.End.Equal(w.End) {
			t.Errorf("span %d: %+v, want %+v", i, g, w)
		}
	}
}

func TestPoolInflightSwitchOff(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolFlight("r1", 20*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(20 * poolMin)}}
	})
	f.poolFlight("r2", 20*poolMin, false)
	on, _ := f.poolDerive()
	f.cfg.InFlight = false
	off, _ := f.poolDerive()
	if len(on.running) != 2 || on.events[0].AffectedCalls != 1 || !on.partial {
		t.Fatalf("on: %d running, %d affected, partial %v", len(on.running), on.events[0].AffectedCalls, on.partial)
	}
	if len(off.running) != 0 || len(off.events) != 1 || off.events[0].AffectedCalls != 0 || off.partial {
		t.Fatalf("off: %d running, partial %v", len(off.running), off.partial)
	}
}

func TestPoolCallEventsAnswer(t *testing.T) {
	f := poolQuotaFix(t)
	touch := poolTAttempt("a1", "M1", 20*poolMin, time.Second)
	f.poolCall("done", 20*poolMin, 21*poolMin, touch)
	f.poolCall("free", 30*poolMin, 31*poolMin, poolTAttempt("a8", "M8", 30*poolMin, time.Second))
	f.poolCall("bad", 22*poolMin, 23*poolMin, touch, poolTProject("p1", ""))
	f.poolFlight("live", 20*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(20 * poolMin)}}
	})
	f.poolFlight("dark", 20*poolMin, false)
	f.poolFlight("idle", 20*poolMin, true)
	v := f.poolViewOf()
	id := v.poolOne(t).ID
	key := func(call string) ledgerapi.CallKey { return ledgerapi.CallKey{ProcessStart: f.proc, CallID: call} }
	got := v.poolCalls(ledgerapi.EventQuery{CallKeys: []ledgerapi.CallKey{key("done"), key("free"), key("bad"), key("ghost"), key("live")}})
	byID := map[string]ledgerapi.CallEvents{}
	for _, c := range got.CallEvents {
		byID[c.Key.CallID] = c
	}
	if len(byID) != 5 || byID["free"].Key.CallID != "" || byID["ghost"].Key.CallID != "" {
		t.Fatalf("answered %v", byID)
	}
	if e := byID["done"]; e.Undetermined || len(e.Events) != 1 || e.Events[0] != (ledgerapi.CallEvent{ID: id, Impact: "waited"}) {
		t.Fatalf("done %+v", e)
	}
	if e := byID["live"]; len(e.Events) != 1 || e.Events[0].Impact != "moved" {
		t.Fatalf("live %+v", e)
	}
	if e := byID["idle"]; e.Undetermined || e.Events == nil || len(e.Events) != 0 {
		t.Fatalf("idle %+v", e)
	}
	for _, name := range []string{"bad", "dark"} {
		if e := byID[name]; !e.Undetermined || e.Events != nil {
			t.Fatalf("%s %+v", name, e)
		}
	}
	if only := v.poolCalls(ledgerapi.EventQuery{}); len(only.CallEvents) != 3 {
		t.Fatalf("no keys answered %d", len(only.CallEvents))
	}
	f.cfg.InFlight = false
	if off := f.poolViewOf().poolCalls(ledgerapi.EventQuery{}); len(off.CallEvents) != 0 {
		t.Fatalf("running=false answered %d", len(off.CallEvents))
	}
}

func TestPoolMembershipExport(t *testing.T) {
	f := poolWorldFix(t)
	f.poolFlight("live", 12*poolMin, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a2", Model: "M2", Start: poolTAt(35 * poolMin)}}
	})
	f.poolFlight("dark", 12*poolMin, false)
	f.chunk = 2
	v := f.poolViewOf()
	for _, e := range v.mem.events {
		refs := v.mem.endedRefs()[e.ID]
		finished := 0
		for _, n := range e.finished {
			finished += n
		}
		if len(refs) != finished {
			t.Fatalf("event %s: %d ended refs for %d finished calls", e.Kind, len(refs), finished)
		}
		if members := v.poolMembers(e.ID); len(members) != e.AffectedCalls {
			t.Fatalf("event %s: %d members, affected %d", e.Kind, len(members), e.AffectedCalls)
		}
		for _, ref := range refs {
			row := v.poolRowOf(t, ref)
			if got := v.poolImpactOf(t, e.ID, row); got != poolImpactNames[ref.impact] {
				t.Fatalf("row %s: impact %q vs %q", row, got, poolImpactNames[ref.impact])
			}
		}
	}
	for _, key := range []callKey{poolCallKey(f.proc, "dark")} {
		if _, ok := v.mem.undetermined[key]; !ok || len(v.mem.calls()[key]) != 0 {
			t.Fatalf("undetermined %v", key)
		}
	}
}

func (v *poolView) poolRowOf(t *testing.T, ref memberRef) string {
	t.Helper()
	if ref.block >= 0 {
		f := v.snap.blocks[ref.block].facts
		for i := range f.rows {
			if f.rows[i].ord == ref.row {
				return string(f.ids[f.rows[i].idStart : f.rows[i].idStart+uint32(f.rows[i].idLen)])
			}
		}
	}
	f, err := project(v.snap.tail)
	if err != nil {
		t.Fatal(err)
	}
	for i := range f.rows {
		if f.rows[i].ord == ref.row {
			return string(f.ids[f.rows[i].idStart : f.rows[i].idStart+uint32(f.rows[i].idLen)])
		}
	}
	t.Fatalf("no row for %+v", ref)
	return ""
}
