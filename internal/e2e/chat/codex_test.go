package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	_ "github.com/iomgaa-ycz/godwit/plugins/strategy/smart"
	"github.com/iomgaa-ycz/godwit/plugins/translate/chatresponses"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
	"github.com/tidwall/gjson"
)

const codexText = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"codex-e2e\",\"model\":\"gpt-test\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello!\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":23,\"output_tokens\":9,\"input_tokens_details\":{\"cached_tokens\":7,\"cache_write_tokens\":5}}}}\n\n"

func codexOptions(t *testing.T, dir string, accts ...account.Account) options {
	t.Helper()
	cfg, err := json.Marshal(map[string]string{"dir": dir})
	if err != nil {
		t.Fatal(err)
	}
	return options{accounts: accts, enabled: []string{chatresponses.ID, codex.ID}, pluginConfig: map[string]json.RawMessage{codex.ID: cfg}}
}

func codexAccount(t *testing.T, dir, base string, persist bool) account.Account {
	t.Helper()
	cred := func(s string) contract.Credential { return contract.NewCredential([]byte(s + "-" + t.Name())) }
	rec := codexauth.Record{AccessToken: cred("access-e2e"), RefreshToken: cred("refresh-e2e"), IDToken: cred("id-e2e"), LastRefresh: time.Now().UTC(), AccountID: "chatgpt-test"}
	seed, err := rec.AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	if persist {
		if err := os.WriteFile(filepath.Join(dir, codexauth.Fingerprint(seed)+".token"), seed, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := json.Marshal(map[string]string{"base_url": base, "instructions": "empty"})
	return account.Account{ID: "codex-a", Adapter: codex.ID, Models: []string{model}, UpstreamNames: map[string]string{model: "gpt-test"}, Credential: contract.NewCredential(seed), Settings: cfg, Proxy: "direct"}
}

func codexServer(t *testing.T, fn func(http.ResponseWriter, *http.Request, int32)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	n := new(atomic.Int32)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fn(w, r, n.Add(1)) }))
	t.Cleanup(s.Close)
	return s, n
}

func codexReload(t *testing.T, w *world, o options) error {
	t.Helper()
	es := []pluginrt.Entry{{ID: "openai-chat"}, {ID: "static-keys", Config: []byte(authConfig)}, {ID: "chat"}, {ID: "openai-compat"}, {ID: meterID}, {ID: obsID}}
	for _, id := range o.enabled {
		es = append(es, pluginrt.Entry{ID: id, Config: o.pluginConfig[id]})
	}
	o.eng.AllowMemoryOnlyState = true
	return w.eng.Reload(context.Background(), engine.ReplaceConfig(es, o.eng)) //nolint:wrapcheck
}

func TestCodexChatStreamAndWhole(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(map[bool]string{true: "stream", false: "whole"}[streaming], func(t *testing.T) {
			dir := t.TempDir()
			s, n := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
				if r.URL.Path != "/responses" || r.Header.Get("originator") != "codex_cli_rs" {
					t.Error("identity")
				}
				sse(w, codexText)
			})
			a := codexAccount(t, dir, s.URL, true)
			w := newWorld(t, codexOptions(t, dir, a))
			got := w.call(request(streaming, `,"stream_options":{"include_usage":true}`))
			if got.status != 200 || n.Load() != 1 {
				t.Fatal("Codex call failed", got.status, n.Load(), w.logs.String())
			}
			if streaming {
				if !strings.Contains(string(got.body), `"content":"Hello!"`) || !strings.HasSuffix(string(got.body), "data: [DONE]\n\n") {
					t.Fatal("missing Chat SSE")
				}
			} else if gjson.GetBytes(got.body, "choices.0.message.content").String() != "Hello!" || gjson.GetBytes(got.body, "usage.prompt_tokens").Int() != 23 {
				t.Fatal("whole Chat result")
			}
			wantTokens(t, w.settledOnce(), tokens{in: 11, out: 9, cacheRead: 7, cacheWrite: 5})
			w.wantFailures()
			serialized, _ := json.Marshal(w.acct.Snapshot(time.Now()))
			for _, mark := range []string{"access-e2e-", "refresh-e2e-", "id-e2e-"} {
				if strings.Contains(string(serialized)+w.logs.String()+string(got.body), mark) {
					t.Fatal("credential escaped")
				}
			}
		})
	}
}

