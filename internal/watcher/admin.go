package watcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
)

var ErrReloadUnavailable = errors.New("file watcher is stopped")

type SourceResult struct {
	Source string  `json:"source"`
	Result string  `json:"result"`
	Reason *string `json:"reason"`
}

type ReloadResult struct {
	Results     []SourceResult `json:"results"`
	WatchErrors []string       `json:"watch_errors"`
}

type reloadReply struct {
	result ReloadResult
	err    error
}

type reloadQueue struct {
	mu      sync.Mutex
	waiting []chan reloadReply
	tracked bool
	last    *LastReload
	wake    chan struct{}
}

type LastReload struct {
	Result ReloadResult
	At     time.Time
}

func (w *Watcher) Reload(ctx context.Context) (ReloadResult, error) {
	return w.requestReload(ctx, false)
}

func (w *Watcher) ReloadRequested(ctx context.Context) (ReloadResult, error) {
	return w.requestReload(ctx, true)
}

func (w *Watcher) LastReload() (LastReload, bool) {
	w.requests.mu.Lock()
	defer w.requests.mu.Unlock()
	if w.requests.last == nil {
		return LastReload{}, false
	}
	out := *w.requests.last
	out.Result = cloneReload(out.Result)
	return out, true
}

func cloneReload(r ReloadResult) ReloadResult {
	out := ReloadResult{Results: slices.Clone(r.Results), WatchErrors: slices.Clone(r.WatchErrors)}
	for i := range out.Results {
		if reason := out.Results[i].Reason; reason != nil {
			copied := *reason
			out.Results[i].Reason = &copied
		}
	}
	return out
}

func (w *Watcher) requestReload(ctx context.Context, tracked bool) (ReloadResult, error) {
	reply := make(chan reloadReply, 1)
	w.requests.mu.Lock()
	if w.stopped.Load() {
		w.requests.mu.Unlock()
		return ReloadResult{}, ErrReloadUnavailable
	}
	w.requests.waiting = append(w.requests.waiting, reply)
	w.requests.tracked = w.requests.tracked || tracked
	select {
	case w.requests.wake <- struct{}{}:
	default:
	}
	w.requests.mu.Unlock()
	select {
	case <-w.stop:
		return ReloadResult{}, ErrReloadUnavailable
	case <-w.done:
		return ReloadResult{}, ErrReloadUnavailable
	case <-ctx.Done():
		return ReloadResult{}, fmt.Errorf("wait for management reload: %w", ctx.Err())
	case r := <-reply:
		if w.stopped.Load() {
			return ReloadResult{}, ErrReloadUnavailable
		}
		return r.result, r.err
	}
}

func (w *Watcher) manualReload() {
	w.requests.mu.Lock()
	waiters, tracked := w.requests.waiting, w.requests.tracked
	w.requests.waiting, w.requests.tracked = nil, false
	w.requests.mu.Unlock()
	if len(waiters) == 0 {
		return
	}
	w.report = make(map[string]SourceResult)
	r := reloadReply{result: ReloadResult{Results: []SourceResult{}, WatchErrors: []string{}}}
	for _, dir := range w.dirs {
		if err := w.fsw.Add(dir); err != nil {
			w.fail(EventWatchError, "could not watch directory before management reload", err, "dir", dir)
			r.result.WatchErrors = append(r.result.WatchErrors, filepath.Base(dir))
		}
	}
	w.catchUp()
	for _, v := range w.report {
		r.result.Results = append(r.result.Results, v)
	}
	slices.SortFunc(r.result.Results, func(a, b SourceResult) int {
		if a.Source < b.Source {
			return -1
		}
		if a.Source > b.Source {
			return 1
		}
		return 0
	})
	w.report = nil
	if w.stopped.Load() {
		r.err = ErrReloadUnavailable
	}
	if tracked && r.err == nil {
		w.requests.mu.Lock()
		w.requests.last = &LastReload{Result: cloneReload(r.result), At: time.Now()}
		w.requests.mu.Unlock()
	}
	for _, ch := range waiters {
		select {
		case ch <- r:
		default:
		}
	}
}

func (w *Watcher) note(source, result string, reason *string) {
	if w.report != nil {
		w.report[source] = SourceResult{Source: filepath.Base(source), Result: result, Reason: reason}
	}
}

func (w *Watcher) invalid(source string, err error, accountFile bool) string {
	reason := config.ReasonAccountFile
	if !accountFile {
		reason = config.Reason(err)
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		w.note(source, "failed", nil)
		return reason
	}
	w.note(source, "invalid", &reason)
	return reason
}

func (w *Watcher) AccountHash(id string) (string, bool) {
	w.hashesMu.RLock()
	defer w.hashesMu.RUnlock()
	hash, ok := w.accountHashes[id]
	return hash, ok
}
