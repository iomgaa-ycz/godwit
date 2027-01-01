package perf_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

const (
	liveWatchers      = 20
	streamsPerUser    = 4
	livePassword      = "test-password-1"
	liveUpstreamDelay = 200 * time.Millisecond
	minDropAfter      = 10 * time.Second
	maxDropAfter      = 45 * time.Second
	maxFrameGap       = 3 * time.Second
	costCalls         = 5000
	ceilingWatchCPU   = 1.20
	ceilingWatchFirst = 15 * time.Millisecond
	smallSocketBuffer = 1
)

type watchersWorld struct {
	srv     *httptest.Server
	cookies []string
	open    atomic.Int64
	closed  sync.Map
}

func newWatchers(t *testing.T, w *world) *watchersWorld {
	t.Helper()
	st, actor := store.OpenMemory(), store.AuditActor{AuthMethod: store.AuthCLIOffline}
	hash, err := store.HashPassword(livePassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.InitFirstAdminWithHash("admin0", hash, actor, time.Now()); err != nil {
		t.Fatal(err)
	}
	h := admin.New(st, false, w.eng, nil, nil, w.guard, slog.New(slog.DiscardHandler))
	out := &watchersWorld{srv: httptest.NewUnstartedServer(h)}
	out.srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			_ = c.(*net.TCPConn).SetWriteBuffer(smallSocketBuffer)
			out.open.Add(1)
		case http.StateClosed:
			out.open.Add(-1)
			out.closed.Store(c.RemoteAddr().String(), time.Now())
		}
	}
	out.srv.Start()
	t.Cleanup(func() {
		h.StopStreams()
		out.srv.Close()
		h.Close()
	})
	for i := range liveWatchers/streamsPerUser + 1 {
		name := "admin" + strconv.Itoa(i)
		if i > 0 {
			u, err := st.CreateUser(name, livePassword, store.RoleAdmin, actor, time.Now())
			if err == nil {
				_, err = st.ChangeOwnPasswordWithHash(u.ID, hash, actor, time.Now())
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		res, err := out.srv.Client().Do(out.request(t, http.MethodPost, "sign-in", "", `{"username":"`+name+`","password":"`+livePassword+`"}`))
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("sign-in: %v %v", res, err)
		}
		_ = res.Body.Close()
		cookie, _, _ := strings.Cut(res.Header.Get("Set-Cookie"), ";")
		out.cookies = append(out.cookies, cookie)
	}
	return out
}

func (o *watchersWorld) request(t *testing.T, method, path, cookie, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, o.srv.URL+"/admin/v1/"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", o.srv.URL)
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	return req
}

type watching struct {
	mu           sync.Mutex
	frames, peak int
	gap          time.Duration
	stop         func()
}

func (w *watching) saw(frame string, last time.Time) time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	var inFlight int
	if _, rest, ok := strings.Cut(frame, `"in_flight":`); ok {
		_, _ = fmt.Sscanf(rest, "%d", &inFlight)
		w.frames++
	}
	w.peak, w.gap = max(w.peak, inFlight), max(w.gap, time.Since(last))
	return time.Now()
}

func (o *watchersWorld) watch(t *testing.T) *watching {
	t.Helper()
	out, before := &watching{}, o.open.Load()
	ctx, hangUp := context.WithCancel(t.Context())
	var readers sync.WaitGroup
	for i := range liveWatchers {
		path := []string{"live/stream", "live/stream", "live/stream", "my/live/stream"}[i%streamsPerUser]
		res, err := (&http.Client{Transport: &http.Transport{}}).Do(o.request(t, http.MethodGet, path, o.cookies[i/streamsPerUser], "").WithContext(ctx))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s", path, res.Status)
		}
		readers.Go(func() {
			last := time.Now()
			for lines := bufio.NewScanner(res.Body); lines.Scan(); {
				if path == "live/stream" && strings.HasPrefix(lines.Text(), "data: ") {
					last = out.saw(lines.Text(), last)
				}
			}
		})
	}
	out.stop = func() {
		hangUp()
		readers.Wait()
		for end := time.Now().Add(10 * time.Second); o.open.Load() > before && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
	}
	return out
}

func (o *watchersWorld) neverRead(t *testing.T) (address string, hangUp func()) {
	t.Helper()
	dialer := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var set error
		err := raw.Control(func(fd uintptr) {
			set = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, smallSocketBuffer)
		})
		return errors.Join(err, set)
	}}
	conn, err := dialer.DialContext(t.Context(), "tcp", o.srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	hangUp = func() { _ = conn.Close() }
	t.Cleanup(hangUp)
	if err := o.request(t, http.MethodGet, "live/stream", o.cookies[len(o.cookies)-1], "").Write(conn); err != nil {
		t.Fatal(err)
	}
	return conn.LocalAddr().String(), hangUp
}

