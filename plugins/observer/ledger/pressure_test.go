package ledger

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	lagBarrierP99 = 11 * time.Millisecond
	lagDepthBytes = 16 << 20
	lagDrain      = 125 * time.Millisecond
)

type drainSample struct {
	at       time.Time
	appended uint64
}

type drainWatch struct {
	mu    sync.Mutex
	equal []drainSample
}

func watchDrain(s *store, stop <-chan struct{}) *drainWatch {
	w := &drainWatch{}
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			p := s.pipe
			p.qmu.Lock()
			appended, applied := p.appended, p.applied
			at := time.Now()
			p.qmu.Unlock()
			if appended == applied {
				w.mu.Lock()
				w.equal = append(w.equal, drainSample{at: at, appended: appended})
				w.mu.Unlock()
			}
			time.Sleep(200 * time.Microsecond)
		}
	}()
	return w
}

func (w *drainWatch) firstAtOrAfter(at time.Time) (drainSample, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, sample := range w.equal {
		if !sample.at.Before(at) {
			return sample, true
		}
	}
	return drainSample{}, false
}

func TestEightWriterPressureKeepsTheFloorTheBudgetAndTheLag(t *testing.T) {
	per, maint := 250, 200
	full := os.Getenv("GODWIT_A1_FULL") != ""
	if full {
		per, maint = 2500, 2000
	}
	latency := full && !raceBuild
	for name, eventEvery := range map[string]int{"event-dense": 4, "production": 300} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000000, MaxLineMiB: 2})
			if err != nil {
				t.Fatal(err)
			}
			scanned(t, s)
			var mu sync.Mutex
			var views []int64
			probe := func(done int64) {
				if done%100 != 0 {
					return
				}
				began := time.Now()
				_, _ = s.view(context.Background())
				mu.Lock()
				views = append(views, time.Since(began).Nanoseconds())
				mu.Unlock()
			}
			stop := make(chan struct{})
			var stopOnce sync.Once
			stopWatch := func() { stopOnce.Do(func() { close(stop) }) }
			t.Cleanup(stopWatch)
			watch := watchDrain(s, stop)
			samples, _ := runBenchLoad(s, benchLoad{workers: 8, per: per, eventEvery: eventEvery, maintEvery: maint, probe: probe})
			var lastWrite time.Time
			for _, sample := range samples {
				if sample.done.After(lastWrite) {
					lastWrite = sample.done
				}
			}
			s.flush()
			var drained drainSample
			waitFor(t, "an observation of applied == appended at or after the last write", func() bool {
				var ok bool
				drained, ok = watch.firstAtOrAfter(lastWrite)
				return ok
			})
			stopWatch()
			drain := drained.at.Sub(lastWrite)
			latencies := benchSorted(samples, false)
			slices.Sort(views)
			high, commandHigh, _, _ := s.occupancy()
			status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
			total := 8 * per
			events := (total + eventEvery - 1) / eventEvery
			t.Logf("max=%v p95=%v view_p99=%v depth_high=%d command_high=%d drain=%v appended=%d", time.Duration(latencies[len(latencies)-1]), time.Duration(benchPercentile(latencies, 0.95)), time.Duration(benchPercentile(views, 0.99)), high, commandHigh, drain, drained.appended)
			if status.WriteFailures != 0 {
				t.Errorf("write failures %d", status.WriteFailures)
			}
			if status.CallsTrimmed || status.CallsTrimmedCount != 0 {
				t.Errorf("the identity comparison needs an untrimmed index, trimmed %d", status.CallsTrimmedCount)
			}
			if high > s.pipe.budgetBytes || commandHigh > s.pipe.commandSlots {
				t.Errorf("occupancy high-water entries=%d commands=%d exceeds the budget", high, commandHigh)
			}
			if high > lagDepthBytes {
				t.Errorf("index depth high-water %d exceeds %d", high, lagDepthBytes)
			}
			if latency {
				if got := time.Duration(latencies[len(latencies)-1]); got > time.Second {
					t.Errorf("slowest write %v exceeds 1s", got)
				}
				if got := time.Duration(benchPercentile(latencies, 0.95)); got > 20*time.Millisecond {
					t.Errorf("P95 %v exceeds 20ms", got)
				}
				if got := time.Duration(benchPercentile(views, 0.99)); got > lagBarrierP99 {
					t.Errorf("barrier P99 %v exceeds %v", got, lagBarrierP99)
				}
				if drain > lagDrain {
					t.Errorf("drain %v exceeds %v", drain, lagDrain)
				}
			}
			if got := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 1}).Total + query(t, s, ledgerapi.Request{Kind: "events", Limit: 1}).Total; got != total {
				t.Errorf("indexed %d of %d writes (%d events)", got, total, events)
			}
			live := visibleIdentity(t, s)
			release(s)
			fresh := newStoreWith(t, dir, 1000000, 2)
			scanned(t, fresh)
			if rescanned := visibleIdentity(t, fresh); rescanned != live {
				t.Fatal("the live index differs from a rescan of the final directory")
			}
		})
	}
}

func TestObserveQueueFeedsTheLedgerWithoutDropsOrAbandonment(t *testing.T) {
	per, maint := 150, 200
	if os.Getenv("GODWIT_A1_FULL") != "" {
		per, maint = 2500, 2000
	}
	const workers = 8
	for name, eventEvery := range map[string]int{"event-dense": 4, "production": 300} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t, t.TempDir(), 1000000)
			scanned(t, s)
			log := slog.New(slog.DiscardHandler)
			guard := hook.NewGuard(log)
			queue := hook.NewRecordObserveQueue(guard, log, ID, s)
			queue.Start()
			t.Cleanup(queue.Stop)
			now := time.Now()
			var order atomic.Uint64
			var sent atomic.Int64
			var wg sync.WaitGroup
			for w := range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := range per {
						for queue.PendingRecords() >= 512 {
							time.Sleep(100 * time.Microsecond)
						}
						at, n := now, w*per+i
						if n%2 == 0 {
							at = now.AddDate(0, 0, -2)
						}
						if n%eventEvery == 0 {
							queue.Record(benchEventRecord(order.Add(1), at))
						} else {
							queue.Record(benchCallRecord("queue-"+strconv.Itoa(n), at))
						}
						if sent.Add(1)%int64(maint) == 0 {
							s.maintain(context.Background(), time.Now())
						}
					}
				}()
			}
			wg.Wait()
			queue.Stop()
			s.flush()
			for key, n := range guard.Counts() {
				t.Errorf("guard counted %d of %v", n, key)
			}
			if queue.Abandoned() != 0 {
				t.Errorf("abandoned callbacks %d", queue.Abandoned())
			}
			if failures := query(t, s, ledgerapi.Request{Kind: "status"}).Status.WriteFailures; failures != 0 {
				t.Errorf("write failures %d", failures)
			}
			if got := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 1}).Total + query(t, s, ledgerapi.Request{Kind: "events", Limit: 1}).Total; got != workers*per {
				t.Errorf("indexed %d of %d records", got, workers*per)
			}
		})
	}
}
