package perf_test

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const (
	burstCalls        = 500
	limitHeld         = 60
	maxLedgerBytes    = 2300
	goroutineSlack    = 8
	goroutinesPerIdle = 3
	maxNewUpstream    = 2
	ledgerSettle      = 300 * time.Millisecond
	maxHeldGoroutines = 6.5
	targetMedianExtra = 5 * time.Millisecond
	targetTailExtra   = 20 * time.Millisecond
	ceilingTailExtra  = 250 * time.Millisecond
	ceilingBusyMedian = 60 * time.Millisecond
	ceilingBusyTail   = time.Second
	allocWarm         = 40
	allocCalls        = 400
	stuckCalls        = 1500
	maxStuckBatch     = 8 * time.Second
	maxStuckCall      = 2500 * time.Millisecond
	stuckObserverID   = "perf-stuck-observer"
)

func kind(stream bool) string {
	if stream {
		return "stream"
	}
	return "whole"
}

func answered(rs []result) (int, string) {
	ok := 0
	first := ""
	for _, r := range rs {
		if r.err == nil && r.status == 200 {
			ok++
		} else if first == "" {
			first = fmt.Sprintf("status %d err %v", r.status, r.err)
		}
	}
	return ok, first
}

func TestFiveHundredCallsAtOnceAreAllAnsweredAndRecorded(t *testing.T) {
	idleCap := upstreamIdleCap(t)
	for _, stream := range []bool{false, true} {
		t.Run(kind(stream), func(t *testing.T) {
			up := newUpstream(t)
			w := newWorld(t, up, worldSpec{accounts: 12, ledger: true})
			c := newClient(t, burstCalls+10)
			burst(t, c, w.url, 4, stream, "")
			c.tr.CloseIdleConnections()
			base := runtime.NumGoroutine()
			sent := up.requests.Load()
			var together int64
			rs := up.heldBurst(t, c, w.url, burstCalls, stream, "", func() bool { return up.inflight.Load() >= burstCalls }, 0, func() { together = up.inflight.Load() })
			ok, why := answered(rs)
			if ok != burstCalls {
				t.Fatalf("%d of %d calls answered 200; first other: %s", ok, burstCalls, why)
			}
			if together != burstCalls {
				t.Fatalf("the upstream held %d calls at once, want all %d", together, burstCalls)
			}
			if got := up.requests.Load() - sent; got != burstCalls {
				t.Fatalf("the upstream saw %d requests for %d calls", got, burstCalls)
			}
			if got := w.waitLedger(t, burstCalls+4, 15*time.Second); got != burstCalls+4 {
				t.Fatalf("the ledger holds %d calls, want %d", got, burstCalls+4)
			}
			if per := ledgerBytes(t, w.dir) / int64(burstCalls+4); per > maxLedgerBytes {
				t.Fatalf("the ledger grew %d bytes per call, ceiling %d", per, maxLedgerBytes)
			}
			c.tr.CloseIdleConnections()
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && (up.active.Load() != 0 || up.open.Load() > int64(idleCap)); {
				time.Sleep(5 * time.Millisecond)
			}
			if n := up.active.Load(); n != 0 {
				t.Fatalf("%d upstream connections still busy after every call ended", n)
			}
			if n := up.open.Load(); n > int64(idleCap) {
				t.Fatalf("%d upstream connections left open, the gateway keeps at most %d idle per host", n, idleCap)
			}
			idle := func() int { return goroutinesPerIdle * int(up.open.Load()) }
			if n := settleGoroutines(base, goroutineSlack, idle, 10*time.Second); n > base+goroutineSlack+idle() {
				t.Fatalf("%d goroutines after the calls, %d before, %d upstream connections idle", n, base, up.open.Load())
			}
			t.Logf("%s: %d calls held at once, ledger %d bytes per call, %d upstream connections opened, %d left open",
				kind(stream), together, ledgerBytes(t, w.dir)/int64(burstCalls+4), up.opened.Load(), up.open.Load())
		})
	}
}

