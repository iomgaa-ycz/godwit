package perf_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

const (
	perfModel = "perf-model"
	perfKey   = "perf-caller-key"
)

type fakeUpstream struct {
	srv      *httptest.Server
	requests atomic.Int64
	inflight atomic.Int64
	peak     atomic.Int64
	opened   atomic.Int64
	active   atomic.Int64
	open     atomic.Int64
	delay    time.Duration
	gate     atomic.Pointer[chan struct{}]
	firsts   atomic.Int64
	timed    atomic.Bool
	spans    sync.Map
}

func newUpstream(t testing.TB) *fakeUpstream {
	t.Helper()
	u := &fakeUpstream{}
	u.srv = httptest.NewUnstartedServer(http.HandlerFunc(u.serve))
	u.srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			u.opened.Add(1)
			u.open.Add(1)
		case http.StateActive:
			u.active.Add(1)
		case http.StateIdle:
			u.active.Add(-1)
		case http.StateClosed, http.StateHijacked:
			u.open.Add(-1)
		}
	}
	u.srv.Start()
	t.Cleanup(u.srv.Close)
	return u
}

func (u *fakeUpstream) hold() func() {
	ch := make(chan struct{})
	u.gate.Store(&ch)
	var once sync.Once
	return func() {
		once.Do(func() {
			u.gate.Store(nil)
			close(ch)
		})
	}
}

func (u *fakeUpstream) serve(w http.ResponseWriter, r *http.Request) {
	began := time.Now()
	if strings.HasSuffix(r.URL.Path, "/models") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
		return
	}
	n := u.inflight.Add(1)
	var left sync.Once
	leave := func() { left.Do(func() { u.inflight.Add(-1) }) }
	defer leave()
	for p := u.peak.Load(); n > p; p = u.peak.Load() {
		if u.peak.CompareAndSwap(p, n) {
			break
		}
	}
	u.requests.Add(1)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	id := requestID(body)
	stream := bytes.Contains(body, []byte(`"stream":true`))
	gate := u.gate.Load()
	if u.delay > 0 {
		time.Sleep(u.delay)
	}
	if !stream {
		if gate != nil {
			<-*gate
		}
		leave()
		took := time.Since(began)
		u.span(id, took, took)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"`+perfModel+`","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`)
		return
	}
	fl, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	chunk := func(s string) {
		_, _ = io.WriteString(w, "data: "+s+"\n\n")
		if fl != nil {
			fl.Flush()
		}
	}
	chunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"` + perfModel + `","choices":[{"index":0,"delta":{"role":"assistant","content":"o"},"finish_reason":null}]}`)
	first := time.Since(began)
	u.firsts.Add(1)
	if gate != nil {
		select {
		case <-*gate:
		case <-r.Context().Done():
			return
		}
	}
	leave()
	u.span(id, first, time.Since(began))
	chunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"` + perfModel + `","choices":[{"index":0,"delta":{"content":"k"},"finish_reason":"stop"}]}`)
	chunk(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"` + perfModel + `","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":2,"total_tokens":4}}`)
	chunk("[DONE]")
}

func (u *fakeUpstream) span(id string, first, total time.Duration) {
	if u.timed.Load() {
		u.spans.Store(id, [2]time.Duration{first, total})
	}
}

func (u *fakeUpstream) takeSpan(id string) ([2]time.Duration, bool) {
	v, ok := u.spans.LoadAndDelete(id)
	if !ok {
		return [2]time.Duration{}, false
	}
	span, ok := v.([2]time.Duration)
	return span, ok
}

func (u *fakeUpstream) heldBurst(t *testing.T, c *client, url string, n int, stream bool, project string, reached func() bool, settle time.Duration, look func()) []result {
	t.Helper()
	release := u.hold()
	defer release()
	done := make(chan []result, 1)
	go func() { done <- burst(t, c, url, n, stream, project) }()
	deadline := time.Now().Add(10 * time.Second)
	for !reached() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(settle)
	look()
	release()
	return <-done
}

func requestID(body []byte) string {
	i := bytes.Index(body, []byte(`"user":"`))
	if i < 0 {
		return ""
	}
	rest := body[i+8:]
	j := bytes.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return string(rest[:j])
}