func TestCodexStreamEmptyReplyReasksSameAttempt(t *testing.T) {
	dir := t.TempDir()
	s, n := codexServer(t, func(w http.ResponseWriter, _ *http.Request, n int32) {
		if n == 1 {
			sse(w, "data: {\"type\":\"response.completed\"}\n\n")
			return
		}
		sse(w, codexText)
	})
	w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
	got := w.call(request(true, ""))
	if got.status != 200 || n.Load() != 2 || !strings.Contains(string(got.body), `"content":"Hello!"`) {
		t.Fatal(got.status, n.Load(), w.logs.String())
	}
	attempts := 0
	for _, r := range w.records() {
		if r.Kind == contract.RecordAttempt {
			attempts++
		}
	}
	if attempts != 1 {
		t.Fatal("empty reask consumed another attempt", attempts)
	}
	w.wantFailures()
}

func TestCodexHeaderQuotaSmartAndAtomicRejection(t *testing.T) {
	dir := t.TempDir()
	var invalid atomic.Bool
	first, n1 := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) {
		w.Header().Set("x-codex-primary-used-percent", "95")
		w.Header().Set("x-codex-primary-window-minutes", "300")
		w.Header().Set("x-codex-primary-reset-after-seconds", "3600")
		if invalid.Load() {
			w.Header().Set("x-codex-secondary-window-minutes", "10080")
		}
		sse(w, codexText)
	})
	second, n2 := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) { sse(w, codexText) })
	a := codexAccount(t, dir, first.URL, true)
	b := a
	b.ID = "codex-b"
	b.Settings = json.RawMessage(`{"base_url":"` + second.URL + `","instructions":"empty"}`)
	o := codexOptions(t, dir, a, b)
	o.enabled = append(o.enabled, "smart")
	o.eng.Models = map[string]engine.ModelPolicy{model: {Strategy: "smart"}}
	w := newWorld(t, o)
	if got := w.call(request(false, "")); got.status != 200 || n1.Load() != 1 {
		t.Fatal("initial selection")
	}
	if got := w.call(request(false, "")); got.status != 200 || n2.Load() != 1 || n1.Load() != 1 {
		t.Fatal("smart did not avoid 95 percent account")
	}

	before := w.acct.Snapshot(time.Now()).Quotas
	if err := w.eng.Reload(context.Background(), engine.RemoveAccount(b.ID)); err != nil {
		t.Fatal(err)
	}
	invalid.Store(true)
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal("invalid quota should not reject answer")
	}
	after := w.acct.Snapshot(time.Now()).Quotas
	if !reflect.DeepEqual(before, after) {
		t.Fatal("invalid partial quota changed windows")
	}
	w.wantFailures()
}

func TestCodexAccountAndDirectoryReload(t *testing.T) {
	dir := t.TempDir()
	s, _ := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) { sse(w, codexText) })
	a := codexAccount(t, dir, s.URL, true)
	o := codexOptions(t, dir, a)
	w := newWorld(t, o)
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal(got.status)
	}
	bad := a
	bad.Settings = []byte(`{"instructions":null}`)
	if err := w.eng.Reload(context.Background(), engine.PutAccount(bad)); err == nil {
		t.Fatal("bad settings reload accepted")
	}
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal("old account settings lost")
	}
	next := t.TempDir()
	newOpts := codexOptions(t, next, a)
	if err := codexReload(t, w, newOpts); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(next, codexauth.Fingerprint(a.Credential.Reveal())+".token")
	if _, err := os.Stat(path); err != nil {
		t.Fatal("record not copied", err)
	}
	missing := codexOptions(t, filepath.Join(t.TempDir(), "missing"), a)
	if err := codexReload(t, w, missing); err == nil {
		t.Fatal("missing directory reload accepted")
	}
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal("directory failure lost previous config")
	}
	w.wantFailures()
}

