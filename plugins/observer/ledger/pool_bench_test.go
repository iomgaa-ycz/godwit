package ledger

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type benchDist struct {
	name                         string
	retryEach, slowEach, sumEach int
}

var benchDists = []benchDist{{"ok98", 50, 500, 200}, {"retry20", 5, 12, 100}, {"storm", 1, 12, 1}}

func poolLoadAverage() string {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "unknown"
	}
	return string(raw[:min(len(raw), 14)])
}

func factsBytes(f *blockFacts) int {
	size := func(n int, typ reflect.Type) int { return n * int(typ.Size()) }
	total := size(cap(f.rows), reflect.TypeFor[factRow]()) + size(cap(f.attempts), reflect.TypeFor[factAttempt]()) + size(cap(f.skips), reflect.TypeFor[factSkip]())
	total += size(cap(f.waits), reflect.TypeFor[factWait]()) + size(cap(f.exts), reflect.TypeFor[factExt]()) + cap(f.ids)
	total += size(cap(f.processes), reflect.TypeFor[time.Time]()) + size(cap(f.versions), reflect.TypeFor[dayVersion]())
	for _, str := range f.strs {
		total += len(str) + int(reflect.TypeFor[string]().Size())
	}
	return total
}

func poolBenchUsage(i int) contract.Usage {
	return contract.Usage{
		"input_tokens":  {Value: float64(1000 + i%5000), Source: "upstream"},
		"output_tokens": {Value: float64(200 + i%900), Source: "upstream"},
	}
}

func poolBenchAttempt(i, seq int, base time.Time, account string, failed bool, d benchDist) contract.AttemptRecord {
	first := time.Duration(800+i%3000) * time.Millisecond
	if i%d.slowEach == 0 {
		first = time.Duration(60+i%140) * time.Second
	}
	a := contract.AttemptRecord{
		Seq: seq, Round: seq, Account: account, Adapter: "openai-compat", Model: "glm-5.3", UpstreamModel: "glm-5.3", Admission: "pooled",
		Start: base.Add(time.Duration(seq) * 2 * time.Second), Sent: true, FirstEvent: first, Generation: time.Duration(5+i%40) * time.Second, End: "completed", Status: 200, Usage: poolBenchUsage(i), RequestID: "req-" + strconv.Itoa(i),
	}
	if failed {
		a.End, a.Status, a.Category, a.Error = "failed", 429, "rate_limited", "upstream said slow down"
		a.Marks = []contract.FailureMark{"retry_after"}
		a.Cooled = &contract.Cooldown{}
	}
	return a
}

func poolBenchRecord(i int, at time.Time, d benchDist, proc time.Time) contract.Record {
	base := at.Add(-time.Duration(10+i%60) * time.Second)
	n := 1
	switch {
	case i%(d.retryEach*4) == 0:
		n = 5
	case i%d.retryEach == 0:
		n = 2
	}
	attempts := make([]contract.AttemptRecord, n)
	for k := range n {
		attempts[k] = poolBenchAttempt(i, k+1, base, "acct-"+strconv.Itoa((i+k)%13), k < n-1, d)
	}
	c := &contract.CallRecord{
		Start: base, Project: "proj-" + strconv.Itoa(i%6), KeyID: "key-" + strconv.Itoa(i%4), Session: "sess-" + strconv.Itoa(i%300), Model: "glm-5.3", CallKind: "chat",
		Protocol: "openai", Ingress: "openai-chat", Stream: true, Policy: "experiment", Attempts: attempts, Stats: &contract.CallStats{Version: 1, FailedAttempts: n - 1},
	}
	if n > 1 {
		acct := "acct-" + strconv.Itoa((i+3)%13)
		c.Skips = []contract.SkipRecord{{Round: 2, Account: acct, Model: "glm-5.3", Reason: "cooling", Cause: "rate_limit", Until: at.Add(time.Minute)}}
		c.Waits = []contract.WaitRecord{{Stage: "quota_restore", Account: acct, Seq: 2, Start: base.Add(time.Second), Duration: 1500 * time.Millisecond}}
	}
	if i%d.sumEach == 0 {
		a := func(k int) string { return "acct-" + strconv.Itoa((i+k)%13) }
		c.OmittedAttempts = 70
		c.Summaries = &contract.CallSummaries{
			Version: 1,
			Attempts: contract.AttemptSummary{
				Buckets:  []contract.AttemptBucket{{Account: a(1), Model: "glm-5.3", Count: 40, FirstAt: base, LastAt: at}, {Account: a(2), Model: "glm-5.4", Count: 20, FirstAt: base, LastAt: at}},
				Triggers: []contract.TriggerRef{{Seq: 3, Account: a(1), Model: "glm-5.3", Start: base}},
				Slowest:  []contract.SlowCandidate{{Seq: 5, Account: a(1), Model: "glm-5.3", Start: base, FirstEventNS: int64(70 * time.Second)}}, SlowestOverflow: 1, SlowestDroppedMaxNS: int64(61 * time.Second),
				Watchdog: []contract.SlowCandidate{{Seq: 6, Account: a(2), Model: "glm-5.3", Start: base}},
			},
			Skips: contract.SkipSummary{Buckets: []contract.SkipBucket{{Round: 3, Account: a(4), Reason: "cooling", Cause: "rate_limit", Count: 9, UntilMin: at, UntilMax: at.Add(time.Minute)}}},
			Waits: contract.WaitSummary{Buckets: []contract.WaitBucket{{Stage: contract.WaitQuotaRestore, Account: a(5), Count: 3, FirstAt: base, LastAt: at, MaxNS: int64(time.Second)}}},
		}
	}
	return contract.Record{
		Kind: contract.RecordCallEnd, At: at, CallID: strconv.FormatInt(1765083248123000+int64(i), 10), Seq: n, AccountID: "acct-" + strconv.Itoa(i%13), Outcome: contract.OutcomeSuccess, Status: 200,
		ProcessStart: proc, FirstEvent: time.Second, Generation: 20 * time.Second, Usage: poolBenchUsage(i), Call: c,
	}
}

