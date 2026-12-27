package ledger

import (
	"errors"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestPoolEventKindsFromRecords(t *testing.T) {
	cases := []struct {
		name string
		add  func(f *poolFix)
		want string
	}{
		{"quota", func(f *poolFix) { f.poolCool(10*time.Minute, "a1", "quota", 20*time.Minute) }, ledgerapi.PoolEventQuota},
		{"rate limit", func(f *poolFix) { f.poolCool(10*time.Minute, "a1", "rate_limit", 20*time.Minute) }, ledgerapi.PoolEventRateLimit},
		{"source dead", func(f *poolFix) { f.poolCool(10*time.Minute, "a1", "source_dead", 20*time.Minute) }, ledgerapi.PoolEventDown},
		{"breaker", func(f *poolFix) { f.poolChange(10*time.Minute, "a1", contract.TransitionBreakerOpened) }, ledgerapi.PoolEventDown},
		{"credential", func(f *poolFix) { f.poolChange(10*time.Minute, "a1", contract.TransitionCredentialLocked) }, ledgerapi.PoolEventLocked},
		{"unlisted reason", func(f *poolFix) { f.poolCool(10*time.Minute, "a1", "balance_low", 20*time.Minute) }, ""},
		{"empty reason", func(f *poolFix) { f.poolCool(10*time.Minute, "a1", "", 20*time.Minute) }, ""},
		{"model cooldown", func(f *poolFix) {
			f.poolChange(10*time.Minute, "a1", contract.TransitionModelCooldown, poolTReason("quota"), poolTUntil(20*time.Minute))
		}, ""},
		{"account added", func(f *poolFix) { f.poolChange(10*time.Minute, "a1", contract.TransitionAccountAdded) }, ""},
		{"account changed", func(f *poolFix) { f.poolChange(10*time.Minute, "a1", contract.TransitionAccountChanged) }, ""},
		{"account removed", func(f *poolFix) { f.poolChange(10*time.Minute, "a1", contract.TransitionAccountRemoved) }, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolNewFix(t)
			c.add(f)
			v := f.poolViewOf()
			if c.want == "" {
				if len(v.mem.events) != 0 {
					t.Fatalf("unexpected events %v", v.poolKindList())
				}
				return
			}
			if got := v.poolOne(t); got.Kind != c.want || got.Start.IsZero() {
				t.Fatalf("event %+v", got.PoolEvent)
			}
		})
	}
}

func TestPoolFragmentChannelsAndExtension(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 50*time.Minute)
	f.poolChange(12*time.Minute, "a1", contract.TransitionBreakerOpened)
	f.poolChange(14*time.Minute, "a1", contract.TransitionCredentialLocked)
	f.poolCool(20*time.Minute, "a1", "quota", 70*time.Minute)
	v := f.poolViewOf()
	if got := poolTJoin(v.poolKindList()); got != "credential_locked,quota_exhausted,upstream_down" {
		t.Fatalf("kinds %s", got)
	}
	quota := v.poolOnly(t, ledgerapi.PoolEventQuota)
	if len(quota.AccountSpans) != 1 || quota.AccountSpans[0].Channel != ledgerapi.ChannelCooldown || !quota.AccountSpans[0].End.Equal(poolTAt(70*time.Minute)) {
		t.Fatalf("quota spans %+v", quota.AccountSpans)
	}
	if down := v.poolOnly(t, ledgerapi.PoolEventDown); !down.End.IsZero() || down.AccountSpans[0].Channel != ledgerapi.ChannelBreaker {
		t.Fatalf("breaker %+v", down.PoolEvent)
	}
}

func TestPoolFragmentChangeOfKindEndsTheOld(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 90*time.Minute)
	f.poolCool(30*time.Minute, "a1", "rate_limit", 40*time.Minute)
	v := f.poolViewOf()
	quota, rate := v.poolOnly(t, ledgerapi.PoolEventQuota), v.poolOnly(t, ledgerapi.PoolEventRateLimit)
	if !quota.End.Equal(poolTAt(30*time.Minute)) || !rate.Start.Equal(poolTAt(30*time.Minute)) || !rate.End.Equal(poolTAt(40*time.Minute)) {
		t.Fatalf("quota %v..%v rate %v..%v", quota.Start, quota.End, rate.Start, rate.End)
	}
}

