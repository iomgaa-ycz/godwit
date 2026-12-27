package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestPoolFirstFragmentTieBreakIsFieldWise(t *testing.T) {
	state := func(account string) *poolFrag {
		return &poolFrag{kind: ledgerapi.PoolEventQuota, channel: ledgerapi.ChannelCooldown, account: account, start: 1, raws: []*poolRaw{{process: 1}}}
	}
	slow := func(call string) *poolFrag {
		return &poolFrag{kind: ledgerapi.PoolEventSlow, account: "a", start: 1, slow: &poolSlowKey{process: 1, callID: call, seq: 1}}
	}
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 50*poolMin)
	f.poolCool(10*poolMin, "a10", "quota", 50*poolMin)
	f.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second))
	f.poolCall("y", 20*poolMin, 21*poolMin, poolTAttempt("a10", "M1", 20*poolMin, time.Second))
	sum := sha256.Sum256([]byte(poolCanonical(ledgerapi.PoolEventQuota, ledgerapi.ChannelCooldown, "a1", factsNS(poolTAt(10*poolMin)), callNS(f.proc), "", 0)))
	if e := f.poolViewOf().poolOne(t); !strings.HasSuffix(e.ID, hex.EncodeToString(sum[:16])) {
		t.Fatalf("id %s", e.ID)
	}
	if poolFragCompare(state("a1"), state("a10")) >= 0 || poolFragCompare(slow("c1"), slow("c10")) >= 0 || poolFragCompare(slow("c10"), slow("c1")) <= 0 {
		t.Fatal("a shorter id sorts after a longer one that extends it")
	}
}

func TestPoolCarryDoesNotSurviveAClearOrAKindChange(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *poolFix, p2 time.Time)
	}{
		{"cooldown cleared", func(f *poolFix, p2 time.Time) {
			f.poolChange(31*time.Minute, "a1", contract.TransitionCooldownCleared, poolTIn(p2))
			f.poolCool(32*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
		}},
		{"kind changed", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "rate_limit", 35*time.Minute, poolTIn(p2))
			f.poolCool(36*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
		}},
		{"account removed", func(f *poolFix, p2 time.Time) {
			f.poolChange(31*time.Minute, "a1", contract.TransitionAccountRemoved, poolTIn(p2))
			f.poolCool(32*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
		}},
		{"reason closing an open fragment", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "rate_limit", 40*time.Minute, poolTIn(p2))
			f.poolCool(32*time.Minute, "a1", "translation", 40*time.Minute, poolTIn(p2))
			f.poolCool(36*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
		}},
		{"reason without an event", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "translation", 35*time.Minute, poolTIn(p2))
			f.poolCool(36*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, p1, p2 := poolTCross(t)
			f.poolCool(5*time.Minute, "a1", "quota", 100*time.Minute, poolTIn(p1))
			c.setup(f, p2)
			f.poolCool(61*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored))
			if !f.poolViewOf().mem.partial {
				t.Fatal("the old fragment was continued across a clear")
			}
		})
	}
	f, p1, p2 := poolTCross(t)
	f.poolChange(5*time.Minute, "a1", contract.TransitionCredentialLocked, poolTIn(p1))
	f.poolChange(31*time.Minute, "a1", contract.TransitionCredentialUnlocked, poolTIn(p2))
	f.poolChange(32*time.Minute, "a1", contract.TransitionCredentialLocked, poolTCause(contract.CauseRestored), poolTIn(p2))
	f.poolChange(61*time.Minute, "a1", contract.TransitionCredentialLocked, poolTCause(contract.CauseRestored))
	if !f.poolViewOf().mem.partial {
		t.Fatal("the credential lock was continued across an unlock")
	}
}

func TestPoolFutureProcessLeavesNoOpenFragment(t *testing.T) {
	f := poolNewFix(t)
	future := poolTAt(10 * time.Minute)
	f.poolRecordProcess(future, contract.ProcessStarted, 10*time.Minute)
	f.poolCool(11*time.Minute, "a1", "quota", 20*time.Minute, poolTIn(future))
	if e := f.poolViewOf().poolOne(t); e.End.IsZero() {
		t.Fatal("an expired cooldown of a process after the host stays open")
	}
}

func TestPoolEmptyPolicyAddsNoEvidenceAndNoSlowEvent(t *testing.T) {
	f := poolNewFix(t)
	f.poolCall("x", 20*poolMin, 23*poolMin, poolTAttempt("a1", "M1", 20*poolMin, 2*poolThreshold), poolTProject("p1", ""))
	if v := f.poolViewOf(); len(v.mem.events) != 0 {
		t.Fatalf("events %v", v.poolKindList())
	}
	g := poolNewFix(t)
	g.poolCool(10*poolMin, "a1", "quota", 50*poolMin)
	g.poolCool(10*poolMin, "a2", "quota", 50*poolMin)
	g.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second), poolTProject("p1", ""))
	g.poolCall("y", 22*poolMin, 23*poolMin, poolTAttempt("a2", "M1", 22*poolMin, time.Second), poolTProject("p1", ""))
	if v := g.poolViewOf(); len(v.mem.events) != 2 {
		t.Fatalf("bad records bridged %v", v.poolKindList())
	}
}

func TestPoolEmptyEndBridgesOnlyTheSameAccount(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 20*poolMin)
	f.poolCool(22*poolMin, "a1", "quota", 30*poolMin)
	f.poolCall("x", 14*poolMin, 15*poolMin, poolTAttempt("a1", "M1", 14*poolMin, time.Second))
	if v := f.poolViewOf(); len(v.mem.events) != 1 {
		t.Fatalf("events %v", v.poolKindList())
	}
}

