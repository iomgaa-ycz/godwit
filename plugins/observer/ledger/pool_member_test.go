package ledger

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func poolQuotaFix(t *testing.T, mut ...func(*contract.Record)) *poolFix {
	t.Helper()
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 90*time.Minute, mut...)
	return f
}

func TestPoolAttributionRules(t *testing.T) {
	m, at20 := time.Minute, 20*time.Minute
	cases := []struct {
		name    string
		trigger bool
		mut     []func(*ledgerapi.Summary)
		want    bool
	}{
		{"attempt retained", false, []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", at20, time.Second)}, true},
		{"attempt bucket", false, []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Buckets = []contract.AttemptBucket{{Account: "a1", Model: "M1", FirstAt: poolTAt(at20), LastAt: poolTAt(at20 + m), Count: 2}}
		})}, true},
		{"attempt outside the fragment", false, []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", 95*m, time.Second)}, false},
		{"attempt on another account", false, []func(*ledgerapi.Summary){poolTAttempt("a2", "M1", at20, time.Second)}, false},
		{"skip retained", false, []func(*ledgerapi.Summary){poolTSkip("a1", contract.SkipCooling, "quota", 90*m)}, true},
		{"skip bucket", false, []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Skips.Buckets = []contract.SkipBucket{{Account: "a1", Reason: contract.SkipCooling, Cause: "quota", Count: 3, UntilMin: poolTAt(90 * m), UntilMax: poolTAt(90 * m)}}
		})}, true},
		{"skip with another until", false, []func(*ledgerapi.Summary){poolTSkip("a1", contract.SkipCooling, "quota", 80*m)}, false},
		{"skip of another cause", false, []func(*ledgerapi.Summary){poolTSkip("a1", contract.SkipCooling, "rate_limit", 90*m)}, false},
		{"quota restore retained", false, []func(*ledgerapi.Summary){poolTWait("a1", at20, 5*m)}, true},
		{"quota restore bucket", false, []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Waits.Buckets = []contract.WaitBucket{{Stage: contract.WaitQuotaRestore, Account: "a1", Count: 1, FirstAt: poolTAt(at20), LastAt: poolTAt(at20), MaxNS: int64(5 * m)}}
		})}, true},
		{"trigger retained before the start", true, []func(*ledgerapi.Summary){poolTAttempt("a9", "M1", 5*m, time.Second)}, true},
		{"trigger bucket", true, []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Triggers = []contract.TriggerRef{{Seq: 1, Account: "a9", Model: "M1"}}
		})}, true},
		{"truncated attempt bucket", false, []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Buckets = []contract.AttemptBucket{{Account: "a1", Model: "M1", FirstAt: poolTAt(at20), LastAt: poolTAt(at20), Count: 1, Truncated: true}}
		})}, false},
		{"truncated trigger", true, []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Triggers = []contract.TriggerRef{{Seq: 1, Account: "a9", Truncated: true}}
		})}, false},
		{"cache hit", false, []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", at20, time.Second), func(s *ledgerapi.Summary) { s.Record.Call.CacheHit = true }}, false},
		{"direct key", false, []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", at20, time.Second), func(s *ledgerapi.Summary) { s.Record.DirectKey = true }}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var f *poolFix
			if c.trigger {
				f = poolQuotaFix(t, poolTTrigger("x", 1))
			} else {
				f = poolQuotaFix(t)
			}
			f.poolCall("x", at20, at20+m, c.mut...)
			v := f.poolViewOf()
			e := v.poolOne(t)
			if got := poolTJoin(v.poolMembers(e.ID)) == "x"; got != c.want {
				t.Fatalf("member %v, want %v", got, c.want)
			}
		})
	}
}