func TestPoolFragmentUntilOpensAndCloses(t *testing.T) {
	cases := []struct {
		name    string
		until   time.Duration
		open    bool
		end     time.Duration
		recover time.Duration
	}{
		{"until not reached", 3 * time.Hour, true, 0, 3 * time.Hour},
		{"until passed", 90 * time.Minute, false, 90 * time.Minute, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := poolNewFix(t)
			f.poolCool(10*time.Minute, "a1", "quota", c.until)
			e := f.poolViewOf().poolOne(t)
			if e.End.IsZero() != c.open {
				t.Fatalf("end %v", e.End)
			}
			if c.open && (e.Recovery != ledgerapi.RecoveryOpen || !e.RecoversAt.Equal(poolTAt(c.recover))) {
				t.Fatalf("recovery %s %v", e.Recovery, e.RecoversAt)
			}
			if !c.open && (e.Recovery != ledgerapi.RecoveryOver || !e.End.Equal(poolTAt(c.end)) || !e.RecoversAt.IsZero()) {
				t.Fatalf("recovery %s end %v", e.Recovery, e.End)
			}
		})
	}
}

func TestPoolFragmentSameInstantFollowsOrder(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 90*time.Minute)
	f.poolChange(10*time.Minute, "a1", contract.TransitionCooldownCleared)
	n := len(f.recs)
	f.recs[n-1], f.recs[n-2] = f.recs[n-2], f.recs[n-1]
	if v := f.poolViewOf(); len(v.mem.events) != 0 {
		t.Fatalf("a cleared cooldown at the same instant left %v", v.poolKindList())
	}
}

func TestPoolFragmentClearedAndRemoved(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 90*time.Minute)
	f.poolChange(20*time.Minute, "a1", contract.TransitionCooldownCleared)
	f.poolChange(30*time.Minute, "a2", contract.TransitionCredentialLocked)
	f.poolChange(40*time.Minute, "a2", contract.TransitionAccountRemoved)
	v := f.poolViewOf()
	if e := v.poolOnly(t, ledgerapi.PoolEventQuota); !e.End.Equal(poolTAt(20 * time.Minute)) {
		t.Fatalf("cleared %v", e.End)
	}
	if e := v.poolOnly(t, ledgerapi.PoolEventLocked); !e.End.Equal(poolTAt(40 * time.Minute)) {
		t.Fatalf("removed %v", e.End)
	}
}

func poolTCross(t *testing.T) (*poolFix, time.Time, time.Time) {
	t.Helper()
	f := poolNewFix(t)
	p1, p2 := poolTAt(0), poolTAt(30*time.Minute)
	f.proc = poolTAt(60 * time.Minute)
	f.recs = nil
	for _, p := range []time.Time{p1, p2, f.proc} {
		f.poolRecordProcess(p, contract.ProcessStarted, p.Sub(poolBase))
	}
	return f, p1, p2
}

func TestPoolCrossProcessContinuation(t *testing.T) {
	zone := time.FixedZone("far", 9*3600)
	cases := []struct {
		name    string
		restore func(f *poolFix, p2 time.Time)
		start   time.Duration
		end     time.Duration
		partial bool
		events  int
	}{
		{"same until continues", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
			f.poolCool(61*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored))
		}, 5 * time.Minute, 100 * time.Minute, false, 1},
		{"other zone same instant", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "", 0, poolTCause(contract.CauseRestored), poolTIn(p2), func(r *contract.Record) { r.AccountChange.Until = poolTAt(100 * time.Minute).In(zone) })
			f.poolCool(61*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored))
		}, 5 * time.Minute, 100 * time.Minute, false, 1},
		{"different until truncates", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "", 110*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2))
		}, 5 * time.Minute, 30 * time.Minute, true, 1},
		{"no restore truncates", func(_ *poolFix, _ time.Time) {}, 5 * time.Minute, 30 * time.Minute, true, 1},
		{"already expired restore", func(f *poolFix, p2 time.Time) {
			f.poolCool(31*time.Minute, "a1", "", 100*time.Minute, poolTCause(contract.CauseRestored), poolTIn(p2), func(r *contract.Record) { r.At = poolTAt(101 * time.Minute) })
		}, 5 * time.Minute, 30 * time.Minute, true, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, p1, p2 := poolTCross(t)
			f.poolCool(5*time.Minute, "a1", "quota", 100*time.Minute, poolTIn(p1))
			c.restore(f, p2)
			v := f.poolViewOf()
			e := v.poolOne(t)
			if e.Kind != ledgerapi.PoolEventQuota || !e.Start.Equal(poolTAt(c.start)) || !e.End.Equal(poolTAt(c.end)) || v.mem.partial != c.partial {
				t.Fatalf("event %v..%v partial %v", e.Start, e.End, v.mem.partial)
			}
		})
	}
}

