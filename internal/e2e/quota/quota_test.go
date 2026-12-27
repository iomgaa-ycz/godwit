package quota_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

func TestQuotaFlowsIntoSmartAndStateRestore(t *testing.T) {
	var queries atomic.Int32
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/monitor/usage/quota/limit":
			queries.Add(1)
			used := 10
			if r.Header.Get("Authorization") == "quota-key-a" {
				used = 95
			}
			_, _ = fmt.Fprintf(w, `{"success":true,"data":{"limits":[{"unit":3,"number":5,"percentage":%d}]}}`, used)
		case "/api/coding/paas/v4/chat/completions":
			w.Header().Set("Content-Type", "application/json")
			label := "account-a"
			if r.Header.Get("Authorization") == "Bearer quota-key-b" {
				label = "account-b"
			}
			_, _ = fmt.Fprintf(w, `{"id":"local","model":"m","choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, label)
		default:
			http.Error(w, "unexpected test path", 400)
		}
	}))
	defer up.Close()
	original := http.DefaultTransport
	base := original.(*http.Transport).Clone()
	pool := x509.NewCertPool()
	pool.AddCert(up.Certificate())
	base.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12}
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "api.z.ai:443" {
			return nil, errors.New("nonlocal test dial refused")
		}
		return (&net.Dialer{}).DialContext(ctx, network, up.Listener.Addr().String())
	}
	http.DefaultTransport = base
	defer func() { http.DefaultTransport = original; base.CloseIdleConnections() }()
	dir := t.TempDir()
	settings := json.RawMessage(`{"base_url":"https://api.z.ai/api/coding/paas/v4","plan":"glm-coding"}`)
	accts := []account.Account{
		{ID: "a", Adapter: "openai-compat", Models: []string{"m", "only-a"}, Settings: settings, Credential: contract.NewCredential([]byte("quota-key-a"))},
		{ID: "b", Adapter: "openai-compat", Models: []string{"m", "only-b"}, Settings: settings, Credential: contract.NewCredential([]byte("quota-key-b"))},
	}
	build := func() (*engine.Engine, *account.Table, *persist.Saver, *pluginrt.Runtime) {
		log := slog.New(slog.NewJSONHandler(io.Discard, nil))
		guard := hook.NewGuard(log)
		rt, err := pluginrt.New(contract.Registered(), guard, log)
		if err != nil {
			t.Fatal(err)
		}
		fileConfig, err := json.Marshal(map[string]string{"dir": dir})
		if err != nil {
			t.Fatal(err)
		}
		entries := []pluginrt.Entry{{ID: "openai-chat"}, {ID: "static-keys", Config: json.RawMessage(`{"keys":[{"id":"local","key":"quota-caller"}]}`)}, {ID: "chat"}, {ID: "openai-compat"}, {ID: "smart"}, {ID: "file", Config: fileConfig}}
		if err := rt.Reconcile(entries); err != nil {
			t.Fatal(err)
		}
		table, err := account.New(accts)
		if err != nil {
			t.Fatal(err)
		}
		saver := persist.NewSaver(rt, table, guard, log)
		if _, err := saver.Restore(t.Context(), false, time.Now()); err != nil {
			t.Fatal(err)
		}
		eng, err := engine.New(rt, table, saver, guard, log, engine.Options{Proxy: "direct", Models: map[string]engine.ModelPolicy{"m": {Strategy: "smart", Affinity: engine.AffinityOff}}}, entries)
		if err != nil {
			t.Fatal(err)
		}
		return eng, table, saver, rt
	}
	eng, table, saver, rt := build()
	srv := httptest.NewServer(eng)
	defer srv.Close()
	saver.Start()
	q := eng.StartQuotaQueries(t.Context())
	defer q.Stop()
	defer func() {
		if err := rt.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	post := func(model string) string {
		body := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`
		r, err := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer quota-caller")
		r.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 {
			t.Fatalf("request failed: %s", b)
		}
		return string(b)
	}
	if queries.Load() != 0 {
		t.Fatal("query ran before any Send")
	}
	post("only-a")
	post("only-b")
	waitFor(t, func() bool { return len(eng.AccountState(time.Now()).Quotas) == 2 })
	if got := post("m"); !strings.Contains(got, "account-b") {
		t.Fatalf("smart did not choose account with quota left: %s", got)
	}

	before := table.Accounts()
	bad := before[0]
	bad.Settings = json.RawMessage(`{"base_url":"https://api.z.ai/api/paas/v4","plan":"glm-coding"}`)
	if err := eng.Reload(t.Context(), engine.PutAccount(bad)); err == nil {
		t.Fatal("bad coding path reloaded")
	}
	if !reflect.DeepEqual(before, table.Accounts()) {
		t.Fatal("rejected reload changed configuration")
	}
	path := filepath.Join(dir, "state.json")
	waitFor(t, func() bool {
		b, err := os.ReadFile(path) //nolint:gosec
		return err == nil && strings.Contains(string(b), `"used":95`) && strings.Contains(string(b), `"used":10`)
	})
	q.Stop()
	if err := saver.Final(); err != nil {
		t.Fatal(err)
	}
	if err := rt.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	eng2, _, saver2, rt2 := build()
	defer func() {
		if err := saver2.Final(); err != nil {
			t.Error(err)
		}
		if err := rt2.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	if got := eng2.AccountState(time.Now()).Quotas; len(got) != 2 || got[0].Windows[0].Used != 95 || got[1].Windows[0].Used != 10 {
		t.Fatalf("restored readings %+v", got)
	}
	if queries.Load() != 2 {
		t.Fatalf("unneeded quota requests: %d", queries.Load())
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected quota state was not observed within five seconds")
}
