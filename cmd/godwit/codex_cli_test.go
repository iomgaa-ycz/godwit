package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type loginPromptWriter struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *loginPromptWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if strings.Contains(string(p), "Open ") {
		w.cancel()
	}
	if err != nil {
		return n, fmt.Errorf("write login test output: %w", err)
	}
	return n, nil
}

func (w *loginPromptWriter) WriteString(text string) (int, error) {
	return w.Write([]byte(text))
}

type failingLoginPromptWriter struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *failingLoginPromptWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "Open ") {
		if w.cancel != nil {
			w.cancel()
		}
		return 0, errors.New("test prompt output failed")
	}
	n, err := w.Buffer.Write(p)
	if err != nil {
		return n, fmt.Errorf("write prompt failure test output: %w", err)
	}
	return n, nil
}

func (w *failingLoginPromptWriter) WriteString(text string) (int, error) {
	return w.Write([]byte(text))
}

func TestCodexPromptFailureCancels(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		status      int
		unconfirmed bool
	}{
		{"cancelled", `{"session":"s","account":"a","status":"cancelled"}`, 200, false},
		{"writing", `{"session":"s","account":"a","status":"writing"}`, 200, false},
		{"http-error", `{"error":{"code":"internal_error","message":"test failure"}}`, 500, true},
		{"invalid-json", `{`, 200, true},
		{"wrong-session", `{"session":"other","account":"a","status":"cancelled"}`, 200, true},
		{"wrong-account", `{"session":"s","account":"other","status":"cancelled"}`, 200, true},
		{"pending", `{"session":"s","account":"a","status":"pending"}`, 200, true},
		{"reflection", `{"session":"s","account":"a","status":"done","plan_type":"http://proxy.invalid:3128"}`, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
			var cancels atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/start") {
					_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
					return
				}
				var body map[string]string
				if r.Method != "POST" || r.URL.Path != "/admin/v1/codex/login/cancel" || r.Header.Get("Authorization") != "Bearer "+fakeAdminKey || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["session"] != "s" {
					t.Error("incorrect cancellation request")
				}
				cancels.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			diagnostic := &failingLoginPromptWriter{cancel: cancel}
			var out bytes.Buffer
			code := cli(ctx, []string{"codex", "login", "a", "-models", "m", "-proxy", "http://proxy.invalid:3128", "-json"}, &out, diagnostic)
			if code != 1 || cancels.Load() != 1 || out.Len() != 0 || !strings.Contains(diagnostic.String(), "cannot write login instructions") {
				t.Fatal("prompt failure did not cancel with failure exit", code, cancels.Load())
			}
			if strings.Contains(diagnostic.String(), "cannot confirm login cancellation") != tc.unconfirmed {
				t.Fatal("incorrect cancellation diagnostic")
			}
			if strings.Contains(diagnostic.String(), "http://proxy.invalid:3128") || strings.Contains(diagnostic.String(), fakeAdminKey) {
				t.Fatal("cancellation diagnostic disclosed protected data")
			}
		})
	}
}

func TestCodexFailureCancellationIsBounded(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, failure := range []string{"prompt", "status"} {
		t.Run(failure, func(t *testing.T) {
			stopped := make(chan struct{})
			var cancels atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/start"):
					_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
				case strings.HasSuffix(r.URL.Path, "/status"):
					_, _ = io.WriteString(w, `{`)
				case strings.HasSuffix(r.URL.Path, "/cancel"):
					cancels.Add(1)
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						t.Error(err)
					}
					<-r.Context().Done()
					close(stopped)
				default:
					t.Error("unexpected login operation")
				}
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var out, diagnostic bytes.Buffer
			var stderr io.Writer = &diagnostic
			if failure == "prompt" {
				stderr = &failingLoginPromptWriter{}
			}
			began := time.Now()
			if code := cli(t.Context(), []string{"codex", "login", "a", "-models", "m"}, &out, stderr); code != 1 {
				t.Fatal("wrong login failure exit", code)
			}
			limit := 12 * time.Second
			if failure == "status" {
				limit += 5 * time.Second
			}
			if time.Since(began) > limit || cancels.Load() != 1 || !strings.Contains(fmt.Sprint(stderr), "cannot confirm login cancellation") {
				t.Fatal("cancellation was not bounded or observable")
			}
			select {
			case <-stopped:
			case <-time.After(time.Second):
				t.Fatal("cancel request remained active after CLI exit")
			}
		})
	}
}

