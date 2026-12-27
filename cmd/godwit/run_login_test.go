package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

type pendingHostLogin struct{ stopped chan struct{} }

func (*pendingHostLogin) Start(context.Context, string) (codexauth.Device, error) {
	return codexauth.Device{VerificationURL: "https://example.test/device", UserCode: "CODE"}, nil
}

func (c *pendingHostLogin) Complete(ctx context.Context, _ string, _ codexauth.Device) (codexauth.Record, string, error) {
	<-ctx.Done()
	close(c.stopped)
	return codexauth.Record{}, "", fmt.Errorf("test login stopped: %w", ctx.Err())
}

func TestRunCancelsPendingLoginAtShutdown(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: codex\n    config:\n      dir: "+t.TempDir()+"\n", nil)
	t.Setenv("GODWIT_TEST_LOGIN_ADMIN", fakeAdminKey)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_LOGIN_ADMIN\n")
	client := &pendingHostLogin{stopped: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &running{logs: &logBuf{}, done: make(chan error, 1), cancel: cancel}
	go func() {
		r.done <- run(ctx, d.config, r.logs.logger(), admin.LoginConfig{Factory: func(_ func() string) admin.LoginClient { return client }, GlobalProxy: func() string { return "direct" }})
	}()
	addr := r.started(t)
	status, body, _ := zeroRequest(t, addr, "POST", "/admin/v1/codex/login/start", `{"account":"login-test","models":["m"]}`, fakeAdminKey)
	var reply struct{ Session string }
	if status != 200 || json.Unmarshal([]byte(body), &reply) != nil || reply.Session == "" {
		t.Fatalf("start %d %s", status, body)
	}
	if err := r.stop(t, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-client.stopped:
	case <-time.After(time.Second):
		t.Fatal("login polling worker did not exit")
	}
	records := r.logs.String()
	ended := strings.Index(records, `"msg":"management login ended"`)
	draining := strings.Index(records, `"msg":"shutting down:`)
	if ended < 0 || draining < 0 || ended > draining || !strings.Contains(records, `"status":"cancelled"`) {
		t.Fatalf("login was not cancelled as shutdown began: %s", records)
	}
}

func TestRunPromptFailureCancelsLoginAndReleasesAccount(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: codex\n    config:\n      dir: "+t.TempDir()+"\n", nil)
	t.Setenv("GODWIT_TEST_LOGIN_ADMIN", fakeAdminKey)
	t.Setenv("GODWIT_ADMIN_KEY", fakeAdminKey)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_LOGIN_ADMIN\n")
	clients := make(chan *pendingHostLogin, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &running{logs: &logBuf{}, done: make(chan error, 1), cancel: cancel}
	go func() {
		r.done <- run(ctx, d.config, r.logs.logger(), admin.LoginConfig{Factory: func(_ func() string) admin.LoginClient {
			client := &pendingHostLogin{stopped: make(chan struct{})}
			clients <- client
			return client
		}})
	}()
	addr := r.started(t)
	defer func() {
		if err := r.stop(t, 3*time.Second); err != nil {
			t.Error(err)
		}
	}()
	t.Setenv("GODWIT_URL", "http://"+addr)
	var out strings.Builder
	if code := cli(t.Context(), []string{"codex", "login", "prompt-test", "-models", "m"}, &out, &failingLoginPromptWriter{}); code != 1 || out.Len() != 0 {
		t.Fatal("prompt failure did not exit with failure", code)
	}
	client := <-clients
	select {
	case <-client.stopped:
	case <-time.After(time.Second):
		t.Fatal("prompt failure left authentication worker running")
	}
	if !strings.Contains(r.logs.String(), `"status":"cancelled"`) {
		t.Fatal("prompt failure did not cancel pending session")
	}
	if _, err := os.Stat(filepath.Join(d.accounts, "prompt-test.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled login wrote an account", err)
	}
	status, _, _ := zeroRequest(t, addr, "POST", "/admin/v1/codex/login/start", `{"account":"prompt-test","models":["m"]}`, fakeAdminKey)
	if status != 200 {
		t.Fatal("prompt failure did not release account reservation", status)
	}
}

type inheritedHostLogin struct {
	pendingHostLogin
	current func() string
	seen    chan string
}

func (c *inheritedHostLogin) Start(ctx context.Context, proxy string) (codexauth.Device, error) {
	if proxy == "" {
		proxy = c.current()
	}
	c.seen <- proxy
	return c.pendingHostLogin.Start(ctx, proxy)
}

func TestRunLoginUsesCurrentGlobalProxyAfterReload(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: codex\n    config:\n      dir: "+t.TempDir()+"\n", nil)
	t.Setenv("GODWIT_TEST_LOGIN_ADMIN", fakeAdminKey)
	source := readFile(t, d.config) + "admin:\n  secret_env: GODWIT_TEST_LOGIN_ADMIN\n"
	write(t, d.config, source+"proxy: http://old.test:3128\n")
	seen := make(chan string, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &running{logs: &logBuf{}, done: make(chan error, 1), cancel: cancel}
	go func() {
		r.done <- run(ctx, d.config, r.logs.logger(), admin.LoginConfig{Factory: func(current func() string) admin.LoginClient {
			return &inheritedHostLogin{pendingHostLogin: pendingHostLogin{stopped: make(chan struct{})}, current: current, seen: seen}
		}})
	}()
	addr := r.started(t)
	defer func() {
		if err := r.stop(t, 3*time.Second); err != nil {
			t.Error(err)
		}
	}()
	for i, proxy := range []string{"http://new.test:3128", "direct"} {
		write(t, d.config, source+"proxy: "+proxy+"\n")
		status, _, _ := zeroRequest(t, addr, "POST", "/admin/v1/reload", "{}", fakeAdminKey)
		if status != 200 {
			t.Fatal("reload failed", status)
		}
		status, _, _ = zeroRequest(t, addr, "POST", "/admin/v1/codex/login/start", fmt.Sprintf(`{"account":"login-%d","models":["m"]}`, i), fakeAdminKey)
		if status != 200 {
			t.Fatal("start failed", status)
		}
		if got := <-seen; got != proxy {
			t.Fatal("login used stale global proxy")
		}
	}
}

func TestRunStatusFailureCancelsLoginAndReleasesAccount(t *testing.T) {
	for _, mode := range []string{"http-500", "connection-closed", "body-truncated", "invalid-json", "wrong-session", "wrong-account"} {
		t.Run(mode, func(t *testing.T) {
			d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: codex\n    config:\n      dir: "+t.TempDir()+"\n", nil)
			t.Setenv("GODWIT_TEST_LOGIN_ADMIN", fakeAdminKey)
			t.Setenv("GODWIT_ADMIN_KEY", fakeAdminKey)
			write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_LOGIN_ADMIN\n")
			clients := make(chan *pendingHostLogin, 2)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := &running{logs: &logBuf{}, done: make(chan error, 1), cancel: cancel}
			go func() {
				r.done <- run(ctx, d.config, r.logs.logger(), admin.LoginConfig{Factory: func(_ func() string) admin.LoginClient {
					client := &pendingHostLogin{stopped: make(chan struct{})}
					clients <- client
					return client
				}})
			}()
			addr := r.started(t)
			defer func() {
				if err := r.stop(t, 3*time.Second); err != nil {
					t.Error(err)
				}
			}()
			target, err := url.Parse("http://" + addr)
			if err != nil {
				t.Fatal(err)
			}

			proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) { pr.SetURL(target) }}
			var queries, cancels atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.URL.Path {
				case "/admin/v1/codex/login/status":
					queries.Add(1)
					switch mode {
					case "http-500":
						w.WriteHeader(500)
						_, _ = io.WriteString(w, `{"error":{"code":"internal_error","message":"test gateway failure"}}`)
					case "connection-closed":
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						_ = conn.Close()
					case "body-truncated":
						w.Header().Set("Content-Length", "100")
						_, _ = io.WriteString(w, `{}`)
					case "invalid-json":
						_, _ = io.WriteString(w, `{`)
					case "wrong-session":
						_, _ = io.WriteString(w, `{"session":"other","account":"status-test","status":"pending"}`)
					case "wrong-account":
						var fields map[string]string
						if json.NewDecoder(req.Body).Decode(&fields) != nil {
							t.Error("decode session")
							return
						}
						_ = json.NewEncoder(w).Encode(map[string]string{"session": fields["session"], "account": "other", "status": "pending"})
					}
				case "/admin/v1/codex/login/cancel":
					cancels.Add(1)
					proxy.ServeHTTP(w, req)
				default:
					proxy.ServeHTTP(w, req)
				}
			}))
			defer gateway.Close()
			t.Setenv("GODWIT_URL", gateway.URL)
			var out, diagnostics strings.Builder
			code := cli(t.Context(), []string{"codex", "login", "status-test", "-models", "m"}, &out, &diagnostics)
			if (mode == "http-500" && code != 3) || (mode != "http-500" && code != 1) {
				t.Errorf("unexpected CLI exit %d", code)
			}
			if !strings.Contains(diagnostics.String(), "Open ") {
				t.Fatal("start did not produce instructions")
			}
			client := <-clients
			t.Logf("CLI exit=%d status_requests=%d cancel_requests=%d", code, queries.Load(), cancels.Load())
			if queries.Load() != 1 || cancels.Load() != 1 {
				t.Errorf("polling failure did not attempt exactly one cancellation: status=%d cancel=%d", queries.Load(), cancels.Load())
			}
			select {
			case <-client.stopped:
			case <-time.After(time.Second):
				t.Error("authentication worker still running after CLI failure")
			}
			if !strings.Contains(r.logs.String(), `"status":"cancelled"`) {
				t.Error("status failure did not cancel pending session")
			}
			if _, err := os.Stat(filepath.Join(d.accounts, "status-test.json")); !errors.Is(err, os.ErrNotExist) {
				t.Error("cancelled login wrote an account", err)
			}
			status, body, _ := zeroRequest(t, addr, "POST", "/admin/v1/codex/login/start", `{"account":"status-test","models":["m"]}`, fakeAdminKey)
			if status != 200 {
				var failure struct{ Error struct{ Code string } }
				_ = json.Unmarshal([]byte(body), &failure)
				t.Errorf("same-account retry after CLI failure: HTTP %d reason=%s; expected 200", status, failure.Error.Code)
			}
		})
	}
}
