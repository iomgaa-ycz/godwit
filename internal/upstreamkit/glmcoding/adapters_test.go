package glmcoding_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/typesafe"
)

func quotaAdapters(t *testing.T) map[string]contract.Upstream {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt, err := pluginrt.New(contract.Registered(), hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile([]pluginrt.Entry{{ID: "openai-compat"}, {ID: "anthropic"}, {ID: "typesafe"}}); err != nil {
		t.Fatal(err)
	}
	set, release := rt.Acquire()
	t.Cleanup(func() {
		release()
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	out := map[string]contract.Upstream{}
	for _, id := range []string{"openai-compat", "anthropic", "typesafe"} {
		u, ok := set.Upstream(id)
		if !ok {
			t.Fatal(id)
		}
		out[id] = u.Impl
	}
	return out
}

func TestAdaptersPlanValidation(t *testing.T) {
	for id, up := range quotaAdapters(t) {
		t.Run(id, func(t *testing.T) {
			path := "/api/coding/paas/v4"
			if id == "anthropic" {
				path = "/api/anthropic"
			}
			for _, plan := range []string{``, `,"plan":"glm-coding"`, `,"plan":""`, `,"plan":null`, `,"plan":42`, `,"plan":"other"`} {
				s, err := up.ParseAccount(json.RawMessage(`{"base_url":"https://open.bigmodel.cn` + path + `"` + plan + `}`))
				good := plan == "" || plan == `,"plan":"glm-coding"` && id != "typesafe"
				if (err == nil) != good {
					t.Fatalf("plan %s: %v", plan, err)
				}
				if good && id != "typesafe" {
					want := time.Duration(0)
					if plan != "" {
						want = time.Minute
					}
					if got := up.(contract.QuotaQuerier).QuotaInterval(contract.UpstreamAccount{Settings: s}); got != want {
						t.Fatalf("interval %v", got)
					}
				}
			}
			if id == "typesafe" {
				return
			}
			for _, base := range []string{"https://api.kimi.com/coding/v1", "https://api.kimi.ai/coding/v1", "https://api.kimi.com/coding/v1/"} {
				s, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + base + `","plan":"kimi-code"}`))
				if good := id == "openai-compat"; (err == nil) != good {
					t.Errorf("%s %s: %v", id, base, err)
				} else if good && up.(contract.QuotaQuerier).QuotaInterval(contract.UpstreamAccount{Settings: s}) != time.Minute {
					t.Errorf("%s %s: wrong interval", id, base)
				}
			}
			if _, err := up.ParseAccount(json.RawMessage(`{"base_url":"https://api.kimi.com/coding/v1","plan":"other"}`)); err == nil || !strings.Contains(err.Error(), "kimi-code") {
				t.Errorf("%s plan error %v does not name kimi-code", id, err)
			}
			for _, host := range []string{"https://open.bigmodel.cn", "https://api.z.ai", "http://api.z.ai", "https://api.z.ai:443", "https://relay.example", "https://api.z.ai.evil.example", "https://api.z.ai."} {
				_, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + host + path + `","plan":"glm-coding"}`))
				good := host == "https://open.bigmodel.cn" || host == "https://api.z.ai"
				if (err == nil) != good {
					t.Errorf("host %s: %v", host, err)
				}
				if _, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + host + path + `"}`)); err != nil {
					t.Errorf("unmarked host restricted: %v", err)
				}
			}
			paths := []string{path, path + "/", "/api/paas/v4", "/other"}
			if id == "anthropic" {
				paths = append(paths, path+"/v1", path+"/v1/messages", path+"/v1/messages/")
			}
			for _, p := range paths {
				_, err := up.ParseAccount(json.RawMessage(`{"base_url":"https://api.z.ai` + p + `","plan":"glm-coding"}`))
				good := strings.HasPrefix(p, path)
				if (err == nil) != good {
					t.Errorf("path %s: %v", p, err)
				}
				if !good && !strings.Contains(err.Error(), path) {
					t.Errorf("error lacks required path: %v", err)
				}
			}
		})
	}
}

