package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

const (
	streamRequest = `{"model":"test-model","messages":[{"role":"user","content":"hi"}],"stream":true}`
	frameHead     = `data: {"id":"x","object":"chat.completion.chunk","created":1,"model":"test-model","choices":[{"index":0,`
	streamFrame1  = frameHead + `"delta":{"role":"assistant","content":"o"}}]}` + "\n\n"
	streamFrame2  = frameHead + `"delta":{"content":"k"},"finish_reason":"stop"}]}` + "\n\n"
	streamDone    = "data: [DONE]\n\n"
)

func setShutdownWait(t *testing.T, d deployment, wait string) {
	t.Helper()
	write(t, d.config, "shutdown_wait: "+wait+"\n"+readFile(t, d.config))
}

func gateEvents() []string {
	gate.Lock()
	defer gate.Unlock()
	return slices.Clone(gate.events)
}

func streamUpstream(t *testing.T) (u *httptest.Server, arrived <-chan struct{}, release func()) {
	t.Helper()
	hold, sent := make(chan struct{}), make(chan struct{}, 8)
	u = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, emptyModelList)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		send := func(frame string) bool {
			if _, err := io.WriteString(w, frame); err != nil { //nolint:gosec
				return false
			}
			w.(http.Flusher).Flush()
			return true
		}
		if !send(streamFrame1) {
			return
		}
		sent <- struct{}{}
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
		_ = send(streamFrame2) && send(streamDone)
	}))
	release = sync.OnceFunc(func() { close(hold) })
	t.Cleanup(u.Close)
	t.Cleanup(release)
	return u, sent, release
}

type answer struct {
	status int
	body   string
	err    error
}

type streaming struct {
	r       *running
	d       deployment
	upURL   string
	addr    string
	release func()
	answer  <-chan answer
}

func startStreaming(t *testing.T, wait string) *streaming {
	t.Helper()
	resetGate(t)
	u, arrived, release := streamUpstream(t)
	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: gated\n", map[string]string{"a1": accountFile(u.URL)}, stateNone)
	setShutdownWait(t, d, wait)
	s := &streaming{r: start(t, d.config), d: d, upURL: u.URL, release: release}
	s.addr = s.r.started(t)
	ch := make(chan answer, 1)
	go func() {
		status, body, err := postBodyAs(s.addr, callerKey, streamRequest)
		ch <- answer{status, body, err}
	}()
	s.answer = ch
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatalf("the upstream got no request\nlog: %s", s.r.logs)
	}
	return s
}

func (s *streaming) requireWholeAnswer(t *testing.T) {
	t.Helper()
	select {
	case a := <-s.answer:
		if a.err != nil || a.status != http.StatusOK {
			t.Fatalf("the stream ended with %d, %v", a.status, a.err)
		}
		if !strings.Contains(a.body, `"content":"o"`) || !strings.Contains(a.body, `"content":"k"`) || !strings.HasSuffix(a.body, streamDone) {
			t.Errorf("the caller did not get the whole stream:\n%s", a.body)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the stream never ended\nlog: %s", s.r.logs)
	}
}

func TestStopDrainsAStreamThenSavesThenStopsThePlugins(t *testing.T) {
	s := startStreaming(t, "30s")
	s.r.cancel()
	eventually(t, s.r, "the listener closed", func() bool { return !dials(s.addr) })
	select {
	case err := <-s.r.done:
		t.Fatalf("run returned (%v) with a stream in flight", err)
	case <-time.After(200 * time.Millisecond):
	}
	if events := gateEvents(); len(events) != 0 {
		t.Fatalf("the store saw %q before the stream ended, want nothing", events)
	}

	s.release()
	s.requireWholeAnswer(t)
	if err := s.r.wait(t, 5*time.Second); err != nil {
		t.Errorf("run returned %v after the stop, want nil", err)
	}

	if got, want := gateEvents(), []string{"save", "dispose"}; !slices.Equal(got, want) {
		t.Errorf("the store saw %q, want %q", got, want)
	}
	for _, msg := range []string{"shutdown did not finish", "the hot reload was still running", "the plugin runtime is not stopped"} {
		if n := len(s.r.records("WARN", msg)); n != 0 {
			t.Errorf("%d warnings %q after a drain that finished", n, msg)
		}
	}
}

func TestStopWaitsAsLongAsTheShutdownWaitInForce(t *testing.T) {
	s := startStreaming(t, "1s")
	write(t, s.d.config, strings.Replace(readFile(t, s.d.config), "shutdown_wait: 1s", "shutdown_wait: 5s", 1))
	eventually(t, s.r, "the file with 5s accepted", func() bool { return s.r.reloads() == 1 })

	const held = 2500 * time.Millisecond
	began := time.Now()
	s.r.cancel()
	select {
	case err := <-s.r.done:
		t.Fatalf("run returned (%v) %v after the stop, with a stream in flight and a shutdown_wait of 5s\nlog: %s", err, time.Since(began), s.r.logs)
	case <-time.After(held):
	}
	s.release()
	s.requireWholeAnswer(t)
	if err := s.r.wait(t, 5*time.Second); err != nil {
		t.Errorf("run returned %v after the stop, want nil", err)
	}
	if took := time.Since(began); took < held {
		t.Errorf("run returned %v after the stop, want after the stream, which was held %v", took, held)
	}
	if n := len(s.r.records("WARN", "shutdown did not finish")); n != 0 {
		t.Errorf("%d warnings that the shutdown did not finish, want 0\nlog: %s", n, s.r.logs)
	}
	if began := s.r.records("INFO", "shutting down"); len(began) != 1 || began[0].Get("shutdown_wait").Str != "5s" {
		t.Errorf("want one record that the stop began with shutdown_wait 5s, got %v", began)
	}
}

func watchLive(t *testing.T, s adminServer, path string, signed func(string) func(*http.Request)) (await func(want ...string)) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+s.addr+"/admin/v1/"+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	signed("")(req)
	res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	lines := bufio.NewScanner(res.Body)
	return func(want ...string) {
		t.Helper()
		limit := time.AfterFunc(5*time.Second, func() { _ = res.Body.Close() })
		defer limit.Stop()
		for lines.Scan() {
			if !slices.ContainsFunc(want, func(part string) bool { return !strings.Contains(lines.Text(), part) }) {
				return
			}
		}
		t.Fatalf("%s: %s ended without %v", path, res.Status, want)
	}
}