func TestProjectAndAccountLimitsHoldUnderFiveHundredCalls(t *testing.T) {
	cases := []struct {
		name        string
		accounts    int
		accountJSON string
		cap         int
	}{
		{"project", 4, "", limitHeld},
		{"account", 1, `"max_concurrency":` + strconv.Itoa(limitHeld), 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)
			w := newWorld(t, up, worldSpec{
				accounts:    tc.accounts,
				accountJSON: tc.accountJSON,
				projects:    "projects:\n  p1:\n    policy: experiment\n    max_concurrency: " + strconv.Itoa(tc.cap) + "\n",
			})
			c := newClient(t, burstCalls+10)
			var held int64
			rs := up.heldBurst(t, c, w.url, burstCalls, true, "p1", func() bool { return up.inflight.Load() >= limitHeld }, 300*time.Millisecond, func() { held = up.inflight.Load() })
			ok, why := answered(rs)
			if ok != burstCalls {
				t.Fatalf("%d of %d calls answered 200; first other: %s", ok, burstCalls, why)
			}
			if got := up.requests.Load(); got != burstCalls {
				t.Fatalf("the upstream saw %d requests for %d calls", got, burstCalls)
			}
			if held != limitHeld {
				t.Fatalf("the upstream held %d calls at once, want the %s limit %d", held, tc.name, limitHeld)
			}
			if p := up.peak.Load(); p != limitHeld {
				t.Fatalf("the upstream peaked at %d calls in flight, want the %s limit %d", p, tc.name, limitHeld)
			}
		})
	}
}

type allocs struct {
	count, bytes float64
	opened       int64
}

func allocsPerCall(t *testing.T, up *fakeUpstream, c *client, url string, stream bool) allocs {
	t.Helper()
	ctx := t.Context()
	for i := range allocWarm {
		if r := c.call(ctx, url, "w"+strconv.Itoa(i), stream, ""); r.err != nil || r.status != 200 {
			t.Fatalf("warm call: status %d err %v", r.status, r.err)
		}
	}
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	opened := up.opened.Load()
	for i := range allocCalls {
		if r := c.call(ctx, url, "m"+strconv.Itoa(i), stream, ""); r.err != nil || r.status != 200 {
			t.Fatalf("call: status %d err %v", r.status, r.err)
		}
	}
	opened = up.opened.Load() - opened
	time.Sleep(ledgerSettle)
	runtime.ReadMemStats(&b)
	return allocs{float64(b.Mallocs-a.Mallocs) / allocCalls, float64(b.TotalAlloc-a.TotalAlloc) / allocCalls, opened}
}

func TestGatewayAllocationsPerCall(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(kind(stream), func(t *testing.T) {
			up := newUpstream(t)
			w := newWorld(t, up, worldSpec{accounts: 1, ledger: true})
			c := newClient(t, 4)
			d := allocsPerCall(t, up, c, up.srv.URL, stream)
			var g allocs
			for attempt := 1; ; attempt++ {
				g = allocsPerCall(t, up, c, w.url, stream)
				want := attempt * (allocWarm + allocCalls)
				got := w.ledgerCalls(t)
				if got == want {
					break
				}
				if attempt == 3 {
					t.Fatalf("the ledger held %d of %d calls %v after the last measured call, three runs in a row", got, want, ledgerSettle)
				}
				t.Logf("the ledger held %d of %d calls %v after the last measured call; measuring again", got, want, ledgerSettle)
				if got = w.waitLedger(t, want, 15*time.Second); got != want {
					t.Fatalf("the ledger holds %d calls, want %d", got, want)
				}
			}
			if g.opened > maxNewUpstream {
				t.Errorf("%d sequential calls opened %d new upstream connections, ceiling %d", allocCalls, g.opened, maxNewUpstream)
			}
			count, size := g.count-d.count, g.bytes-d.bytes
			ceilA, ceilB := float64(maxWholeAllocs), float64(maxWholeBytes)
			if stream {
				ceilA, ceilB = maxStreamAllocs, maxStreamBytes
			}
			t.Logf("%s: gateway share %.1f allocations and %.0f bytes per call, ledger included (direct %.1f / %.0f, via %.1f / %.0f); %d new upstream connections", kind(stream), count, size, d.count, d.bytes, g.count, g.bytes, g.opened)
			if count > ceilA {
				t.Errorf("the gateway made %.1f allocations per call, ceiling %.0f", count, ceilA)
			}
			if size > ceilB {
				t.Errorf("the gateway allocated %.0f bytes per call, ceiling %.0f", size, ceilB)
			}
		})
	}
}