func TestPoolSkipReasonTable(t *testing.T) {
	cases := []struct {
		kind, channel, reason, cause string
		want                         bool
	}{
		{ledgerapi.PoolEventQuota, ledgerapi.ChannelCooldown, "cooling", "quota", true},
		{ledgerapi.PoolEventQuota, ledgerapi.ChannelCooldown, "unusable", "cooling", true},
		{ledgerapi.PoolEventQuota, ledgerapi.ChannelCooldown, "cooling", "rate_limit", false},
		{ledgerapi.PoolEventRateLimit, ledgerapi.ChannelCooldown, "cooling", "rate_limit", true},
		{ledgerapi.PoolEventRateLimit, ledgerapi.ChannelCooldown, "cooling", "quota", false},
		{ledgerapi.PoolEventRateLimit, ledgerapi.ChannelCooldown, "unusable", "cooling", true},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelCooldown, "unusable", "cooling", true},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelCooldown, "cooling", "source_dead", true},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelCooldown, "breaker_open", "", false},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelBreaker, "breaker_open", "", true},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelBreaker, "breaker_probing", "", true},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelBreaker, "breaker_gate", "", true},
		{ledgerapi.PoolEventDown, ledgerapi.ChannelBreaker, "cooling", "source_dead", false},
		{ledgerapi.PoolEventLocked, ledgerapi.ChannelCredential, "credential_locked", "", true},
		{ledgerapi.PoolEventLocked, ledgerapi.ChannelCredential, "unusable", "locked", true},
		{ledgerapi.PoolEventLocked, ledgerapi.ChannelCredential, "unusable", "cooling", false},
		{ledgerapi.PoolEventSlow, "", "cooling", "quota", false},
	}
	for _, c := range cases {
		if got := poolSkipMask(c.reason, c.cause)&poolFragBit(&poolFrag{kind: c.kind, channel: c.channel}) != 0; got != c.want {
			t.Errorf("%s/%s %s/%s: %v, want %v", c.kind, c.channel, c.reason, c.cause, got, c.want)
		}
	}
}

func TestPoolSkipsDifferingOnlyInCauseBothMatch(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 20*time.Minute, 21*time.Minute, poolTSkip("a1", contract.SkipUnusable, "locked", 0), poolTSkip("a1", contract.SkipUnusable, "cooling", 0), poolTOutcome(contract.OutcomeExhausted, "no_source"))
	v := f.poolViewOf()
	if got := poolTJoin(v.poolMembers(v.poolOne(t).ID)); got != "x" {
		t.Fatalf("members %q", got)
	}
}

func TestPoolRunningCallJoinsByItsTrigger(t *testing.T) {
	f := poolQuotaFix(t, poolTTrigger("r1", 1))
	f.poolFlight("r1", 5*time.Minute, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a9", Model: "M1", Start: poolTAt(5 * time.Minute)}}
	})
	m, _ := f.poolDerive()
	if len(m.events) != 1 || m.events[0].AffectedCalls != 1 {
		t.Fatalf("%d events %+v", len(m.events), m.events)
	}
}

func TestPoolOnlySkipOrOnlyRestoreWaitStillAttributes(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("skipped", 20*time.Minute, 21*time.Minute, poolTSkip("a1", contract.SkipUnusable, "cooling", 0), poolTOutcome(contract.OutcomeExhausted, "no_source"))
	f.poolCall("waited", 22*time.Minute, 30*time.Minute, poolTWait("a1", 22*time.Minute, 5*time.Minute))
	v := f.poolViewOf()
	if got := poolTJoin(v.poolMembers(v.poolOne(t).ID)); got != "skipped,waited" {
		t.Fatalf("members %s", got)
	}
}

func TestPoolSingleSuccessDuringBreakerProbeIsWaited(t *testing.T) {
	f := poolNewFix(t)
	f.poolChange(10*time.Minute, "a1", contract.TransitionBreakerOpened)
	f.poolChange(15*time.Minute, "a1", contract.TransitionBreakerHalfOpen)
	f.poolChange(40*time.Minute, "a1", contract.TransitionBreakerClosed)
	f.poolCall("x", 20*time.Minute, 21*time.Minute, poolTAttempt("a1", "M1", 20*time.Minute, time.Second))
	v := f.poolViewOf()
	if got := v.poolImpactOf(t, v.poolOne(t).ID, "x"); got != ledgerapi.ImpactWaited {
		t.Fatalf("impact %q", got)
	}
}