func TestAdaptersQuotaRequestAndProxy(t *testing.T) {
	for _, tc := range []struct{ plan, host, chatPath, messagesPath, queryPath, authorization, response string }{
		{"deepseek", "api.deepseek.com", "/v1", "", "/user/balance", "Bearer local-quota-key", `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"0.00","granted_balance":"0.00","topped_up_balance":"0.00"}]}`},
		{"kimi-code", "api.kimi.com", "/coding/v1", "", "/coding/v1/usages", "Bearer local-quota-key", `{"usage":{"limit":"100","used":"25"},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"10","used":"5"}}]}`},
		{"glm-coding", "api.z.ai", "/api/coding/paas/v4", "/api/anthropic", "/api/monitor/usage/quota/limit", "local-quota-key", `{"success":true,"data":{"limits":[{"unit":3,"number":5,"percentage":95}]}}`},
		{"minimax-token", "api.minimax.cn", "/v1", "/anthropic", "/v1/token_plan/remains", "Bearer local-quota-key", `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_status":1,"current_interval_remaining_percent":5,"current_weekly_status":3}]}`},
		{"minimax-token", "api.minimaxi.com", "/v1", "/anthropic", "/v1/token_plan/remains", "Bearer local-quota-key", `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_status":1,"current_interval_remaining_percent":5,"current_weekly_status":3}]}`},
		{"minimax-token", "api.minimax.io", "/v1", "/anthropic", "/v1/token_plan/remains", "Bearer local-quota-key", `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_status":1,"current_interval_remaining_percent":5,"current_weekly_status":3}]}`},
	} {
		t.Run(tc.host, func(t *testing.T) {
			const key = "local-quota-key"
			var requests, connects atomic.Int32
			var status atomic.Int32
			status.Store(200)
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" || r.URL.Path != tc.queryPath || r.Header.Get("Authorization") != tc.authorization || r.Header.Get("Accept") != "application/json" {
					t.Errorf("wrong query: %s %s %v", r.Method, r.URL.Path, r.Header)
				}
				w.WriteHeader(int(status.Load()))
				if status.Load() != 200 {
					_, _ = io.WriteString(w, `{"error":"`+key+` local-proxy-user local-proxy-pass"}`)
					return
				}
				_, _ = io.WriteString(w, tc.response)
			}))
			defer upstream.Close()
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				connects.Add(1)
				if r.Method != http.MethodConnect || r.Host != tc.host+":443" {
					t.Errorf("unexpected proxy request %s %s", r.Method, r.Host)
					http.Error(w, "unexpected target", 400)
					return
				}
				remote, err := (&net.Dialer{}).DialContext(r.Context(), "tcp", upstream.Listener.Addr().String())
				if err != nil {
					http.Error(w, "dial failed", http.StatusBadGateway)
					return
				}
				local, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					_ = remote.Close()
					return
				}
				_, _ = io.WriteString(local, "HTTP/1.1 200 Connection Established\r\n\r\n")
				go func() { _, _ = io.Copy(remote, local); _ = remote.Close() }()
				_, _ = io.Copy(local, remote)
				_ = local.Close()
			}))
			defer proxy.Close()
			original := http.DefaultTransport
			base := original.(*http.Transport).Clone()
			pool := x509.NewCertPool()
			pool.AddCert(upstream.Certificate())
			base.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12}
			base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if address == tc.host+":443" {
					address = upstream.Listener.Addr().String()
				}
				if address != upstream.Listener.Addr().String() && address != proxy.Listener.Addr().String() {
					return nil, errors.New("nonlocal test dial refused")
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}
			http.DefaultTransport = base
			defer func() { http.DefaultTransport = original; base.CloseIdleConnections() }()
			adapters := quotaAdapters(t)
			for _, id := range []string{"openai-compat", "anthropic"} {
				if (tc.plan == "deepseek" || tc.plan == "kimi-code") && id == "anthropic" {
					continue
				}
				path := tc.chatPath
				if id == "anthropic" {
					path = tc.messagesPath
				}
				s, err := adapters[id].ParseAccount(json.RawMessage(`{"base_url":"https://` + tc.host + path + `","plan":"` + tc.plan + `"}`))
				if err != nil {
					t.Fatal(err)
				}
				p, err := url.Parse(proxy.URL)
				if err != nil {
					t.Fatal(err)
				}
				p.User = url.UserPassword("local-proxy-user", "local-proxy-pass")
				for _, route := range []string{"direct", p.String()} {
					acct := contract.UpstreamAccount{ID: id, Settings: s, Credential: contract.NewCredential([]byte(key)), Proxy: route}
					before := time.Now()
					q, err := adapters[id].(contract.QuotaQuerier).QueryQuota(t.Context(), acct)
					after := time.Now()
					if err != nil {
						t.Fatal(err)
					}
					wantUsed := float64(95)
					wantWindows := 1
					if tc.plan == "deepseek" {
						wantUsed = 100
						if !slices.Equal(q.Balances, []contract.QuotaBalance{{Currency: "CNY", Total: "0.00", Granted: "0.00", ToppedUp: "0.00"}}) {
							t.Fatal("missing balance", q)
						}
					}
					if tc.plan == "kimi-code" {
						wantUsed, wantWindows = 50, 2
					}
					if !q.Complete || q.ObservedAt.Before(before) || q.ObservedAt.After(after) || len(q.Windows) != wantWindows || q.Windows[0].Used != wantUsed {
						t.Fatalf("signal %+v", q)
					}
					status.Store(401)
					_, err = adapters[id].(contract.QuotaQuerier).QueryQuota(t.Context(), acct)
					if err == nil {
						t.Fatal("non-2xx accepted")
					}
					for _, secret := range []string{key, "local-proxy-user", "local-proxy-pass"} {
						if strings.Contains(err.Error(), secret) {
							t.Errorf("query error leaked %s", secret)
						}
					}
					status.Store(200)
				}
			}
			wantRequests, wantConnects := int32(8), int32(2)
			if tc.plan == "deepseek" || tc.plan == "kimi-code" {
				wantRequests, wantConnects = 4, 1
			}
			if requests.Load() != wantRequests || connects.Load() != wantConnects {
				t.Fatalf("requests %d CONNECTs %d", requests.Load(), connects.Load())
			}
		})
	}
}

