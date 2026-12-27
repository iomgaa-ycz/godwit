package ledger

import (
	"context"
	"errors"
	"math/rand/v2"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var costWaits = []struct {
	share float64
	low   int
	high  int
}{{0.707, 0, 0}, {0.083, 1, 1}, {0.067, 2, 5}, {0.120, 6, 20}, {0.023, 21, 64}}

var costSkips = []struct {
	share float64
	low   int
	high  int
}{{0.590, 0, 0}, {0.197, 1, 1}, {0.053, 2, 5}, {0.130, 6, 20}, {0.030, 21, 64}}

func costCount(r *rand.Rand, table []struct {
	share float64
	low   int
	high  int
},
) int {
	x := r.Float64()
	for _, b := range table {
		if x < b.share {
			return b.low + r.IntN(b.high-b.low+1)
		}
		x -= b.share
	}
	return 0
}

var (
	costProjects = []string{"lab-a", "lab-b", "batch", "none"}
	costModels   = []string{"glm-5.3", "glm-5.3-flash", "minimax-m3", "qwen-4", "kimi-k3", "deepseek-v4", "gpt-6", "claude-x", "glm-5", "qwen-4-mini", "m3-pro", "ds-r2"}
	costAccounts = []string{"glm-main", "glm-2", "glm-3", "mm-1", "mm-2", "qw-1", "ds-1", "ds-2", "kimi-1", "codex-1"}
	costStages   = []contract.WaitStage{contract.WaitAdmission, contract.WaitAdmission, contract.WaitRPM, contract.WaitRound, contract.WaitQuotaRestore}
	costReasons  = []contract.SkipReason{"cooling", "cooling", "rpm", "quota", "breaker"}
)

func costRecord(r *rand.Rand, i int, at, proc time.Time) contract.Record {
	model := costModels[r.IntN(len(costModels))]
	usage := contract.Usage{"input_tokens": {Value: float64(1000 + r.IntN(60000)), Source: contract.SourceMeasured}, "output_tokens": {Value: float64(r.IntN(4000)), Source: contract.SourceMeasured}}
	if r.IntN(100) < 54 {
		usage["cache_read_tokens"] = contract.Quantity{Value: float64(r.IntN(50000)), Source: contract.SourceMeasured}
		usage["reasoning_tokens"] = contract.Quantity{Value: float64(r.IntN(3000)), Source: contract.SourceMeasured}
	}
	start := at.Add(-time.Duration(2000+r.IntN(90_000)) * time.Millisecond)
	session := ""
	if r.IntN(100) < 54 {
		session = "sess-" + strconv.Itoa((i+r.IntN(256))/7)
	}
	c := &contract.CallRecord{
		Start: start, Project: costProjects[r.IntN(len(costProjects))], KeyID: "key-" + strconv.Itoa(r.IntN(4)), Session: session, Model: model,
		CallKind: "chat", Protocol: "openai", Ingress: "chat", Stream: r.IntN(100) < 12, Policy: "standard", PolicySource: "standard", Stop: contract.CallStopAnswered, Message: "a short message",
	}
	tries := 1
	if r.IntN(1000) < 7 {
		tries = 2 + r.IntN(4)
	}
	for k := range tries {
		a := contract.AttemptRecord{
			Seq: k, Round: k, Account: costAccounts[r.IntN(len(costAccounts))], Adapter: "openai-compat", Model: model, UpstreamModel: model, Admission: "pooled", Start: start.Add(time.Duration(k) * time.Second),
			Sent: true, FirstEvent: time.Duration(300+r.IntN(5000)) * time.Millisecond, Generation: time.Duration(r.IntN(60)) * time.Second, End: "completed", Status: 200, Next: "answered", Usage: usage, RequestID: "req-" + strconv.Itoa(i),
		}
		if k < tries-1 {
			a.End, a.Status, a.Category, a.Next, a.Error = "failed", 429, "rate_limited", "next", "slow down"
			a.Marks = []contract.FailureMark{contract.MarkPushback}
			a.Cooled = &contract.Cooldown{Scope: "account", Until: at, Reason: "rate_limit"}
		}
		c.Attempts = append(c.Attempts, a)
	}
	for k := range costCount(r, costWaits) {
		c.Waits = append(c.Waits, contract.WaitRecord{Stage: costStages[r.IntN(len(costStages))], Account: costAccounts[r.IntN(len(costAccounts))], Seq: k, Start: start, Duration: time.Duration(r.IntN(4000)) * time.Millisecond})
	}
	for k := range costCount(r, costSkips) {
		c.Skips = append(c.Skips, contract.SkipRecord{Round: k, Account: costAccounts[r.IntN(len(costAccounts))], Model: model, Reason: costReasons[r.IntN(len(costReasons))], Cause: "rate_limit", Until: at})
	}
	failed := tries - 1
	c.Stats = &contract.CallStats{Version: 1, FailedAttempts: failed, BlockedFailures: failed, Switches: failed}
	for _, w := range c.Waits {
		if queuedStage(w.Stage) {
			c.Stats.QueuedNS += int64(w.Duration)
		} else {
			c.Stats.WaitedNS += int64(w.Duration)
		}
	}
	if len(c.Waits) > 60 || len(c.Skips) > 60 {
		c.OmittedWaits, c.OmittedSkips = 3, 2
		c.Summaries = &contract.CallSummaries{
			Version: 1, Waits: contract.WaitSummary{Buckets: []contract.WaitBucket{{Stage: contract.WaitAdmission, Account: costAccounts[0], Count: 3, TotalNS: 9e8, MaxNS: 4e8, FirstAt: start, LastAt: at}}},
			Skips: contract.SkipSummary{Buckets: []contract.SkipBucket{{Account: costAccounts[1], Reason: "cooling", Count: 2, UntilMin: at, UntilMax: at}}},
		}
	}
	outcome := contract.OutcomeSuccess
	if r.IntN(1000) < 5 {
		outcome = []contract.OutcomeKind{contract.OutcomeExhausted, contract.OutcomeCanceled, contract.OutcomeStalled}[r.IntN(3)]
		c.Code = map[contract.OutcomeKind]string{contract.OutcomeExhausted: "no_sources", contract.OutcomeStalled: "stalled"}[outcome]
	}
	return contract.Record{Kind: contract.RecordCallEnd, At: at, CallID: strconv.Itoa(1_000_000 + i), ProcessStart: proc, Status: 200, Outcome: outcome, Usage: usage, Call: c}
}

func costRows(n int, end time.Time) ([]ledgerapi.Summary, map[string]dayState) {
	proc := end.Add(-8 * 24 * time.Hour)
	rows := make([]ledgerapi.Summary, n)
	days := map[string]dayState{}
	span := 7 * 24 * time.Hour
	for i := range n {
		at := end.Add(-span + time.Duration(int64(span)/int64(n)*int64(i)))
		day := at.Local().Format(dayLayout)
		days[day] = dayState{generation: 1, bases: map[int]int64{0: 0}}
		r := rand.New(rand.NewPCG(uint64(i), 0x5eed)) //nolint:gosec
		rows[i] = summarize(costRecord(r, i, at, proc), ledgerapi.Summary{Day: day, Offset: int64(i) * 3200, DayGeneration: 1})
	}
	return rows, days
}

func costSnap(t testing.TB, rows []ledgerapi.Summary, days map[string]dayState) snapshot {
	t.Helper()
	v := snapshot{days: days, status: ledgerapi.Status{Ready: true, Calls: len(rows)}, events: eventView{meter: &opMeter{}}}
	full := len(rows) / 512
	v.blocks = make([]*block, full)
	var wg sync.WaitGroup
	errs := make([]error, full)
	work := make(chan int)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for k := range work {
				v.blocks[k], errs[k] = pack(rows[k*512 : (k+1)*512])
			}
		})
	}
	for k := range full {
		work <- k
	}
	close(work)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	v.tail = rows[full*512:]
	return v
}

