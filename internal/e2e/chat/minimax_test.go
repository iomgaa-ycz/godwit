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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func TestMiniMaxPlanEndToEnd(t *testing.T) {
	for _, host := range []string{"api.minimax.cn", "api.minimaxi.com"} {
		t.Run(host, func(t *testing.T) {
			runMiniMaxPlanEndToEnd(t, host)
		})
	}
}

func runMiniMaxPlanEndToEnd(t *testing.T, host string) {
	var reject atomic.Bool
	var calls, queries atomic.Int32
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-minimax-key" {
			t.Error("wrong authorization")
		}
		switch r.URL.Path {
		case "/v1/chat/completions":
			calls.Add(1)
			if reject.Load() {
				jsonReply(w, 200, `{"base_resp":{"status_code":1004,"status_msg":"login fail"}}`)
				return
			}
			jsonReply(w, 200, `{"choices":[{"index":0,"message":{"role":"assistant","name":"MiniMax AI","content":"<think>local thought</think>local answer"},"finish_reason":"stop"}],"base_resp":{"status_code":0,"status_msg":""}}`)
		case "/v1/token_plan/remains":
			queries.Add(1)
			jsonReply(w, 200, `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"video","current_interval_status":2,"current_weekly_status":2},{"model_name":"general","start_time":4102444800,"end_time":4102462800,"current_interval_status":1,"current_interval_remaining_percent":75,"current_weekly_status":2}]}`)
		default:
			t.Error("unexpected local endpoint")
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
		if address != host+":443" {
			return nil, errors.New("nonlocal test dial refused")
		}
		return (&net.Dialer{}).DialContext(ctx, network, up.Listener.Addr().String())
	}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = original; transport.CloseIdleConnections() }()
	const management = "local-minimax-management-placeholder"
	t.Setenv("TEST_ADMIN", management)
	w := newWorld(t, options{admin: &config.Admin{SecretEnv: "TEST_ADMIN"}, accounts: []account.Account{{
		ID: "local-minimax", Adapter: "openai-compat", Models: []string{model}, Proxy: "direct",
		Credential: contract.NewCredential([]byte("local-minimax-key")),
		Settings:   json.RawMessage(`{"base_url":"https://` + host + `/v1","plan":"minimax-token"}`),
	}}})
	q := w.eng.StartQuotaQueries(t.Context())
	defer q.Stop()
	r := w.call(request(false, ""))
	if r.status != 200 || !strings.Contains(string(r.body), "<think>local thought</think>local answer") {
		t.Fatalf("successful MiniMax reply not preserved: %d %s", r.status, r.body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(w.eng.AccountState(time.Now()).Quotas) != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", w.srv.URL+"/admin/v1/accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+management)
	res, err := w.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Accounts []struct {
			Quota struct {
				Windows []struct {
					Name string  `json:"name"`
					Used float64 `json:"used_percent"`
				} `json:"windows"`
			} `json:"quota"`
		} `json:"accounts"`
	}
	if res.StatusCode != 200 || json.Unmarshal(body, &list) != nil || len(list.Accounts) != 1 || len(list.Accounts[0].Quota.Windows) != 2 {
		t.Fatalf("missing account quota: %s", body)
	}
	windows := list.Accounts[0].Quota.Windows
	if windows[0].Name != "5 hours" || windows[0].Used != 25 || windows[1].Name != "7 days" || windows[1].Used != 100 || queries.Load() != 1 {
		t.Fatalf("general quota not applied: %+v", windows)
	}
	reject.Store(true)
	w.call(request(false, ""))
	state := w.acct.Snapshot(time.Now())
	if calls.Load() != 2 || len(state.Cooldowns) != 1 {
		t.Fatalf("auth failure retried or failed to cool account: calls=%d cooldowns=%+v", calls.Load(), state.Cooldowns)
	}
	w.call(request(false, ""))
	if calls.Load() != 2 {
		t.Fatal("cooled account was sent another request")
	}
	q.Stop()
}