func TestAdaptersZonedResetKeepsFallback(t *testing.T) {
	adapters := quotaAdapters(t)
	written := time.Now().UTC().Add(9 * time.Hour)
	for _, code := range []string{"1308", "1310"} {
		for _, stamp := range []string{written.Format("2006-01-02T15:04:05") + ".000Z", written.Format("2006-01-02 15:04:05") + ".123+02:00", written.Format("2006-01-02 15:04:05") + "\t+02:00", written.Format("2006-01-02 15:04:05") + "\nUTC+2,", written.Format("2006-01-02 15:04:05") + "\rGMT+2,", written.Format("2006-01-02 15:04:05") + "\fZ", written.Format("2006-01-02 15:04:05") + "\u00a0+02:00", written.Format("2006-01-02 15:04:05") + " (UTC+02:00)", written.Format("2006-01-02 15:04:05") + " (GMT+2)", written.Format("2006-01-02 15:04:05") + " EST", written.Format("2006-01-02 15:04:05") + " CST"} {
			for _, message := range []string{"Usage limit reached. Your limit will reset at " + stamp, "您的套餐额度已用尽。您的限额将在 " + stamp + " 重置"} {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(429)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
				}))
				for id, up := range adapters {
					if id == "typesafe" {
						continue
					}
					s, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + server.URL + `"}`))
					if err != nil {
						t.Fatal(err)
					}
					before := time.Now()
					_, err = up.Send(t.Context(), &contract.Call{}, &contract.Attempt{Target: contract.Target{Model: "m"}, Request: contract.AttemptRequest{Body: []byte(`{"model":"m","messages":[]}`)}}, contract.UpstreamAccount{ID: id, Settings: s, Credential: contract.NewCredential([]byte("local-error-key")), Proxy: "direct"})
					after := time.Now()
					var f *contract.Failure
					if !errors.As(err, &f) || f.Cooldown == nil || f.Cooldown.Until.Before(before.Add(15*time.Minute)) || f.Cooldown.Until.After(after.Add(15*time.Minute)) {
						t.Errorf("%s code %s stamp %q: zoned time changed fallback: %v", id, code, stamp, err)
					}
				}
				server.Close()
			}
		}
	}
}

func TestAdaptersUseBeijingResetTimes(t *testing.T) {
	for _, code := range []string{"1308", "1310"} {
		for _, chinese := range []bool{false, true} {
			reset := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
			stamp := reset.In(time.FixedZone("UTC+8", 8*3600)).Format("2006-01-02 15:04:05")
			message := "Usage limit reached. Your limit will reset at " + stamp
			if chinese {
				message = "您的套餐额度已用尽。您的限额将在 " + stamp + " 重置"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(429)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
			}))
			for id, up := range quotaAdapters(t) {
				if id == "typesafe" {
					continue
				}
				s, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + server.URL + `"}`))
				if err != nil {
					t.Fatal(err)
				}
				_, err = up.Send(t.Context(), &contract.Call{}, &contract.Attempt{Target: contract.Target{Model: "m"}, Request: contract.AttemptRequest{Body: []byte(`{"model":"m","messages":[]}`)}}, contract.UpstreamAccount{ID: id, Settings: s, Credential: contract.NewCredential([]byte("local-error-key")), Proxy: "direct"})
				var f *contract.Failure
				if !errors.As(err, &f) || f.Cooldown == nil || !f.Cooldown.Until.Equal(reset) {
					t.Errorf("%s code %s: wrong reset: %v", id, code, err)
				}
			}
			server.Close()
		}
	}
}