var costEnd = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func liveBytes() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func factsHeapPerCall(t *testing.T, rows []ledgerapi.Summary) float64 {
	t.Helper()
	before := liveBytes()
	facts := make([]*callFacts, len(rows)/512)
	for k := range facts {
		var err error
		if facts[k], err = projectCalls(rows[k*512:(k+1)*512], true); err != nil {
			t.Fatal(err)
		}
	}
	after := liveBytes()
	runtime.KeepAlive(facts)
	return float64(after-before) / float64(len(facts)*512)
}

type costLoad struct {
	rows           uint64
	mallocs, bytes uint64
	took           time.Duration
}

func measure(t *testing.T, m *opMeter, run func() error) costLoad {
	t.Helper()
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	rows0 := m.callRows.Load()
	t0 := time.Now()
	if err := run(); err != nil {
		t.Fatal(err)
	}
	took := time.Since(t0)
	runtime.ReadMemStats(&m1)
	return costLoad{m.callRows.Load() - rows0, m1.Mallocs - m0.Mallocs, m1.TotalAlloc - m0.TotalAlloc, took}
}

func TestConsoleQueriesReadNoBlockJSON(t *testing.T) {
	rows, days := costRows(48*512+64, costEnd)
	per := factsHeapPerCall(t, rows)
	t.Logf("call facts keep %.0f bytes a call on the heap", per)
	if per > 380 {
		t.Errorf("call facts keep %.0f bytes a call on the heap, over 380", per)
	}
	base := costSnap(t, rows, days)
	v := base
	v.blocks = nil
	for k := range 1953 {
		v.blocks = append(v.blocks, base.blocks[k%len(base.blocks)])
	}
	calls := len(v.blocks)*512 + len(v.tail)
	if calls != 1_000_000 {
		t.Fatalf("the guard reads %d calls, want 1000000", calls)
	}
	week := ledgerapi.Window{From: costEnd.Add(-7 * 24 * time.Hour), Until: costEnd}
	day := ledgerapi.Window{From: costEnd.Add(-24 * time.Hour), Until: costEnd}
	type check struct {
		name         string
		q            ledgerapi.Request
		rows         uint64
		perCall      float64
		bytesPerCall float64
	}
	var checks []check
	for _, w := range []struct {
		name string
		w    ledgerapi.Window
	}{{"7d", week}, {"24h", day}} {
		stats := func(f ledgerapi.Filter, dim string) ledgerapi.Request {
			return ledgerapi.Request{Kind: "stats", Window: w.w, UntilGiven: true, Filter: f, Dimension: dim}
		}
		list := func(f ledgerapi.Filter, sort string) ledgerapi.Request {
			return ledgerapi.Request{Kind: "calls", Window: w.w, UntilGiven: true, Filter: f, Sort: sort, Desc: true, Limit: 100}
		}
		checks = append(checks,
			check{w.name + " home projects", stats(ledgerapi.Filter{}, "project"), 0, 0.01, 200},
			check{w.name + " calls list", list(ledgerapi.Filter{}, "start"), 100, 0.03, 100},
		)
		if w.name == "7d" {
			checks = append(checks,
				check{w.name + " home refused by key", stats(ledgerapi.Filter{Outcome: "refused"}, "key_id"), 0, 0.01, 10},
				check{w.name + " calls tiles", stats(ledgerapi.Filter{}, ""), 0, 0.01, 80},
				check{w.name + " calls reasons", stats(ledgerapi.Filter{Segment: "not_recovered"}, "code"), 0, 0.01, 10},
				check{w.name + " longest first", list(ledgerapi.Filter{}, "duration"), 100, 0.03, 130},
			)
		}
	}
	limit := 3 * time.Second
	if raceBuild {
		limit = 20 * time.Second
	}
	for _, c := range checks {
		var res ledgerapi.Result
		got := measure(t, v.events.meter, func() (err error) { res, err = new(store).compute(c.q, v); return err })
		t.Logf("%-26s rows=%d mallocs=%.3f/call bytes=%.0f/call took=%v", c.name, got.rows, float64(got.mallocs)/float64(calls), float64(got.bytes)/float64(calls), got.took)
		if got.rows > c.rows {
			t.Errorf("%s decoded %d rows, at most %d", c.name, got.rows, c.rows)
		}
		if per := float64(got.mallocs) / float64(calls); per > c.perCall {
			t.Errorf("%s made %.3f allocations a call, at most %.3f", c.name, per, c.perCall)
		}
		if per := float64(got.bytes) / float64(calls); per > c.bytesPerCall {
			t.Errorf("%s allocated %.0f bytes a call, at most %.0f", c.name, per, c.bytesPerCall)
		}
		if got.took > limit {
			t.Errorf("%s took %v, over %v", c.name, got.took, limit)
		}
		if c.q.Kind == "calls" && len(res.Calls) != 100 {
			t.Errorf("%s answered %d rows", c.name, len(res.Calls))
		}
	}
}