func TestPoolInflightWinsOverTheEndedRowWithTheSameKey(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 20*time.Minute, 21*time.Minute, poolTAttempt("a1", "M1", 20*time.Minute, time.Second))
	f.poolFlight("x", 20*time.Minute, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(20 * time.Minute)}}
	})
	v := f.poolViewOf()
	e := v.poolOne(t)
	if got := v.poolImpactOf(t, e.ID, "x"); got != ledgerapi.ImpactMoved || len(v.mem.endedRefs()[e.ID]) != 0 || e.AffectedCalls != 1 {
		t.Fatalf("impact %q, ended %d, affected %d", got, len(v.mem.endedRefs()[e.ID]), e.AffectedCalls)
	}
}

func TestPoolImpactClasses(t *testing.T) {
	f := poolQuotaFix(t)
	touch := poolTAttempt("a1", "M1", 20*time.Minute, time.Second)
	f.poolCall("absorbed", 20*time.Minute, 21*time.Minute, touch, func(s *ledgerapi.Summary) { s.BlockedFailures = 2 })
	f.poolCall("waited", 20*time.Minute, 21*time.Minute, touch)
	f.poolCall("unsaved", 20*time.Minute, 21*time.Minute, touch, poolTOutcome(contract.OutcomeExhausted, "no_source"))
	f.poolCall("stalled", 20*time.Minute, 21*time.Minute, touch, poolTOutcome(contract.OutcomeStalled, "stalled"))
	f.poolCall("other", 20*time.Minute, 21*time.Minute, touch, poolTOutcome(contract.OutcomeCanceled, "client_gone"))
	waiting := func(stage contract.WaitStage, account string) func(*ledgerapi.AdminCallDetail) {
		return func(d *ledgerapi.AdminCallDetail) {
			d.Call.Phase, d.Call.Stage, d.Call.Account = ledgerapi.PhaseWaiting, stage, account
			d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(20 * time.Minute)}}
		}
	}
	f.poolFlight("moved", 20*time.Minute, true)
	f.running[0].Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(20 * time.Minute)}}
	f.poolFlight("held-account", 20*time.Minute, true, waiting(contract.WaitQuotaRestore, "a1"))
	f.poolFlight("held-round", 20*time.Minute, true, waiting(contract.WaitRound, ""), func(d *ledgerapi.AdminCallDetail) { d.Call.Model = "m1" })
	f.poolFlight("left-account", 20*time.Minute, true, waiting(contract.WaitQuotaRestore, "a7"))
	f.poolFlight("left-round", 20*time.Minute, true, waiting(contract.WaitRound, ""), func(d *ledgerapi.AdminCallDetail) { d.Call.Model = "other" })
	v := f.poolViewOf()
	e := v.poolOne(t)
	want := map[string]string{
		"absorbed": "absorbed", "waited": "waited", "unsaved": "unsaved", "stalled": "unsaved", "other": "other",
		"moved": "moved", "held-account": "still_waiting", "held-round": "still_waiting", "left-account": "moved", "left-round": "moved",
	}
	for id, impact := range want {
		if got := v.poolImpactOf(t, e.ID, id); got != impact {
			t.Errorf("%s: %q, want %q", id, got, impact)
		}
	}
	total := 0
	for _, n := range e.finished {
		total += n
	}
	for _, n := range e.running {
		total += n
	}
	groups := 0
	for g, n := range e.groups {
		groups += n
		if (g.Impact == ledgerapi.ImpactUnsaved) != (g.Code != "") {
			t.Errorf("group %+v: code belongs to unsaved only", g)
		}
	}
	if total != e.AffectedCalls || groups != e.AffectedCalls || e.AffectedCalls != len(want) || len(v.mem.endedRefs()[e.ID]) != 5 {
		t.Fatalf("totals %d groups %d affected %d ended %d", total, groups, e.AffectedCalls, len(v.mem.endedRefs()[e.ID]))
	}
}

