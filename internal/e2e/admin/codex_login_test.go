package admin_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	_ "github.com/iomgaa-ycz/godwit/plugins/translate/chatresponses"
)

func TestZeroAccountCodexDeviceLoginAndCall(t *testing.T) {
	var refreshes, sends atomic.Int32
	access, refresh := "test-only-login-access", "test-only-login-refresh"
	claims := `{"https://api.openai.com/auth":{"chatgpt_account_id":"test-account","chatgpt_plan_type":"plus"}}`
	id := "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".test"
	auth := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			_, _ = io.WriteString(w, `{"device_auth_id":"d","user_code":"ABCD","interval":1}`)
		case "/api/accounts/deviceauth/token":
			_, _ = io.WriteString(w, `{"authorization_code":"c","code_verifier":"v"}`)
		case "/oauth/token":
			if r.Header.Get("Content-Type") == "application/json" {
				refreshes.Add(1)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": id, "access_token": access, "refresh_token": refresh})
		default:
			t.Error("unexpected fake auth path")
			w.WriteHeader(404)
		}
	}))
	defer auth.Close()

	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	tlsConfig := auth.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tlsConfig.ServerName = "example.com"
	addr := auth.Listener.Addr().String()
	transport.TLSClientConfig = tlsConfig
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == "auth.openai.com:443" {
			address = addr
		}
		host, _, err := net.SplitHostPort(address)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() {
			return nil, errors.New("nonlocal test destination refused")
		}
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, address)
	}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = original; transport.CloseIdleConnections() }()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"models":[{"slug":"m","priority":1}]}`)
			return
		}
		sends.Add(1)
		if r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer "+access {
			t.Error("wrong fake model request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello!\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
	}))
	defer up.Close()
	w := newWorld(t, true)
	tokenDir := t.TempDir()
	put(t, w.path, w.source+fmt.Sprintf("  - id: codex\n    config:\n      dir: %q\n  - id: chat-responses\n", tokenDir))
	for _, result := range w.reload(t).Results {
		if result.Result != "applied" {
			t.Fatal("fake Codex plugin activation refused")
		}
	}
	w.management.ConfigureLogins(admin.LoginConfig{Factory: func(_ func() string) admin.LoginClient {
		return codexauth.NewClient(codexauth.WithBaseURL(auth.URL), codexauth.WithClock(time.Now, func(context.Context, time.Duration) error { return nil }))
	}, GlobalProxy: func() string { return "direct" }})
	body, _ := json.Marshal(map[string]any{"account": "login", "models": []string{"m"}, "proxy": "direct", "settings": map[string]string{"base_url": up.URL, "instructions": "empty"}})
	status, reply := w.request(t, "POST", "/admin/v1/codex/login/start", string(body), w.adminKey)
	var begun struct{ Session string }
	if status != 200 || json.Unmarshal([]byte(reply), &begun) != nil || begun.Session == "" {
		t.Fatal("local device start failed", status)
	}
	done := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		status, reply = w.request(t, "POST", "/admin/v1/codex/login/status", fmt.Sprintf(`{"session":%q}`, begun.Session), w.adminKey)
		var result struct{ Status, PlanType string }
		if status != 200 {
			t.Fatal("local device query failed", status)
		}
		if json.Unmarshal([]byte(reply), &result) != nil {
			t.Fatal("invalid login query")
		}
		if result.Status == "done" {
			done = true
			break
		}
		if result.Status == "failed" {
			t.Fatal("local login failed", reply)
		}
		time.Sleep(time.Millisecond)
	}
	if !done {
		t.Fatal("local login did not complete")
	}
	path := filepath.Join(w.dir, "accounts", "login.json")
	stored, _, err := config.ReadAccount(path)
	if err != nil || stored.Adapter != "codex" || len(w.eng.AdminAccounts(time.Now())) != 1 {
		t.Fatal("login account not written and applied")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("login file permissions")
	}
	status, reply = w.request(t, "POST", "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, w.callerKey)
	if status != 200 || !strings.Contains(reply, "Hello!") || sends.Load() != 1 || refreshes.Load() != 1 {
		t.Fatal("local login-to-call chain failed", status, sends.Load(), refreshes.Load())
	}
	for _, private := range []string{access, refresh, id, up.URL} {
		if strings.Contains(w.logs.String()+reply, private) {
			t.Fatal("private login data leaked")
		}
	}
}

type shutdownLoginClient struct {
	record  codexauth.Record
	stopped chan struct{}
}

func (*shutdownLoginClient) Start(context.Context, string) (codexauth.Device, error) {
	return codexauth.Device{VerificationURL: "https://example.test/device", UserCode: "CODE"}, nil
}

func (c *shutdownLoginClient) Complete(ctx context.Context, _ string, _ codexauth.Device) (codexauth.Record, string, error) {
	if c.stopped != nil {
		defer close(c.stopped)
		<-ctx.Done()
		return codexauth.Record{}, "", fmt.Errorf("test shutdown login: %w", ctx.Err())
	}
	return c.record, "plus", nil
}

func refuseNonLoopbackDials(t *testing.T) *atomic.Int32 {
	t.Helper()
	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	refused := &atomic.Int32{}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() {
			refused.Add(1)
			return nil, errors.New("nonlocal test destination refused")
		}
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, address)
	}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = original
		transport.CloseIdleConnections()
	})
	return refused
}

func TestLoginShutdownCancelsPendingAndStopsWritingWithRealWatcher(t *testing.T) {
	refuseNonLoopbackDials(t)
	w := newWorld(t, true)
	put(t, w.path, w.source+fmt.Sprintf("  - id: codex\n    config:\n      dir: %q\n", t.TempDir()))
	for _, result := range w.reload(t).Results {
		if result.Result != "applied" {
			t.Fatal("fake Codex activation refused")
		}
	}
	record, err := codexauth.ParseSeed([]byte(`{"tokens":{"id_token":"i","access_token":"a","refresh_token":"r"}}`))
	if err != nil {
		t.Fatal(err)
	}
	pendingStopped := make(chan struct{})
	clients := make(chan admin.LoginClient, 2)
	clients <- &shutdownLoginClient{stopped: pendingStopped}
	clients <- &shutdownLoginClient{record: record}
	w.management.ConfigureLogins(admin.LoginConfig{Factory: func(_ func() string) admin.LoginClient { return <-clients }, GlobalProxy: func() string { return "direct" }})
	start := func(account string) string {
		t.Helper()
		status, body := w.request(t, "POST", "/admin/v1/codex/login/start", fmt.Sprintf(`{"account":%q,"models":["m"],"proxy":"direct"}`, account), w.adminKey)
		var reply struct{ Session string }
		if status != 200 || json.Unmarshal([]byte(body), &reply) != nil || reply.Session == "" {
			t.Fatal("login start failed", status, body)
		}
		return reply.Session
	}
	state := func(id, wantStatus, wantError string) {
		t.Helper()
		status, body := w.request(t, "POST", "/admin/v1/codex/login/status", fmt.Sprintf(`{"session":%q}`, id), w.adminKey)
		var reply struct{ Status, Error string }
		if status != 200 || json.Unmarshal([]byte(body), &reply) != nil || reply.Status != wantStatus || reply.Error != wantError {
			t.Fatalf("want %s/%s, got %d %s", wantStatus, wantError, status, body)
		}
	}
	pending := start("pending")
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	callback := func() { close(entered); <-release }
	w.reloader.before.Store(&callback)
	writing := start("writing")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("writing did not reach catch-up boundary")
	}
	state(pending, "pending", "")
	state(writing, "writing", "")
	loginWorkers := func() int {
		stacks := make([]byte, 1<<20)
		n := runtime.Stack(stacks, true)
		if n == len(stacks) {
			t.Fatal("goroutine evidence truncated")
		}
		return strings.Count(string(stacks[:n]), "internal/admin.(*Handler).completeLogin(")
	}
	if workers := loginWorkers(); workers != 2 {
		t.Fatal("expected both pending and writing login workers before shutdown", workers)
	}
	began := time.Now()
	w.management.StopLogins()
	state(pending, "cancelled", "")
	state(writing, "writing", "")
	select {
	case <-pendingStopped:
	case <-time.After(time.Second):
		t.Fatal("pending authentication worker did not exit at shutdown")
	}
	stop, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := w.reloader.watch.StopWithin(stop); err != nil {
		t.Fatal("real watcher did not stop within shutdown budget", err)
	}
	unblock()

	for loginWorkers() != 0 {
		if time.Since(began) >= 3*time.Second {
			t.Fatal("login worker remained after real watcher shutdown")
		}
		time.Sleep(time.Millisecond)
	}
	state(pending, "cancelled", "")
	state(writing, "failed", "write_uncertain")
	w.management.Close()
	if elapsed := time.Since(began); elapsed >= 3*time.Second || elapsed >= w.reloader.watch.ShutdownWait() {
		t.Fatal("login shutdown exceeded existing shutdown budget", elapsed)
	}
}

func TestCodexRefreshCannotReachTheRealAuthHost(t *testing.T) {
	refused := refuseNonLoopbackDials(t)
	w := newWorld(t, true)
	put(t, w.path, w.source+fmt.Sprintf("  - id: codex\n    config:\n      dir: %q\n", t.TempDir()))
	for _, result := range w.reload(t).Results {
		if result.Result != "applied" {
			t.Fatal("fake Codex activation refused")
		}
	}
	record, err := codexauth.ParseSeed([]byte(`{"tokens":{"id_token":"i","access_token":"a","refresh_token":"r"}}`))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := record.AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	credential, err := json.Marshal(string(seed))
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(w.dir, "accounts", "writing.json"), fmt.Sprintf(`{"adapter":"codex","models":["m"],"proxy":"direct","credential":%s}`, credential))
	w.reload(t)
	status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"writing"}`, w.adminKey)
	if refused.Load() == 0 {
		t.Fatalf("the guarded transport was not exercised: the refresh answered %d %s", status, body)
	}
	if !strings.Contains(body, `"result":"failed"`) {
		t.Fatalf("the refresh did not fail although every nonlocal dial is refused: %d %s", status, body)
	}
}