type benchWorld struct {
	snap snapshot
	proc time.Time
	end  time.Time
	heap uint64
}

func poolHeapNow() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func poolBenchWorld(tb testing.TB, total int, d benchDist, gap time.Duration, extra ...contract.Record) *benchWorld {
	tb.Helper()
	proc := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	w := &benchWorld{proc: proc, end: proc.Add(time.Duration(total) * gap)}
	days := map[string]dayState{}
	mark := func(at time.Time) { days[dayOf(at)] = dayState{generation: 1, bases: map[int]int64{0: 0}} }
	ev := newEventIndex(config{IndexMaxEventsMiB: 64}, func(bool) {})
	var off int64
	add := func(r contract.Record) {
		off += 10
		ev.add(&indexedEvent{Record: r, day: dayOf(r.At), generation: 1, offset: off})
		mark(r.At)
	}
	add(processAt(proc, proc, contract.ProcessStarted))
	for _, r := range extra {
		add(r)
	}
	span := time.Duration(total) * gap
	var order uint64
	for k := range total / 1000 {
		at, acct := proc.Add(span/time.Duration(total/1000)*time.Duration(k)), "acct-"+strconv.Itoa(k%13)
		if slices.ContainsFunc(extra, func(r contract.Record) bool { return r.AccountID == acct }) {
			continue
		}
		until := at.Add(time.Duration(10+(k*37)%350) * time.Minute)
		mk := func(tr contract.Transition, when time.Time, reason string, u time.Time) contract.Record {
			order++
			return contract.Record{Kind: contract.RecordAccountChange, At: when, AccountID: acct, ProcessStart: proc, AccountChange: &contract.AccountChange{Transition: tr, Order: order, Reason: reason, Until: u}}
		}
		switch k % 5 {
		case 0, 1, 2:
			add(mk(contract.TransitionCooldown, at, []string{"quota", "rate_limit", "source_dead"}[k%5], until))
		case 3:
			add(mk(contract.TransitionBreakerOpened, at, "", time.Time{}))
			add(mk(contract.TransitionBreakerClosed, until, "", time.Time{}))
		default:
			add(mk(contract.TransitionCredentialLocked, at, "", time.Time{}))
			add(mk(contract.TransitionCredentialUnlocked, until, "", time.Time{}))
		}
	}
	h0 := poolHeapNow()
	rows := make([]ledgerapi.Summary, 0, 512)
	for i := range total {
		at := proc.Add(time.Duration(i) * gap)
		mark(at)
		rows = append(rows, summarize(poolBenchRecord(i, at, d, proc), ledgerapi.Summary{Day: dayOf(at), DayGeneration: 1, Offset: int64(i) * 2000}))
		if len(rows) == 512 {
			b, err := pack(rows)
			if err != nil {
				tb.Fatal(err)
			}
			w.snap.blocks = append(w.snap.blocks, b)
			rows = rows[:0]
		}
	}
	w.snap.tail = append([]ledgerapi.Summary(nil), rows...)
	w.heap = poolHeapNow() - h0
	w.snap.days = days
	view, err := ev.view(w.snap.retained)
	if err != nil {
		tb.Fatal(err)
	}
	w.snap.events = view
	return w
}