func TestPoolDirectKeyWithoutDetailIsNotUndetermined(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolFlight("d", 20*poolMin, false, func(d *ledgerapi.AdminCallDetail) { d.Call.DirectKey = true })
	if v := f.poolViewOf(); len(v.mem.undetermined) != 0 || v.mem.partial {
		t.Fatalf("undetermined %v partial %v", v.mem.undetermined, v.mem.partial)
	}
}

func TestPoolPartialRangeFollowsTheEventAndSurvivesHugeGaps(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 93*poolMin, 94*poolMin, poolTAttempt("a9", "M9", 93*poolMin, time.Second), func(s *ledgerapi.Summary) { s.UnknownVersion = true })
	if v := f.poolViewOf(); !v.poolPartialAt(0, 20*poolMin) {
		t.Fatal("the picked event's span is not part of the range")
	}
	g := poolQuotaFix(t)
	g.poolCall("x", 100*poolMin, 101*poolMin, poolTAttempt("a9", "M9", 100*poolMin, time.Second), func(s *ledgerapi.Summary) { s.UnknownVersion = true })
	if v := g.poolViewOf(); !v.poolPartialAt(0, 95*poolMin) || v.poolPartialAt(0, 94*poolMin) {
		t.Fatal("the merge gap edge moved")
	}
	h := poolQuotaFix(t)
	h.cfg.MergeGap = time.Duration(math.MaxInt64)
	h.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a9", "M9", 20*poolMin, time.Second), func(s *ledgerapi.Summary) { s.UnknownVersion = true })
	if v := h.poolViewOf(); !v.poolPartialAt(20*poolMin, 40*poolMin) {
		t.Fatal("a huge merge gap overflowed the range")
	}
}

func TestPoolFutureWindowIsEmptyAndNotPartial(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 118*poolMin, 119*poolMin, poolTAttempt("a9", "M9", 118*poolMin, time.Second), func(s *ledgerapi.Summary) { s.UnknownVersion = true })
	got := f.poolViewOf().poolList(ledgerapi.Request{Window: ledgerapi.Window{From: poolTAt(121 * poolMin)}}, ledgerapi.EventQuery{})
	if got.Partial || got.Window.Until.Before(got.Window.From) || got.Total != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestPoolClippedWhenTheWindowStartsOnTheFloor(t *testing.T) {
	f := poolWorldFix(t)
	f.tweak = func(v *snapshot) { v.events.floor, v.events.hasFloor = eventKey{at: poolTAt(10 * poolMin)}, true }
	if !f.poolViewOf().poolList(ledgerapi.Request{Window: ledgerapi.Window{From: poolTAt(10 * poolMin)}}, ledgerapi.EventQuery{}).Clipped {
		t.Fatal("a window starting on the floor instant is not clipped")
	}
}

func TestPoolProjectNoneFilterAsTheAdminParserSetsIt(t *testing.T) {
	f := poolQuotaFix(t)
	f.poolCall("x", 20*poolMin, 21*poolMin, poolTAttempt("a1", "M1", 20*poolMin, time.Second), poolTProject("", "standard"))
	got := f.poolViewOf().poolList(ledgerapi.Request{Filter: ledgerapi.Filter{Project: "none", ProjectNone: true}}, ledgerapi.EventQuery{})
	if got.Total != 1 || got.PoolEvents[0].Models == nil || got.PoolEvents[0].AccountSpans == nil || got.PoolEvents[0].Projects == nil {
		t.Fatalf("%+v", got)
	}
}

func TestPoolShortFragmentBehindALongOneIsStillFound(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*poolMin, "a1", "quota", 100*poolMin)
	f.poolChange(20*poolMin, "a1", contract.TransitionCredentialLocked)
	f.poolChange(25*poolMin, "a1", contract.TransitionCredentialUnlocked)
	f.poolCall("x", 50*poolMin, 51*poolMin, poolTAttempt("a1", "M1", 50*poolMin, time.Second))
	v := f.poolViewOf()
	if got := v.poolMembers(v.poolOnly(t, ledgerapi.PoolEventQuota).ID); poolTJoin(got) != "x" {
		t.Fatalf("members %v", got)
	}
}

func TestPoolRejectsAZeroNowAndAnUnknownEventKind(t *testing.T) {
	f := poolQuotaFix(t)
	q := f.poolQctx()
	q.Now = time.Time{}
	if _, err := eventMembership(context.Background(), f.poolSnap(), q, nil); err == nil {
		t.Fatal("a zero now was accepted")
	}
	if poolValidID("ev-unknown-1772366400000-0123456789abcdef0123456789abcdef") {
		t.Fatal("an unknown kind was accepted")
	}
}

func TestPoolEmptyPolicySlowCallIsUndetermined(t *testing.T) {
	f := poolNewFix(t)
	f.poolCall("x", 20*poolMin, 23*poolMin, poolTAttempt("a1", "M1", 20*poolMin, 2*poolThreshold), poolTProject("p1", ""))
	mem, _ := f.poolDerive()
	if _, ok := mem.undetermined[poolCallKey(f.proc, "x")]; !ok || len(mem.badSpans) != 1 || mem.emptyPolicy != 1 || len(mem.events) != 0 {
		t.Fatalf("%+v", mem)
	}
}