func TestCodexStatusFailureCancellationResults(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, tc := range []struct {
		name, reply string
		status      int
		unconfirmed bool
	}{
		{"cancelled", `{"session":"s","account":"a","status":"cancelled"}`, 200, false},
		{"writing", `{"session":"s","account":"a","status":"writing"}`, 200, false},
		{"done", `{"session":"s","account":"a","status":"done","plan_type":"plus"}`, 200, false},
		{"http-error", `{"error":{"code":"internal_error","message":"test cancel failure"}}`, 500, true},
		{"invalid-json", `{`, 200, true},
		{"wrong-session", `{"session":"other","account":"a","status":"cancelled"}`, 200, true},
		{"wrong-account", `{"session":"s","account":"other","status":"cancelled"}`, 200, true},
		{"pending", `{"session":"s","account":"a","status":"pending"}`, 200, true},
		{"proxy-reflection", `{"session":"s","account":"a","status":"done","plan_type":"http://proxy.invalid:3128"}`, 200, true},
		{"key-reflection", `{"session":"s","account":"a","status":"done","plan_type":"` + fakeAdminKey + `"}`, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var starts, queries, cancels atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/admin/v1/codex/login/start":
					starts.Add(1)
					_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
				case "/admin/v1/codex/login/status":
					queries.Add(1)
					w.WriteHeader(500)
					_, _ = io.WriteString(w, `{"error":{"code":"internal_error","message":"test status failure"}}`)
				case "/admin/v1/codex/login/cancel":
					cancels.Add(1)
					var body map[string]string
					if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+fakeAdminKey || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["session"] != "s" {
						t.Error("incorrect cancellation request")
					}
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.reply)
				default:
					t.Error("unexpected login operation")
				}
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var out, diagnostic bytes.Buffer
			code := cli(t.Context(), []string{"codex", "login", "a", "-models", "m", "-proxy", "http://proxy.invalid:3128", "-json"}, &out, &diagnostic)
			if code != 3 || starts.Load() != 1 || queries.Load() != 1 || cancels.Load() != 1 {
				t.Fatal("status failure did not cancel once while retaining its exit code", code)
			}
			if out.String() != `{"error":{"code":"internal_error","message":"test status failure"}}` {
				t.Fatal("cleanup response replaced the original failure output")
			}
			if strings.Contains(diagnostic.String(), "cannot confirm login cancellation") != tc.unconfirmed {
				t.Fatal("incorrect cancellation diagnostic")
			}
			if strings.Contains(diagnostic.String()+out.String(), "http://proxy.invalid:3128") || strings.Contains(diagnostic.String()+out.String(), fakeAdminKey) {
				t.Fatal("cleanup disclosed protected data")
			}
		})
	}
}

func TestCodexLoginInterruptCancels(t *testing.T) {
	for _, state := range []string{"cancelled", "writing"} {
		t.Run(state, func(t *testing.T) {
			t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get("Authorization") != "Bearer "+fakeAdminKey {
					t.Error("wrong management authorization")
				}
				if strings.HasSuffix(r.URL.Path, "start") {
					_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
					return
				}
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["session"] != "s" || !strings.HasSuffix(r.URL.Path, "cancel") {
					t.Error("incorrect cancellation request")
				}
				_, _ = io.WriteString(w, `{"session":"s","account":"a","status":"`+state+`"}`)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			diagnostics := &loginPromptWriter{cancel: cancel}
			var out bytes.Buffer
			code := cli(ctx, []string{"codex", "login", "a", "-models", "m"}, &out, diagnostics)
			if code != 4 || calls.Load() != 2 || !strings.Contains(diagnostics.String(), "ABCD") || !strings.Contains(diagnostics.String(), "https://auth.example/device") {
				t.Fatal("login cancellation did not complete", code, diagnostics.String())
			}
		})
	}
}

