package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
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

	"github.com/tidwall/gjson"
)

const (
	callerKey   = "sk-test-caller"
	upstreamKey = "sk-test-upstream"

	extraValue = "sk-test-extra"

	limitFor     = "600"
	limitedReply = `{"error":{"message":"Rate limit reached for requests","type":"requests","code":"rate_limit_exceeded"}}`

	emptyModelList = `{"object":"list","data":[]}`

	chatRequest = `{"model":"test-model","messages":[{"role":"user","content":"hi"}]}`
	chatReply   = `{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"ok","role":"assistant"}}],` +
		`"created":1,"id":"x","model":"test-model","object":"chat.completion",` +
		`"usage":{"completion_tokens":1,"prompt_tokens":2,"total_tokens":3}}`

	pluginIngress = "  - id: openai-chat\n"
	pluginAuth    = "  - id: static-keys\n    config:\n      keys:\n        - id: lab\n          key: " + callerKey + "\n"
	pluginKind    = "  - id: chat\n"
	pluginAdapter = "  - id: openai-compat\n"
	allPlugins    = pluginIngress + pluginAuth + pluginKind + pluginAdapter
)

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p) //nolint:wrapcheck
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *logBuf) find(match func(line string) bool) string {
	for _, line := range strings.Split(l.String(), "\n") {
		if line != "" && match(line) {
			return line
		}
	}
	return ""
}

func (l *logBuf) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

type deployment struct {
	dir, config, accounts, state string
}

type stateMode int

const (
	stateInMemory stateMode = iota

	stateInFile

	stateNone

	stateBoth
)

func deploy(t *testing.T, listen, plugins string, accounts map[string]string) deployment {
	t.Helper()
	return deployWith(t, listen, plugins, accounts, stateInMemory)
}

func deployWith(t *testing.T, listen, plugins string, accounts map[string]string, mode stateMode) deployment {
	t.Helper()
	d := deployment{dir: t.TempDir()}
	d.config = filepath.Join(d.dir, "config.yaml")
	d.accounts = filepath.Join(d.dir, "accounts")
	d.state = filepath.Join(d.dir, "state")
	if err := os.Mkdir(d.accounts, 0o750); err != nil {
		t.Fatal(err)
	}
	for id, content := range accounts {
		write(t, filepath.Join(d.accounts, id+".json"), content)
	}
	head := "listen: \"" + listen + "\"\ndata_dir: \"" + d.dir + "\"\n"
	if mode == stateInMemory || mode == stateBoth {
		head += "allow_memory_only_state: true\n"
	}
	if mode == stateInFile || mode == stateBoth {
		if err := os.Mkdir(d.state, 0o750); err != nil {
			t.Fatal(err)
		}
		plugins += "  - id: file\n    config:\n      dir: \"" + d.state + "\"\n"
	}
	write(t, d.config, head+"plugins:\n"+plugins)
	return d
}

func accountFile(baseURL string) string { return accountFileKey(baseURL, upstreamKey) }

func accountFileKey(baseURL, credential string) string {
	return `{"adapter":"openai-compat","models":["test-model"],"credential":"` + credential +
		`","settings":{"base_url":"` + baseURL + `/v1"}}`
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func dials(addr string) bool {
	c, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return false
	}
	return c.Close() == nil
}

func upstream(t *testing.T, hold <-chan struct{}) (u *httptest.Server, auths <-chan string) {
	t.Helper()
	return limitingUpstream(t, hold, nil)
}

func limitingUpstream(t *testing.T, hold <-chan struct{}, limited func(auth string) bool) (u *httptest.Server, auths <-chan string) {
	t.Helper()
	ch := make(chan string, 8)
	u = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			if _, err := io.WriteString(w, emptyModelList); err != nil {
				return
			}
			return
		}
		auth := r.Header.Get("Authorization")
		ch <- auth
		if hold != nil {
			<-hold
		}
		w.Header().Set("Content-Type", "application/json")
		body := chatReply
		if limited != nil && limited(auth) {
			w.Header().Set("Retry-After", limitFor)
			w.WriteHeader(http.StatusTooManyRequests)
			body = limitedReply
		}
		if _, err := io.WriteString(w, body); err != nil {
			return
		}
	}))
	t.Cleanup(u.Close)
	return u, ch
}