func TestPoolCrossProcessExpiredBeforeBoundaryIsNotPartial(t *testing.T) {
	f, p1, _ := poolTCross(t)
	f.poolCool(5*time.Minute, "a1", "quota", 20*time.Minute, poolTIn(p1))
	v := f.poolViewOf()
	if e := v.poolOne(t); !e.End.Equal(poolTAt(20*time.Minute)) || v.mem.partial {
		t.Fatalf("end %v partial %v", e.End, v.mem.partial)
	}
}

func TestPoolCrossProcessCredentialAndBreaker(t *testing.T) {
	t.Run("credential continues", func(t *testing.T) {
		f, p1, p2 := poolTCross(t)
		f.poolChange(5*time.Minute, "a1", contract.TransitionCredentialLocked, poolTIn(p1))
		f.poolChange(31*time.Minute, "a1", contract.TransitionCredentialLocked, poolTCause(contract.CauseRestored), poolTIn(p2))
		f.poolChange(61*time.Minute, "a1", contract.TransitionCredentialLocked, poolTCause(contract.CauseRestored))
		v := f.poolViewOf()
		if e := v.poolOne(t); !e.End.IsZero() || e.Recovery != ledgerapi.RecoveryPerson || len(e.AccountSpans) != 1 || v.mem.partial {
			t.Fatalf("event %+v partial %v", e.PoolEvent, v.mem.partial)
		}
	})
	t.Run("credential without evidence truncates", func(t *testing.T) {
		f, p1, _ := poolTCross(t)
		f.poolChange(5*time.Minute, "a1", contract.TransitionCredentialLocked, poolTIn(p1))
		v := f.poolViewOf()
		if e := v.poolOne(t); !e.End.Equal(poolTAt(30*time.Minute)) || !v.mem.partial {
			t.Fatalf("event %v..%v partial %v", e.Start, e.End, v.mem.partial)
		}
	})
	t.Run("old breaker ends at the last record or the stop", func(t *testing.T) {
		f, p1, p2 := poolTCross(t)
		f.poolChange(5*time.Minute, "a1", contract.TransitionBreakerOpened, poolTIn(p1))
		f.poolChange(8*time.Minute, "a1", contract.TransitionBreakerHalfOpen, poolTIn(p1))
		f.poolChange(32*time.Minute, "a2", contract.TransitionBreakerOpened, poolTIn(p2))
		f.poolRecordProcess(p2, contract.ProcessStopped, 45*time.Minute)
		v := f.poolViewOf()
		if len(v.mem.events) != 2 || v.mem.partial {
			t.Fatalf("events %v partial %v", v.poolKindList(), v.mem.partial)
		}
		ends := map[string]time.Time{}
		for _, e := range v.mem.events {
			ends[e.Accounts[0]] = e.End
		}
		if !ends["a1"].Equal(poolTAt(8*time.Minute)) || !ends["a2"].Equal(poolTAt(45*time.Minute)) {
			t.Fatalf("ends %v", ends)
		}
	})
	t.Run("current breaker stays open", func(t *testing.T) {
		f, _, _ := poolTCross(t)
		f.poolChange(62*time.Minute, "a1", contract.TransitionBreakerOpened)
		if e := f.poolViewOf().poolOne(t); !e.End.IsZero() {
			t.Fatalf("end %v", e.End)
		}
	})
}

func TestPoolMissingStartRecordIsReported(t *testing.T) {
	f := poolNewFix(t)
	f.recs = nil
	f.poolCool(10*time.Minute, "a1", "quota", 20*time.Minute)
	if mem, _ := f.poolDerive(); !mem.startMissing {
		t.Fatal("a host process without a start record must be reported")
	}
	g := poolNewFix(t)
	g.poolCool(10*time.Minute, "a1", "quota", 20*time.Minute)
	if mem, _ := g.poolDerive(); mem.startMissing {
		t.Fatal("a host process with a start record is not missing")
	}
}

func TestPoolZeroProcessStartIsAnInternalError(t *testing.T) {
	f := poolNewFix(t)
	f.poolCool(10*time.Minute, "a1", "quota", 20*time.Minute)
	q := f.poolQctx()
	q.ProcessStart = time.Time{}
	_, err := eventMembership(t.Context(), f.poolSnap(), q, nil)
	if err == nil || !errors.Is(err, errPoolInternal) {
		t.Fatalf("zero process start: %v", err)
	}
	q = f.poolQctx()
	q.Inflight = nil
	if _, err := eventMembership(t.Context(), f.poolSnap(), q, nil); !errors.Is(err, errPoolInternal) {
		t.Fatalf("nil inflight: %v", err)
	}
	q = f.poolQctx()
	q.EventConfig = nil
	if _, err := eventMembership(t.Context(), f.poolSnap(), q, nil); !errors.Is(err, errPoolInternal) {
		t.Fatalf("nil config: %v", err)
	}
}