func TestAWatcherThatNeverReadsHoldsNobody(t *testing.T) {
	up := newUpstream(t)
	up.delay = liveUpstreamDelay
	w := newWorld(t, up, worldSpec{accounts: 12})
	o := newWatchers(t, w)
	others := o.watch(t)
	began := time.Now()
	stuck, _ := o.neverRead(t)
	c := newClient(t, burstCalls+10)
	dropped := func() bool { _, gone := o.closed.Load(stuck); return gone }
	var calls, bad atomic.Int64
	fanOut(burstCalls, burstCalls, func(i int) {
		for n := 0; !dropped() && time.Since(began) < maxDropAfter; n++ {
			if r := c.call(t.Context(), w.url, fmt.Sprintf("l%d-%d", i, n), n%2 == 0, ""); r.err != nil || r.status != 200 {
				bad.Add(1)
			}
			calls.Add(1)
		}
	})
	if !dropped() {
		t.Fatalf("a client that never reads is still connected, want it dropped within %v", maxDropAfter)
	}
	at, _ := o.closed.Load(stuck)
	others.stop()
	after := at.(time.Time).Sub(began)
	t.Logf("dropped after %v; %d calls meanwhile, %d not answered 200; %d frames for the others, at most %v apart, up to %d calls in flight", after, calls.Load(), bad.Load(), others.frames, others.gap, others.peak)
	if bad.Load() != 0 {
		t.Errorf("%d of %d calls were not answered 200", bad.Load(), calls.Load())
	}
	if after < minDropAfter {
		t.Errorf("dropped after %v, want the write deadline of %v first", after, minDropAfter)
	}
	if others.gap > maxFrameGap {
		t.Errorf("another watcher waited %v for a frame, ceiling %v", others.gap, maxFrameGap)
	}
	if others.peak < burstCalls/2 || others.peak > burstCalls {
		t.Errorf("the frames showed up to %d calls in flight, want most of %d", others.peak, burstCalls)
	}
}

func processCPU(t *testing.T) time.Duration {
	t.Helper()
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func TestTwentyWatchersStayUnderTheCeiling(t *testing.T) {
	if raceEnabled {
		t.Skip("cost is checked by the run without the race detector")
	}
	up := newUpstream(t)
	up.delay = liveUpstreamDelay
	w := newWorld(t, up, worldSpec{accounts: 12})
	o := newWatchers(t, w)
	c := newClient(t, burstCalls+10)
	measure := func() (cpu, first time.Duration) {
		firsts := make([]time.Duration, costCalls)
		before := processCPU(t)
		fanOut(costCalls, burstCalls, func(i int) {
			r := c.call(t.Context(), w.url, "c"+strconv.Itoa(i), true, "")
			if r.err != nil || r.status != 200 {
				t.Errorf("call %d: status %d err %v", i, r.status, r.err)
			}
			firsts[i] = r.first
		})
		return (processCPU(t) - before) / costCalls, percentile(firsts, 50)
	}
	measure()
	bestCPU, bestFirst := 1e9, time.Hour
	for attempt := range 3 {
		var baseCPU, baseFirst, cpu, first time.Duration
		for turn := range 2 {
			if turn == attempt%2 {
				baseCPU, baseFirst = measure()
				continue
			}
			watched := o.watch(t)
			_, hangUp := o.neverRead(t)
			cpu, first = measure()
			hangUp()
			watched.stop()
		}
		ratio, extra := float64(cpu)/float64(baseCPU), first-baseFirst
		bestCPU, bestFirst = min(bestCPU, ratio), min(bestFirst, extra)
		t.Logf("attempt %d: %v of CPU per call alone, %v watched (%.3f times); median first byte %v alone, %v watched (%+v)", attempt+1, baseCPU, cpu, ratio, baseFirst, first, extra)
		if bestCPU <= ceilingWatchCPU && bestFirst <= ceilingWatchFirst {
			break
		}
	}
	if bestCPU > ceilingWatchCPU {
		t.Errorf("a watched call takes %.3f times the CPU in the best of three runs, ceiling %.2f", bestCPU, ceilingWatchCPU)
	}
	if bestFirst > ceilingWatchFirst {
		t.Errorf("watchers added %v to the median first byte in the best of three runs, ceiling %v", bestFirst, ceilingWatchFirst)
	}
}