func TestPoolProjectsAndPolicies(t *testing.T) {
	f := poolQuotaFix(t)
	touch := poolTAttempt("a1", "M1", 20*time.Minute, time.Second)
	f.poolCall("real", 20*time.Minute, 21*time.Minute, touch, poolTProject("p1", "none"))
	f.poolCall("free", 20*time.Minute, 21*time.Minute, touch, poolTProject("", "standard"))
	e := f.poolViewOf().poolOne(t)
	if !e.noProject || len(e.Projects) != 1 || e.Projects[0] != "p1" || poolTJoin(e.Policies) != "none,standard" {
		t.Fatalf("projects %v policies %v noProject %v", e.Projects, e.Policies, e.noProject)
	}
	seen := map[string]bool{}
	for g := range e.groups {
		seen[g.Project+"/"+g.Policy] = true
	}
	if !seen["p1/none"] || !seen["none/standard"] || e.AffectedCalls != 2 {
		t.Fatalf("groups %v affected %d", seen, e.AffectedCalls)
	}
}

func TestPoolEmptyPolicyIsUndeterminedEverywhere(t *testing.T) {
	f := poolQuotaFix(t)
	touch := poolTAttempt("a1", "M1", 20*time.Minute, time.Second)
	f.poolCall("bad", 20*time.Minute, 21*time.Minute, touch, poolTProject("p1", ""))
	f.poolCall("good", 22*time.Minute, 23*time.Minute, touch)
	f.poolCall("bad2", 24*time.Minute, 25*time.Minute, touch, poolTProject("p1", ""))
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	s := &store{cfg: config{RetentionDays: 30}}
	snap := f.poolSnap()
	mem, err := s.deriveMembership(t.Context(), snap, f.poolQctx())
	if err != nil {
		t.Fatal(err)
	}
	e := mem.events[0]
	key := poolCallKey(f.proc, "bad")
	if _, ok := mem.undetermined[key]; !ok || len(mem.calls()[key]) != 0 || e.AffectedCalls != 1 || len(mem.endedRefs()[e.ID]) != 1 || poolTJoin(e.Policies) != "standard" {
		t.Fatalf("undetermined %v byCall %v affected %d ended %d policies %v", mem.undetermined, mem.calls()[key], e.AffectedCalls, len(mem.endedRefs()[e.ID]), e.Policies)
	}
	if len(mem.badSpans) != 2 || mem.partial {
		t.Fatalf("bad spans %v partial %v", mem.badSpans, mem.partial)
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "count=2") || strings.Contains(logs.String(), "bad") {
		t.Fatalf("log %q", logs.String())
	}
	first := s.lastPolicyWarn
	for _, step := range []struct {
		back time.Duration
		want int
	}{{0, 1}, {5 * time.Minute, 1}, {11 * time.Minute, 2}} {
		s.lastPolicyWarn = first.Add(-step.back)
		if _, err := s.deriveMembership(t.Context(), snap, f.poolQctx()); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(logs.String(), "level=WARN"); n != step.want {
			t.Fatalf("last warning %v earlier: %d warnings, want %d: %q", step.back, n, step.want, logs.String())
		}
	}
	quiet := poolQuotaFix(t)
	quiet.poolCall("good", 22*time.Minute, 23*time.Minute, touch)
	if _, err := (&store{cfg: config{RetentionDays: 30}}).deriveMembership(t.Context(), quiet.poolSnap(), quiet.poolQctx()); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 2 {
		t.Fatalf("calls that all name a policy logged a warning: %q", logs.String())
	}
}

func TestPoolEmptyPolicyWarningIsSharedByConcurrentQueries(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("bad", 20*time.Minute, 21*time.Minute, poolTAttempt("a1", "M1", 20*time.Minute, time.Second), poolTProject("p1", ""))
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	s := &store{cfg: config{RetentionDays: 30}}
	snap, qctx := f.poolSnap(), f.poolQctx()
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 20 {
				if _, err := s.deriveMembership(t.Context(), snap, qctx); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("%d warnings from 320 concurrent queries: %q", n, logs.String())
	}
}
