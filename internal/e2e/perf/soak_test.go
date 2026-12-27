//go:build soak

package perf_test

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	soakSample           = 30 * time.Second
	soakIndexMax         = 1000
	soakGrace            = 10 * time.Minute
	maxHeapPerCall       = 100
	maxSoakGoroutineRise = 20
	maxSoakFDRise        = 20
	minSoakHalfCalls     = 30000
)

type soakPoint struct {
	at         time.Duration
	heap       float64
	goroutines int
	fds        int
	calls      int64
}

func soakDuration(t *testing.T) time.Duration {
	t.Helper()
	v := os.Getenv("GODWIT_SOAK_DURATION")
	if v == "" {
		return 6 * time.Hour
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		t.Fatalf("GODWIT_SOAK_DURATION=%q: want a positive duration such as 6h", v)
	}
	return d
}

func soakAgents(t *testing.T) int {
	t.Helper()
	v := os.Getenv("GODWIT_SOAK_AGENTS")
	if v == "" {
		return 10
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		t.Fatalf("GODWIT_SOAK_AGENTS=%q: want a positive whole number", v)
	}
	return n
}

func openFDs(t *testing.T) int {
	t.Helper()
	es, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

func (w *world) console(ctx context.Context) error {
	now := time.Now()
	win := ledgerapi.Window{From: now.Add(-7 * 24 * time.Hour), Until: now}
	for _, req := range []ledgerapi.Request{
		{Kind: "stats", Window: win, UntilGiven: true},
		{Kind: "calls", Window: win, UntilGiven: true, Limit: 100},
	} {
		if _, err := w.query(ctx, req); err != nil {
			return err
		}
	}
	return nil
}

func settledGoroutines() int {
	n := runtime.NumGoroutine()
	for range 100 {
		time.Sleep(20 * time.Millisecond)
		m := runtime.NumGoroutine()
		if m == n {
			return m
		}
		n = m
	}
	return n
}

func slope(ps []soakPoint, y func(soakPoint) float64, x func(soakPoint) float64) float64 {
	var sx, sy, sxx, sxy float64
	n := float64(len(ps))
	for _, p := range ps {
		sx += x(p)
		sy += y(p)
		sxx += x(p) * x(p)
		sxy += x(p) * y(p)
	}
	d := n*sxx - sx*sx
	if d == 0 {
		return 0
	}
	return (n*sxy - sx*sy) / d
}

func TestSoakStaysFlat(t *testing.T) {
	dur := soakDuration(t)
	agents := soakAgents(t)
	countFDs := runtime.GOOS == "linux"
	if !countFDs {
		t.Logf("open files are not counted on %s", runtime.GOOS)
	}
	watchdog := time.AfterFunc(dur+soakGrace, func() {
		debug.SetTraceback("all")
		panic(fmt.Sprintf("the soak test was still running %v after its %v", soakGrace, dur))
	})
	defer watchdog.Stop()
	up := newUpstream(t)
	up.delay = 50 * time.Millisecond
	w := newWorld(t, up, worldSpec{accounts: 12, ledger: true, indexMax: soakIndexMax, projects: "projects:\n  p1:\n    policy: experiment\n    max_concurrency: 8\n"})
	c := newClient(t, agents+10)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var pause sync.RWMutex
	var calls, bad atomic.Int64
	var wg sync.WaitGroup
	for a := range agents {
		wg.Go(func() {
			for i := 0; ctx.Err() == nil; i++ {
				project := ""
				if i%4 == 0 {
					project = "p1"
				}
				pause.RLock()
				r := c.call(ctx, w.url, fmt.Sprintf("s%d-%d", a, i), i%2 == 0, project)
				pause.RUnlock()
				if ctx.Err() != nil {
					return
				}
				calls.Add(1)
				if r.err != nil || r.status != 200 {
					bad.Add(1)
				}
				select {
				case <-ctx.Done():
				case <-time.After(time.Duration(500+(a*7919+i*104729)%1000) * time.Millisecond):
				}
			}
		})
	}
	wg.Go(func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				pause.RLock()
				err := w.console(ctx)
				pause.RUnlock()
				if err != nil && ctx.Err() == nil {
					t.Errorf("console query: %v", err)
				}
			}
		}
	})
	began := time.Now()
	var points []soakPoint
	sample := func() {
		pause.Lock()
		defer pause.Unlock()
		c.tr.CloseIdleConnections()
		w.srv.CloseClientConnections()
		up.srv.CloseClientConnections()
		runtime.GC()
		p := soakPoint{at: time.Since(began), goroutines: settledGoroutines(), heap: liveHeap(), calls: calls.Load()}
		if countFDs {
			p.fds = openFDs(t)
		}
		points = append(points, p)
		t.Logf("%5.0fs: live heap %.0f bytes, %d goroutines, %d open files, %d calls, %d not answered 200", p.at.Seconds(), p.heap, p.goroutines, p.fds, p.calls, bad.Load())
	}
	tick := time.NewTicker(soakSample)
	for time.Since(began) < dur {
		<-tick.C
		sample()
	}
	tick.Stop()
	cancel()
	wg.Wait()
	if len(points) < 6 {
		t.Fatalf("only %d samples; run the soak for at least %v", len(points), 6*soakSample)
	}
	half := points[len(points)/2:]
	if half[0].calls < soakIndexMax {
		t.Fatalf("only %d calls by the middle of the run, fewer than the %d the ledger index keeps, so the second half never reached a steady state; run longer or with more agents", half[0].calls, soakIndexMax)
	}
	if n := half[len(half)-1].calls - half[0].calls; n < minSoakHalfCalls {
		t.Fatalf("only %d calls in the second half, fewer than %d, so the live heap slope would be mostly noise; run longer or with more agents", n, minSoakHalfCalls)
	}
	hours := func(p soakPoint) float64 { return p.at.Hours() }
	perCall := slope(half, func(p soakPoint) float64 { return p.heap }, func(p soakPoint) float64 { return float64(p.calls) })
	span := (half[len(half)-1].at - half[0].at).Hours()
	gRise := slope(half, func(p soakPoint) float64 { return float64(p.goroutines) }, hours) * span
	fdRise := slope(half, func(p soakPoint) float64 { return float64(p.fds) }, hours) * span
	t.Logf("%d calls, %d not answered 200; second half: live heap %+.1f bytes per call, goroutines %+.1f, open files %+.1f", calls.Load(), bad.Load(), perCall, gRise, fdRise)
	if bad.Load() != 0 {
		t.Errorf("%d of %d calls were not answered 200", bad.Load(), calls.Load())
	}
	if perCall > maxHeapPerCall {
		t.Errorf("the live heap grew %.1f bytes per call in the second half, ceiling %d", perCall, maxHeapPerCall)
	}
	if gRise > maxSoakGoroutineRise {
		t.Errorf("goroutines kept rising in the second half: %+.1f, ceiling %d", gRise, maxSoakGoroutineRise)
	}
	if fdRise > maxSoakFDRise {
		t.Errorf("open files kept rising in the second half: %+.1f, ceiling %d", fdRise, maxSoakFDRise)
	}
}