func (w *benchWorld) poolQctx() ledgerapi.QueryContext {
	cfg := ledgerapi.DefaultEventConfig()
	calls := make([]ledgerapi.AdminCallDetail, 200)
	for i := range calls {
		calls[i] = ledgerapi.AdminCallDetail{
			Detail: true, Call: ledgerapi.AdminCall{ID: strconv.Itoa(1765083248123000 + i*997), ProcessStart: w.proc, Start: w.end.Add(-time.Minute), Project: "proj-1", Policy: "experiment", Model: "glm-5.3", Phase: ledgerapi.PhaseAttempting, Stats: &contract.CallStats{Version: 1}},
			Attempts: []ledgerapi.AdminAttempt{{Seq: 1, Account: "acct-" + strconv.Itoa(i%13), Model: "glm-5.3", Start: w.end.Add(-time.Minute)}},
		}
	}
	return ledgerapi.QueryContext{Now: w.end, Inflight: &ledgerapi.InflightSnapshot{Calls: calls}, EventConfig: &cfg, ProcessStart: w.proc}
}

func BenchmarkPoolEvents(b *testing.B) {
	for _, d := range benchDists {
		for _, total := range []int{100_000, 1_000_000} {
			gap := 26 * time.Second
			if total > 100_000 {
				gap = 2600 * time.Millisecond
			}
			b.Run(fmt.Sprintf("%s/%dk", d.name, total/1000), func(b *testing.B) {
				w := poolBenchWorld(b, total, d, gap)
				compressed, resident := 0, 0
				for _, blk := range w.snap.blocks {
					compressed, resident = compressed+len(blk.data), resident+factsBytes(blk.facts)
				}
				qctx := w.poolQctx()
				load := poolLoadAverage()
				first := time.Now()
				mem, err := eventMembership(context.Background(), &w.snap, qctx, nil)
				cold := time.Since(first)
				if errors.Is(err, errPoolBudget) && d.name == "storm" {
					b.Logf("BUDGET dist=%s rows=%d: the default budgets are exceeded after %v; report only, no derivation figure", d.name, total, cold)
					return
				}
				if err != nil {
					b.Fatal(err)
				}
				for _, blk := range w.snap.blocks {
					blk.data = nil
				}
				reps := max(b.N, 7)
				best, sum := time.Hour, time.Duration(0)
				var m0, m1 runtime.MemStats
				runtime.ReadMemStats(&m0)
				b.ResetTimer()
				for range reps {
					t0 := time.Now()
					if _, err := eventMembership(context.Background(), &w.snap, qctx, nil); err != nil {
						b.Fatal(err)
					}
					e := time.Since(t0)
					sum, best = sum+e, min(best, e)
				}
				b.StopTimer()
				runtime.ReadMemStats(&m1)
				par := time.Now()
				var wg sync.WaitGroup
				for range 5 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if _, err := eventMembership(context.Background(), &w.snap, qctx, nil); err != nil {
							b.Error(err)
						}
					}()
				}
				wg.Wait()
				wall := time.Since(par)
				perRow := float64(resident) / float64(total)
				b.ReportMetric(float64(best.Milliseconds()), "ms/best")
				b.ReportMetric(perRow, "B/row")
				b.Logf("DERIVE dist=%s rows=%d load=%q cold_first=%v hot_best=%v hot_avg=%v gc_per_run=%.2f alloc_per_run=%.0fKB par5_wall=%v events=%d members=%d projection_est=%.0fB/row compressed=%dB/row index_heap_over_compressed=%.2f index_heap=%dMB",
					d.name, total, load, cold, best, sum/time.Duration(reps), float64(m1.NumGC-m0.NumGC)/float64(reps), float64(m1.TotalAlloc-m0.TotalAlloc)/float64(reps)/1024, wall, len(mem.events), len(mem.calls()), perRow, compressed/total, float64(w.heap)/float64(compressed), w.heap>>20)
				if total == 100_000 && d.name != "storm" && best > 200*time.Millisecond {
					b.Errorf("hot derivation %v exceeds 200 ms", best)
				}
			})
		}
	}
}

