package hook_test

import (
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestCallIDs(t *testing.T) {
	var ids hook.CallIDs
	start := time.UnixMilli(1_700_000_000_000)
	for i, want := range []string{"1700000000001", "1700000000002"} {
		if got := ids.Next(start); got != want {
			t.Errorf("ID %d: %s, want %s", i, got, want)
		}
	}
	if got := ids.Next(start.Add(time.Hour)); got != "1700000000003" {
		t.Errorf("later time: %s, want 1700000000003 (no new start)", got)
	}
}

func TestCallIDsConcurrent(t *testing.T) {
	var ids hook.CallIDs
	const workers, each = 16, 500
	got := make(chan string, workers*each)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range each {
				got <- ids.Next(time.UnixMilli(1000))
			}
		})
	}
	wg.Wait()
	close(got)
	seen := map[string]bool{}
	for id := range got {
		if seen[id] {
			t.Fatalf("ID %s handed out twice", id)
		}
		seen[id] = true
	}
	if len(seen) != workers*each {
		t.Errorf("%d IDs, want %d", len(seen), workers*each)
	}
}
