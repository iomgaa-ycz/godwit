package codexauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeviceLogin(t *testing.T) {
	for _, tt := range []struct {
		name, interval string
		seconds        int
	}{
		{"string", `"2"`, 2}, {"number", `3`, 3}, {"missing", ``, 5}, {"zero", `0`, 5}, {"negative", `-1`, 5}, {"invalid", `"bad"`, 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := testNow
			polls := 0
			prompted := false
			id := jwt(t, map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "account-id", "chatgpt_plan_type": "plus"}})
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" {
					t.Error("not POST")
				}
				switch r.URL.Path {
				case "/api/accounts/deviceauth/usercode":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if len(body) != 1 || body["client_id"] != ClientID {
						t.Error("wrong device request")
					}
					interval := ""
					if tt.interval != "" {
						interval = `,"interval":` + tt.interval
					}
					_, _ = io.WriteString(w, `{"device_auth_id":"private-device-id","usercode":"ABCD-EFGH"`+interval+`}`)
				case "/api/accounts/deviceauth/token":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if !prompted || len(body) != 2 || body["device_auth_id"] != "private-device-id" || body["user_code"] != "ABCD-EFGH" {
						t.Error("wrong poll request")
					}
					polls++
					if polls == 1 {
						w.WriteHeader(403)
						return
					}
					if polls == 2 {
						w.WriteHeader(404)
						return
					}
					_, _ = io.WriteString(w, `{"authorization_code":"marked-auth-code","code_verifier":"marked-verifier"}`)
				case "/oauth/token":
					if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
						t.Error("exchange is not a form")
					}
					if err := r.ParseForm(); err != nil {
						t.Error(err)
					}
					want := map[string]string{"client_id": ClientID, "grant_type": "authorization_code", "code": "marked-auth-code", "code_verifier": "marked-verifier", "redirect_uri": "https://auth.openai.com/deviceauth/callback"}
					if len(r.PostForm) != 5 {
						t.Error("unexpected form fields")
					}
					for k, v := range want {
						if r.PostForm.Get(k) != v {
							t.Errorf("wrong %s", k)
						}
					}
					_, _ = io.WriteString(w, `{"access_token":"marked-access-token","refresh_token":"marked-refresh-token","id_token":"`+id+`"}`)
				default:
					t.Error("unexpected path")
					w.WriteHeader(500)
				}
			})
			c.now = func() time.Time { return now }
			c.sleep = func(_ context.Context, d time.Duration) error {
				if d != time.Duration(tt.seconds)*time.Second {
					t.Errorf("sleep %s", d)
				}
				now = now.Add(d)
				return nil
			}
			device, err := c.Start(context.Background(), "direct")
			if err != nil {
				t.Fatal(err)
			}
			prompted = true
			if device.VerificationURL != c.baseURL+"/codex/device" || device.UserCode != "ABCD-EFGH" {
				t.Fatal("wrong prompt")
			}
			r, plan, err := c.Complete(context.Background(), "direct", device)
			if err != nil || plan != "plus" || r.AccountID != "account-id" || polls != 3 {
				t.Fatalf("device login: plan %q account %q polls %d err %v", plan, r.AccountID, polls, err)
			}
			if !r.LastRefresh.Equal(now) || string(r.RefreshToken.Reveal()) != "marked-refresh-token" {
				t.Fatal("wrong login tokens or timestamp")
			}
		})
	}
}