func TestStopEndsLiveStreamsAtOnceAndStillDrainsTheCall(t *testing.T) {
	team := seedTeam(t)
	u, _, release := streamUpstream(t)
	d := deploy(t, "127.0.0.1:0", storedPlugins, map[string]string{"a1": accountFile(u.URL)})
	write(t, d.config, readFile(t, d.config)+team.yaml)
	setShutdownWait(t, d, "30s")
	r := start(t, d.config)
	s := adminServer{addr: r.started(t), key: team.token, run: r}
	signed := s.signIn(t)
	all, mine := watchLive(t, s, "live/stream", signed), watchLive(t, s, "my/live/stream", signed)
	ch := make(chan answer, 1)
	go func() {
		status, body, err := postBodyAs(s.addr, team.secret, streamRequest)
		ch <- answer{status, body, err}
	}()
	all(`"in_flight":1`, `"streaming":1`, `"project":"team"`, `"account":"a1"`)
	mine(`"in_flight":1`, `"streaming":1`, `"project":"team"`, `"key_id":"`+team.key.ID+`"`)

	began := time.Now()
	r.cancel()
	all(`data: {"reason":"shutting_down"}`)
	mine(`data: {"reason":"shutting_down"}`)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the live streams ended %v after the stop", took)
	}
	select {
	case err := <-r.done:
		t.Fatalf("run returned (%v) with a call in flight", err)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	(&streaming{r: r, answer: ch}).requireWholeAnswer(t)
	if err := r.wait(t, 5*time.Second); err != nil {
		t.Errorf("run returned %v after the stop, want nil", err)
	}
	if n := len(r.records("WARN", "shutdown did not finish")); n != 0 {
		t.Errorf("%d warnings that the shutdown did not finish\nlog: %s", n, r.logs)
	}
}

func TestShutdownWaitFollowsAReload(t *testing.T) {
	u, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile(u.URL)})
	setShutdownWait(t, d, "1s")
	r := start(t, d.config)
	r.started(t)

	orig := readFile(t, d.config)
	write(t, d.config, strings.Replace(orig, "shutdown_wait: 1s", "shutdown_wait: 3s", 1))
	eventually(t, r, "the file with 3s accepted", func() bool { return r.reloads() == 1 })
	atomicWrite(t, d.config, strings.NewReplacer("shutdown_wait: 1s", "shutdown_wait: 7s", "  - id: chat\n", "  - id: chatt\n").Replace(orig))
	eventually(t, r, "the file with 7s refused", func() bool { return len(r.records("ERROR", "configuration file refused")) == 1 })

	if err := r.stop(t, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	began := r.records("INFO", "shutting down")
	if len(began) != 1 || began[0].Get("shutdown_wait").Str != "3s" {
		t.Errorf("want one record that the stop began with shutdown_wait 3s, got %v", began)
	}
}

func TestStopLogsTheDrain(t *testing.T) {
	u, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile(u.URL)})
	setShutdownWait(t, d, "45s")
	r := start(t, d.config)
	r.started(t)
	if err := r.stop(t, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	began, done := r.records("INFO", "shutting down"), r.records("INFO", "shutdown: the requests in flight are done")
	if len(began) != 1 || began[0].Get("shutdown_wait").Str != "45s" {
		t.Errorf("want one record that the stop began, with shutdown_wait 45s, got %v", began)
	}
	if len(done) != 1 || done[0].Get("elapsed").Str == "" || done[0].Get("within_limit").Raw != "true" {
		t.Errorf("want one record that the drain ended, with the time it took and within_limit true, got %v", done)
	}
}

type brokenListener struct{ net.Listener }

func (brokenListener) Accept() (net.Conn, error) { return nil, errors.New("accept broke") }

func TestServeDrainsAfterTheServerFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "accounts"), 0o750); err != nil {
		t.Fatal(err)
	}
	logs := &logBuf{}
	log := logs.logger()
	w, err := watcher.Start(t.Context(), watcher.Params{
		ConfigPath: filepath.Join(dir, "config.yaml"), DataDir: dir, ShutdownWait: time.Second,
		Events: ledgerapi.DefaultEventConfig(), Guard: hook.NewGuard(log), Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l, err := serve(context.Background(), newServer(http.NotFoundHandler(), log), brokenListener{ln}, log, w, func() <-chan struct{} { done := make(chan struct{}); close(done); return done })
	if err == nil || !strings.Contains(err.Error(), "accept broke") {
		t.Errorf("serve returned %v, want the error of Serve", err)
	}
	if l != (left{}) {
		t.Errorf("serve left %+v with nothing in flight, want nothing", l)
	}
	r := &running{logs: logs}
	if n := len(r.records("ERROR", "the server stopped serving")) + len(r.records("INFO", "shutdown: the requests in flight are done")); n != 2 {
		t.Errorf("%d of the 2 records, the failure of the server and the end of the drain\nlog: %s", n, logs)
	}
}