func BenchmarkPoolEventsPack(b *testing.B) {
	proc := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, d := range benchDists {
		rows := make([]ledgerapi.Summary, 0, 512)
		for i := range 512 {
			at := proc.Add(time.Duration(i) * 26 * time.Second)
			rows = append(rows, summarize(poolBenchRecord(i, at, d, proc), ledgerapi.Summary{Day: dayOf(at), DayGeneration: 1, Offset: int64(i) * 2000}))
		}
		measure := func(f func() (*block, error)) time.Duration {
			best := time.Hour
			for range 15 {
				t0 := time.Now()
				if _, err := f(); err != nil {
					b.Fatal(err)
				}
				best = min(best, time.Since(t0))
			}
			return best
		}
		b.Run(d.name, func(b *testing.B) {
			var plain, packed, only time.Duration
			for range max(b.N, 3) {
				plain = measure(func() (*block, error) { b, err := packRows(rows); _, _ = projectCalls(rows, true); return b, err })
				packed = measure(func() (*block, error) { return pack(rows) })
				only = measure(func() (*block, error) { _, err := project(rows); return nil, err })
			}
			inc := 100 * float64(packed-plain) / float64(plain)
			b.ReportMetric(inc, "pack_increase_pct")
			b.Logf("PACK dist=%s load=%q pack_only=%v pack_with_projection=%v project_only=%v increase=%.1f%%", d.name, poolLoadAverage(), plain, packed, only, inc)
			if d.name != "storm" && inc > 10 {
				b.Errorf("packing grows by %.1f%%, over 10%%", inc)
			}
		})
	}
}

func TestPoolDeriveAllocationsStayFlatWithUnaffectedRows(t *testing.T) {
	alloc := func(rows int) uint64 {
		f := poolQuotaFix(t)
		for i := range rows {
			account := "a9"
			if i < 5 {
				account = "a1"
			}
			f.poolCall(fmt.Sprintf("x%d", i), 20*poolMin+time.Duration(i)*time.Millisecond, 21*poolMin, poolTAttempt(account, "M1", 20*poolMin, time.Second))
		}
		f.chunk = 512
		snap, qctx := f.poolSnap(), f.poolQctx()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if _, err := eventMembership(t.Context(), snap, qctx, nil); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&m1)
		return m1.TotalAlloc - m0.TotalAlloc
	}
	small, large := alloc(2000), alloc(20000)
	t.Logf("FLAT rows_2k_alloc=%dB rows_20k_alloc=%dB", small, large)
	if large > small*3/2+64<<10 {
		t.Fatalf("allocation grew from %d to %d bytes with unaffected rows", small, large)
	}
}

func BenchmarkPoolEventsHeap(b *testing.B) {
	proc := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, d := range benchDists {
		b.Run(d.name, func(b *testing.B) {
			rows := make([][]ledgerapi.Summary, 40)
			for k := range rows {
				for i := range 512 {
					at := proc.Add(time.Duration(k*512+i) * 26 * time.Second)
					rows[k] = append(rows[k], summarize(poolBenchRecord(k*512+i, at, d, proc), ledgerapi.Summary{Day: dayOf(at), DayGeneration: 1, Offset: int64(i) * 2000}))
				}
			}
			h0 := poolHeapNow()
			plain := make([]*block, len(rows))
			for k := range rows {
				var err error
				if plain[k], err = packRows(rows[k]); err != nil {
					b.Fatal(err)
				}
			}
			h1 := poolHeapNow()
			full := make([]*block, len(rows))
			for k := range rows {
				var err error
				if full[k], err = pack(rows[k]); err != nil {
					b.Fatal(err)
				}
				if full[k].facts == nil {
					b.Fatal("packed block carries no projection")
				}
				full[k].calls, full[k].ends = nil, nil
			}
			h2 := poolHeapNow()
			count := float64(len(rows) * 512)
			perRow := (float64(h2-h1) - float64(h1-h0)) / count
			b.ReportMetric(perRow, "B/row")
			b.Logf("HEAP dist=%s rows=%.0f block_without_projection=%.0fB/row block_with_projection=%.0fB/row projection=%.0fB/row", d.name, count, float64(h1-h0)/count, float64(h2-h1)/count, perRow)
			runtime.KeepAlive(rows)
			runtime.KeepAlive(plain)
			runtime.KeepAlive(full)
			if d.name != "storm" && perRow > 200 {
				b.Errorf("projection %.0f B/row exceeds 200", perRow)
			}
		})
	}
}

func packRows(rows []ledgerapi.Summary) (*block, error) {
	b := shellBlock(rows)
	data, ends, err := encodeRows(rows)
	if err != nil {
		return nil, err
	}
	b.data, b.ends = data, ends
	return b, nil
}
