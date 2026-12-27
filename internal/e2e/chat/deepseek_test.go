package chat_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func TestDeepSeekEndToEnd(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			var denied, accepted atomic.Int32
			var available atomic.Bool
			up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth := r.Header.Get("Authorization")
				if auth == "Bearer deny-ph" {
					if r.URL.Path == "/v1/chat/completions" {
						denied.Add(1)
					}
					jsonReply(w, 401, `{"error":{"message":"Authentication Fails, local placeholder is invalid","type":"authentication_error","param":null,"code":"invalid_request_error"}}`)
					return
				}
				if auth != "Bearer bal-ph" {
					t.Error("wrong local credential")
					http.Error(w, "unexpected", 400)
					return
				}
				switch r.URL.Path {
				case "/v1/chat/completions":
					accepted.Add(1)
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						return
					}
					if gjson.GetBytes(body, "messages.0.reasoning_content").Str != " " || gjson.GetBytes(body, "max_tokens").Int() != 20 || gjson.GetBytes(body, "max_completion_tokens").Exists() || gjson.GetBytes(body, "tools.0.function.parameters.properties.x.pattern").Str != `\u0000` {
						jsonReply(w, 400, `{"error":{"message":"The reasoning_content in the thinking mode must be passed back to the API","type":"invalid_request_error"}}`)
						return
					}
					if streaming {
						sse(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"local answer"},"finish_reason":"stop"}]}`+"\n\n", "data: [DONE]\n\n")
					} else {
						jsonReply(w, 200, `{"choices":[{"index":0,"message":{"role":"assistant","content":"local answer"},"finish_reason":"stop"}]}`)
					}
				case "/user/balance":
					jsonReply(w, 200, fmt.Sprintf(`{"is_available":%t,"balance_infos":[{"currency":"USD","total_balance":"001.2300","granted_balance":"0","topped_up_balance":"1.2300"},{"currency":"CNY","total_balance":"2.50","granted_balance":"0.50","topped_up_balance":"2.00"}]}`, available.Load()))
				default:
					t.Error("unexpected endpoint")
					http.Error(w, "unexpected", 400)
				}
			}))
			defer up.Close()
			original := http.DefaultTransport
			transport := original.(*http.Transport).Clone()
			pool := x509.NewCertPool()
			pool.AddCert(up.Certificate())
			transport.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12}
			transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if address != "api.deepseek.com:443" {
					return nil, errors.New("nonlocal test dial refused")
				}
				return (&net.Dialer{}).DialContext(ctx, network, up.Listener.Addr().String())
			}
			http.DefaultTransport = transport
			defer func() { http.DefaultTransport = original; transport.CloseIdleConnections() }()
			const management = "local-management-placeholder-for-tests"
			t.Setenv("TEST_ADMIN", management)
			accounts := []account.Account{}
			for _, item := range []struct{ id, key string }{{"denied", "deny-ph"}, {"funded", "bal-ph"}} {
				accounts = append(accounts, account.Account{ID: item.id, Adapter: "openai-compat", Models: []string{model}, Proxy: "direct", Credential: contract.NewCredential([]byte(item.key)), Settings: json.RawMessage(`{"base_url":"https://api.deepseek.com/v1///","plan":"deepseek"}`)})
			}
			w := newWorld(t, options{admin: &config.Admin{SecretEnv: "TEST_ADMIN"}, accounts: accounts})
			queries := w.eng.StartQuotaQueries(t.Context())
			defer queries.Stop()
			body := fmt.Sprintf(`{"model":%q,"stream":%t,"max_completion_tokens":20,"messages":[{"role":"assistant","tool_calls":[{"id":"local-call","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"local-call","content":"local result"}],"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object","properties":{"x":{"type":"string","pattern":"\\0"}}}}}]}`, model, streaming)
			r := w.call(body)
			if r.status != 200 || !strings.Contains(string(r.body), "local answer") || denied.Load() != 1 || accepted.Load() != 1 {
				t.Fatalf("tool request or auth fallback failed: %d %s calls %d/%d", r.status, r.body, denied.Load(), accepted.Load())
			}
			state := w.eng.AccountState(time.Now())
			if len(state.Cooldowns) != 1 || state.Cooldowns[0].AccountID != "denied" || !state.Cooldowns[0].AuthFailure {
				t.Fatalf("auth failure did not cool account: %+v", state.Cooldowns)
			}
			deadline := time.Now().Add(5 * time.Second)
			for len(w.eng.AccountState(time.Now()).Quotas) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, w.srv.URL+"/admin/v1/accounts", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+management)
			res, err := w.srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(res.Body)
			if closeErr := res.Body.Close(); closeErr != nil {
				t.Error(closeErr)
			}
			if err != nil {
				t.Fatal(err)
			}
			funded := gjson.GetBytes(raw, "accounts.1.quota")
			if res.StatusCode != 200 || funded.Get("balances.0.currency").Str != "USD" || funded.Get("balances.0.total").Str != "001.2300" || funded.Get("balances.1.currency").Str != "CNY" || funded.Get("windows.0.name").Str != "balance" || funded.Get("windows.0.used_percent").Int() != 100 {
				t.Fatalf("account balance unavailable: %s", raw)
			}
			queries.Stop()

			available.Store(true)
			set, release := w.rt.Acquire()
			defer release()
			upstream, _ := set.Upstream("openai-compat")
			v := w.acct.QuotaAccounts()[1]
			sig, err := upstream.Impl.(contract.QuotaQuerier).QueryQuota(t.Context(), v.Account)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.acct.Quota(v.Account.ID, v.Generation, sig); err != nil {
				t.Fatal(err)
			}
			got := w.eng.AccountState(time.Now()).Quotas[0]
			if len(got.Windows) != 0 || !slices.Equal(got.Balances, sig.Balances) {
				t.Fatal("available snapshot lost balances or retained exhaustion", got)
			}
			if r := w.call(body); r.status != 200 || denied.Load() != 1 || accepted.Load() != 2 {
				t.Fatal("restored funded account unavailable", r.status)
			}
		})
	}
}
