package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

func reloginIDToken(account string) string {
	raw, _ := json.Marshal(map[string]any{"email": account + "@example.test", "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": account}})
	return "e30." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

func reloginAccountFile(upstream, account string) string {
	seed, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]string{"id_token": reloginIDToken(account), "access_token": "seed-access-" + fmt.Sprint(time.Now().UnixNano()), "refresh_token": "old-refresh-" + account}, "last_refresh": "2026-01-01T00:00:00Z"})
	file, _ := json.Marshal(map[string]any{"adapter": "codex", "models": []string{"m-" + account}, "credential": string(seed), "proxy": "direct", "settings": map[string]string{"base_url": upstream + "/" + account, "instructions": "empty"}})
	return string(file)
}

func renewedOnDisk(dir, accountFile string) bool {
	var account struct{ Credential string }
	_ = json.Unmarshal([]byte(accountFile), &account)
	raw, err := fs.ReadFile(os.DirFS(dir), codexauth.Fingerprint([]byte(account.Credential))+".token")
	return err == nil && strings.Contains(string(raw), "access-of-old-refresh-x")
}

func snapshotDir(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := fs.ReadFile(os.DirFS(dir), entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = sha256.Sum256(raw)
	}
	return out
}

type reloginWorld struct {
	addr, key  string
	authorized atomic.Bool
	identity   atomic.Value
	lockY      atomic.Bool
	failX      atomic.Bool
	gate       chan struct{}
	mu         sync.Mutex
	bearers    map[string][]string
}

func (w *reloginWorld) lastBearer(account string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	list := w.bearers[account]
	if len(list) == 0 {
		return ""
	}
	return list[len(list)-1]
}

func (w *reloginWorld) view(t *testing.T, id string) map[string]any {
	t.Helper()
	status, body, _ := zeroRequest(t, w.addr, "GET", "/admin/v1/accounts", "", w.key)
	var reply struct{ Accounts []map[string]any }
	if status != 200 || json.Unmarshal([]byte(body), &reply) != nil {
		t.Fatal("accounts", status, body)
	}
	for _, a := range reply.Accounts {
		if a["id"] == id {
			return a
		}
	}
	t.Fatal("account not loaded", id)
	return nil
}

func (w *reloginWorld) chat(t *testing.T, account string) int {
	t.Helper()
	status, _, err := postBodyAs(w.addr, callerKey, fmt.Sprintf(`{"model":"m-%s","messages":[{"role":"user","content":"hi"}]}`, account))
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func (w *reloginWorld) briefChat(t *testing.T, account string) (status int, retryAfter string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+w.addr+"/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":"m-%s","messages":[{"role":"user","content":"hi"}]}`, account)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+callerKey)
	req.Header.Set("X-Godwit-Deadline", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("Retry-After")
}

func (w *reloginWorld) start(t *testing.T, id, identity string) string {
	t.Helper()
	w.identity.Store(identity)
	status, body, _ := zeroRequest(t, w.addr, "POST", "/admin/v1/codex/login/relogin", fmt.Sprintf(`{"account":%q}`, id), w.key)
	var begun struct{ Session string }
	if status != 200 || json.Unmarshal([]byte(body), &begun) != nil {
		t.Fatal("relogin", status, body)
	}
	return begun.Session
}

func (w *reloginWorld) finish(t *testing.T, session string) (status, failure string) {
	t.Helper()
	w.authorized.Store(true)
	defer w.authorized.Store(false)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		_, body, _ := zeroRequest(t, w.addr, "POST", "/admin/v1/codex/login/status", fmt.Sprintf(`{"session":%q}`, session), w.key)
		var reply struct{ Status, Error string }
		if json.Unmarshal([]byte(body), &reply) != nil {
			t.Fatal("status", body)
		}
		if reply.Status != "pending" && reply.Status != "writing" {
			return reply.Status, reply.Error
		}
	}
	t.Fatal("login did not finish")
	return "", ""
}

func reloginServers(t *testing.T, w *reloginWorld) (auth, up *httptest.Server) {
	t.Helper()
	auth = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			_, _ = io.WriteString(rw, `{"device_auth_id":"d","user_code":"ABCD","interval":1}`)
		case "/api/accounts/deviceauth/token":
			if !w.authorized.Load() {
				rw.WriteHeader(403)
				return
			}
			_, _ = io.WriteString(rw, `{"authorization_code":"c","code_verifier":"v"}`)
		case "/oauth/token":
			if r.Header.Get("Content-Type") != "application/json" {
				id, _ := w.identity.Load().(string)
				_ = json.NewEncoder(rw).Encode(map[string]string{"id_token": reloginIDToken(id), "access_token": "new-access-" + id, "refresh_token": "new-refresh-" + id})
				return
			}
			var body struct {
				Refresh string `json:"refresh_token"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Refresh == "old-refresh-x" && w.gate != nil {
				select {
				case <-w.gate:
				case <-r.Context().Done():
					return
				}
			}
			if body.Refresh == "old-refresh-y" && w.lockY.Load() {
				rw.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(rw).Encode(map[string]string{"access_token": "access-of-" + body.Refresh, "refresh_token": body.Refresh})
		default:
			t.Error("unexpected fake authentication path")
			rw.WriteHeader(404)
		}
	}))
	t.Cleanup(auth.Close)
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
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			return nil, errors.New("nonlocal test destination refused")
		}
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, address)
	}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original; transport.CloseIdleConnections() })
	up = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		account := strings.Split(r.URL.Path, "/")[1]
		if strings.HasSuffix(r.URL.Path, "/models") {
			_, _ = io.WriteString(rw, `{"models":[{"slug":"m","priority":1}]}`)
			return
		}
		w.mu.Lock()
		w.bearers[account] = append(w.bearers[account], strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		w.mu.Unlock()
		if account == "x" && w.failX.Load() {
			rw.WriteHeader(500)
			return
		}
		rw.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(rw, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello!\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
	}))
	t.Cleanup(up.Close)
	return auth, up
}

