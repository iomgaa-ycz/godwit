package admin

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type scriptedWatch struct {
	mu    sync.Mutex
	calls map[string]engine.LiveCall
	ends  map[engine.LiveRoute]engine.LiveEnds
	open  int
}

func (s *scriptedWatch) Snapshot() engine.LiveSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	shot := engine.LiveSnapshot{Calls: slices.Collect(maps.Values(s.calls)), Ends: s.ends}
	s.ends = map[engine.LiveRoute]engine.LiveEnds{}
	return shot
}

func (s *scriptedWatch) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open--
}

func (s *scriptedWatch) watches() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

func (s *scriptedWatch) put(id string, route engine.LiveRoute, change ...func(*engine.LiveCall)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	call := engine.LiveCall{LiveRoute: route, ID: id, Phase: ledgerapi.PhaseAttempting}
	for _, f := range change {
		f(&call)
	}
	s.calls[id] = call
}

func (s *scriptedWatch) end(id string, n engine.LiveEnds) {
	s.mu.Lock()
	defer s.mu.Unlock()
	route := s.calls[id].LiveRoute
	delete(s.calls, id)
	if s.open == 0 {
		return
	}
	sum := s.ends[route]
	s.ends[route] = engine.LiveEnds{Ended: sum.Ended + n.Ended, Recovered: sum.Recovered + n.Recovered, NotRecovered: sum.NotRecovered + n.NotRecovered}
}

func (*backend) WatchLive() engine.LiveWatch { return &scriptedWatch{} }

type liveBackend struct {
	Backend
	script *scriptedWatch
}

func (b liveBackend) WatchLive() engine.LiveWatch {
	b.script.mu.Lock()
	defer b.script.mu.Unlock()
	b.script.open++
	b.script.ends = map[engine.LiveRoute]engine.LiveEnds{}
	return b.script
}

func liveFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	h, key, _ := adminFixture(t, false)
	switch strings.TrimSuffix(name, "_cookie") {
	case "live_full":
		for range maxUserStreams {
			if _, err := h.joinStreams(userNamed(t, h, fixtureUsername).ID, true, func() {}); err != nil {
				t.Fatal(err)
			}
		}
	case "live_stopping":
		h.StopStreams()
	default:
		t.Fatalf("unknown live fixture %q", name)
	}
	return h, key
}

type liveWorld struct {
	t      *testing.T
	h      *Handler
	script *scriptedWatch
}

func newLiveWorld(t *testing.T) *liveWorld {
	t.Helper()
	h := teamWorld(t)
	h.now = time.Now
	w := &liveWorld{t: t, h: h, script: &scriptedWatch{calls: map[string]engine.LiveCall{}}}
	h.backend = liveBackend{h.backend, w.script}
	return w
}

func (w *liveWorld) route(key, project, model, account string) engine.LiveRoute {
	w.t.Helper()
	return engine.LiveRoute{Project: project, KeyID: keyNamed(w.t, w.h, key).ID, Model: model, Account: account}
}

type liveMessage struct {
	at    time.Time
	event string
	data  string
}

func (m liveMessage) decode(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(m.data), &out); err != nil {
		t.Fatalf("%q: %v", m.data, err)
	}
	return out
}

type liveTail struct {
	*httptest.ResponseRecorder
	t      *testing.T
	token  string
	hangUp func()
	mu     sync.Mutex
	unread string
	got    []liveMessage
	ended  time.Time
}

func (*liveTail) SetWriteDeadline(time.Time) error { return nil }

func (l *liveTail) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.unread += string(p)
	for {
		message, rest, whole := strings.Cut(l.unread, "\n\n")
		if !whole {
			return len(p), nil
		}
		m := liveMessage{at: time.Now()}
		for line := range strings.SplitSeq(message, "\n") {
			switch field, value, _ := strings.Cut(line, ": "); field {
			case "event":
				m.event = value
			case "data":
				m.data = value
			default:
				m.event, m.data = field, value
			}
		}
		l.got, l.unread = append(l.got, m), rest
	}
}

func (w *liveWorld) request(name, route string) (r *http.Request, token string, hangUp func()) {
	w.t.Helper()
	token = sessionFor(w.t, w.h, userNamed(w.t, w.h, name))
	ctx, cancel := context.WithCancel(w.t.Context())
	r = httptest.NewRequestWithContext(ctx, http.MethodGet, routePrefix+route, http.NoBody)
	r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
	browser(withCookie(token))(r)
	r.Header.Set("Accept-Encoding", "gzip")
	return r, token, cancel
}

func (w *liveWorld) watch(name, route string) *liveTail {
	w.t.Helper()
	r, token, hangUp := w.request(name, route)
	tail := &liveTail{ResponseRecorder: httptest.NewRecorder(), t: w.t, token: token, hangUp: hangUp}
	go func() {
		w.h.ServeHTTP(tail, r)
		tail.mu.Lock()
		defer tail.mu.Unlock()
		tail.ended = time.Now()
	}()
	if ended := tail.closedAt(); tail.Code != http.StatusOK || !ended.IsZero() {
		w.t.Fatalf("%s as %s: %d, ended %v", route, name, tail.Code, ended)
	}
	return tail
}

func (l *liveTail) after(d time.Duration) []liveMessage {
	time.Sleep(d)
	synctest.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	got := l.got
	l.got = nil
	return got
}

func (l *liveTail) frame(d time.Duration) map[string]any {
	l.t.Helper()
	got := l.after(d)
	if len(got) == 0 || got[len(got)-1].event != "frame" {
		l.t.Fatalf("no frame within %v: %+v", d, got)
	}
	return got[len(got)-1].decode(l.t)
}

func (l *liveTail) closedAt() time.Time {
	synctest.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ended
}

type stuckWriter struct {
	*httptest.ResponseRecorder
	begun    atomic.Bool
	deadline atomic.Int64
}

func (s *stuckWriter) SetWriteDeadline(at time.Time) error {
	s.deadline.Store(at.UnixNano())
	return nil
}

func (s *stuckWriter) Write(p []byte) (int, error) {
	if !s.begun.Swap(true) {
		return len(p), nil
	}
	for time.Now().UnixNano() < s.deadline.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	return 0, os.ErrDeadlineExceeded
}

func (w *liveWorld) watchWithoutReading(name, route string) (gone <-chan time.Duration) {
	w.t.Helper()
	r, _, _ := w.request(name, route)
	done, start := make(chan time.Duration, 1), time.Now()
	go func() {
		w.h.ServeHTTP(&stuckWriter{ResponseRecorder: httptest.NewRecorder()}, r)
		done <- time.Since(start)
	}()
	return done
}