func TestCodexImportUsesAccountCreate(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	content := "test-only-private-import-file-content"
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Account    string
			Definition struct {
				Adapter    string
				Models     []any
				Credential string
			}
		}
		if r.Method != "POST" || r.URL.Path != "/admin/v1/accounts/create" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Account != "a" || body.Definition.Adapter != "codex" || body.Definition.Credential != content || len(body.Definition.Models) != 1 {
			t.Error("incorrect import request")
		}
		_, _ = io.WriteString(w, `{"account":"a","result":"applied","reload":{"results":[],"watch_errors":[]}}`)
	}))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	var out, diagnostics bytes.Buffer
	code := cli(t.Context(), []string{"codex", "import", "a", "-models", "m", path}, &out, &diagnostics)
	if code != 0 || calls.Load() != 1 || strings.Contains(out.String()+diagnostics.String(), content) || strings.Contains(out.String()+diagnostics.String(), path) {
		t.Fatal("import output or request incorrect", code)
	}
}

func TestCodexImportAutoModelFields(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	content := "test-only-private-import-file-content"
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"omitted models", []string{"codex", "import", "a", path}, `{"account":"a","definition":{"adapter":"codex","credential":"test-only-private-import-file-content"}}`},
		{"auto models", []string{"codex", "import", "a", "-auto-models", "-exclude-models", "x,y", path}, `{"account":"a","definition":{"adapter":"codex","auto_models":true,"credential":"test-only-private-import-file-content","exclude_models":["x","y"]}}`},
		{"models with auto off", []string{"codex", "import", "a", "-models", "m", "-auto-models=false", path}, `{"account":"a","definition":{"adapter":"codex","auto_models":false,"credential":"test-only-private-import-file-content","models":["m"]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bodies []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				bodies = append(bodies, string(b))
				_, _ = io.WriteString(w, `{"account":"a","result":"applied","reload":{"results":[],"watch_errors":[]}}`)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var out, diagnostics bytes.Buffer
			if code := cli(t.Context(), tc.args, &out, &diagnostics); code != 0 {
				t.Fatal("import failed", code, diagnostics.String())
			}
			var actual, want any
			if len(bodies) != 1 || json.Unmarshal([]byte(bodies[0]), &actual) != nil || json.Unmarshal([]byte(tc.want), &want) != nil {
				t.Fatal("unexpected import request", bodies)
			}
			actualJSON, _ := json.Marshal(actual)
			wantJSON, _ := json.Marshal(want)
			if !bytes.Equal(actualJSON, wantJSON) {
				t.Fatal("wrong import body", bodies[0])
			}
		})
	}
}

func TestCodexLoginSendsAutoModelFields(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"omitted models", []string{"codex", "login", "a"}, `{"account":"a"}`},
		{"auto models", []string{"codex", "login", "a", "-auto-models", "-exclude-models", "re:^gpt-.*$,*prev*"}, `{"account":"a","auto_models":true,"exclude_models":["re:^gpt-.*$","*prev*"]}`},
		{"models with auto off", []string{"codex", "login", "a", "-models", "m1,m2=alias", "-auto-models=false"}, `{"account":"a","auto_models":false,"models":["m1",{"name":"m2","alias":"alias"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bodies []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/start") {
					b, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					bodies = append(bodies, string(b))
					_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
					return
				}
				_, _ = io.WriteString(w, `{"session":"s","account":"a","status":"cancelled"}`)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			diagnostic := &loginPromptWriter{cancel: cancel}
			var out bytes.Buffer
			if code := cli(ctx, tc.args, &out, diagnostic); code != 4 {
				t.Fatal("unexpected login exit", code, diagnostic.String())
			}
			var actual, want any
			if len(bodies) != 1 || json.Unmarshal([]byte(bodies[0]), &actual) != nil || json.Unmarshal([]byte(tc.want), &want) != nil {
				t.Fatal("unexpected start request", bodies)
			}
			actualJSON, _ := json.Marshal(actual)
			wantJSON, _ := json.Marshal(want)
			if !bytes.Equal(actualJSON, wantJSON) {
				t.Fatal("wrong start body", bodies[0])
			}
		})
	}
}

