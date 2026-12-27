package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type digestSpan struct {
	Day        string
	Generation uint64
	Segment    int
	First      time.Time
	FirstOff   int64
	LastOff    int64
}

type digestBlock struct {
	Data  []byte
	Count int
	First time.Time
	Last  time.Time
	Spans []digestSpan
}

type digestDay struct {
	Generation uint64
	First      int64
	Bases      map[int]int64
}

type digestEvent struct {
	Record     contract.Record
	Day        string
	Generation uint64
	Segment    int
	Offset     int64
}

type digestEventBlock struct {
	Data        []byte
	Count       int
	First, Last time.Time
	Spans       int
}

type digestSnapshot struct {
	Blocks      []digestBlock
	Tail        []ledgerapi.Summary
	Events      []digestEvent
	EventBlocks []digestEventBlock
	Days        map[string]digestDay
	Floor       time.Time
	Status      ledgerapi.Status
	Version     uint64
}

func snapshotDigest(t *testing.T, v snapshot) string {
	t.Helper()
	d := digestSnapshot{Tail: v.tail, Floor: v.floor, Status: v.status, Version: v.version, Days: map[string]digestDay{}}
	for _, b := range v.blocks {
		db := digestBlock{Data: b.data, Count: b.count, First: b.first, Last: b.last}
		for version, span := range b.firstByDay {
			db.Spans = append(db.Spans, digestSpan{Day: version.day, Generation: version.generation, Segment: version.segment, First: span.first, FirstOff: span.firstOffset, LastOff: span.lastOffset})
		}
		slices.SortFunc(db.Spans, func(a, b digestSpan) int {
			if c := strings.Compare(a.Day, b.Day); c != 0 {
				return c
			}
			if a.Generation != b.Generation {
				return compareUint(a.Generation, b.Generation)
			}
			return compareInt(a.Segment, b.Segment)
		})
		d.Blocks = append(d.Blocks, db)
	}
	for _, b := range v.events.blocks {
		d.EventBlocks = append(d.EventBlocks, digestEventBlock{Data: b.data, Count: b.count, First: b.first.at, Last: b.last.at, Spans: len(b.spans)})
	}
	for _, e := range tailRowsOf(t, v.events.tail) {
		d.Events = append(d.Events, digestEvent{Record: e.Record, Day: e.Day, Generation: e.Generation, Segment: e.Segment, Offset: e.Offset})
	}
	for day, state := range v.days {
		d.Days[day] = digestDay{Generation: state.generation, First: state.first, Bases: state.bases}
	}
	out, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func versionKey(t *testing.T, s *store, q ledgerapi.Request) string {
	t.Helper()
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return strconv.FormatUint(s.readView().version, 10) + string(data)
}

func cacheEntry(t *testing.T, s *store, q ledgerapi.Request) (int, bool) {
	t.Helper()
	key := versionKey(t, s, q)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.cache[key]
	return len(s.cache), ok
}

func clearCache(t *testing.T, s *store) {
	t.Helper()
	s.mu.Lock()
	clear(s.cache)
	s.mu.Unlock()
}

func cachedPayload(t *testing.T, s *store, q ledgerapi.Request) []byte {
	t.Helper()
	key := versionKey(t, s, q)
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.cache[key]
	if !ok {
		t.Fatal("query result is not cached")
	}
	return data
}

func storePayload(t *testing.T, s *store, q ledgerapi.Request, data []byte) {
	t.Helper()
	key := versionKey(t, s, q)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache[key] = data
}

type queryOutcome struct {
	result ledgerapi.Result
	err    error
}

func beginQuery(s *store, q ledgerapi.Request) <-chan queryOutcome {
	done := make(chan queryOutcome, 1)
	go func() {
		result, err := s.Query(context.Background(), ledgerapi.QueryContext{}, q)
		done <- queryOutcome{result, err}
	}()
	return done
}

func awaitQuery(t *testing.T, done <-chan queryOutcome) ledgerapi.Result {
	t.Helper()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		return got.result
	case <-time.After(5 * time.Second):
		t.Fatal("query did not finish")
		return ledgerapi.Result{}
	}
}

