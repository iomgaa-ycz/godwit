package ledger

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func benchEnvInt(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return fallback
	}
	return v
}

func benchCallRecord(id string, at time.Time) contract.Record {
	usage := contract.Usage{"tokens": {Value: 3, Source: contract.SourceMeasured}}
	return contract.Record{
		Kind:         contract.RecordCallEnd,
		At:           at,
		CallID:       id,
		ProcessStart: at.Add(-time.Hour),
		Status:       200,
		Outcome:      contract.OutcomeSuccess,
		Usage:        usage,
		Call: &contract.CallRecord{
			Start:       at.Add(-30 * time.Second),
			Project:     "alpha",
			Model:       "example",
			Session:     "session-a",
			Policy:      "standard",
			Stop:        contract.CallStopAnswered,
			Message:     "bench message",
			SentHeaders: map[string]string{"Content-Type": "application/json"},
			Attempts: []contract.AttemptRecord{{
				Account: "a",
				Model:   "example",
				Adapter: "fake",
				Start:   at.Add(-20 * time.Second),
				End:     contract.AttemptSuccess,
				Next:    contract.NextAnswered,
				Usage:   usage,
			}},
		},
	}
}

func benchEventRecord(order uint64, at time.Time) contract.Record {
	return contract.Record{
		Kind:          contract.RecordAccountChange,
		At:            at,
		AccountID:     "a",
		AccountChange: &contract.AccountChange{Order: order, Model: "example", Reason: "bench"},
	}
}

func benchPercentile(sorted []int64, fraction float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(fraction*float64(len(sorted)) + 0.999999999)
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

type benchSample struct {
	latency int64
	noise   int64
	idle    bool
	done    time.Time
}

type benchSummary struct {
	Workers    int     `json:"workers"`
	Per        int     `json:"per"`
	EventEvery int     `json:"event_every"`
	MaintEvery int     `json:"maint_every"`
	Rate       int     `json:"rate"`
	Writes     int     `json:"writes"`
	WallNS     int64   `json:"wall_ns"`
	Throughput float64 `json:"throughput"`
	P50        int64   `json:"p50_ns"`
	P90        int64   `json:"p90_ns"`
	P95        int64   `json:"p95_ns"`
	P99        int64   `json:"p99_ns"`
	P999       int64   `json:"p999_ns"`
	Max        int64   `json:"max_ns"`
	NoiseP99   int64   `json:"noise_p99_ns"`
	NoiseCount int     `json:"noise_count"`
	IntervalNS int64   `json:"interval_ns"`

	WriteFailures       uint64 `json:"write_failures"`
	MaintenanceFailures uint64 `json:"maintenance_failures"`
}

type benchLoad struct {
	workers, per, eventEvery, maintEvery, rate int
	probe                                      func(done int64)
}

func runBenchLoad(s *store, p benchLoad) ([]benchSample, time.Duration) {
	total := p.workers * p.per
	now := time.Now()
	old := now.AddDate(0, 0, -2)
	var order atomic.Uint64
	var writes atomic.Int64
	var next atomic.Int64
	samples := make([]benchSample, total)
	arrivals := make([]time.Time, total)
	begin := time.Now()
	if p.rate > 0 {
		for i := range total {
			arrivals[i] = begin.Add(time.Duration(float64(i) * float64(time.Second) / float64(p.rate)))
		}
	}
	var wg sync.WaitGroup
	for range p.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var previous time.Time
			for {
				i := int(next.Add(1) - 1)
				if i >= total {
					return
				}
				at := now
				if i%2 == 0 {
					at = old
				}
				var r contract.Record
				if p.eventEvery > 0 && i%p.eventEvery == 0 {
					r = benchEventRecord(order.Add(1), at)
				} else {
					r = benchCallRecord("bench-"+strconv.Itoa(i), at)
				}
				idle := false
				if p.rate > 0 {
					due := arrivals[i]
					idle = previous.IsZero() || !previous.After(due)
					if wait := time.Until(due); wait > 0 {
						if wait > 2*time.Millisecond {
							time.Sleep(wait - time.Millisecond)
						}
						for time.Now().Before(due) {
							runtime.Gosched()
						}
					}
				}
				started := time.Now()
				s.ObserveRecord(context.Background(), r)
				finished := time.Now()
				if p.rate > 0 {
					samples[i] = benchSample{latency: finished.Sub(arrivals[i]).Nanoseconds(), noise: started.Sub(arrivals[i]).Nanoseconds(), idle: idle, done: finished}
				} else {
					samples[i] = benchSample{latency: finished.Sub(started).Nanoseconds(), done: finished}
				}
				done := writes.Add(1)
				if p.maintEvery > 0 && done%int64(p.maintEvery) == 0 {
					s.maintain(context.Background(), time.Now())
				}
				if p.probe != nil {
					p.probe(done)
				}
				previous = time.Now()
			}
		}()
	}
	wg.Wait()
	return samples, time.Since(begin)
}

