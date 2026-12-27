package ledger

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const poolThreshold = 60 * time.Second

func poolSlowKinds(v *poolView) int {
	n := 0
	for _, e := range v.mem.events {
		if e.Kind == ledgerapi.PoolEventSlow {
			n++
		}
	}
	return n
}

func TestPoolSlowFirstTokenSources(t *testing.T) {
	stopped := func(s *ledgerapi.Summary) {
		a := &s.Record.Call.Attempts[0]
		a.FirstEvent, a.End, a.StopReason = 0, contract.AttemptStopped, contract.StopWatchdog
	}
	cases := []struct {
		name string
		mut  []func(*ledgerapi.Summary)
		want int
	}{
		{"retained attempt", []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", 10*time.Minute, poolThreshold)}, 1},
		{"retained watchdog stop", []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", 10*time.Minute, 0), stopped}, 1},
		{"slowest side table", []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Slowest = []contract.SlowCandidate{{Seq: 3, Account: "a1", Model: "M1", Start: poolTAt(10 * time.Minute), FirstEventNS: int64(poolThreshold)}}
		})}, 1},
		{"watchdog side table", []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Watchdog = []contract.SlowCandidate{{Seq: 3, Account: "a1", Model: "M1", Start: poolTAt(10 * time.Minute)}}
		})}, 1},
		{"one nanosecond under the threshold", []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", 10*time.Minute, poolThreshold-1)}, 0},
		{"truncated side table item", []func(*ledgerapi.Summary){poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Slowest = []contract.SlowCandidate{{Seq: 3, Account: "a1", Start: poolTAt(10 * time.Minute), FirstEventNS: int64(poolThreshold), Truncated: true}}
		})}, 0},
		{"retained and side table are one", []func(*ledgerapi.Summary){poolTAttempt("a1", "M1", 10*time.Minute, poolThreshold), poolTBrief(func(s *contract.CallSummaries) {
			s.Attempts.Slowest = []contract.SlowCandidate{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(10 * time.Minute), FirstEventNS: int64(poolThreshold)}}
		})}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolNewFix(t)
			f.poolCall("c1", 9*time.Minute, 12*time.Minute, c.mut...)
			v := f.poolViewOf()
			if got := poolSlowKinds(v); got != c.want {
				t.Fatalf("%d slow events, want %d", got, c.want)
			}
			if c.want == 1 {
				e := v.poolOnly(t, ledgerapi.PoolEventSlow)
				if !e.Start.Equal(poolTAt(10*time.Minute)) || !e.End.Equal(poolTAt(12*time.Minute)) || len(e.AccountSpans) != 0 || e.Recovery != ledgerapi.RecoveryOver || e.AffectedCalls != 1 {
					t.Fatalf("event %+v", e.PoolEvent)
				}
			}
		})
	}
}

func TestPoolSlowFirstTokenSwitchesAndHotThreshold(t *testing.T) {
	f := poolNewFix(t)
	f.poolCall("c1", 9*time.Minute, 12*time.Minute, poolTAttempt("a1", "M1", 10*time.Minute, 90*time.Second), poolTBrief(func(s *contract.CallSummaries) {
		s.Attempts.SlowestOverflow, s.Attempts.SlowestDroppedMaxNS = 1, int64(100*time.Second)
	}))
	f.poolFlight("r1", 11*time.Minute, true, func(d *ledgerapi.AdminCallDetail) {
		d.Attempts = []ledgerapi.AdminAttempt{{Seq: 1, Account: "a1", Model: "M1", Start: poolTAt(11 * time.Minute), FirstEvent: poolTDur(5 * time.Minute)}}
	})
	snap := f.poolSnap()
	run := func(mut func(*ledgerapi.EventConfig)) *membership {
		q := f.poolQctx()
		mut(q.EventConfig)
		mem, err := eventMembership(t.Context(), snap, q, nil)
		if err != nil {
			t.Fatal(err)
		}
		return mem
	}
	if mem := run(func(*ledgerapi.EventConfig) {}); len(mem.events) != 1 || len(mem.badSpans) != 1 {
		t.Fatalf("default: %d events, %d bad spans", len(mem.events), len(mem.badSpans))
	}
	if mem := run(func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Threshold = 2 * time.Minute }); len(mem.events) != 0 || len(mem.badSpans) != 0 {
		t.Fatalf("raised threshold: %d events, %d bad spans", len(mem.events), len(mem.badSpans))
	}
	if mem := run(func(c *ledgerapi.EventConfig) { c.SlowFirstToken.Enabled = false }); len(mem.events) != 0 || len(mem.badSpans) != 0 {
		t.Fatalf("disabled: %d events, %d bad spans", len(mem.events), len(mem.badSpans))
	}
	fresh := poolNewFix(t)
	fresh.cfg.SlowFirstToken.Threshold = 2 * time.Minute
	fresh.rows = f.rows
	if got := poolSlowKinds(fresh.poolViewOf()); got != 0 {
		t.Fatalf("a fresh ledger with the raised threshold derived %d", got)
	}
}

func poolTDur(d time.Duration) *time.Duration { return &d }