type worldSpec struct {
	accounts    int
	accountJSON string
	projects    string
	ledger      bool
	indexMax    int
	plugins     string
}

type world struct {
	url   string
	eng   *engine.Engine
	guard *hook.Guard
	rt    *pluginrt.Runtime
	dir   string
	srv   *httptest.Server
}

func newWorld(t testing.TB, up *fakeUpstream, spec worldSpec) *world {
	t.Helper()
	dir := t.TempDir()
	accounts := filepath.Join(dir, "accounts")
	if err := os.Mkdir(accounts, 0o750); err != nil {
		t.Fatal(err)
	}
	for i := range max(1, spec.accounts) {
		extra := ""
		if spec.accountJSON != "" {
			extra = "," + spec.accountJSON
		}
		acct := `{"adapter":"openai-compat","models":["` + perfModel + `"],"credential":"perf-upstream-` + strconv.Itoa(i) + `","settings":{"base_url":"` + up.srv.URL + `/v1"}` + extra + `}`
		if err := os.WriteFile(filepath.Join(accounts, fmt.Sprintf("a%02d.json", i)), []byte(acct), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plugins := "  - id: openai-chat\n  - id: static-keys\n    config:\n      keys:\n        - id: perf\n          key: " + perfKey + "\n          projects: [p1]\n  - id: chat\n  - id: openai-compat\n  - id: experiment\n" + spec.plugins
	if spec.ledger {
		ledgerDir := filepath.Join(dir, "ledger")
		if err := os.Mkdir(ledgerDir, 0o750); err != nil {
			t.Fatal(err)
		}
		plugins += "  - id: ledger\n    config:\n      dir: \"" + ledgerDir + "\"\n"
		if spec.indexMax > 0 {
			plugins += "      index_max_calls: " + strconv.Itoa(spec.indexMax) + "\n"
		}
	}
	src := "listen: \"127.0.0.1:0\"\ndata_dir: \"" + dir + "\"\nallow_memory_only_state: true\nproxy: direct\nplugins:\n" + plugins + spec.projects
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	guard := hook.NewGuard(log)
	rt, err := pluginrt.NewWithHost(contract.Registered(), guard, log, pluginrt.Host{Reads: []string{ledgerapi.ServiceName}, Provides: pricingtest.Services()})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile(cfg.Plugins); err != nil {
		t.Fatal(err)
	}
	if err := rt.CheckActive(cfg.Plugins); err != nil {
		t.Fatal(err)
	}
	accts, _, err := config.LoadAccounts(dir, log)
	if err != nil {
		t.Fatal(err)
	}
	table, err := account.New(accts)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(rt, table, persist.NewSaver(rt, table, guard, log), guard, log, cfg.Options, cfg.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(eng)
	eng.ProcessRecord(contract.ProcessStarted, "perf", false)
	w := &world{url: srv.URL, eng: eng, guard: guard, rt: rt, dir: dir, srv: srv}
	t.Cleanup(func() {
		srv.Close()
		eng.ProcessRecord(contract.ProcessStopped, "perf", true)
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return w
}

func (w *world) query(ctx context.Context, req ledgerapi.Request) (ledgerapi.Result, error) {
	set, release := w.rt.Acquire()
	defer release()
	value, ok := set.Service(ledgerapi.ServiceName)
	if !ok {
		return ledgerapi.Result{}, errors.New("no ledger service")
	}
	svc, ok := value.(ledgerapi.Service)
	if !ok {
		return ledgerapi.Result{}, fmt.Errorf("the ledger service is a %T", value)
	}
	res, err := svc.Query(ctx, ledgerapi.QueryContext{}, req)
	if err != nil {
		return ledgerapi.Result{}, fmt.Errorf("query %s: %w", req.Kind, err)
	}
	return res, nil
}

func (w *world) ledgerCalls(t testing.TB) int {
	t.Helper()
	res, err := w.query(context.Background(), ledgerapi.Request{Kind: "calls", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	return res.Total
}

func (w *world) waitLedger(t testing.TB, n int, limit time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(limit)
	got := w.ledgerCalls(t)
	for got < n && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		got = w.ledgerCalls(t)
	}
	return got
}

func (w *world) count(event string) uint64 {
	var n uint64
	for k, v := range w.guard.Counts() {
		if k.Event == event {
			n += v
		}
	}
	return n
}

func ledgerBytes(t testing.TB, dir string) int64 {
	t.Helper()
	var n int64
	err := filepath.WalkDir(filepath.Join(dir, "ledger"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return fmt.Errorf("stat %s: %w", path, err)
			}
			n += info.Size()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

type client struct {
	hc *http.Client
	tr *http.Transport
}

func newClient(t testing.TB, conns int) *client {
	t.Helper()
	tr := &http.Transport{MaxIdleConns: conns, MaxIdleConnsPerHost: conns, IdleConnTimeout: time.Minute, DisableCompression: true}
	t.Cleanup(tr.CloseIdleConnections)
	return &client{hc: &http.Client{Transport: tr}, tr: tr}
}

type result struct {
	status int
	total  time.Duration
	first  time.Duration
	err    error
}

func (c *client) call(ctx context.Context, url, id string, stream bool, project string) result {
	body := `{"model":"` + perfModel + `","user":"` + id + `","messages":[{"role":"user","content":"hello"}]}`
	if stream {
		body = `{"model":"` + perfModel + `","stream":true,"user":"` + id + `","messages":[{"role":"user","content":"hello"}]}`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		return result{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+perfKey)
	if project != "" {
		req.Header.Set("X-Godwit-Project", project)
	}
	began := time.Now()
	res, err := c.hc.Do(req)
	if err != nil {
		return result{err: err}
	}
	defer func() { _ = res.Body.Close() }()
	out := result{status: res.StatusCode}
	if !stream || res.StatusCode != http.StatusOK {
		_, err = io.Copy(io.Discard, res.Body)
		out.total, out.first, out.err = time.Since(began), time.Since(began), err
		return out
	}
	br := bufio.NewReader(res.Body)
	done := false
	for {
		line, err := br.ReadString('\n')
		if strings.HasPrefix(line, "data: ") && out.first == 0 {
			out.first = time.Since(began)
		}
		if strings.HasPrefix(line, "data: [DONE]") {
			done = true
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				out.err = err
			}
			break
		}
	}
	out.total = time.Since(began)
	if !done && out.err == nil {
		out.err = errors.New("stream ended without [DONE]")
	}
	return out
}

func burst(t *testing.T, c *client, url string, n int, stream bool, project string) []result {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	out := make([]result, n)
	fanOut(n, n, func(i int) { out[i] = c.call(ctx, url, "b"+strconv.Itoa(i), stream, project) })
	return out
}

func fanOut(n, workers int, do func(i int)) {
	ids := make(chan int, n)
	for i := range n {
		ids <- i
	}
	close(ids)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range ids {
				do(i)
			}
		})
	}
	wg.Wait()
}

func upstreamIdleCap(t testing.TB) int {
	t.Helper()
	tr := reflect.ValueOf(httpsend.NewClient().Transport)
	for tr.Kind() == reflect.Pointer || tr.Kind() == reflect.Interface {
		tr = tr.Elem()
	}
	if tr.Type() != reflect.TypeFor[http.Transport]() {
		base := tr.FieldByName("base")
		if !base.IsValid() || base.Type() != reflect.TypeFor[*http.Transport]() {
			t.Fatalf("cannot find the *http.Transport inside %s", tr.Type())
		}
		tr = base.Elem()
	}
	perHost := int(tr.FieldByName("MaxIdleConnsPerHost").Int())
	if perHost == 0 {
		perHost = http.DefaultMaxIdleConnsPerHost
	}
	if all := int(tr.FieldByName("MaxIdleConns").Int()); all > 0 {
		perHost = min(perHost, all)
	}
	return perHost
}

func settleGoroutines(base, slack int, idle func() int, limit time.Duration) int {
	deadline := time.Now().Add(limit)
	n := runtime.NumGoroutine()
	for n > base+slack+idle() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		n = runtime.NumGoroutine()
	}
	return n
}

func percentile(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	i := int(p/100*float64(len(s)-1) + 0.5)
	return s[min(i, len(s)-1)]
}
