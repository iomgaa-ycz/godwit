package ledger

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func recordAt(id string, at time.Time) contract.Record {
	return contract.Record{Kind: contract.RecordCallEnd, At: at, CallID: id, ProcessStart: at.Add(-time.Hour), Status: 200, Outcome: contract.OutcomeSuccess, Usage: contract.Usage{"tokens": {Value: 3, Source: contract.SourceMeasured}}, Call: &contract.CallRecord{Start: at.Add(-30 * time.Second), Project: "alpha", Model: "example", Session: "session-a", Policy: "standard", Stop: contract.CallStopAnswered, Message: "test message", SentHeaders: map[string]string{"Content-Type": "application/json"}, Attempts: []contract.AttemptRecord{{Account: "a", Model: "example", Adapter: "fake", Start: at.Add(-20 * time.Second), End: contract.AttemptSuccess, Next: contract.NextAnswered, Error: "test error", RequestID: "test request", Usage: contract.Usage{"tokens": {Value: 3, Source: contract.SourceMeasured}}}}}}
}

func newStore(t *testing.T, dir string, maxCalls int) *store {
	t.Helper()
	return newStoreWith(t, dir, maxCalls, 0)
}

func newStoreWith(t *testing.T, dir string, maxCalls, maxLineMiB int) *store {
	t.Helper()
	s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: maxCalls, MaxLineMiB: maxLineMiB})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	return s
}

func ready(t *testing.T, s *store) {
	t.Helper()
	s.start(t.Context())
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := s.barrier(ctx, false, true); err != nil {
			t.Fatal(err)
		}
		out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "status"})
		if err != nil {
			t.Fatal(err)
		}
		if out.Status.Ready {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("index not ready: %+v", out.Status)
		case <-ticker.C:
		}
	}
}

func query(t *testing.T, s *store, q ledgerapi.Request) ledgerapi.Result {
	t.Helper()
	out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, q)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func appendRecord(t *testing.T, path string, r contract.Record) {
	t.Helper()
	b, err := json.Marshal(envelope{Version: 1, Record: r})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(append(b, '\n'))
	cerr := f.Close()
	if err != nil || cerr != nil {
		t.Fatalf("append: %v, close: %v", err, cerr)
	}
}

func TestConfigAndDirectory(t *testing.T) {
	dir := t.TempDir()
	cases := []string{`{}`, `null`, `{"dir":"missing-ledger-directory"}`, `{"dir":42}`, `{"dir":%q,"retention_days":0}`, `{"dir":%q,"retention_days":-1}`, `{"dir":%q,"retention_days":1.5}`, `{"dir":%q,"retention_mib":-1}`, `{"dir":%q,"index_max_calls":0}`, `{"dir":%q,"unknown":1}`, `{"dir":%q} {}`}
	for _, raw := range cases {
		if rawContainsFormat(raw) {
			b, _ := json.Marshal(dir)
			raw = replaceFormat(raw, string(b))
		}
		if _, err := parse(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	raw, _ := json.Marshal(map[string]any{"dir": dir})
	c, err := parse(raw)
	if err != nil || c.RetentionDays != 30 || c.RetentionMiB != 0 || c.IndexMaxCalls != 1150000 || c.MaxLineMiB != 2 || c.IndexMaxMiB != 0 || c.Dir != dir {
		t.Fatalf("defaults %+v: %v", c, err)
	}
	file := filepath.Join(dir, "regular")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(map[string]any{"dir": file})
	if _, err := parse(raw); err == nil {
		t.Fatal("accepted regular file as directory")
	}
}

func rawContainsFormat(raw string) bool {
	for i := 0; i+1 < len(raw); i++ {
		if raw[i:i+2] == "%q" {
			return true
		}
	}
	return false
}

func replaceFormat(raw, value string) string {
	for i := 0; i+1 < len(raw); i++ {
		if raw[i:i+2] == "%q" {
			return raw[:i] + value + raw[i+2:]
		}
	}
	return raw
}

func TestAppendRebuildAndSummary(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Millisecond)
	s := newStore(t, dir, 1000000)
	r := recordAt("1", now)
	s.ObserveRecord(context.Background(), contract.Record{Kind: contract.RecordAttempt})
	s.ObserveRecord(context.Background(), r)
	r.Call.Message = "mutated"
	r.Call.Attempts[0].Account = "mutated"
	if _, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"}); err == nil {
		t.Fatal("query accepted before publication")
	}
	ready(t, s)
	list := query(t, s, ledgerapi.Request{Kind: "calls"})
	if list.Total != 1 || list.Calls[0].Record.Call.Message != "" || list.Calls[0].Record.Call.SentHeaders != nil || list.Calls[0].Record.Call.Attempts[0].Error != "" || list.Calls[0].Record.Call.Attempts[0].RequestID != "" || list.Calls[0].Record.Call.Attempts[0].Account != "a" {
		t.Fatalf("summary %+v", list)
	}
	full := query(t, s, ledgerapi.Request{Kind: "call", CallID: "1"})
	if full.Record.Call.Message != "test message" || full.Record.Call.Attempts[0].RequestID != "test request" {
		t.Fatalf("full %+v", full)
	}
	list.Calls[0].Record.Call.Attempts[0].Account = "caller-mutated"
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}).Calls[0].Record.Call.Attempts[0].Account; got != "a" {
		t.Fatalf("cache aliased %s", got)
	}
	path := filepath.Join(dir, now.Local().Format(dayLayout)+".jsonl")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions %v", info.Mode())
	}
	s2, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	s2.start(t.Context())
	t.Cleanup(s2.stop)
	ready(t, s2)
	rebuilt := query(t, s2, ledgerapi.Request{Kind: "calls"})
	if !reflect.DeepEqual(list.Calls[0].Record.Call.Start, rebuilt.Calls[0].Record.Call.Start) || rebuilt.Total != 1 {
		t.Fatalf("rebuild %+v", rebuilt)
	}
}