func TestDeviceFailuresAndDeadline(t *testing.T) {
	for _, tt := range []struct {
		name   string
		phase  string
		status int
		body   string
	}{
		{"usercode status", "usercode", 500, "marked-access-token"},
		{"usercode not json", "usercode", 200, "marked-refresh-token"},
		{"missing user code", "usercode", 200, `{"device_auth_id":"id"}`},
		{"poll rejected", "poll", 500, "marked-auth-code"},
		{"poll malformed", "poll", 200, `{"authorization_code":"marked-auth-code"}`},
		{"exchange rejected", "exchange", 400, "marked-verifier"},
		{"exchange malformed", "exchange", 200, "marked-access-token"},
		{"missing id", "exchange", 200, `{"access_token":"marked-access-token","refresh_token":"marked-refresh-token"}`},
		{"missing access", "exchange", 200, `{"id_token":"marked-id-token","refresh_token":"marked-refresh-token"}`},
		{"missing refresh", "exchange", 200, `{"id_token":"marked-id-token","access_token":"marked-access-token"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				phase := "usercode"
				good := `{"device_auth_id":"id","user_code":"CODE"}`
				if strings.HasSuffix(r.URL.Path, "deviceauth/token") {
					phase = "poll"
					good = `{"authorization_code":"marked-auth-code","code_verifier":"marked-verifier"}`
				}
				if r.URL.Path == "/oauth/token" {
					phase = "exchange"
					good = `{"id_token":"marked-id-token","access_token":"marked-access-token","refresh_token":"marked-refresh-token"}`
				}
				if phase == tt.phase {
					w.WriteHeader(tt.status)
					_, _ = io.WriteString(w, tt.body)
				} else {
					_, _ = io.WriteString(w, good)
				}
			})
			c.sleep = func(context.Context, time.Duration) error { return nil }
			device, err := c.Start(context.Background(), "direct")
			if err == nil {
				_, _, err = c.Complete(context.Background(), "direct", device)
			}
			want := ErrTokenExchange
			if tt.phase == "usercode" {
				want = ErrUpstream
			} else if tt.phase == "poll" && tt.status != 200 {
				want = ErrDenied
			}
			if !errors.Is(err, want) || strings.Contains(err.Error(), "marked-") {
				t.Fatalf("unsafe or missing failure: %v", err)
			}
		})
	}
	now := testNow
	polls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "usercode") {
			_, _ = io.WriteString(w, `{"device_auth_id":"id","user_code":"CODE","interval":300}`)
			return
		}
		polls++
		w.WriteHeader(404)
	})
	c.now = func() time.Time { return now }
	c.sleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	device, err := c.Start(context.Background(), "direct")
	if err == nil {
		_, _, err = c.Complete(context.Background(), "direct", device)
	}
	if err == nil || !strings.Contains(err.Error(), "15 minutes") || now.Sub(testNow) != 15*time.Minute || polls != 2 {
		t.Fatalf("deadline: now %v polls %d err %v", now, polls, err)
	}
}

func TestDeviceCancellation(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"device_auth_id":"id","user_code":"CODE"}`)
	})
	device, err := c.Start(context.Background(), "direct")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.Complete(ctx, "direct", device); err == nil {
		t.Fatal("cancelled login succeeded")
	}
	if _, err := c.Start(ctx, "direct"); err == nil {
		t.Fatal("cancelled start succeeded")
	}
}

func TestPollIntervalOverflow(t *testing.T) {
	for _, raw := range []string{`"9223372036854775807"`, `9223372036854775807`} {
		if got := pollInterval(json.RawMessage(raw)); got != 15*time.Minute {
			t.Errorf("overflow interval: %s", got)
		}
	}
	if got := pollInterval(json.RawMessage(strconv.Quote("not-a-number"))); got != 5*time.Second {
		t.Fatal(got)
	}
}

func TestDeviceConnectionFailureIsNotRetried(t *testing.T) {
	for _, phase := range []string{"usercode", "poll", "exchange"} {
		t.Run(phase, func(t *testing.T) {
			var failures atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				current, good := "usercode", `{"device_auth_id":"private-device","user_code":"CODE"}`
				if strings.HasSuffix(r.URL.Path, "deviceauth/token") {
					current, good = "poll", `{"authorization_code":"private-code","code_verifier":"private-verifier"}`
				}
				if r.URL.Path == "/oauth/token" {
					current = "exchange"
				}
				if current == phase {
					failures.Add(1)
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					if err := conn.Close(); err != nil {
						t.Error(err)
					}
					return
				}
				_, _ = io.WriteString(w, good)
			}))
			defer server.Close()
			c := NewClient(WithBaseURL(server.URL+"/"), WithClock(func() time.Time { return testNow }, func(context.Context, time.Duration) error { return nil }))
			device, err := c.Start(context.Background(), "direct")
			if err == nil {
				_, _, err = c.Complete(context.Background(), "direct", device)
			}
			if !errors.Is(err, ErrUpstream) || failures.Load() != 1 {
				t.Fatalf("failure %v; requests %d", err, failures.Load())
			}
		})
	}
}