func postChat(addr string) (status int, body string, err error) {
	return postChatAs(addr, callerKey)
}

func postChatAs(addr, key string) (status int, body string, err error) {
	return postBodyAs(addr, key, chatRequest)
}

func postBodyAs(addr, key, reqBody string) (status int, body string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/v1/chat/completions", strings.NewReader(reqBody))
	if err != nil {
		return 0, "", err //nolint:wrapcheck
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err //nolint:wrapcheck
	}
	defer resp.Body.Close() //nolint:errcheck
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

type running struct {
	logs    *logBuf
	done    chan error
	stopped chan struct{}
	cancel  context.CancelFunc
	code    int
}

func waitStopped(t *testing.T, r *running) {
	t.Helper()
	r.cancel()
	select {
	case <-r.stopped:
	case <-time.After(10 * time.Second):
		t.Errorf("run did not stop in 10s\nlog: %s", r.logs)
	}
}

func start(t *testing.T, config string) *running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{logs: &logBuf{}, done: make(chan error, 1), stopped: make(chan struct{}), cancel: cancel}
	log := r.logs.logger()
	go func() {
		defer close(r.stopped)
		r.done <- run(ctx, config, log, io.Discard)
	}()
	t.Cleanup(func() { waitStopped(t, r) })
	return r
}

func restoreDefaultLogger(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
}

func startCLI(t *testing.T, config string) *running {
	t.Helper()
	restoreDefaultLogger(t)
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{logs: &logBuf{}, done: make(chan error, 1), stopped: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(r.stopped)
		r.code = cli(ctx, []string{"serve", "-config", config}, io.Discard, r.logs)
		var err error
		if r.code != 0 {
			err = fmt.Errorf("exit status %d", r.code)
		}
		r.done <- err
	}()
	t.Cleanup(func() { waitStopped(t, r) })
	return r
}

func (r *running) started(t *testing.T) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		line := r.logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "godwit started" })
		if line != "" {
			return gjson.Get(line, "addr").Str
		}
		select {
		case err := <-r.done:
			t.Fatalf("run returned before it started: %v\nlog: %s", err, r.logs)
		case <-deadline:
			t.Fatalf("no start-up record in 5 seconds\nlog: %s", r.logs)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (r *running) stop(t *testing.T, limit time.Duration) error {
	t.Helper()
	r.cancel()
	return r.wait(t, limit)
}

func (r *running) wait(t *testing.T, limit time.Duration) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(limit):
		t.Fatalf("run did not return in %v\nlog: %s", limit, r.logs)
		return nil
	}
}

func TestRunServesAChatCallAndStops(t *testing.T) {
	u, auths := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a1": accountFile(u.URL)})
	r := start(t, d.config)
	addr := r.started(t)

	status, body, err := postChat(addr)
	if err != nil {
		t.Fatalf("Chat call: %v", err)
	}
	if status != http.StatusOK || !strings.Contains(body, `"content":"ok"`) {
		t.Fatalf("Chat call got %d %s, want 200 with the reply", status, body)
	}
	if got := <-auths; got != "Bearer "+upstreamKey {
		t.Errorf("the upstream got Authorization %q, want the account's key as a bearer token", got)
	}
	if err := r.stop(t, 3*time.Second); err != nil {
		t.Errorf("run returned %v after a stop, want nil", err)
	}
}

