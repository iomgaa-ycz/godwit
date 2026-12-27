package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func replayLine(t *testing.T, r contract.Record) []byte {
	t.Helper()
	b, err := json.Marshal(envelope{Version: 1, Record: r})
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func replayMember(t *testing.T, comment string, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	z.Comment = comment
	if _, err := z.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func replayDay(t *testing.T, day string, from, n int, extra func(at time.Time, i int) []byte) []byte {
	t.Helper()
	at, err := time.ParseInLocation(dayLayout, day, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	for i := from; i < from+n; i++ {
		ts := at.Add(time.Hour + time.Duration(i)*time.Second)
		r := recordAt(day+"-"+strconv.Itoa(i), ts)
		r.Call.Attempts[0].Account = "acct-" + strconv.Itoa(i%3)
		if i%7 == 0 {
			r.Call.Attempts = append(r.Call.Attempts, contract.AttemptRecord{Account: "acct-9", Model: "example", Adapter: "fake", Start: ts.Add(-10 * time.Second), End: contract.AttemptFailure, Category: contract.Transient})
		}
		body.Write(replayLine(t, r))
		if extra != nil {
			body.Write(extra(ts, i))
		}
	}
	return body.Bytes()
}

func writeReplayFixture(t *testing.T, dir string) {
	t.Helper()
	day := func(back int) string { return time.Now().AddDate(0, 0, -back).Format(dayLayout) }
	a, b, c := day(3), day(2), day(1)
	odd := func(at time.Time, i int) []byte {
		switch {
		case i == 40:
			return []byte("{not json}\n")
		case i == 41:
			return append(bytes.Repeat([]byte("x"), 1<<20+5), '\n')
		case i%300 == 0:
			change := contract.Record{Kind: contract.RecordAccountChange, At: at, AccountID: "acct-1", AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Reason: "limited", Until: at.Add(time.Hour)}}
			return replayLine(t, change)
		case i == 5:
			return replayLine(t, contract.Record{Kind: contract.RecordProcess, At: at, ProcessStart: at, Process: &contract.ProcessRecord{Phase: contract.ProcessStarted, Version: "test"}})
		}
		return nil
	}
	packedA := append(replayMember(t, "", replayDay(t, a, 0, 700, odd)), replayMember(t, `{"Source":".ledger-source-`+a+`-a"}`, replayDay(t, a, 700, 650, odd))...)
	files := map[string][]byte{
		a + ".jsonl.gz":                         packedA,
		b + ".jsonl.gz":                         replayMember(t, `{"Source":".ledger-source-`+b+`-a"}`, replayDay(t, b, 0, 520, odd)),
		".ledger-source-" + b + "-b":            replayDay(t, b, 520, 610, odd),
		b + ".jsonl":                            replayDay(t, b, 1130, 230, nil),
		c + ".jsonl":                            append(replayDay(t, c, 0, 905, odd), []byte(`{"version":1,"record":{"kind":"call_end"`)...),
		time.Now().Format(dayLayout) + ".jsonl": replayDay(t, time.Now().Format(dayLayout), 0, 3, nil),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func openReplayStore(t *testing.T, dir string, workers, maxCalls int) *store {
	t.Helper()
	s, err := openStore(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: maxCalls, MaxLineMiB: 1, IndexMaxEventsMiB: defaultEventMiB}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	s.gate = make(chan struct{}, workers)
	t.Cleanup(s.stop)
	return s
}

func sequentialReplay(t *testing.T, s *store) (*indexState, []replayResult) {
	t.Helper()
	ctx := context.Background()
	limit := s.maxLine.Load()
	dates := map[string]dayState{}
	for _, d := range s.initial {
		dates[d.day] = dayState{generation: d.incarnation}
	}
	x := newIndexState(s.cfg, dates)
	var results []replayResult
	visit := func(day string, segment int) func([]byte, int64) {
		return func(b []byte, off int64) {
			if it := scanLine(b, day, off, segment, x.dates[day]); it == nil {
				x.skippedLines++
			} else {
				x.applyEntry(it)
			}
		}
	}
	for _, d := range s.initial {
		unpacked, marker, err := s.scanPacked(ctx, d, limit, visit(d.day, -1))
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, replayResult{day: d.day, unpackedSize: unpacked, marker: marker})
		scanned := d
		scanned.sourcePacked = d.source != "" && marker.Source == d.source
		if pending := scanned.pendingSize(); pending > 0 {
			if err := s.scanSource(ctx, d.source, pending, unpacked, limit, visit(d.day, -1)); err != nil {
				t.Fatal(err)
			}
		}
		if d.rawSize > 0 {
			if err := s.scanSource(ctx, d.day+".jsonl", d.rawSize, 0, limit, visit(d.day, d.generation)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return x, results
}

func sameIndex(t *testing.T, got, want *indexState) {
	t.Helper()
	if len(got.blocks) != len(want.blocks) || len(want.blocks) < 2 {
		t.Fatalf("blocks %d, want %d (at least 2)", len(got.blocks), len(want.blocks))
	}
	for i := range want.blocks {
		g, w := got.blocks[i], want.blocks[i]
		if !bytes.Equal(g.data, w.data) || !reflect.DeepEqual(g.ends, w.ends) || g.count != w.count || !g.first.Equal(w.first) || !g.last.Equal(w.last) ||
			!reflect.DeepEqual(g.firstByDay, w.firstByDay) || !reflect.DeepEqual(g.calls, w.calls) || !reflect.DeepEqual(g.facts, w.facts) {
			t.Fatalf("block %d differs", i)
		}
	}
	type counters struct {
		calls                int
		skipped              uint64
		trimmed              bool
		trimmedCount, failed uint64
		floor                time.Time
	}
	if g, w := (counters{got.calls, got.skippedLines, got.callsTrimmed, got.callsTrimmedCount, got.failures, got.callFloor}), (counters{want.calls, want.skippedLines, want.callsTrimmed, want.callsTrimmedCount, want.failures, want.callFloor}); g != w || w.skipped < 3 {
		t.Fatalf("counters %+v, want %+v", g, w)
	}
	if !reflect.DeepEqual(got.tail, want.tail) {
		t.Fatal("tails differ")
	}
	ge, we := got.event, want.event
	if !reflect.DeepEqual(ge.blocks, we.blocks) || !reflect.DeepEqual(ge.tail, we.tail) || ge.tailBytes != we.tailBytes || ge.dataBytes != we.dataBytes ||
		ge.metaBytes != we.metaBytes || ge.blockCount != we.blockCount || ge.floor != we.floor || ge.hasFloor != we.hasFloor || ge.trimmed != we.trimmed ||
		ge.trimmedCount != we.trimmedCount || ge.next != we.next || ge.defect != we.defect || len(we.tail)+len(we.blocks) == 0 {
		t.Fatal("event indexes differ")
	}
}

func TestParallelReplayBuildsTheSequentialIndex(t *testing.T) {
	dir := t.TempDir()
	writeReplayFixture(t, dir)
	for _, maxCalls := range []int{1_000_000, 1300} {
		want, wantResults := sequentialReplay(t, openReplayStore(t, dir, 1, maxCalls))
		if maxCalls == 1300 && !want.callsTrimmed {
			t.Fatal("the small limit did not trim during the replay")
		}
		for _, workers := range []int{1, 2, 8} {
			s := openReplayStore(t, dir, workers, maxCalls)
			got, results, err := s.replay(context.Background(), s.initial)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(results, wantResults) {
				t.Fatalf("workers %d results %+v, want %+v", workers, results, wantResults)
			}
			sameIndex(t, got, want)
		}
	}
}

func TestReplayPanicsReachTheScanGoroutine(t *testing.T) {
	b := &replayBatch{data: []byte("{}"), ends: []int{9}, offsets: []int64{0}, done: make(chan struct{})}
	b.decode()
	if b.panicked == nil {
		t.Fatal("a panic while decoding was not kept")
	}
	dir := t.TempDir()
	writeReplayFixture(t, dir)
	s := openReplayStore(t, dir, 2, 1_000_000)
	r := s.newReplayRun(context.Background(), s.initial[:1], s.maxLine.Load())
	ch := make(chan replayStep, 1)
	ch <- replayStep{batch: b}
	close(ch)
	r.feeds = []chan replayStep{ch}
	x := newIndexState(s.cfg, map[string]dayState{})
	_, err := consumeReplay(x, r)
	var p replayPanic
	if !errors.As(err, &p) || p.value != b.panicked {
		t.Fatalf("error %v", err)
	}
	r = s.newReplayRun(context.Background(), s.initial[:1], s.maxLine.Load())
	r.s = nil
	if _, err := consumeReplay(newIndexState(s.cfg, map[string]dayState{}), r); !errors.As(err, &p) {
		t.Fatalf("a panic while reading: %v", err)
	}
	pool := newReplayPool(1)
	pool.pack([]ledgerapi.Summary{{}})
	if err := pool.close(); !errors.As(err, &p) {
		t.Fatalf("a panic while packing: %v", err)
	}
	r = s.newReplayRun(context.Background(), s.initial, s.maxLine.Load())
	x = newIndexState(s.cfg, map[string]dayState{})
	x.event = nil
	func() {
		defer func() { _ = recover() }()
		_, _ = consumeReplay(x, r)
	}()
	select {
	case _, open := <-r.pool.jobs:
		if open {
			t.Fatal("a job was still queued")
		}
	default:
		t.Fatal("the replay workers outlived a panic in the scan goroutine")
	}
}

func TestIndexLimitDropsOnlyWholeBlocksOverTheLimit(t *testing.T) {
	s := newStore(t, t.TempDir(), 4000)
	now := time.Now()
	for i := range 4097 {
		s.ObserveRecord(context.Background(), recordAt(strconv.Itoa(i), now.Add(time.Duration(i)*time.Second)))
	}
	ready(t, s)
	out := query(t, s, ledgerapi.Request{Kind: "calls", Window: ledgerapi.Window{From: now.Add(-time.Hour)}, Limit: 1})
	if out.Total != 3585 || !out.Window.From.Equal(now.Add(512*time.Second)) || !out.Status.CallsTrimmed {
		t.Fatalf("total %d from %s trimmed %v", out.Total, out.Window.From, out.Status.CallsTrimmed)
	}
}

func TestByteTrimCountsEveryOversizedBlock(t *testing.T) {
	x := newIndexState(config{IndexMaxCalls: 1000000, IndexMaxMiB: 1}, map[string]dayState{})
	for i, kib := range []int{300, 1100, 200, 500, 400, 1300, 100, 300, 500} {
		x.blocks = append(x.blocks, sizedBlock(kib<<10, i+1, time.Unix(int64(i+1), 0)))
		x.calls += i + 1
	}
	x.trim()
	if len(x.blocks) != 3 || x.blocks[0].count != 7 || x.calls != 7+8+9 || x.failures != 2 || x.callsTrimmedCount != 21 {
		t.Fatalf("blocks %d calls %d failures %d trimmed %d", len(x.blocks), x.calls, x.failures, x.callsTrimmedCount)
	}
}

func TestReplayCountsAnOversizedBlockTheCountLimitDropsLater(t *testing.T) {
	dir, at := t.TempDir(), time.Now().AddDate(0, 0, -2).Truncate(time.Hour)
	for i := range 512 {
		r := recordAt("big-"+strconv.Itoa(i), at.Add(time.Duration(i)*time.Second))
		r.Call.Model = base64.StdEncoding.EncodeToString([]byte(noisy(i, 3072)))
		appendRecord(t, filepath.Join(dir, dayOf(at)+".jsonl"), r)
	}
	next := at.AddDate(0, 0, 1)
	for i := range 1100 {
		appendRecord(t, filepath.Join(dir, dayOf(next)+".jsonl"), recordAt("small-"+strconv.Itoa(i), next.Add(time.Duration(i)*time.Second)))
	}
	ref, s := openReplayStore(t, dir, 1, 1100), openReplayStore(t, dir, 2, 1100)
	ref.cfg.IndexMaxMiB, s.cfg.IndexMaxMiB = 1, 1
	want, _ := sequentialReplay(t, ref)
	got, _, err := s.replay(context.Background(), s.initial)
	if err != nil {
		t.Fatal(err)
	}
	if got.failures != 1 || got.warns != 1 || want.failures != 1 || want.warns != 1 || got.callsTrimmedCount != want.callsTrimmedCount || len(got.blocks) != len(want.blocks) {
		t.Fatalf("parallel %d failures, %d warnings, %d trimmed; sequential %d, %d, %d", got.failures, got.warns, got.callsTrimmedCount, want.failures, want.warns, want.callsTrimmedCount)
	}
}

func TestReplayReadsAtMostTwoDaysAhead(t *testing.T) {
	dir := t.TempDir()
	writeReplayFixture(t, dir)
	s := openReplayStore(t, dir, 3, 1_000_000)
	if len(s.initial) < 4 {
		t.Fatalf("fixture has %d days", len(s.initial))
	}
	r := s.newReplayRun(context.Background(), s.initial, s.maxLine.Load())
	dates := map[string]dayState{}
	for i := range 2 {
		r.advance(i, dates)
		if len(r.feeds) != i+2 {
			t.Fatalf("day %d: %d days are being read", i, len(r.feeds))
		}
	}
	for _, ch := range r.feeds {
		if cap(ch) != 6 {
			t.Fatalf("queue capacity %d, want twice the 3 compute slots", cap(ch))
		}
	}
	idle := s.newReplayRun(context.Background(), nil, 0)
	hold := make(chan struct{})
	for range 3 {
		idle.pool.jobs <- func() { <-hold }
	}
	select {
	case idle.pool.jobs <- func() {}:
		t.Fatal("more replay workers than the 3 compute slots")
	case <-time.After(100 * time.Millisecond):
	}
	close(hold)
	if err := idle.finish(); err != nil {
		t.Fatal(err)
	}
	if err := r.finish(); err != nil {
		t.Fatal(err)
	}
}