func TestDeviceDeadlineBeginsBeforeStart(t *testing.T) {
	var elapsed atomic.Int64
	var polls atomic.Int32
	now := func() time.Time { return testNow.Add(time.Duration(elapsed.Load())) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "usercode") {
			elapsed.Store(int64(14 * time.Minute))
			_, _ = io.WriteString(w, `{"device_auth_id":"private-device","user_code":"CODE","interval":60}`)
			return
		}
		polls.Add(1)
		w.WriteHeader(404)
	}))
	defer server.Close()
	c := NewClient(WithBaseURL(server.URL), WithClock(now, func(_ context.Context, d time.Duration) error { elapsed.Add(int64(d)); return nil }))
	device, err := c.Start(context.Background(), "direct")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = c.Complete(context.Background(), "direct", device)
	if !errors.Is(err, ErrExpired) || polls.Load() != 0 || now().Sub(testNow) != 15*time.Minute {
		t.Fatalf("deadline error %v polls %d", err, polls.Load())
	}
}

func TestDeviceSingleSendWithHTTP2CapablePeer(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") == "application/json" && r.URL.Path == "/oauth/token" {
			if r.ProtoMajor != 2 {
				t.Error("refresh transport changed")
			}
			_, _ = io.WriteString(w, `{"access_token":"new"}`)
			return
		}
		if r.ProtoMajor != 1 {
			t.Error("device negotiated a replay-capable HTTP/2 stream")
		}
		if strings.HasSuffix(r.URL.Path, "/usercode") {
			_, _ = io.WriteString(w, `{"device_auth_id":"d","user_code":"CODE","interval":1}`)
			return
		}
		polls.Add(1)
		panic(http.ErrAbortHandler)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	original := http.DefaultTransport
	transport := server.Client().Transport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = true
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = original; transport.CloseIdleConnections() }()
	c := NewClient(WithBaseURL(server.URL), WithClock(func() time.Time { return testNow }, func(context.Context, time.Duration) error { return nil }))
	defer c.http.CloseIdleConnections()
	defer c.deviceHTTP.CloseIdleConnections()
	device, err := c.Start(t.Context(), "direct")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = c.Complete(t.Context(), "direct", device)
	if !errors.Is(err, ErrUpstream) || polls.Load() != 1 {
		t.Fatal("device failure was replayed", err, polls.Load())
	}
	_, err = c.refresh(t.Context(), Record{RefreshToken: secret("old")}, "direct", Forced)
	if err != nil {
		t.Fatal("refresh changed", err)
	}
}

func TestDeviceResolvesGlobalProxyForEveryRequest(t *testing.T) {
	for _, choice := range []string{"", "direct", "explicit"} {
		t.Run(choice, func(t *testing.T) {
			var current atomic.Pointer[string]
			var requests atomic.Int32
			proxies := make([]string, 4)
			servers := make([]*httptest.Server, 4)
			for i := range servers {
				servers[i] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					n := int(requests.Add(1)) - 1
					if choice == "" && i != n {
						t.Error("request used stale inherited proxy")
					}
					if choice != "" && i != 0 {
						t.Error("explicit choice followed global proxy")
					}
					if n < 3 {
						current.Store(&proxies[n+1])
					}
					switch n {
					case 0:
						_, _ = io.WriteString(w, `{"device_auth_id":"d","user_code":"CODE","interval":1}`)
					case 1:
						w.WriteHeader(403)
					case 2:
						_, _ = io.WriteString(w, `{"authorization_code":"c","code_verifier":"v"}`)
					case 3:
						id := jwt(t, map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_plan_type": strings.Join(proxies, " ")}})
						_ = json.NewEncoder(w).Encode(map[string]string{"id_token": id, "access_token": "http", "refresh_token": "r"})
					default:
						t.Error("unexpected additional request")
						w.WriteHeader(500)
					}
				}))
				proxies[i] = servers[i].URL
				defer servers[i].Close()
			}
			current.Store(&proxies[0])
			base, proxy := "http://auth.invalid", choice
			if choice == "direct" {
				base = servers[0].URL
			}
			if choice == "explicit" {
				proxy = proxies[0]
			}
			c := NewClient(WithBaseURL(base), WithGlobalProxy(func() string { return *current.Load() }), WithClock(time.Now, func(context.Context, time.Duration) error { return nil }))
			device, err := c.Start(t.Context(), proxy)
			if err != nil {
				t.Fatal(err)
			}
			_, plan, err := c.Complete(t.Context(), proxy, device)
			if err != nil || requests.Load() != 4 {
				t.Fatal("device login failed", err)
			}
			if choice == "" {
				if plan != "[key redacted] [key redacted] [key redacted] [key redacted]" {
					t.Fatal("overlapping token must not destroy complete proxy redaction")
				}
				for _, value := range proxies {
					if strings.Contains(plan, value) {
						t.Fatal("inherited proxy escaped in plan")
					}
				}
			}
		})
	}
}