func TestRemovedCodexLoginCommand(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if code := cli(t.Context(), []string{"codex-login"}, &out, &diagnostics); code != 2 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "codex login/import") {
		t.Fatal("removed command still available", code)
	}
}

func TestCodexInterruptDuringStatusCancels(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var queries, cancels atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
		case strings.HasSuffix(r.URL.Path, "/status"):
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
			}
			queries.Add(1)
			cancel()
			<-r.Context().Done()
		case strings.HasSuffix(r.URL.Path, "/cancel"):
			cancels.Add(1)
			_, _ = io.WriteString(w, `{"session":"s","account":"a","status":"cancelled"}`)
		default:
			t.Error("unexpected login operation")
		}
	}))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	var out, diagnostic bytes.Buffer
	code := cli(ctx, []string{"codex", "login", "a", "-models", "m"}, &out, &diagnostic)
	if code != 4 || queries.Load() != 1 || cancels.Load() != 1 {
		t.Fatal("in-flight interrupt did not send exactly one cancel", code, queries.Load(), cancels.Load())
	}
}

func TestCodexRetainsProxyReflectionAcrossRequests(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	proxy := "http://test-user:test-pass@proxy.invalid:8080" //nolint:gosec
	for _, action := range []string{"status", "cancel"} {
		for _, escaped := range []bool{false, true} {
			for _, duplicate := range []bool{false, true} {
				t.Run(fmt.Sprint(action, escaped, duplicate), func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					wireProxy := proxy
					if escaped {
						wireProxy = strings.ReplaceAll(wireProxy, "p", `\u0070`)
					}
					wire := `{"session":"s","account":"a","status":"done","plan_type":"` + wireProxy + `"}`
					if duplicate {
						wire = strings.TrimSuffix(wire, "}") + `,"plan_type":"plus"}`
					}
					var cancels atomic.Int32
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if strings.HasSuffix(r.URL.Path, "/start") {
							_, _ = io.WriteString(w, `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`)
							return
						}
						if strings.HasSuffix(r.URL.Path, "/cancel") {
							cancels.Add(1)
							if action == "status" {
								_, _ = io.WriteString(w, `{"session":"s","account":"a","status":"cancelled"}`)
								return
							}
						}
						if !strings.HasSuffix(r.URL.Path, "/"+action) {
							t.Error("wrong subsequent operation")
						}
						_, _ = io.WriteString(w, wire)
					}))
					defer server.Close()
					t.Setenv("GODWIT_URL", server.URL)
					var out bytes.Buffer
					diagnostic := &loginPromptWriter{cancel: func() {}}
					if action == "cancel" {
						diagnostic.cancel = cancel
					}
					code := cli(ctx, []string{"codex", "login", "a", "-models", "m", "-proxy", proxy, "-json"}, &out, diagnostic)
					if code != 1 || cancels.Load() != 1 || out.Len() != 0 || !strings.Contains(diagnostic.String(), "credential or proxy") || strings.Contains(diagnostic.String(), proxy) {
						t.Fatal("subsequent proxy reflection was not rejected", code)
					}
				})
			}
		}
	}
}
