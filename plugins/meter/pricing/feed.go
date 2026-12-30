package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

const (
	userAgent    = "godwit"
	refreshEvery = time.Hour
	missingAfter = 6 * time.Hour
)

type feedRules struct {
	timeout    time.Duration
	limit      int64
	maxAge     time.Duration
	retryAfter time.Duration
}

type storedCache struct {
	Version int `json:"version"`
	storedData
}

type fetched[T any] struct {
	data T
	at   time.Time
}

type feedSet[T json.Marshaler] struct {
	env     *environment
	name    string
	file    string
	rules   feedRules
	parse   func([]byte) (T, error)
	restore func([]byte) (T, error)

	dir  string
	root *os.Root

	feeds map[string]*feed[T]

	mu     sync.Mutex
	holder *feed[T]
}

type feed[T json.Marshaler] struct {
	set  *feedSet[T]
	url  string
	refs int

	problems alarm

	mu        sync.Mutex
	latest    *fetched[T]
	attemptAt time.Time
	failed    bool
	left      bool
	flight    *flight
	listeners map[chan struct{}]struct{}
}

type flight struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *feedSet[T]) join(url string, listener chan struct{}) *feed[T] {
	f := s.feeds[url]
	if f == nil {
		f = &feed[T]{set: s, url: url, listeners: map[chan struct{}]struct{}{}}
		f.problems.message = "refreshing the " + s.name + " failed; the previous data stays in use"
		f.load()
		s.feeds[url] = f
	}
	f.refs++
	f.mu.Lock()
	f.listeners[listener] = struct{}{}
	f.mu.Unlock()
	return f
}

func (s *feedSet[T]) leave(f *feed[T], listener chan struct{}) {
	if f == nil {
		return
	}
	f.mu.Lock()
	delete(f.listeners, listener)
	f.mu.Unlock()
	if f.refs--; f.refs > 0 {
		return
	}
	delete(s.feeds, f.url)
	f.mu.Lock()
	last := f.flight
	f.left = true
	f.mu.Unlock()
	if last != nil {
		last.cancel()
		<-last.done
	}
}

func (s *feedSet[T]) hold(f *feed[T]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holder = f
}

func (f *feed[T]) load() {
	if f.set.root == nil {
		return
	}
	got, err := f.readCache()
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		slog.Warn(ID+": the cached "+f.set.name+" is not used", "file", f.set.file, "err", err)
		return
	}
	f.latest = got
}

func (f *feed[T]) readCache() (*fetched[T], error) {
	file, err := f.set.root.Open(f.set.file)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	raw, err := readLimited(file, f.set.rules.limit)
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	var in storedCache
	if err := decodeStrict(raw, &in); err != nil {
		return nil, err
	}
	switch {
	case in.Version != storedVersion:
		return nil, fmt.Errorf("format version %d is not %d", in.Version, storedVersion)
	case in.URL != f.url:
		return nil, errors.New("it was fetched from another address")
	case in.FetchedAt.IsZero() || in.FetchedAt.After(f.set.env.now()):
		return nil, errors.New("its fetch time is not in the past")
	}
	data, err := f.set.restore(in.Data)
	if err != nil {
		return nil, err
	}
	return &fetched[T]{data: data, at: in.FetchedAt}, nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("more than %d bytes", limit)
	}
	return raw, nil
}

func (f *feed[T]) current() *fetched[T] {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.latest
}

func (f *feed[T]) refreshStale(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	stale := f.latest == nil || now.Sub(f.latest.at) > f.set.rules.maxAge
	if stale && (!f.failed || now.Sub(f.attemptAt) >= f.set.rules.retryAfter) {
		f.launch(now)
	}
}

func (f *feed[T]) refreshMissing(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old := f.latest == nil || now.Sub(f.latest.at) >= missingAfter
	if old && (f.attemptAt.IsZero() || now.Sub(f.attemptAt) >= missingAfter) {
		f.launch(now)
	}
}

func (f *feed[T]) launch(now time.Time) {
	if f.flight != nil || f.left {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), f.set.rules.timeout)
	f.attemptAt, f.flight = now, &flight{cancel: cancel, done: make(chan struct{})}
	go f.fetch(ctx, f.flight)
}

func (f *feed[T]) fetch(ctx context.Context, this *flight) {
	defer close(this.done)
	defer this.cancel()
	data, err := f.download(ctx)
	now := f.set.env.now()
	f.mu.Lock()
	left := f.left
	f.mu.Unlock()
	switch {
	case left:
	case err != nil:
		f.problems.raise(now, "err", err)
	default:
		f.publish(&fetched[T]{data: data, at: now})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failed = err != nil
	f.flight = nil
}

func (f *feed[T]) publish(got *fetched[T]) {
	f.mu.Lock()
	f.latest = got
	for listener := range f.listeners {
		select {
		case listener <- struct{}{}:
		default:
		}
	}
	f.mu.Unlock()
	if err := f.set.save(f, got); err != nil {
		slog.Warn(ID+": the "+f.set.name+" could not be cached", "file", f.set.file, "err", err)
	}
}

func (f *feed[T]) download(ctx context.Context) (data T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return data, errors.New("the address is not valid")
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := f.set.env.client.Do(req)
	if err != nil {
		if wrapped, ok := errors.AsType[*url.Error](err); ok {
			err = wrapped.Err
		}
		return data, fmt.Errorf("request: %w", err)
	}
	var raw []byte
	if resp.StatusCode == http.StatusOK {
		raw, err = readLimited(resp.Body, f.set.rules.limit)
	} else {
		err = fmt.Errorf("the answer has status %d", resp.StatusCode)
	}
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return data, err
	}
	return f.set.parse(raw)
}

func (s *feedSet[T]) save(f *feed[T], got *fetched[T]) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil || s.holder != f {
		return nil
	}
	data, err := got.data.MarshalJSON()
	if err != nil {
		return fmt.Errorf("encode the data: %w", err)
	}
	raw, err := json.Marshal(storedCache{Version: storedVersion, storedData: storedData{URL: f.url, FetchedAt: got.at.UTC(), Data: data}})
	if err != nil {
		return fmt.Errorf("encode the cache: %w", err)
	}
	if err := filekit.WriteFile(filepath.Join(s.dir, s.file), append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("write the cache: %w", err)
	}
	return nil
}