func TestOneCallReadsOneBlock(t *testing.T) {
	t.Parallel()
	s := newStore(t, t.TempDir(), 100_000)
	ready(t, s)
	now := time.Now()
	proc := now.Add(-time.Hour)
	for i := range 5*512 + 100 {
		r := rand.New(rand.NewPCG(uint64(i), 0x5eed)) //nolint:gosec
		s.ObserveRecord(t.Context(), costRecord(r, i, now.Add(-time.Duration(5*512+100-i)*time.Second), proc))
	}
	cfg := ledgerapi.DefaultEventConfig()
	qctx := ledgerapi.QueryContext{Now: now, Inflight: &ledgerapi.InflightSnapshot{}, EventConfig: &cfg, ProcessStart: now}
	snap, err := s.barrier(t.Context(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		name string
		ctx  ledgerapi.QueryContext
		req  ledgerapi.Request
		rows uint64
	}{
		{"lookup", ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "call", CallID: strconv.Itoa(1_000_000 + 700)}, 1},
		{"lookup with events", qctx, ledgerapi.Request{Kind: "call", CallID: strconv.Itoa(1_000_000 + 700), WithEvents: true}, 1},
		{"lookup of the newest", qctx, ledgerapi.Request{Kind: "call", CallID: strconv.Itoa(1_000_000 + 5*512 + 99), WithEvents: true}, 0},
	} {
		var res ledgerapi.Result
		got := measure(t, snap.events.meter, func() (err error) { res, err = s.Query(t.Context(), q.ctx, q.req); return err })
		t.Logf("%-22s rows=%d mallocs=%d took=%v", q.name, got.rows, got.mallocs, got.took)
		if res.Record == nil || res.Record.CallID != q.req.CallID {
			t.Fatalf("%s found %v", q.name, res.Record)
		}
		if got.rows != q.rows {
			t.Errorf("%s decoded %d rows, want %d", q.name, got.rows, q.rows)
		}
	}
}