func TestMalformedLinesAndCapturedScanBoundary(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	path := filepath.Join(dir, now.Local().Format(dayLayout)+".jsonl")
	if err := os.WriteFile(path, []byte("not-json\n{\"version\":99}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendRecord(t, path, recordAt("old", now.Add(-time.Second)))
	s := newStore(t, dir, 1000)
	s.ObserveRecord(context.Background(), recordAt("new", now))
	ready(t, s)
	result := query(t, s, ledgerapi.Request{Kind: "calls"})
	if result.Total != 2 || result.Status.SkippedLines != 2 {
		t.Fatalf("scan %+v", result)
	}
}

func TestPartialLastLineDoesNotConsumeNextRecord(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	path := filepath.Join(dir, now.Local().Format(dayLayout)+".jsonl")
	if err := os.WriteFile(path, []byte(`{"version":1,"record":`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, dir, 1000)
	s.ObserveRecord(context.Background(), recordAt("new", now))
	ready(t, s)
	full := query(t, s, ledgerapi.Request{Kind: "call", CallID: "new"})
	if full.Record == nil || full.Record.CallID != "new" || full.Status.SkippedLines != 1 {
		t.Fatalf("partial %+v", full)
	}
}

func TestIndexBlocksLimitsAndClipping(t *testing.T) {
	s := newStore(t, t.TempDir(), 1024)
	now := time.Now()
	for i := 0; i < 1025; i++ {
		s.ObserveRecord(context.Background(), recordAt(strconv.Itoa(i), now.Add(time.Duration(i)*time.Second)))
	}
	ready(t, s)
	out := query(t, s, ledgerapi.Request{Kind: "calls", Window: ledgerapi.Window{From: now.Add(-time.Hour)}, Limit: 500})
	blocks, tail := indexBlocks(t, s), indexTail(t, s)
	if out.Total != 513 || len(out.Calls) != 500 || !out.Window.From.Equal(now.Add(512*time.Second)) || len(blocks) != 1 || len(tail) != 1 {
		t.Fatalf("trim total %d, from %s, blocks %d, tail %d", out.Total, out.Window.From, len(blocks), len(tail))
	}
	if len(blocks[0].data) == 0 {
		t.Fatal("uncompressed full block")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "0"}); got.Record != nil {
		t.Fatal("evicted call returned")
	}
	small := newStore(t, t.TempDir(), 1)
	small.ObserveRecord(context.Background(), recordAt("a", now))
	small.ObserveRecord(context.Background(), recordAt("b", now.Add(time.Second)))
	ready(t, small)
	if out := query(t, small, ledgerapi.Request{Kind: "calls"}); out.Total != 0 || !out.Window.From.After(now.Add(time.Second)) {
		t.Fatalf("small index %+v", out)
	}
}

func indexBlocks(t *testing.T, s *store) []*block {
	t.Helper()
	return slices.Clone(owned(t, s).blocks)
}

func indexTail(t *testing.T, s *store) []ledgerapi.Summary {
	t.Helper()
	return slices.Clone(owned(t, s).tail)
}

func appendDerived(t *testing.T, s *store, r contract.Record, loc ledgerapi.Summary) {
	t.Helper()
	tok, err := s.reserveEntry(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.releaseToken(tok)
	if !s.submit(tok, deriveEntry(r, loc, dayState{generation: loc.DayGeneration})) {
		t.Fatal("entry submission was rejected")
	}
}

func TestEventLimitAndOrder(t *testing.T) {
	t.Parallel()
	const total = 30000
	s, _, err := acquire(config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 1000, IndexMaxEventsMiB: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	now := time.Now()
	day := now.Local().Format(dayLayout)
	for i := range total {
		appendDerived(t, s, contract.Record{Kind: contract.RecordAccountChange, At: now.Add(time.Duration(i)), AccountID: "a", AccountChange: &contract.AccountChange{Order: uint64(i), Reason: noise(150, uint64(i))}}, ledgerapi.Summary{Day: day})
	}
	ready(t, s)
	out := query(t, s, ledgerapi.Request{Kind: "events", Filter: ledgerapi.Filter{Account: "a"}, Window: ledgerapi.Window{From: now}})
	trimmed := total - len(out.Events)
	if trimmed <= 0 || trimmed%eventBlockSize != 0 || uint64(trimmed) != out.Status.EventsTrimmedCount || out.Status.EventIndexBytes > 1<<20 {
		t.Fatalf("event count %d, trimmed %d, status %+v", len(out.Events), trimmed, out.Status)
	}
	for i, e := range out.Events {
		if e.AccountChange.Order != uint64(trimmed+i) { //nolint:gosec
			t.Fatalf("event %d has order %d", i, e.AccountChange.Order)
		}
	}
	if !out.Window.From.Equal(now.Add(time.Duration(trimmed))) {
		t.Fatalf("window starts at %v", out.Window.From)
	}
}

func newRuntime(t *testing.T) *pluginrt.Runtime {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt, err := pluginrt.NewWithHost([]contract.Manifest{{ID: ID, Slots: []string{"observer"}, Requires: []string{pricingapi.ServiceCosts}, Provides: []string{ledgerapi.ServiceName}, Apply: apply}}, hook.NewGuard(log), log, pluginrt.Host{Reads: []string{ledgerapi.ServiceName}, Provides: pricingtest.Services()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return rt
}

func entry(t *testing.T, dir string, days int) pluginrt.Entry {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"dir": dir, "retention_days": days})
	if err != nil {
		t.Fatal(err)
	}
	return pluginrt.Entry{ID: ID, Config: raw}
}

func runtimeStore(t *testing.T, rt *pluginrt.Runtime) *store {
	t.Helper()
	set, release := rt.Acquire()
	defer release()
	value, ok := set.Service(ledgerapi.ServiceName)
	if !ok {
		t.Fatal("missing service")
	}
	return value.(*store)
}

func TestPublicationDiscardAndSharedLifecycle(t *testing.T) {
	dir := t.TempDir()
	rt := newRuntime(t)
	pr, err := rt.Prepare([]pluginrt.Entry{entry(t, dir, 30)})
	if err != nil {
		t.Fatal(err)
	}
	value, _ := pr.Set().Service(ledgerapi.ServiceName)
	s := value.(*store)
	if s.cancel != nil {
		t.Fatal("maintenance started before publication")
	}
	if err := pr.Discard(); err != nil {
		t.Fatal(err)
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	shared.Lock()
	_, found := shared.stores[dir]
	shared.Unlock()
	if found || s.cancel != nil {
		t.Fatal("discard retained or started store")
	}
	rt2 := newRuntime(t)
	if err := rt2.Reconcile([]pluginrt.Entry{entry(t, dir, 30)}); err != nil {
		t.Fatal(err)
	}
	old, leave := rt2.Acquire()
	s = runtimeStore(t, rt2)
	ready(t, s)
	if err := rt2.Reconcile([]pluginrt.Entry{entry(t, dir, 15)}); err != nil {
		t.Fatal(err)
	}
	current, currentRelease := rt2.Acquire()
	next := runtimeStore(t, rt2)
	waitConfig(t, next, 15)
	if next != s {
		t.Fatal("store not shared or latest config missing")
	}
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			set := old
			if i%2 == 0 {
				set = current
			}
			set.Observers()[0].Impl.Record(recordAt(strconv.Itoa(i), time.Now()))
		}(i)
	}
	wg.Wait()
	currentRelease()
	leave()
	if err := rt2.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened := newStore(t, dir, 1000)
	ready(t, reopened)
	list := query(t, reopened, ledgerapi.Request{Kind: "calls"})
	ids := []string{}
	for _, r := range list.Calls {
		ids = append(ids, r.Record.CallID)
	}
	slices.Sort(ids)
	if list.Total != 100 || len(slices.Compact(ids)) != 100 {
		t.Fatalf("lost or duplicated records: %d", list.Total)
	}
}

func TestCanonicalDirectoryStaysPinned(t *testing.T) {
	sourceDir := t.TempDir()
	link := filepath.Join(t.TempDir(), "ledger-link")
	if err := os.Symlink(sourceDir, link); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]string{"dir": link})
	if err != nil {
		t.Fatal(err)
	}
	c, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := acquire(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	next, _, err := acquire(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(next) })
	if next != s {
		t.Fatal("canonical path not shared")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.ObserveRecord(context.Background(), recordAt("pinned", now))
	if _, err := os.Stat(filepath.Join(sourceDir, now.Local().Format(dayLayout)+".jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, now.Local().Format(dayLayout)+".jsonl")); !os.IsNotExist(err) {
		t.Fatal("write followed changed link")
	}
}

func waitConfig(t *testing.T, s *store, days int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		s.mu.Lock()
		got := s.cfg.RetentionDays
		s.mu.Unlock()
		if got == days {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("config days %d want %d", got, days)
		case <-time.After(time.Millisecond):
		}
	}
}

func TestDiscardDoesNotMutateSharedConfiguration(t *testing.T) {
	dir := t.TempDir()
	rt := newRuntime(t)
	if err := rt.Reconcile([]pluginrt.Entry{entry(t, dir, 30)}); err != nil {
		t.Fatal(err)
	}
	s := runtimeStore(t, rt)
	ready(t, s)
	for _, id := range []string{"one", "two"} {
		s.ObserveRecord(context.Background(), recordAt(id, time.Now()))
	}
	raw, err := json.Marshal(map[string]any{"dir": dir, "retention_days": 1, "retention_mib": 1, "index_max_calls": 1})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := rt.Prepare([]pluginrt.Entry{{ID: ID, Config: raw}})
	if err != nil {
		t.Fatal(err)
	}
	if err := pr.Discard(); err != nil {
		t.Fatal(err)
	}
	out := query(t, s, ledgerapi.Request{Kind: "calls"})
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	if out.Total != 2 || cfg.RetentionDays != 30 || cfg.RetentionMiB != 0 || cfg.IndexMaxCalls != 1150000 {
		t.Fatalf("discard changed active config: total=%d cfg=%+v", out.Total, cfg)
	}
	if err := rt.Reconcile([]pluginrt.Entry{{ID: ID, Config: raw}}); err != nil {
		t.Fatal(err)
	}
	waitConfig(t, s, 1)
	if out := query(t, s, ledgerapi.Request{Kind: "calls"}); out.Total != 0 {
		t.Fatalf("published config not applied: %d", out.Total)
	}
	s.activate(t.Context(), config{Dir: dir, RetentionDays: 90, IndexMaxCalls: 1000000}, 1)
	s.mu.Lock()
	got := s.cfg.RetentionDays
	s.mu.Unlock()
	if got != 1 {
		t.Fatal("older publication task replaced newer config")
	}
}

func TestAbandonedObserverCannotWriteAfterDirectoryRelease(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000}
	s, _, err := acquire(cfg)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	startedRelease := false
	defer func() {
		if !startedRelease {
			release(s)
		}
	}()
	scanned(t, s)
	log := slog.New(slog.DiscardHandler)
	queue := hook.NewRecordObserveQueue(hook.NewGuard(log), log, ID, s)
	queue.Start()
	defer queue.Stop()
	s.ioMu.Lock()
	locked := true
	defer func() {
		if locked {
			s.ioMu.Unlock()
		}
	}()
	queue.Record(recordAt("abandoned-old", time.Now()))
	deadline := time.After(7 * time.Second)
	for queue.Abandoned() == 0 {
		select {
		case <-deadline:
			t.Fatal("observer did not time out")
		case <-time.After(time.Millisecond):
		}
	}
	queue.Stop()
	began := make(chan struct{})
	go func() { close(began); release(s); close(released) }()
	startedRelease = true
	<-began
	select {
	case <-released:
		t.Fatal("directory released while callback can still write")
	case <-time.After(100 * time.Millisecond):
	}
	s.ioMu.Unlock()
	locked = false
	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("release did not finish")
	}
	deadline = time.After(3 * time.Second)
	for queue.Abandoned() != 0 {
		select {
		case <-deadline:
			t.Fatal("abandoned callback did not return")
		case <-time.After(time.Millisecond):
		}
	}
	fresh := newStore(t, dir, 1000)
	scanned(t, fresh)
	if got := query(t, fresh, ledgerapi.Request{Kind: "calls"}); got.Total != 0 {
		t.Fatal("expired callback wrote after stop")
	}
	for _, id := range []string{"new-one", "new-two"} {
		fresh.ObserveRecord(context.Background(), recordAt(id, time.Now()))
		if got := query(t, fresh, ledgerapi.Request{Kind: "call", CallID: id}); got.Record == nil {
			t.Fatalf("fresh full record missing %s", id)
		}
	}
	s.ObserveRecord(context.Background(), recordAt("stopped", time.Now()))
	if got := len(fileRecords(t, dir)); got != 2 {
		t.Fatalf("stopped store wrote to fresh directory: %d", got)
	}
}