func TestRunStartupLog(t *testing.T) {
	u, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"b": accountFile(u.URL), "a": accountFile(u.URL)})
	r := start(t, d.config)
	addr := r.started(t)
	if status, _, err := postChat(addr); err != nil || status != http.StatusOK {
		t.Fatalf("Chat call: %d, %v", status, err)
	}
	if err := r.stop(t, 3*time.Second); err != nil {
		t.Fatal(err)
	}

	line := r.logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "godwit started" })
	for field, want := range map[string]string{
		"level":    "INFO",
		"plugins":  `["openai-chat","static-keys","chat","openai-compat"]`,
		"accounts": `["a","b"]`,
		"config":   d.config,
		"data_dir": d.dir,
		"version":  "dev",
	} {
		got := gjson.Get(line, field)
		if got.Raw != want && got.Str != want {
			t.Errorf("start-up record %s is %s, want %s", field, got.Raw, want)
		}
	}
	for _, key := range []string{callerKey, upstreamKey} {
		if n := strings.Count(r.logs.String(), key); n != 0 {
			t.Errorf("a key is in the log %d times, want 0", n)
		}
	}
}

func TestRunRefusesToStart(t *testing.T) {
	const keysEmpty = "  - id: static-keys\n    config:\n      keys: []\n"
	badIngress := "  - id: openai-chat\n    config:\n      bogus: 1\n"

	tests := []struct {
		name     string
		plugins  string
		accounts string
		want     []string
	}{
		{
			"misspelled plugin ID", pluginIngress + pluginAuth + "  - id: chatt\n" + pluginAdapter, accountFile("http://upstream.test"),
			[]string{"%CONFIG%", `"chatt"`},
		},
		{
			"plugin failed to enable", pluginIngress + keysEmpty + pluginKind + pluginAdapter, accountFile("http://upstream.test"),
			[]string{"%CONFIG%", `plugin "static-keys" is failed`, "keys is empty; list at least one caller key"},
		},
		{
			"plugin config with an unknown field",
			pluginIngress + "  - id: static-keys\n    config:\n      keys:\n        - id: lab\n          key: " + callerKey +
				"\n      extra: " + extraValue + "\n" + pluginKind + pluginAdapter,
			accountFile("http://upstream.test"),
			[]string{"%CONFIG%", `plugin "static-keys" is failed`, "an unknown field (its name is not shown"},
		},
		{
			"two plugins failed to enable", badIngress + keysEmpty + pluginKind + pluginAdapter, accountFile("http://upstream.test"),
			[]string{`plugin "openai-chat" is failed`, `plugin "static-keys" is failed`},
		},
		{
			"no auth plugin", pluginIngress + pluginKind + pluginAdapter, accountFile("http://upstream.test"),
			[]string{"no auth plugin"},
		},
		{
			"invalid account JSON", allPlugins, `{"adapter":`,
			[]string{"load accounts", "%ACCOUNTS%/glm.json"},
		},
		{
			"empty account file", allPlugins, "",
			[]string{"load accounts", "%ACCOUNTS%/glm.json", "empty"},
		},
		{
			"account settings without base_url", allPlugins,
			`{"adapter":"openai-compat","models":["test-model"],"credential":"` + upstreamKey + `","settings":{}}`,
			[]string{"%ACCOUNTS%/glm.json", "base_url"},
		},
		{
			"account adapter not in the list", allPlugins,
			`{"adapter":"nowhere","models":["test-model"],"credential":"` + upstreamKey + `","settings":{"base_url":"http://upstream.test"}}`,
			[]string{"%ACCOUNTS%/glm.json", `"nowhere"`},
		},
		{
			"template account with a credential", allPlugins,
			`{"adapter":"openai-compat","models":["test-model"],"template":true,"credential":"` + upstreamKey +
				`","settings":{"base_url":"http://upstream.test"}}`,
			[]string{"%ACCOUNTS%/glm.json", "template account must not carry a credential"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr := freeAddr(t)
			d := deploy(t, addr, tt.plugins, map[string]string{"glm": tt.accounts})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			logs := &logBuf{}
			err := run(ctx, d.config, logs.logger(), io.Discard)
			if err == nil {
				t.Fatal("run returned nil, want an error")
			}
			if logs.find(func(l string) bool { return gjson.Get(l, "msg").Str == "godwit started" }) != "" {
				t.Error("run logged that it started, then returned an error")
			}
			for _, w := range tt.want {
				w = strings.NewReplacer("%CONFIG%", d.config, "%ACCOUNTS%", d.accounts).Replace(w)
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			for _, secret := range []string{callerKey, upstreamKey, extraValue} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error holds %q: %q", secret, err)
				}
			}
			if dials(addr) {
				t.Errorf("%s is listened on after run refused to start", addr)
			}
		})
	}
}