func TestQueriesWaitForAFreeComputeSlot(t *testing.T) {
	t.Parallel()
	s := readyStore(t)
	if got, want := cap(s.gate), max(1, runtime.GOMAXPROCS(0)/2); got != want {
		t.Fatalf("compute slots = %d, want %d", got, want)
	}
	for range cap(s.gate) {
		s.gate <- struct{}{}
	}
	if _, ok := s.spare(); ok {
		t.Fatal("a second goroutine took a slot while every slot was taken")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Query(ctx, poolStoreContext(time.Now()), ledgerapi.Request{Kind: ledgerapi.KindPoolEvents}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an events query with every slot taken returned %v, want the deadline", err)
	}
	done := make(chan error, 3)
	waiting := 2
	for _, qctx := range []ledgerapi.QueryContext{{}, poolStoreContext(time.Now())} {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		got := make(chan error, 1)
		go func() {
			_, err := s.Query(ctx, qctx, ledgerapi.Request{Kind: "calls", Limit: 1})
			got <- err
		}()
		for n := 0; n == 0 && !qctx.Bypass() && ctx.Err() == nil; time.Sleep(time.Millisecond) {
			s.mu.Lock()
			n = len(s.flights)
			s.mu.Unlock()
			if n > 0 {
				waiting++
				go func() {
					_, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: "calls", Limit: 1})
					done <- err
				}()
			}
		}
		select {
		case err := <-got:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("a calls query (bypass %v) with every slot taken returned %v, want the deadline", qctx.Bypass(), err)
			}
		case <-time.After(time.Second):
			t.Fatalf("a calls query (bypass %v) waiting for a slot outlived its deadline", qctx.Bypass())
		}
		cancel()
	}
	for _, qctx := range []ledgerapi.QueryContext{{}, poolStoreContext(time.Now())} {
		go func() {
			_, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: "calls"})
			done <- err
		}()
	}
	select {
	case err := <-done:
		t.Fatalf("a calls query computed while every slot was taken: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	<-s.gate
	for range waiting {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	leave, ok := s.spare()
	if !ok || len(s.gate) != cap(s.gate) {
		t.Fatalf("second goroutine got a slot = %v with %d of %d slots taken", ok, len(s.gate), cap(s.gate))
	}
	leave()
	if len(s.gate) != cap(s.gate)-1 {
		t.Fatalf("%d of %d slots taken after the second goroutine left", len(s.gate), cap(s.gate))
	}
}

func TestComputePanicsReturnTheirSlotsAndCloseTheirFlights(t *testing.T) {
	t.Parallel()
	s := newStore(t, t.TempDir(), 100_000)
	ready(t, s)
	s.gate = make(chan struct{}, 2)
	now := time.Now()
	for i := range 600 {
		r := rand.New(rand.NewPCG(uint64(i), 0x5eed)) //nolint:gosec
		s.ObserveRecord(t.Context(), costRecord(r, i, now.Add(-time.Duration(600-i)*time.Second), now.Add(-time.Hour)))
	}
	snap, err := s.barrier(t.Context(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	broken := snap.blocks[0].calls
	shapes := broken.shapes
	broken.shapes = nil
	hour := ledgerapi.Window{From: now.Add(-time.Hour), Until: now.Add(time.Minute)}
	for i, q := range []ledgerapi.Request{{Kind: "calls"}, {Kind: "calls"}, {Kind: "stats", Dimension: "project", Window: hour, UntilGiven: true}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%+v over a broken projection did not panic", q)
				}
			}()
			_, _ = s.Query(t.Context(), map[bool]ledgerapi.QueryContext{true: poolStoreContext(now)}[i == 1], q)
		}()
	}
	for range cap(s.gate) {
		select {
		case s.gate <- struct{}{}:
		case <-time.After(5 * time.Second):
			t.Fatal("after the panics a slot stays taken")
		}
	}
	for range cap(s.gate) {
		<-s.gate
	}
	s.mu.Lock()
	flights := len(s.flights)
	s.mu.Unlock()
	if flights != 0 {
		t.Fatalf("after the panics %d flights stay open", flights)
	}
	broken.shapes = shapes
	tries := append([]tryShape(nil), broken.tries...)
	for i := range broken.tries {
		broken.tries[i].adapter = ^uint32(0)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a statistics whose grouping alone panics did not panic")
			}
		}()
		_, _ = s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "stats", Dimension: "adapter", Window: hour, UntilGiven: true})
	}()
	copy(broken.tries, tries)
	if res, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"}); err != nil || res.Total != 600 {
		t.Fatalf("after the panics a calls query answered %d calls, %v", res.Total, err)
	}
}