func TestMiniMaxNonContentFields(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		for _, tc := range []struct {
			name, fields string
			empty        bool
		}{
			{"labels", `"content":"","extra":""`, true},
			{"null", `"content":null,"extra":null`, true},
			{"text", `"content":"answer"`, false},
			{"thought", `"content":"","reasoning_content":"thought"`, false},
			{"tool", `"tool_calls":[{"index":0,"id":"call-local","type":"function","function":{"name":"read","arguments":"{}"}}]`, false},
			{"other", `"extra":"nonempty"`, false},
		} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, streaming), func(t *testing.T) {
				message := `{"role":"assistant","name":"MiniMax AI",` + tc.fields + `}`
				u := newUpstream(t, func(rw http.ResponseWriter, _ *http.Request, _ []byte) {
					if streaming {
						sse(rw, "data: "+`{"choices":[{"index":0,"delta":`+message+`,"finish_reason":"stop"}],"base_resp":{"status_code":0}}`+"\n\n", "data: [DONE]\n\n")
					} else {
						jsonReply(rw, 200, `{"choices":[{"index":0,"message":`+message+`,"finish_reason":"stop"}],"base_resp":{"status_code":0}}`)
					}
				})
				w := worldOn(t, u, options{})

				set, release := w.rt.Acquire()
				defer release()
				up, _ := set.Upstream("openai-compat")
				kind, _ := set.Kind("chat")
				settings, err := up.Impl.ParseAccount(json.RawMessage(`{"base_url":"` + u.base() + `"}`))
				if err != nil {
					t.Fatal(err)
				}
				call := &contract.Call{Stream: streaming}
				rep, err := up.Impl.Send(t.Context(), call, &contract.Attempt{Target: contract.Target{Model: model}, Request: contract.AttemptRequest{Body: []byte(request(streaming, ""))}}, contract.UpstreamAccount{Settings: settings, Credential: contract.NewCredential([]byte("local-empty-test")), Proxy: "direct"})
				if err != nil {
					t.Fatal(err)
				}
				answer := contract.Answer{Result: rep.Result}
				if rep.Stream != nil {
					for {
						ev, err := rep.Stream.Next()
						if err != nil {
							t.Fatal(err)
						}
						answer.Events = append(answer.Events, ev)
						if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
							break
						}
					}
					if err := rep.Stream.Close(); err != nil {
						t.Fatal(err)
					}
				}
				_, verdict := kind.Impl.Complete(t.Context(), call, answer, nil)
				release()
				if tc.empty {
					var f *contract.Failure
					if !errors.As(verdict, &f) || !strings.Contains(f.Message, "empty_completion") {
						t.Fatalf("wrong empty verdict: %v", verdict)
					}
				} else if verdict != nil {
					t.Fatal(verdict)
				}
				w.call(request(streaming, ""))
				if tc.empty {
					fs := w.wantFailures(contract.OutcomeExhausted)
					if len(fs) != 1 {
						t.Fatalf("labels counted as output: %+v", fs)
					}
				} else if fs := w.failures(); len(fs) != 0 {
					t.Fatalf("content was judged empty: %+v", fs)
				}
			})
		}
	}
}

func TestMiniMaxMixedErrorsEndToEnd(t *testing.T) {
	for _, adapter := range []string{"openai-compat", "anthropic"} {
		for _, streaming := range []bool{false, true} {
			shapes := []string{"http", "whole", "frame", "response.error"}
			if adapter == "openai-compat" && !streaming {
				shapes = shapes[:2]
			}
			for _, shape := range shapes {
				for _, status := range []int{400, 401} {
					t.Run(fmt.Sprintf("%s/%t/%s/%d", adapter, streaming, shape, status), func(t *testing.T) {
						var calls atomic.Int32
						errFields := `"type":"bad_request_error","code":"original","param":"temperature","message":"request denied"`
						body := fmt.Sprintf(`{"status":%d,"error":{%s},"base_resp":{"status_code":9999,"status_msg":"request denied"}}`, status, errFields)
						if shape == "response.error" {
							body = fmt.Sprintf(`{"response":{"error":{"status_code":%d,%s}},"base_resp":{"status_code":9999,"status_msg":"request denied"}}`, status, errFields)
						}
						s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
							calls.Add(1)
							switch shape {
							case "http":
								jsonReply(w, status, body)
							case "frame", "response.error":
								sse(w, "data: "+body+"\n\n")
							default:
								jsonReply(w, 200, body)
							}
						}))
						defer s.Close()
						a := account1("local-mixed-error", s.URL, upKey)
						a.Adapter = adapter
						opts := options{accounts: []account.Account{a}}
						if adapter == "anthropic" {
							opts = anthropicOptions(a)
						}
						w := newWorld(t, opts)
						r := w.call(request(streaming, ""))
						if calls.Load() != 1 {
							t.Fatalf("explicit error was retried: %d", calls.Load())
						}
						if status == 400 {
							wantCode := "9999"
							if adapter == "openai-compat" && shape != "response.error" {
								wantCode = "original"
							}
							if r.status != 400 || gjson.GetBytes(r.body, "error.type").String() != "bad_request_error" || gjson.GetBytes(r.body, "error.param").String() != "temperature" || gjson.GetBytes(r.body, "error.code").String() != wantCode {
								t.Fatalf("request rejection fields lost: %d %s", r.status, r.body)
							}
							outs := w.outs.all()
							if len(outs) != 1 || outs[0].Type != "bad_request_error" || outs[0].Code != "9999" || outs[0].Param != "temperature" {
								t.Fatalf("mixed outcome fields lost: %+v", outs)
							}
							w.wantFailures(contract.OutcomeRequestRejected)
						} else {
							state := w.acct.Snapshot(time.Now())
							if len(state.Cooldowns) != 1 || state.Cooldowns[0].Model != "" || !state.Cooldowns[0].AuthFailure {
								t.Fatalf("explicit auth failure did not cool account: %+v", state.Cooldowns)
							}
							w.call(request(streaming, ""))
							if calls.Load() != 1 {
								t.Fatal("cooled account was called again")
							}
						}
					})
				}
			}
		}
	}
}