func TestSnapshotImmutableAcrossAppendTrimPruneAndHotReload(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	old := now.AddDate(0, 0, -2)
	appendRecord(t, filepath.Join(dir, now.Local().Format(dayLayout)+".jsonl"), recordAt("seed", now))
	s := newStore(t, dir, 100000)
	scanned(t, s)
	for i := range 600 {
		s.ObserveRecord(context.Background(), recordAt("old-"+strconv.Itoa(i), old))
		s.ObserveRecord(context.Background(), recordAt("kept-"+strconv.Itoa(i), now))
		if i%10 == 0 {
			s.ObserveRecord(context.Background(), contract.Record{Kind: contract.RecordAccountChange, At: old, AccountID: "a", AccountChange: &contract.AccountChange{Order: uint64(i)}})
		}
	}
	held := s.readView()
	before := snapshotDigest(t, held)
	heldVersion := held.version
	repeat := s.readView()
	if snapshotDigest(t, repeat) != before || repeat.version != heldVersion {
		t.Fatal("repeated freeze without a change produced a different snapshot or version")
	}
	s.ObserveRecord(context.Background(), recordAt("appended", now))
	if snapshotDigest(t, held) != before {
		t.Fatal("append changed a published snapshot")
	}
	appendVersion := s.readView().version
	if appendVersion <= heldVersion {
		t.Fatalf("version did not advance after append: %d then %d", heldVersion, appendVersion)
	}
	if err := s.deleteDay(t.Context(), old.Local().Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	if snapshotDigest(t, held) != before {
		t.Fatal("retention pruning changed a published snapshot")
	}
	pruneVersion := s.readView().version
	if pruneVersion <= appendVersion {
		t.Fatalf("version did not advance after pruning: %d then %d", appendVersion, pruneVersion)
	}
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 100}, 2)
	if snapshotDigest(t, held) != before {
		t.Fatal("hot reload changed a published snapshot")
	}
	reloadVersion := s.readView().version
	if reloadVersion <= pruneVersion {
		t.Fatalf("version did not advance after hot reload: %d then %d", pruneVersion, reloadVersion)
	}
	if rows, err := held.summaries(ledgerapi.Window{}); err != nil || len(rows) != 1201 {
		t.Fatalf("held snapshot rows=%d error=%v", len(rows), err)
	}
	live := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	if live.Status.Calls > 100 || live.Status.CallsTrimmedCount == 0 {
		t.Fatalf("hot reload did not trim the live index: %+v", live.Status)
	}
	today := now.Local().Format(dayLayout)
	s.ioMu.Lock()
	s.mu.Lock()
	if s.days[today] == nil {
		s.mu.Unlock()
		s.ioMu.Unlock()
		t.Fatal("today has no day record")
	}
	s.days[today].bases[len(s.days[today].bases)+1000] = 1 << 40
	s.mu.Unlock()
	s.ioMu.Unlock()
	if snapshotDigest(t, held) != before {
		t.Fatal("an in-place change to a published offset base map changed a published snapshot")
	}
}