func TestRunRefusesAnAddressInUse(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close() //nolint:errcheck
	d := deploy(t, taken.Addr().String(), allPlugins, map[string]string{"a1": accountFile("http://upstream.test")})

	stopped, stop := context.WithCancel(context.Background())
	stop()
	for name, ctx := range map[string]context.Context{"no stop": context.Background(), "stopped": stopped} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			err := run(ctx, d.config, (&logBuf{}).logger(), io.Discard)
			if err == nil {
				t.Fatal("run returned nil, want an error")
			}
			for _, w := range []string{d.config, taken.Addr().String(), "address already in use"} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
}

func TestRunStoppedBeforeListening(t *testing.T) {
	d := deploy(t, "localhost:0", allPlugins, map[string]string{"a1": accountFile("http://upstream.test")})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logs := &logBuf{}
	if err := run(ctx, d.config, logs.logger(), io.Discard); err != nil {
		t.Errorf("run returned %v, want nil", err)
	}
	if logs.find(func(l string) bool { return strings.Contains(gjson.Get(l, "msg").Str, "stopped before") }) == "" {
		t.Errorf("no record that the stop came before the server started\nlog: %s", logs)
	}
}

func TestNewServerTimeouts(t *testing.T) {
	srv := newServer(http.NotFoundHandler(), (&logBuf{}).logger())
	if srv.ReadHeaderTimeout != 30*time.Second {
		t.Errorf("ReadHeaderTimeout is %v, want 30s", srv.ReadHeaderTimeout)
	}
	if srv.IdleTimeout != 5*time.Minute {
		t.Errorf("IdleTimeout is %v, want 5m", srv.IdleTimeout)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Errorf("ReadTimeout %v and WriteTimeout %v, want both 0", srv.ReadTimeout, srv.WriteTimeout)
	}
}

func TestRunStopWithARequestInFlight(t *testing.T) {
	resetGate(t)

	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	u, arrived := upstream(t, release)

	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: gated\n", map[string]string{"a1": accountFile(u.URL)}, stateNone)
	setShutdownWait(t, d, "1s")
	r := start(t, d.config)
	addr := r.started(t)
	clientDone := make(chan error, 1)
	go func() {
		_, _, err := postChat(addr)
		clientDone <- err
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream got no request")
	}

	began := time.Now()
	if err := r.stop(t, 4*time.Second); err != nil {
		t.Errorf("run returned %v after a stop, want nil", err)
	}
	if took := time.Since(began); took < 900*time.Millisecond {
		t.Errorf("run returned after %v with a request in flight, want about the 1s of shutdown_wait", took)
	}
	warned := r.records("WARN", "shutdown did not finish in time")
	if len(warned) != 1 || warned[0].Get("within_limit").Raw != "false" || warned[0].Get("shutdown_wait").Str != "1s" {
		t.Errorf("want one warning that the shutdown did not finish within 1s, got %v\nlog: %s", warned, r.logs)
	}
	if events := gateEvents(); !slices.Contains(events, "save") || slices.Contains(events, "dispose") {
		t.Errorf("the store saw %q, want the last save and no clean-up of the plugins", events)
	}
	if n := len(r.records("WARN", "the plugin runtime is not stopped")); n != 1 {
		t.Errorf("%d warnings that the plugin runtime is not stopped, want 1\nlog: %s", n, r.logs)
	}

	unblock()
	select {
	case err := <-clientDone:
		if err != nil {
			t.Errorf("the in-flight call ended with an error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the in-flight call never ended")
	}
}