func benchSorted(samples []benchSample, idleOnly bool) []int64 {
	out := make([]int64, 0, len(samples))
	for _, sample := range samples {
		switch {
		case idleOnly && sample.idle:
			out = append(out, sample.noise)
		case !idleOnly:
			out = append(out, sample.latency)
		}
	}
	slices.Sort(out)
	return out
}

func TestLedgerLatencyFixture(t *testing.T) {
	out := os.Getenv("GODWIT_BENCH_OUT")
	if out == "" {
		t.Skip("set GODWIT_BENCH_OUT to run the paired latency fixture")
	}
	load := benchLoad{
		workers:    benchEnvInt("GODWIT_BENCH_WORKERS", 8),
		per:        benchEnvInt("GODWIT_BENCH_PER", 2500),
		eventEvery: benchEnvInt("GODWIT_BENCH_EVENT_EVERY", 4),
		maintEvery: benchEnvInt("GODWIT_BENCH_MAINT_EVERY", 2000),
		rate:       benchEnvInt("GODWIT_BENCH_RATE", 0),
	}
	if load.workers <= 0 || load.per <= 0 {
		t.Fatal("workers and per must be positive")
	}
	total := load.workers * load.per
	s, _, err := acquire(config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 1000000, MaxLineMiB: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer release(s)
	samples, wall := runBenchLoad(s, load)
	latencies, noises := benchSorted(samples, false), benchSorted(samples, true)
	summary := benchSummary{
		Workers:    load.workers,
		Per:        load.per,
		EventEvery: load.eventEvery,
		MaintEvery: load.maintEvery,
		Rate:       load.rate,
		Writes:     total,
		WallNS:     wall.Nanoseconds(),
		Throughput: float64(total) / wall.Seconds(),
		P50:        benchPercentile(latencies, 0.50),
		P90:        benchPercentile(latencies, 0.90),
		P95:        benchPercentile(latencies, 0.95),
		P99:        benchPercentile(latencies, 0.99),
		P999:       benchPercentile(latencies, 0.999),
		Max:        latencies[len(latencies)-1],
		NoiseP99:   benchPercentile(noises, 0.99),
		NoiseCount: len(noises),
	}
	if load.rate > 0 {
		summary.IntervalNS = int64(time.Second) / int64(load.rate)
	}
	status, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "status"})
	if err != nil {
		t.Fatal(err)
	}
	summary.WriteFailures = status.Status.WriteFailures
	summary.MaintenanceFailures = status.Status.MaintenanceFailures
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, append(encoded, '\n'), 0o600); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	if raw := os.Getenv("GODWIT_BENCH_RAW"); raw != "" {
		var buf []byte
		for _, sample := range samples {
			buf = strconv.AppendInt(buf, sample.latency, 10)
			buf = append(buf, '\n')
		}
		if err := os.WriteFile(raw, buf, 0o600); err != nil { //nolint:gosec
			t.Fatal(err)
		}
	}
	t.Logf("workers=%d per=%d event_every=%d maint_every=%d rate=%d writes=%d throughput=%.1f p50=%dns p95=%dns p99=%dns max=%dns", load.workers, load.per, load.eventEvery, load.maintEvery, load.rate, total, summary.Throughput, summary.P50, summary.P95, summary.P99, summary.Max)
}