func TestRunReloginServesOldCredentialAndThenRestoresAccountState(t *testing.T) {
	w := &reloginWorld{bearers: map[string][]string{}, gate: make(chan struct{})}
	release := sync.OnceFunc(func() { close(w.gate) })
	w.lockY.Store(true)
	auth, up := reloginServers(t, w)
	xFile := reloginAccountFile(up.URL, "x")
	tokens := t.TempDir()
	d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: codex\n    config:\n      dir: "+tokens+"\n  - id: chat-responses\n", map[string]string{"x": xFile, "y": reloginAccountFile(up.URL, "y")})
	t.Cleanup(release)
	adminYAML, key := adminConfig(t)
	w.key = key
	write(t, d.config, readFile(t, d.config)+adminYAML)
	login := admin.LoginConfig{Factory: func(func() string) admin.LoginClient {
		return codexauth.NewClient(codexauth.WithBaseURL(auth.URL), codexauth.WithClock(time.Now, func(context.Context, time.Duration) error { time.Sleep(time.Millisecond); return nil }))
	}, GlobalProxy: func() string { return "direct" }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &running{logs: &logBuf{}, done: make(chan error, 1), cancel: cancel}
	go func() { r.done <- run(ctx, d.config, r.logs.logger(), io.Discard, login) }()
	w.addr = r.started(t)
	defer func() {
		if err := r.stop(t, 3*time.Second); err != nil {
			t.Error(err)
		}
	}()

	defer release()
	defer func() {
		if t.Failed() {
			t.Log(r.logs.String())
		}
	}()
	session := w.start(t, "x", "x")
	if renewedOnDisk(tokens, xFile) {
		t.Fatal("renewal reached the token directory before the login session existed")
	}
	release()
	if status := w.chat(t, "x"); status != 200 || w.lastBearer("x") != "access-of-old-refresh-x" {
		t.Fatal("old credential did not serve during the login", status, w.lastBearer("x"))
	}
	if !renewedOnDisk(tokens, xFile) {
		t.Fatal("renewal during the login did not reach the token directory")
	}
	before := w.view(t, "x")["generation"].(float64)
	w.failX.Store(true)
	for i := 0; i < 20 && w.view(t, "x")["breaker"].(map[string]any)["state"] != "open"; i++ {
		w.briefChat(t, "x")
	}
	if status, after := w.briefChat(t, "x"); status != 503 || !slices.Contains([]string{"15", "16", "17"}, after) {
		t.Fatal("the only account is open and its probe is 15 seconds away", status, after)
	}
	if tripped := w.view(t, "x"); tripped["breaker"].(map[string]any)["state"] != "open" || tripped["callable"] != false {
		t.Fatal("breaker did not open", tripped)
	}
	if status, failure := w.finish(t, session); status != "done" {
		t.Fatal("login ended", status, failure)
	}
	after := w.view(t, "x")
	breaker := after["breaker"].(map[string]any)
	if after["generation"].(float64) != before+1 || breaker["state"] != "closed" || (breaker["health"] != nil && breaker["health"] != 1.0) || after["callable"] != true {
		t.Fatal("breaker did not restart with the new generation", after)
	}
	w.failX.Store(false)
	if status := w.chat(t, "x"); status != 200 || w.lastBearer("x") != "access-of-new-refresh-x" {
		t.Fatal("new credential not in use", status, w.lastBearer("x"))
	}

	if w.chat(t, "y") == 200 || w.view(t, "y")["credential_locked"] != true {
		t.Fatal("account was not locked by the refused renewal")
	}
	locked := w.view(t, "y")
	file := filepath.Join(d.accounts, "y.json")
	original, tokenState := readFile(t, file), snapshotDir(t, tokens)
	if status, failure := w.finish(t, w.start(t, "y", "someone-else")); status != "failed" || failure != "account_mismatch" {
		t.Fatal("other account was accepted", status, failure)
	}
	if got := readFile(t, file); got != original || !maps.Equal(snapshotDir(t, tokens), tokenState) || w.view(t, "y")["generation"] != locked["generation"] || w.view(t, "y")["credential_locked"] != true {
		t.Fatal("rejected login changed the account or the token directory")
	}
	if status, failure := w.finish(t, w.start(t, "y", "y")); status != "done" {
		t.Fatal("login ended", status, failure)
	}
	if unlocked := w.view(t, "y"); unlocked["credential_locked"] != false || unlocked["generation"].(float64) != locked["generation"].(float64)+1 {
		t.Fatal("lock was not released", unlocked)
	}
	if status := w.chat(t, "y"); status != 200 || w.lastBearer("y") != "access-of-new-refresh-y" {
		t.Fatal("account not served with the new credential", status)
	}
	if strings.Contains(r.logs.String(), "new-refresh") || strings.Contains(r.logs.String(), "new-access") {
		t.Fatal("new tokens escaped to the log")
	}
}
