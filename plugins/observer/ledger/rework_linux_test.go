//go:build linux

package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func readBytes(t *testing.T) uint64 {
	t.Helper()
	b, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "rchar:" {
			v, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatal("read byte counter missing")
	return 0
}

func TestRawDetailSeeksPastPrefix(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	at := time.Now()
	r := recordAt("near-end", at)
	day := at.Local().Format(dayLayout)
	f, err := os.Create(filepath.Join(s.dir, day+".jsonl")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	const offset int64 = 64 << 20
	_, err = f.Seek(offset, io.SeekStart)
	if err == nil {
		err = json.NewEncoder(f).Encode(envelope{Version: 1, Record: r})
	}
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	d := s.dayLocked(day)
	before := readBytes(t)
	got, err := s.readFull(ledgerapi.Summary{Day: day, DayGeneration: d.incarnation, Offset: offset, Record: r})
	delta := readBytes(t) - before
	if err != nil || got.Record.CallID != r.CallID || delta > 1<<20 {
		t.Fatalf("detail offset=%d read=%d record=%s error=%v", offset, delta, got.Record.CallID, err)
	}
	t.Logf("detail offset=%d read_bytes=%d", offset, delta)
}

func TestCancelledCompressionDoesNotReadLargeSource(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	day := time.Now().AddDate(0, 0, -1).Local().Format(dayLayout)
	f, err := os.Create(filepath.Join(s.dir, day+".jsonl")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	const size int64 = 64 << 20
	if err := errors.Join(f.Truncate(size), f.Close()); err != nil {
		t.Fatal(err)
	}
	s.dayLocked(day).rawSize = size
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := readBytes(t)
	err = s.compressDay(ctx, day)
	delta := readBytes(t) - before
	if !errors.Is(err, context.Canceled) || delta > 1<<20 {
		t.Fatalf("source=%d read_after_cancel=%d error=%v", size, delta, err)
	}
	t.Logf("source=%d read_bytes_after_cancel=%d", size, delta)
}