func liveHeap() float64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return float64(ms.HeapAlloc)
}

func heldFootprint(t *testing.T, up *fakeUpstream, c *client, url string, n int) (float64, int) {
	t.Helper()
	burst(t, c, url, 4, true, "")
	c.tr.CloseIdleConnections()
	heap0, g0 := liveHeap(), runtime.NumGoroutine()
	firsts := up.firsts.Load()
	var heap1 float64
	var g1 int
	var held int64
	rs := up.heldBurst(t, c, url, n, true, "", func() bool { return up.firsts.Load()-firsts >= int64(n) }, 200*time.Millisecond, func() {
		held = up.firsts.Load() - firsts
		heap1, g1 = liveHeap(), runtime.NumGoroutine()
	})
	if held < int64(n) {
		t.Fatalf("only %d of %d streams had sent their first chunk when the footprint was read", held, n)
	}
	if ok, why := answered(rs); ok != n {
		t.Fatalf("%d of %d held calls answered; first other: %s", ok, n, why)
	}
	return heap1 - heap0, g1 - g0
}

func TestInFlightCallFootprint(t *testing.T) {
	const n = 200
	up := newUpstream(t)
	w := newWorld(t, up, worldSpec{accounts: 12})
	c := newClient(t, n+10)
	dh, dg := heldFootprint(t, up, c, up.srv.URL, n)
	gh, gg := heldFootprint(t, up, c, w.url, n)
	perBytes := (gh - dh) / n
	perG := float64(gg-dg) / n
	t.Logf("each held stream adds %.0f bytes of live heap and %.2f goroutines in the gateway (direct %.0f / %d, via %.0f / %d for %d calls)", perBytes, perG, dh, dg, gh, gg, n)
	if perBytes > maxHeldBytes {
		t.Errorf("a held stream keeps %.0f bytes in the gateway, ceiling %d", perBytes, maxHeldBytes)
	}
	if perG > maxHeldGoroutines {
		t.Errorf("a held stream keeps %.2f goroutines in the gateway, ceiling %.1f", perG, maxHeldGoroutines)
	}
}

func pairedExtra(t *testing.T, up *fakeUpstream, c *client, url, direct string, stream bool, conc, n int) (time.Duration, time.Duration) {
	t.Helper()
	up.timed.Store(true)
	measure := func(target string, tag string) []time.Duration {
		ctx := t.Context()
		out := make([]time.Duration, n)
		fanOut(n, conc, func(i int) {
			id := tag + strconv.Itoa(i)
			r := c.call(ctx, target, id, stream, "")
			span, ok := up.takeSpan(id)
			if r.err != nil || r.status != 200 {
				t.Errorf("call %s: status %d err %v", id, r.status, r.err)
				return
			}
			if !ok {
				t.Errorf("the upstream kept no timing for call %s", id)
				return
			}
			if stream {
				out[i] = r.first - span[0]
			} else {
				out[i] = r.total - span[1]
			}
		})
		return out
	}
	measure(direct, "warmd")
	measure(url, "warmg")
	d := measure(direct, "d")
	g := measure(url, "g")
	base := percentile(d, 50)
	t.Logf("direct median %v, P99 %v", base, percentile(d, 99))
	return percentile(g, 50) - base, percentile(g, 99) - base
}