func TestCacheAndFlightsAreKeyedBySnapshotVersion(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(context.Background(), recordAt("one", at))
	q := ledgerapi.Request{Kind: "call", CallID: "one"}
	if out := query(t, s, q); out.Record == nil || !out.Record.ProcessStart.Equal(at.Add(-time.Hour)) {
		t.Fatalf("first query %+v", out)
	}
	s.diskMu.Lock()
	locked := true
	defer func() {
		if locked {
			s.diskMu.Unlock()
		}
	}()
	hit := beginQuery(s, q)
	select {
	case got := <-hit:
		if got.err != nil || got.result.Record == nil || got.result.Record.CallID != "one" {
			t.Fatalf("cached query result=%+v error=%v", got.result, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an unchanged query recomputed instead of reading the cache")
	}
	s.diskMu.Unlock()
	locked = false
	newer := recordAt("one", at.Add(time.Second))
	newer.ProcessStart = at
	s.ObserveRecord(context.Background(), newer)
	s.diskMu.Lock()
	locked = true
	recomputed := beginQuery(s, q)
	waitQueryFlights(t, s, 1)
	s.diskMu.Unlock()
	locked = false
	out := awaitQuery(t, recomputed)
	if out.Record == nil || !out.Record.ProcessStart.Equal(at) {
		t.Fatalf("recomputed result %+v", out)
	}
	firstVersion := s.readView().version
	clearCache(t, s)
	s.diskMu.Lock()
	locked = true
	first := beginQuery(s, q)
	waitQueryFlights(t, s, 1)
	third := recordAt("one", at.Add(2*time.Second))
	third.ProcessStart = at.Add(time.Second)
	s.ObserveRecord(context.Background(), third)
	second := beginQuery(s, q)
	waitQueryFlights(t, s, 2)
	s.diskMu.Unlock()
	locked = false
	old := awaitQuery(t, first)
	fresh := awaitQuery(t, second)
	if old.Record == nil || !old.Record.ProcessStart.Equal(at) {
		t.Fatalf("older version result %+v", old)
	}
	if fresh.Record == nil || !fresh.Record.ProcessStart.Equal(at.Add(time.Second)) {
		t.Fatalf("newer version result %+v", fresh)
	}
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	stale := strconv.FormatUint(firstVersion, 10) + string(data)
	s.mu.Lock()
	_, cached := s.cache[stale]
	s.mu.Unlock()
	if cached {
		t.Fatal("a result computed under an older version entered the cache")
	}
	latest := awaitQuery(t, beginQuery(s, q))
	if latest.Record == nil || !latest.Record.ProcessStart.Equal(at.Add(time.Second)) {
		t.Fatalf("query after both flights %+v", latest)
	}
	size, _ := cacheEntry(t, s, q)
	query(t, s, ledgerapi.Request{Kind: "status"})
	after, _ := cacheEntry(t, s, q)
	if after != size {
		t.Fatalf("status query touched the result cache: %d then %d", size, after)
	}
}

func TestStatusFieldClassesAndFailureOverlay(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	for i := range 5 {
		s.ObserveRecord(context.Background(), recordAt("row-"+strconv.Itoa(i), at.Add(time.Duration(i)*time.Second)))
	}
	list := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	if list.Status.Calls != 5 || list.Total != 5 {
		t.Fatalf("A class fields and total disagree: %+v total=%d", list.Status, list.Total)
	}
	calls := ledgerapi.Request{Kind: "calls", Limit: 500}
	if _, ok := cacheEntry(t, s, calls); !ok {
		t.Fatal("the first query did not populate the cache")
	}
	over, _ := sizedRecord(t, (2<<20)+1, at)
	s.ObserveRecord(context.Background(), over)
	if _, ok := cacheEntry(t, s, calls); !ok {
		t.Fatal("a write failure invalidated the result cache")
	}
	decoded, err := decodeResult(cachedPayload(t, s, calls))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Status.WriteFailures != 0 || decoded.Status.MaintenanceFailures != 0 {
		t.Fatalf("failure counters entered the result cache: %+v", decoded.Status)
	}
	decoded.Total = 4242
	tampered, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	storePayload(t, s, calls, tampered)
	again := query(t, s, calls)
	if again.Total != 4242 || again.Status.WriteFailures != 1 || again.Status.Calls != 5 {
		t.Fatalf("cached query did not overlay the current failure count: total=%d status=%+v", again.Total, again.Status)
	}
	statusQuery := ledgerapi.Request{Kind: "status"}
	fake, err := json.Marshal(ledgerapi.Result{Status: ledgerapi.Status{Ready: false, Calls: 999}})
	if err != nil {
		t.Fatal(err)
	}
	storePayload(t, s, statusQuery, fake)
	status := query(t, s, statusQuery)
	if status.Status.Calls != 5 || !status.Status.Ready || status.Status.WriteFailures != 1 || status.Status.MaintenanceFailures != 0 {
		t.Fatalf("status query read the result cache or skipped the overlay: %+v", status.Status)
	}
	if !bytes.Equal(cachedPayload(t, s, statusQuery), fake) {
		t.Fatal("status query wrote the result cache")
	}
	callQuery := ledgerapi.Request{Kind: "call", CallID: "row-1"}
	if out := query(t, s, callQuery); out.Record == nil {
		t.Fatal("detail query returned no record")
	}
	s.failure(true)
	if _, ok := cacheEntry(t, s, callQuery); !ok {
		t.Fatal("a maintenance failure invalidated the result cache")
	}
	s.diskMu.Lock()
	hit := beginQuery(s, callQuery)
	select {
	case got := <-hit:
		if got.err != nil || got.result.Status.MaintenanceFailures != 1 || got.result.Status.WriteFailures != 1 {
			s.diskMu.Unlock()
			t.Fatalf("cached detail query result=%+v error=%v", got.result, got.err)
		}
	case <-time.After(5 * time.Second):
		s.diskMu.Unlock()
		t.Fatal("an unchanged detail query recomputed instead of reading the cache")
	}
	s.diskMu.Unlock()
	clearCache(t, s)
	s.diskMu.Lock()
	locked := true
	defer func() {
		if locked {
			s.diskMu.Unlock()
		}
	}()
	leader := beginQuery(s, callQuery)
	waitQueryFlights(t, s, 1)
	follower := beginQuery(s, callQuery)
	s.failure(true)
	s.diskMu.Unlock()
	locked = false
	lead := awaitQuery(t, leader)
	follow := awaitQuery(t, follower)
	if lead.Status.MaintenanceFailures != 2 || follow.Status.MaintenanceFailures != 2 {
		t.Fatalf("in-flight results returned stale failure counts: leader=%d follower=%d", lead.Status.MaintenanceFailures, follow.Status.MaintenanceFailures)
	}
	if lead.Record == nil || follow.Record == nil {
		t.Fatal("in-flight results lost the record")
	}
	s.ObserveRecord(context.Background(), recordAt("row-5", at.Add(5*time.Second)))
	computed := ledgerapi.Request{Kind: "calls", Limit: 400}
	out := query(t, s, computed)
	if out.Total != 6 || out.Status.WriteFailures != 1 || out.Status.MaintenanceFailures != 2 {
		t.Fatalf("query computed after failures: total=%d status=%+v", out.Total, out.Status)
	}
	freshPayload, err := decodeResult(cachedPayload(t, s, computed))
	if err != nil {
		t.Fatal(err)
	}
	if freshPayload.Status.WriteFailures != 0 || freshPayload.Status.MaintenanceFailures != 0 {
		t.Fatalf("a snapshot taken after failures carried counters into the cache: %+v", freshPayload.Status)
	}
}
