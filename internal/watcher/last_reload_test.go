package watcher

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func queueRequest(t *testing.T, w *Watcher, tracked bool) chan reloadReply {
	t.Helper()
	reply := make(chan reloadReply, 1)
	w.requests.mu.Lock()
	w.requests.waiting = append(w.requests.waiting, reply)
	w.requests.tracked = w.requests.tracked || tracked
	w.requests.mu.Unlock()
	return reply
}

func TestLastReloadIsEmptyUntilARequestedReloadFinishes(t *testing.T) {
	w := managementWatcher(t)
	if _, ok := w.LastReload(); ok {
		t.Fatal("a watcher that never reloaded reports a last reload")
	}
	reply := queueRequest(t, w, false)
	w.manualReload()
	<-reply
	if _, ok := w.LastReload(); ok {
		t.Fatal("a plain reload was recorded")
	}

	reply = queueRequest(t, w, true)
	before := time.Now()
	w.manualReload()
	got := <-reply
	last, ok := w.LastReload()
	if !ok || last.At.Before(before) || len(last.Result.Results) != len(got.result.Results) {
		t.Fatalf("last reload %+v %v, reply %+v", last, ok, got)
	}
}

func TestLastReloadTracksABatchThatContainsARequestedReload(t *testing.T) {
	w := managementWatcher(t)
	plain, tracked := queueRequest(t, w, false), queueRequest(t, w, true)
	w.manualReload()
	<-plain
	<-tracked
	if _, ok := w.LastReload(); !ok {
		t.Fatal("a batch with a requested reload was not recorded")
	}
	if w.requests.tracked {
		t.Fatal("the tracked mark outlived its batch")
	}
	first, _ := w.LastReload()
	reply := queueRequest(t, w, false)
	w.manualReload()
	<-reply
	if again, _ := w.LastReload(); !again.At.Equal(first.At) {
		t.Fatal("a later plain reload replaced the record")
	}
}

func TestLastReloadUpdatesWhenTheRequesterHasLeft(t *testing.T) {
	w := managementWatcher(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := w.ReloadRequested(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, ok := w.LastReload(); ok {
		t.Fatal("recorded before the catch-up ran")
	}
	w.manualReload()
	if _, ok := w.LastReload(); !ok {
		t.Fatal("a request that timed out did not update the record when its catch-up finished")
	}
}

func TestLastReloadIgnoresAStoppedWatcher(t *testing.T) {
	w := managementWatcher(t)
	reply := queueRequest(t, w, true)
	w.stopped.Store(true)
	w.manualReload()
	if got := <-reply; !errors.Is(got.err, ErrReloadUnavailable) {
		t.Fatalf("reply %+v", got)
	}
	if _, ok := w.LastReload(); ok {
		t.Fatal("a failed reload was recorded")
	}
}

func TestLastReloadReturnsACopyAndIsRaceFree(t *testing.T) {
	w := managementWatcher(t)
	putManagementFile(t, w.configPath, "listen: [\n")
	putManagementFile(t, filepath.Join(w.accountsDir, "empty.json"), "")
	reply := queueRequest(t, w, true)
	w.manualReload()
	<-reply
	first, _ := w.LastReload()
	if len(first.Result.Results) == 0 {
		t.Fatal("no results to compare")
	}
	first.Result.Results[0].Source = "changed"
	if first.Result.Results[0].Reason != nil {
		*first.Result.Results[0].Reason = "changed"
	}
	again, _ := w.LastReload()
	if again.Result.Results[0].Source == "changed" || again.Result.Results[0].Reason != nil && *again.Result.Results[0].Reason == "changed" {
		t.Fatal("the stored record shares memory with the copy")
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				w.LastReload()
			}
		})
	}
	for range 5 {
		reply := queueRequest(t, w, true)
		w.manualReload()
		<-reply
	}
	wg.Wait()
}

func TestInvalidAccountFilesCarryOnlyTheFixedReason(t *testing.T) {
	const sentinel = "sentinel-secret-value-0123"
	w := managementWatcher(t)
	w.report = map[string]SourceResult{}
	a := filepath.Join(w.accountsDir, "a.json")
	w.invalid(a, errors.New("decode: credential "+sentinel+" at "+w.accountsDir), true)
	got := w.report[a]
	if got.Result != "invalid" || got.Reason == nil || *got.Reason != "account file is invalid" {
		t.Fatalf("result %+v", got)
	}
	w.report = map[string]SourceResult{}
	b := filepath.Join(w.accountsDir, "b.json")
	w.invalid(b, &fs.PathError{Op: "read", Path: sentinel, Err: errors.New(sentinel)}, true)
	if got := w.report[b]; got.Result != "failed" || got.Reason != nil {
		t.Fatalf("a read failure carries %+v, want no reason", got)
	}
}
