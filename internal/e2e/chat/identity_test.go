package chat_test

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/tidwall/gjson"
)

func TestIdentityAccountOptInAndBYOKHTTP(t *testing.T) {
	for _, expose := range []bool{false, true} {
		t.Run(fmt.Sprint(expose), func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, 200, string(readSample(t, "glm_nonstream.json")))
			})
			w := worldOn(t, u, options{eng: engine.Options{ExposeAccountHeader: expose}})
			r := w.call(request(false, ""))
			want := ""
			if expose {
				want = "a1"
			}
			if r.status != 200 || r.header.Get("X-Godwit-Account") != want || r.header.Get("X-Godwit-Call-Id") == "" {
				t.Fatal(r.status, r.header)
			}
			for _, private := range []string{callerKey, upKey} {
				if strings.Contains(fmt.Sprint(r.header)+string(r.body), private) || w.logsHold(private) {
					t.Fatal("private value exposed")
				}
			}
		})
	}
	pool := newUpstream(t, func(http.ResponseWriter, *http.Request, []byte) { t.Error("BYOK used pool") })
	tpl := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, 200, string(readSample(t, "glm_nonstream.json")))
	})
	w := byokWorld(t, pool, tpl, func(o *options) { o.eng.ExposeAccountHeader = true })
	r := w.callHeaders(request(false, ""), byokHeaders())
	if r.status != 200 || r.header.Get("X-Godwit-Model") != model || r.header.Get("X-Godwit-Account") != "" {
		t.Fatal(r.status, r.header, string(r.body))
	}
}

func TestIdentityPrivateConfigHTTP(t *testing.T) {
	for _, expose := range []bool{false, true} {
		for _, status := range []int{http.StatusOK, http.StatusBadRequest} {
			t.Run(fmt.Sprintf("expose=%t/status=%d", expose, status), func(t *testing.T) {
				adminKey := rand.Text() + rand.Text()
				t.Setenv("GODWIT_IDENTITY_TEST_ADMIN", adminKey)

				proxy := newUpstream(t, func(rw http.ResponseWriter, r *http.Request, _ []byte) {
					if !r.URL.IsAbs() || r.URL.Host != "identity-upstream.invalid" || r.Header.Get("Authorization") != "Bearer "+upKey {
						t.Error("configured proxy did not receive the upstream request")
					}
					if r.Header.Get("X-Godwit-Admin-Secret") != "" {
						t.Error("management key reached the upstream")
					}
					body := body400
					if status == http.StatusOK {
						body = string(readSample(t, "glm_nonstream.json"))
					}
					jsonReply(rw, status, body)
				})
				dir := t.TempDir()
				path := filepath.Join(dir, "config.yaml")
				source := fmt.Sprintf("listen: 127.0.0.1:0\ndata_dir: %q\nproxy: %q\nexpose_account_header: %t\nadmin:\n  secret_env: GODWIT_IDENTITY_TEST_ADMIN\n", dir, proxy.srv.URL, expose)
				if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
				cfg, err := config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if cfg.Options.Proxy != proxy.srv.URL || cfg.Admin == nil {
					t.Fatal("proxy or management configuration was not loaded")
				}
				w := newWorld(t, options{
					admin: cfg.Admin, eng: cfg.Options,
					accounts: []account.Account{account1("a1", "http://identity-upstream.invalid/v1", upKey)},
				})

				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, w.srv.URL+"/admin/v1/accounts", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+adminKey)
				res, err := w.srv.Client().Do(req)
				if err != nil {
					t.Fatal("management request failed")
				}
				if err := res.Body.Close(); err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != http.StatusOK {
					t.Fatal("generated management key did not authenticate")
				}
				r := w.callHeaders(request(false, ""), map[string]string{
					"Authorization": "Bearer " + callerKey, "X-Godwit-Admin-Secret": adminKey,
				})
				wantAccount := ""
				if expose {
					wantAccount = "a1"
				}
				if r.status != status || proxy.count() != 1 || r.header.Get("X-Godwit-Call-Id") == "" || r.header.Get("X-Godwit-Account") != wantAccount {
					t.Fatal("identity or configured proxy behavior changed")
				}
				if status == http.StatusBadRequest && (r.header.Get("X-Godwit-Outcome") != "request_rejected" || !gjson.GetBytes(r.body, "error").IsObject()) {
					t.Fatal("expected an error response with identity headers")
				}
				w.finish()
				for _, private := range []string{callerKey, upKey, adminKey, proxy.srv.URL, strings.TrimPrefix(proxy.srv.URL, "http://")} {
					for surface, text := range map[string]string{"headers": fmt.Sprint(r.header), "body": string(r.body), "logs": w.logs.String()} {
						if strings.Contains(text, private) {
							t.Errorf("private value exposed in %s", surface)
						}
					}
				}
			})
		}
	}
}

func TestIdentityEarlyFailureAndGatewayReasonHTTP(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		jsonReply(w, 401, `{"error":{"message":"bad account"}}`)
	})
	w := worldOn(t, u, options{})
	r := w.callHeaders(request(false, ""), map[string]string{contract.HeaderDeadline: "invalid"})
	if r.status != 400 || r.header.Get("X-Godwit-Call-Id") == "" || r.header.Get("X-Godwit-Outcome") != "refused" || r.header.Get("X-Godwit-Policy") != "" || u.count() != 0 {
		t.Fatal(r.status, r.header)
	}
	r = w.call(request(false, ""))
	if r.status != 503 || r.header.Get("X-Godwit-Outcome") != "exhausted" || gjson.GetBytes(r.body, "error.code").String() != "no_sources" || gjson.GetBytes(r.body, "error.message").String() != "no account can serve this model now" {
		t.Fatal(r.status, r.header, string(r.body))
	}
	for _, name := range []string{"X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Account"} {
		if r.header.Get(name) != "" {
			t.Fatal(r.header)
		}
	}
}