func TestLateMaintenanceTaskCannotStartAfterDirectoryRelease(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := time.Now().AddDate(0, 0, -2)
	appendRecord(t, filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl"), recordAt("before", at))
	rt := newRuntime(t)
	pr, err := rt.Prepare([]pluginrt.Entry{entry(t, dir, 1)})
	if err != nil {
		t.Fatal(err)
	}
	value, _ := pr.Set().Service(ledgerapi.ServiceName)
	old := value.(*store)
	t.Cleanup(old.stop)
	old.mu.Lock()
	locked := true
	defer func() {
		if locked {
			old.mu.Unlock()
		}
	}()
	if err := pr.Commit(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := rt.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	statuses := rt.Statuses()
	if len(statuses) != 1 || len(statuses[0].Retiring) != 1 || len(statuses[0].Retiring[0].Tasks) != 1 || !statuses[0].Retiring[0].Tasks[0].Stuck {
		t.Fatalf("delayed startup was not abandoned: %+v", statuses)
	}
	fresh := newStore(t, dir, 1000)
	if fresh == old {
		t.Fatal("released store reused")
	}
	scanned(t, fresh)
	fresh.ObserveRecord(context.Background(), recordAt("fresh", at.Add(time.Second)))
	old.mu.Unlock()
	locked = false
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for len(rt.Statuses()[0].Retiring) != 0 {
		select {
		case <-deadline.C:
			t.Fatal("delayed startup did not finish")
		case <-time.After(time.Millisecond):
		}
	}
	old.ioMu.Lock()
	started := old.cancel != nil
	old.ioMu.Unlock()
	if started {
		t.Fatal("released store started maintenance")
	}
	for _, id := range []string{"before", "fresh"} {
		if got := query(t, fresh, ledgerapi.Request{Kind: "call", CallID: id}); got.Record == nil {
			t.Fatalf("missing full record %s", id)
		}
	}
	rebuilt, err := openStore(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, rebuilt)
	if got := query(t, rebuilt, ledgerapi.Request{Kind: "calls"}); got.Total != 2 {
		t.Fatalf("rebuilt total %d", got.Total)
	}
}

func TestConcurrentMaintenanceStartAndStop(t *testing.T) {
	for range 32 {
		s := newStore(t, t.TempDir(), 1000)
		gate := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() { <-gate; s.start(t.Context()) })
		wg.Go(func() { <-gate; s.stop() })
		close(gate)
		wg.Wait()
		s.start(t.Context())
		s.ioMu.Lock()
		closed, done := s.closed, s.done
		s.ioMu.Unlock()
		if !closed {
			t.Fatal("store not closed")
		}
		if done != nil {
			select {
			case <-done:
			default:
				t.Fatal("maintenance outlived stop")
			}
		}
	}
}
