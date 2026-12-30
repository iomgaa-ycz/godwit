package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestOversizedScanLinesPreserveOffsets(t *testing.T) {
	const limit = int64(1 << 20)
	for _, packed := range []bool{false, true} {
		name := "raw"
		if packed {
			name = "gzip"
		}
		t.Run(name, func(t *testing.T) {
			at := time.Now().Truncate(time.Hour)
			day := at.Local().Format(dayLayout)
			good, err := json.Marshal(envelope{Version: 1, Record: recordAt("after-long-line", at)})
			if err != nil {
				t.Fatal(err)
			}
			var data bytes.Buffer
			data.Write(bytes.Repeat([]byte("x"), int(limit)+1))
			data.WriteByte('\n')
			data.Write(good)
			data.WriteByte('\n')
			data.Write(bytes.Repeat([]byte("y"), int(limit)+1))
			dir := t.TempDir()
			path := filepath.Join(dir, day+".jsonl")
			if packed {
				var compressed bytes.Buffer
				z := gzip.NewWriter(&compressed)
				if _, err := z.Write(data.Bytes()); err != nil {
					t.Fatal(err)
				}
				if err := z.Close(); err != nil {
					t.Fatal(err)
				}
				path += ".gz"
				data = compressed
			}
			if err := os.WriteFile(path, data.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			s := newStoreWith(t, dir, 1000, 1)
			scanned(t, s)
			got := query(t, s, ledgerapi.Request{Kind: "calls"})
			if got.Total != 1 || got.Status.SkippedLines != 2 || got.Calls[0].Offset != limit+2 {
				t.Fatalf("scan result: %+v", got)
			}
			full, err := s.readFull(got.Calls[0])
			if err != nil || full.Record.CallID != "after-long-line" {
				t.Fatalf("full=%s error=%v", full.Record.CallID, err)
			}
		})
	}
}

func TestRawScanCancellationAtEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input := &cancelAfterRead{source: bytes.NewReader([]byte("unfinished")), cancel: cancel}
	visits := 0
	_, err := lines(ctx, input, 0, 1<<20, func([]byte, int64) { visits++ })
	if !errors.Is(err, context.Canceled) || visits != 0 {
		t.Fatalf("visits=%d error=%v", visits, err)
	}
}

func TestUnpublishedSourceAndLateRawRecoverTogether(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	at := time.Now().AddDate(0, 0, -1)
	day := at.Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt("archived", at))
	if err := s.compressDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(t.Context(), recordAt("staged", at.Add(time.Second)))
	if _, err := s.stageDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(t.Context(), recordAt("late", at.Add(2*time.Second)))
	for _, id := range []string{"archived", "staged", "late"} {
		if query(t, s, ledgerapi.Request{Kind: "call", CallID: id}).Record == nil {
			t.Fatalf("missing before reopen: %s", id)
		}
	}
	s.stop()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, rebuilt)
	for range 2 {
		if err := rebuilt.compressDay(t.Context(), day); err != nil {
			t.Fatal(err)
		}
	}
	assertRetainedRecords(t, rebuilt, []string{"archived", "staged", "late"}, 0)
	files, err := filepath.Glob(filepath.Join(s.dir, sourcePrefix+"*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("pending files=%v error=%v", files, err)
	}
}

func TestScanFragmentLimitAtBoundary(t *testing.T) {
	const limit = int64(1 << 20)
	for _, size := range []int64{limit, limit + 1} {
		var visited []byte
		off, err := lines(t.Context(), io.LimitReader(bytes.NewReader(bytes.Repeat([]byte("x"), int(size))), size), 7, limit, func(b []byte, at int64) {
			if at != 7 {
				t.Fatalf("offset=%d", at)
			}
			visited = bytes.Clone(b)
		})
		if err != nil || off != size+7 || (size == limit && len(visited) != int(size)) || (size > limit && len(visited) != 0) {
			t.Fatalf("size=%d visited=%d offset=%d error=%v", size, len(visited), off, err)
		}
	}
}

func TestEscapedCallRecordExceedsEncodedLineLimit(t *testing.T) {
	at := time.Now()
	r := recordAt("bounded", at)
	id := strings.Repeat("\x00", 256)
	c := r.Call
	c.Project, c.DeclaredProject, c.KeyID = strings.Repeat("\x00", 512), strings.Repeat("\x00", 512), strings.Repeat("\x00", 512)
	c.Model, c.Session, c.Message = id, id, strings.Repeat("\x00", 500)
	c.SentHeaders = map[string]string{"X-Godwit-Model": id, "X-Godwit-Account": id, "X-Godwit-Policy": id}
	c.Attempts, c.Waits, c.Skips = nil, nil, nil
	for range 64 {
		c.Attempts = append(c.Attempts, contract.AttemptRecord{Account: id, Adapter: id, Model: id, UpstreamModel: id, Judge: id, RequestID: strings.Repeat("\x00", 128), Error: strings.Repeat("\x00", 500), Cooled: &contract.Cooldown{Reason: strings.Repeat("\x00", 64)}})
		c.Waits = append(c.Waits, contract.WaitRecord{Account: id, Start: at})
		c.Skips = append(c.Skips, contract.SkipRecord{Account: id, Model: id, Cause: strings.Repeat("\x00", 128), Until: at})
	}
	data, err := json.Marshal(envelope{Version: 1, Record: r})
	if err != nil {
		t.Fatal(err)
	}
	if len(data)+1 <= 1<<20 {
		t.Fatalf("escaped record does not exceed byte limit: %d", len(data)+1)
	}
	t.Logf("escaped_bounded_record_bytes=%d", len(data)+1)
	s := newStoreWith(t, t.TempDir(), 1000, 1)
	scanned(t, s)
	s.ObserveRecord(t.Context(), r)
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 0 || got.Status.WriteFailures != 1 {
		t.Fatalf("oversized escaped write accepted: %+v", got.Status)
	}
	dir := t.TempDir()
	appendRecord(t, filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl"), r)
	rebuilt := newStoreWith(t, dir, 1000, 1)
	scanned(t, rebuilt)
	got := query(t, rebuilt, ledgerapi.Request{Kind: "calls"})
	if got.Total != 0 || got.Status.SkippedLines != 1 {
		t.Fatalf("oversized escaped scan accepted: %+v", got.Status)
	}
}