func TestFollowersOfAPanickedLeaderGetItsError(t *testing.T) {
	t.Parallel()
	s := newStore(t, t.TempDir(), 100_000)
	ready(t, s)
	s.gate = make(chan struct{}, 1)
	now := time.Now()
	for i := range 600 {
		r := rand.New(rand.NewPCG(uint64(i), 0x5eed)) //nolint:gosec
		s.ObserveRecord(t.Context(), costRecord(r, i, now.Add(-time.Duration(600-i)*time.Second), now.Add(-time.Hour)))
	}
	snap, err := s.barrier(t.Context(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	snap.blocks[0].calls.shapes = nil
	q := ledgerapi.Request{Kind: "calls"}
	s.gate <- struct{}{}
	led := make(chan any)
	go func() {
		defer func() { led <- recover() }()
		_, _ = s.Query(t.Context(), ledgerapi.QueryContext{}, q)
	}()
	var key string
	var f *flight
	for f == nil {
		time.Sleep(time.Millisecond)
		s.mu.Lock()
		for k, v := range s.flights {
			key, f = k, v
		}
		s.mu.Unlock()
	}
	<-s.gate
	if p := <-led; p == nil {
		t.Fatal("the leader did not panic over a broken projection")
	}
	<-f.done
	s.mu.Lock()
	s.flights[key] = f
	s.mu.Unlock()
	ctx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	_, err = s.Query(ctx, ledgerapi.QueryContext{}, q)
	s.mu.Lock()
	delete(s.flights, key)
	s.mu.Unlock()
	if !errors.Is(err, errLeaderPanicked) {
		t.Fatalf("a follower of a panicked leader got %v", err)
	}
}
