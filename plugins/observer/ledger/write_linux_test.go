//go:build linux

package ledger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiskFullWriteDoesNotEnterIndex(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	now := time.Now()
	path := filepath.Join(s.dir, now.Local().Format(dayLayout)+".jsonl")
	if err := os.Symlink("/dev/full", path); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(context.Background(), recordAt("disk-full", now))
	calls := owned(t, s).calls
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writeFailures != 1 || calls != 0 {
		t.Fatalf("failed write indexed: failures=%d calls=%d", s.writeFailures, calls)
	}
}
