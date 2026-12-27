package account

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestApplyWatchdogWaitsAloneKeepsTheAccount(t *testing.T) {
	old := WatchdogWaits{FirstEvent: 30 * time.Second, EventGap: 120 * time.Second}
	next := WatchdogWaits{FirstEvent: 60 * time.Second, EventGap: 3600 * time.Second}
	withWaits := func(a Account, w WatchdogWaits) Account { a.Watchdog = w; return a }

	tb := newTable(t, withWaits(acct("a", "m"), old), acct("b", "m"))
	cands, _ := tb.Candidates("m", t0, nil, nil)
	if len(cands) != 2 || cands[0].Watchdog != old || cands[1].Watchdog != (WatchdogWaits{}) {
		t.Fatalf("candidate waits %+v, want a's as configured and b's zero", cands)
	}
	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	win := []contract.QuotaWindow{{Name: "5h", Used: 10}}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
		t.Fatal(err)
	}
	pending(tb)

	applyList(t, tb, withWaits(acct("a", "m"), next), acct("b", "m"))

	wantGens(t, tb, map[string]uint64{"a": 1, "b": 1})
	if pending(tb) {
		t.Error("a change of watchdog waits told Changed")
	}
	wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1})
	wantQuotas(t, tb, []contract.QuotaRecord{{AccountID: "a", Windows: win, ObservedAt: t0}})
	if cands, _ := tb.Candidates("m", t0.Add(time.Minute), nil, nil); len(cands) != 2 || cands[0].Watchdog != next || cands[0].Generation != 1 {
		t.Errorf("candidates %+v, want a with the new waits at generation 1", cands)
	}
	if got := tb.Accounts()[0].Watchdog; got != next {
		t.Errorf("Accounts()[0].Watchdog = %+v, want %+v (a reload starts from the list)", got, next)
	}
	if err := tb.Fail("a", gen1, "m", rateLimit(0), false, t0); err != nil {
		t.Errorf("Fail with the generation from before the change of waits: %v", err)
	}

	applyList(t, tb, acct("a", "m"), acct("b", "m"))
	if cands, _ := tb.Candidates("m", t0.Add(time.Hour), nil, nil); cands[0].Account.ID != "a" || cands[0].Watchdog != (WatchdogWaits{}) {
		t.Errorf("candidates %+v after the waits were taken off, want a with none", cands)
	}
	wantGens(t, tb, map[string]uint64{"a": 1})
}

func TestApplyWatchdogWaitsKeepsDiscoveryIdentity(t *testing.T) {
	a := autoAcct("a", "hand")
	a.Settings = []byte(`{"a":1}`)
	a.Watchdog = WatchdogWaits{EventGap: 120 * time.Second}
	tb := newTable(t, a)
	id := identityOf(t, tb, "a")
	if _, err := tb.SetGoodList("a", id, []string{"listed"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	var deleted bool
	tb.SetListSink(func(_ string, _ string, names []string, _ time.Time) { deleted = deleted || names == nil })

	a.Watchdog = WatchdogWaits{EventGap: 3600 * time.Second, FirstEvent: 90 * time.Second}
	applyAccount(t, tb, a)

	if got := identityOf(t, tb, "a"); got != id {
		t.Fatalf("discovery identity moved from %q to %q", id, got)
	}
	s := tb.adminStatus(tb.byID["a"], time.Now()).Discovery
	if len(s.Models) != 1 || s.Models[0] != "listed" || deleted {
		t.Fatalf("list lost without an identity change: %+v deleted=%v", s, deleted)
	}
	if got := tb.Accounts()[0].Watchdog; got != a.Watchdog {
		t.Fatalf("table holds %+v, want the reloaded %+v", got, a.Watchdog)
	}
}

func TestTemplateCandidatesCarryWatchdogWaits(t *testing.T) {
	waits := WatchdogWaits{FirstEvent: 45 * time.Second, EventGap: 150 * time.Second}
	templateAcct := tmpl("t", "m")
	templateAcct.Watchdog = waits
	tb := newTable(t, acct("a", "m"), templateAcct)
	if cands := tb.Templates("m"); len(cands) != 1 || cands[0].Watchdog != waits {
		t.Fatalf("template candidates %+v, want the waits %+v", cands, waits)
	}
	applyList(t, tb, acct("a", "m"), tmpl("t", "m"))
	if cands := tb.Templates("m"); len(cands) != 1 || cands[0].Watchdog != (WatchdogWaits{}) {
		t.Fatalf("template candidates after the waits were taken off %+v, want none", cands)
	}
	if got := genOf(tb, "t"); got != 1 {
		t.Fatalf("template generation %d, want 1 (the waits alone do not raise it)", got)
	}
}