func TestMiniMaxPlanValidation(t *testing.T) {
	for id, up := range quotaAdapters(t) {
		if id == "typesafe" {
			if _, err := up.ParseAccount(json.RawMessage(`{"base_url":"https://api.minimax.io/v1","plan":"minimax-token"}`)); err == nil {
				t.Fatal("typesafe accepted plan")
			}
			continue
		}
		path := "/v1"
		if id == "anthropic" {
			path = "/anthropic"
		}
		for _, host := range []string{"https://api.minimax.cn", "https://api.minimaxi.com", "https://api.minimax.io", "http://api.minimax.cn", "http://api.minimax.io", "https://api.minimax.cn:443", "https://api.minimax.io:443", "https://api.minimax.cn.", "https://api.minimax.io.", "https://api.minimax.cn.evil.example", "https://api.minimax.io.evil.example", "https://www.minimax.cn", "https://minimax.cn", "https://local-user:local-secret@api.minimax.cn", "https://relay.example", "https://api.z.ai"} {
			for _, suffix := range []string{path, path + "/", path + "/v1", path + "/v1/messages/", "/wrong", path + "?x=1", path + "#fragment", "/%76%31"} {
				settings, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + host + suffix + `","plan":"minimax-token"}`))
				goodHost := host == "https://api.minimax.cn" || host == "https://api.minimaxi.com" || host == "https://api.minimax.io"
				goodPath := suffix == path || suffix == path+"/" || id == "anthropic" && (suffix == path+"/v1" || suffix == path+"/v1/messages/")
				if (err == nil) != (goodHost && goodPath) {
					t.Errorf("%s %s%s: %v", id, host, suffix, err)
				}
				if !goodHost && suffix == path && err != nil {
					if !strings.Contains(host, "@") {
						for _, want := range []string{"api.minimax.cn", "api.minimaxi.com", "api.minimax.io"} {
							if !strings.Contains(err.Error(), want) {
								t.Errorf("%s %s%s error %q missing host %s", id, host, suffix, err, want)
							}
						}
					}
					for _, secret := range []string{"local-user", "local-secret"} {
						if strings.Contains(err.Error(), secret) {
							t.Errorf("%s %s%s error leaked %s", id, host, suffix, secret)
						}
					}
				}
				if err == nil && up.(contract.QuotaQuerier).QuotaInterval(contract.UpstreamAccount{Settings: settings}) != time.Minute {
					t.Fatal("wrong interval")
				}
			}
		}
		for _, plan := range []string{`null`, `42`, `false`, `""`, `"other"`, `{}`, `[]`} {
			if _, err := up.ParseAccount(json.RawMessage(`{"base_url":"https://api.minimax.io` + path + `","plan":` + plan + `}`)); err == nil {
				t.Errorf("%s accepted plan %s", id, plan)
			}
		}
	}
}

func TestDeepSeekPlanValidation(t *testing.T) {
	for id, up := range quotaAdapters(t) {
		for _, host := range []string{"https://api.deepseek.com", "http://api.deepseek.com", "https://api.deepseek.com:443", "https://api.deepseek.com.", "https://api.deepseek.com.evil", "https://relay.example"} {
			for _, path := range []string{"/v1", "/v1/", "/v1///", "", "/beta", "/v1/messages", "/%76%31", "/v1?x=1", "/v1#fragment"} {
				settings, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + host + path + `","plan":"deepseek"}`))
				good := id == "openai-compat" && host == "https://api.deepseek.com" && (path == "/v1" || path == "/v1/" || path == "/v1///")
				if (err == nil) != good {
					t.Errorf("%s %s%s: %v", id, host, path, err)
				}
				if good && up.(contract.QuotaQuerier).QuotaInterval(contract.UpstreamAccount{Settings: settings}) != time.Minute {
					t.Fatal("wrong balance interval")
				}
			}
		}
	}
}