func fakeCodexAuth(t *testing.T, fn http.HandlerFunc) *atomic.Int32 {
	t.Helper()
	calls := new(atomic.Int32)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/oauth/token" {
			t.Error("unexpected auth path")
		}
		fn(w, r)
	}))
	t.Cleanup(s.Close)
	old := http.DefaultTransport
	tr := s.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = tr.TLSClientConfig.Clone()
	tr.TLSClientConfig.ServerName = "example.com"
	dial := (&net.Dialer{}).DialContext
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "auth.openai.com:443" {
			addr = s.Listener.Addr().String()
		} else {
			host, _, err := net.SplitHostPort(addr)
			if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
				return nil, errors.New("test forbids external dialing")
			}
		}
		return dial(ctx, network, addr)
	}
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = old; tr.CloseIdleConnections() })
	return calls
}

func TestCodexRealStoreSharedSeedAndSettings(t *testing.T) {
	authCalls := fakeCodexAuth(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"rotated-access-e2e","refresh_token":"rotated-refresh-e2e"}`)
	})
	dir := t.TempDir()
	var seenEmpty, seenOfficial atomic.Int32
	s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if r.Header.Get("Authorization") != "Bearer rotated-access-e2e" {
			t.Error("not rotated")
		}
		if gjson.GetBytes(body, "instructions").String() == "" {
			seenEmpty.Add(1)
		} else {
			seenOfficial.Add(1)
		}
		sse(w, codexText)
	})
	a := codexAccount(t, dir, s.URL, false)
	b := a
	b.ID = "codex-b"
	b.Settings = []byte(`{"base_url":"` + s.URL + `","instructions":"codex"}`)
	w := newWorld(t, codexOptions(t, dir, a, b))
	if w.call(request(false, "")).status != 200 {
		t.Fatal("first account")
	}
	if err := w.eng.Reload(context.Background(), engine.RemoveAccount(a.ID)); err != nil {
		t.Fatal(err)
	}
	if w.call(request(false, "")).status != 200 {
		t.Fatal("second account")
	}
	if authCalls.Load() != 1 || seenEmpty.Load() != 1 || seenOfficial.Load() != 1 {
		t.Fatal(authCalls.Load(), seenEmpty.Load(), seenOfficial.Load())
	}
	records, err := filepath.Glob(filepath.Join(dir, codexauth.Fingerprint(a.Credential.Reveal())+".token"))
	if err != nil || len(records) != 1 {
		t.Fatal("same seed did not share a record")
	}
	w.wantFailures()
}

func TestCodexRealStore401RecoveryAndPermanentLock(t *testing.T) {
	for _, permanent := range []bool{false, true} {
		t.Run(map[bool]string{true: "permanent", false: "recover"}[permanent], func(t *testing.T) {
			authCalls := fakeCodexAuth(t, func(w http.ResponseWriter, _ *http.Request) {
				if permanent {
					w.WriteHeader(400)
					_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
				} else {
					_, _ = io.WriteString(w, `{"access_token":"t-recovered"}`)
				}
			})
			dir := t.TempDir()
			s, n := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
				if r.Header.Get("Authorization") != "Bearer t-recovered" {
					w.WriteHeader(401)
					_, _ = io.WriteString(w, `{"error":{"message":"unauthorized"}}`)
					return
				}
				sse(w, codexText)
			})
			a := codexAccount(t, dir, s.URL, true)
			w := newWorld(t, codexOptions(t, dir, a))
			got := w.call(request(false, ""))
			if !permanent {
				if got.status != 200 || n.Load() != 2 || authCalls.Load() != 1 {
					t.Fatal(got.status, n.Load(), authCalls.Load())
				}
				w.wantFailures()
				return
			}
			if got.status == 200 || authCalls.Load() != 1 {
				t.Fatal("permanent refresh accepted")
			}
			before := n.Load()
			_ = w.call(request(false, ""))
			if n.Load() != before {
				t.Fatal("locked account sent again")
			}
			fresh := codexAccount(t, dir, s.URL, false)
			fresh.Credential = contract.NewCredential(append(fresh.Credential.Reveal(), ' '))
			if err := w.eng.Reload(context.Background(), engine.PutAccount(fresh)); err != nil {
				t.Fatal(err)
			}
			_ = w.call(request(false, ""))
			if authCalls.Load() != 2 {
				t.Fatal("new seed did not unlock")
			}
		})
	}
}