func TestGatewayAddedLatencyStaysUnderTheCeiling(t *testing.T) {
	if raceEnabled {
		t.Skip("latency is checked by the run without the race detector")
	}
	cases := []struct {
		conc         int
		median, tail time.Duration
	}{
		{1, targetMedianExtra, ceilingTailExtra},
		{50, ceilingBusyMedian, ceilingBusyTail},
	}
	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-c%d", kind(stream), tc.conc), func(t *testing.T) {
				up := newUpstream(t)
				w := newWorld(t, up, worldSpec{accounts: 12})
				c := newClient(t, tc.conc+10)
				best50, best99 := time.Hour, time.Hour
				for attempt := range 3 {
					p50, p99 := pairedExtra(t, up, c, w.url, up.srv.URL, stream, tc.conc, 300+tc.conc*6)
					best50, best99 = min(best50, p50), min(best99, p99)
					t.Logf("attempt %d: added %v at the median, %v at P99", attempt+1, p50, p99)
					if best50 <= tc.median && best99 <= tc.tail {
						break
					}
				}
				t.Logf("best: median %v (target %v, ceiling %v), P99 %v (target %v, ceiling %v)", best50, targetMedianExtra, tc.median, best99, targetTailExtra, tc.tail)
				if best50 > tc.median {
					t.Errorf("the gateway added %v at the median in the best of three runs, ceiling %v", best50, tc.median)
				}
				if best99 > tc.tail {
					t.Errorf("the gateway added %v at P99 in the best of three runs, ceiling %v", best99, tc.tail)
				}
			})
		}
	}
}

type stuckObserver struct{ stop chan struct{} }

func (o *stuckObserver) ObserveRecord(ctx context.Context, _ contract.Record) {
	select {
	case <-o.stop:
	case <-ctx.Done():
		<-o.stop
	}
}

var stuck atomic.Pointer[stuckObserver]

func init() {
	contract.Register(contract.Manifest{ID: stuckObserverID, Slots: []string{"observer"}, Apply: func(ctx contract.Ctx) error {
		undo, err := ctx.Registry().RecordObserver(ctx.ID(), stuck.Load())
		if err != nil {
			return fmt.Errorf("register the stuck observer: %w", err)
		}
		ctx.OnDispose(undo)
		return nil
	}})
}

func TestAStuckRecordObserverDoesNotHoldCalls(t *testing.T) {
	o := &stuckObserver{stop: make(chan struct{})}
	stuck.Store(o)
	up := newUpstream(t)
	w := newWorld(t, up, worldSpec{accounts: 12, plugins: "  - id: " + stuckObserverID + "\n"})
	t.Cleanup(func() { close(o.stop) })
	c := newClient(t, 60)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var mu sync.Mutex
	var worst time.Duration
	bad := 0
	began := time.Now()
	fanOut(stuckCalls, 50, func(i int) {
		r := c.call(ctx, w.url, "s"+strconv.Itoa(i), false, "")
		mu.Lock()
		defer mu.Unlock()
		if r.err != nil || r.status != 200 {
			bad++
		}
		worst = max(worst, r.total)
	})
	wall := time.Since(began)
	dropped := w.count(hook.EventRecordDropped)
	t.Logf("%d calls in %v, %d not answered 200, slowest %v, %d records dropped by the stuck observer", stuckCalls, wall, bad, worst, dropped)
	if bad != 0 {
		t.Fatalf("%d of %d calls were not answered 200 while the observer was stuck", bad, stuckCalls)
	}
	if dropped == 0 {
		t.Fatal("the observer queue dropped nothing, so the observer never held it up")
	}
	if wall > maxStuckBatch {
		t.Errorf("the %d calls took %v together while the observer was stuck, ceiling %v", stuckCalls, wall, maxStuckBatch)
	}
	if worst > maxStuckCall {
		t.Errorf("the slowest call took %v while the observer was stuck, ceiling %v", worst, maxStuckCall)
	}
}