func TestPoolGroupingRules(t *testing.T) {
	gap := 5 * time.Minute
	type spec struct {
		account string
		model   string
		at      time.Duration
		until   time.Duration
		reason  string
	}
	cases := []struct {
		name   string
		cfgGap time.Duration
		specs  []spec
		want   int
	}{
		{"gap equal links", gap, []spec{{"a1", "", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a1", "", 25 * time.Minute, 30 * time.Minute, "quota"}}, 1},
		{"gap one nanosecond over", gap, []spec{{"a1", "", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a1", "", 25*time.Minute + 1, 30 * time.Minute, "quota"}}, 2},
		{"models intersect across accounts", gap, []spec{{"a1", "M1", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a2", "m1", 12 * time.Minute, 22 * time.Minute, "quota"}}, 1},
		{"models differ", gap, []spec{{"a1", "M1", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a2", "M2", 12 * time.Minute, 22 * time.Minute, "quota"}}, 2},
		{"empty models and different accounts", gap, []spec{{"a1", "", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a2", "", 12 * time.Minute, 22 * time.Minute, "quota"}}, 2},
		{"one empty side and different accounts", gap, []spec{{"a1", "M1", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a2", "", 12 * time.Minute, 22 * time.Minute, "quota"}}, 2},
		{"different kinds", gap, []spec{{"a1", "", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a1", "", 12 * time.Minute, 22 * time.Minute, "rate_limit"}}, 2},
		{"zero gap overlap", 0, []spec{{"a1", "M1", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a2", "M1", 12 * time.Minute, 22 * time.Minute, "quota"}}, 2},
		{"zero gap adjacent", 0, []spec{{"a1", "", 10 * time.Minute, 20 * time.Minute, "quota"}, {"a1", "", 20 * time.Minute, 30 * time.Minute, "quota"}}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolNewFix(t)
			f.cfg.MergeGap = c.cfgGap
			for i, s := range c.specs {
				if s.reason == "rate_limit" {
					f.poolChange(s.at, s.account, contract.TransitionCooldown, poolTReason(s.reason), poolTUntil(s.until))
				} else {
					f.poolCool(s.at, s.account, s.reason, s.until)
				}
				if s.model != "" {
					f.poolCall(fmt.Sprintf("c%d", i), s.at, s.at+time.Minute, poolTAttempt(s.account, s.model, s.at, time.Second))
				}
			}
			a, b := f.poolViewOf(), f.poolViewOf()
			if len(a.mem.events) != c.want {
				t.Fatalf("%d events, want %d: %v", len(a.mem.events), c.want, a.poolKindList())
			}
			for i := range a.mem.events {
				if a.mem.events[i].ID != b.mem.events[i].ID {
					t.Fatalf("derivation is not deterministic: %s vs %s", a.mem.events[i].ID, b.mem.events[i].ID)
				}
			}
		})
	}
}

func TestPoolModelsShowTheSmallestSpelling(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 20*time.Minute)
	f.poolCall("c1", 10*time.Minute, 11*time.Minute, poolTAttempt("a1", "Zeta-Model", 10*time.Minute, time.Second))
	f.poolCall("c2", 12*time.Minute, 13*time.Minute, poolTAttempt("a1", "zeta-model", 12*time.Minute, time.Second))
	f.poolCall("c3", 14*time.Minute, 15*time.Minute, poolTAttempt("a1", "ZETA-MODEL", 14*time.Minute, time.Second))
	e := f.poolViewOf().poolOne(t)
	if len(e.Models) != 1 || e.Models[0] != "ZETA-MODEL" {
		t.Fatalf("models %v", e.Models)
	}
}

var poolIDShape = regexp.MustCompile(`^ev-[a-z_]+-[0-9]{13}-[0-9a-f]{32}$`)

func TestPoolEventIDs(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 20*time.Minute)
	f.poolCall("c1", 10*time.Minute, 11*time.Minute, poolTAttempt("a1", "M1", 10*time.Minute, time.Second))
	base := f.poolViewOf().poolOne(t).ID
	if !poolIDShape.MatchString(base) || base == "none" {
		t.Fatalf("id %q", base)
	}
	f.poolCool(22*time.Minute, "a2", "quota", 25*time.Minute)
	f.poolCall("c2", 22*time.Minute, 23*time.Minute, poolTAttempt("a2", "M1", 22*time.Minute, time.Second))
	grown := f.poolViewOf()
	if len(grown.mem.events) != 1 || grown.mem.events[0].ID != base {
		t.Fatalf("a later member changed the id: %d events, %s", len(grown.mem.events), grown.mem.events[0].ID)
	}
	g := poolNewFix(t)
	g.poolCool(11*time.Minute, "a1", "quota", 20*time.Minute)
	if other := g.poolViewOf().poolOne(t).ID; other == base {
		t.Fatal("a different first fragment kept the id")
	}
}

func TestPoolEventIDsAreDistinct(t *testing.T) {
	f := poolNewFix(t)
	f.cfg.MergeGap = 0
	for i := range 1000 {
		start := time.Duration(i) * 20 * time.Minute
		f.poolCool(start, fmt.Sprintf("a%d", i), "quota", start+10*time.Minute)
	}
	f.now = poolTAt(400 * time.Hour)
	v := f.poolViewOf()
	if len(v.mem.events) != 1000 {
		t.Fatalf("%d events", len(v.mem.events))
	}
	seen := map[string]bool{}
	for _, e := range v.mem.events {
		if !poolIDShape.MatchString(e.ID) || seen[e.ID] {
			t.Fatalf("bad or repeated id %q", e.ID)
		}
		seen[e.ID] = true
	}
}
