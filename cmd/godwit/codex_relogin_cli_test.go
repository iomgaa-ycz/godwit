package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const reloginStarted = `{"session":"s","verification_url":"https://auth.example/device","user_code":"ABCD","expires_at":"2026-01-01T00:15:00Z"}`

type reloginServer struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []string
}

func newReloginServer(t *testing.T, answers map[string]string) *reloginServer {
	t.Helper()
	s := &reloginServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.paths, s.bodies = append(s.paths, r.URL.Path), append(s.bodies, string(raw))
		s.mu.Unlock()
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+fakeAdminKey {
			t.Error("incorrect management request")
		}
		answer, ok := answers[strings.TrimPrefix(r.URL.Path, "/admin/v1/codex/login/")]
		if !ok {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(s.Close)
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	t.Setenv("GODWIT_URL", s.URL)
	return s
}

func TestCodexReloginRejectsLoginOptionsWithoutARequest(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	t.Setenv("GODWIT_URL", server.URL)
	for _, args := range [][]string{
		{"codex", "relogin", "a", "-models", "m"},
		{"codex", "relogin", "a", "-proxy", "direct"},
		{"codex", "relogin", "a", "-settings", "{}"},
		{"codex", "relogin", "a", "-auto-models"},
		{"codex", "relogin", "a", "-exclude-models", "x"},
		{"codex", "relogin"},
		{"codex", "relogin", "a", "b"},
	} {
		var out, diagnostics bytes.Buffer
		if code := cli(t.Context(), args, &out, &diagnostics); code != 2 || out.Len() != 0 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("usage errors sent a request")
	}
	var out, diagnostics bytes.Buffer
	if code := cli(t.Context(), []string{"codex-login"}, &out, &diagnostics); code != 2 || !strings.Contains(diagnostics.String(), "relogin") {
		t.Fatal("usage line does not list relogin")
	}
}

func TestCodexReloginSharesCancelAndExitCodes(t *testing.T) {
	for _, tt := range []struct{ name, reply string }{
		{"cancelled", `{"session":"s","account":"a","status":"cancelled"}`},
		{"mismatch", `{"session":"s","account":"a","status":"failed","error":"account_mismatch"}`},
		{"changed", `{"session":"s","account":"a","status":"failed","error":"account_changed"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := newReloginServer(t, map[string]string{"relogin": reloginStarted, "cancel": tt.reply})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			diagnostic := &loginPromptWriter{cancel: cancel}
			var out bytes.Buffer
			if code := cli(ctx, []string{"codex", "relogin", "a", "-json"}, &out, diagnostic); code != 4 {
				t.Fatalf("exit %d: %s", code, diagnostic.String())
			}
			if strings.TrimSpace(out.String()) != tt.reply || !strings.Contains(diagnostic.String(), "Open https://auth.example/device and enter code ABCD") {
				t.Fatal("incorrect output", out.String())
			}
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.paths) != 2 || server.paths[0] != "/admin/v1/codex/login/relogin" || server.bodies[0] != `{"account":"a"}` || server.bodies[1] != `{"session":"s"}` {
				t.Fatalf("incorrect requests %v %v", server.paths, server.bodies)
			}
		})
	}
}

func TestCodexReloginPollsStatusUntilTerminal(t *testing.T) {
	replies := map[string]string{
		"done":     `{"session":"done","account":"done","status":"done","plan_type":"plus"}`,
		"mismatch": `{"session":"mismatch","account":"mismatch","status":"failed","error":"account_mismatch"}`,
		"unknown":  `{"session":"unknown","account":"unknown","status":"failed","error":"nope"}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/relogin"):
			_ = json.NewEncoder(w).Encode(map[string]string{"session": body["account"], "verification_url": "https://auth.example/device", "user_code": "ABCD", "expires_at": "2026-01-01T00:15:00Z"})
		case strings.HasSuffix(r.URL.Path, "/status"):
			_, _ = io.WriteString(w, replies[body["session"]])
		default:
			_ = json.NewEncoder(w).Encode(map[string]string{"session": body["session"], "account": body["session"], "status": "cancelled"})
		}
	}))
	defer server.Close()
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	t.Setenv("GODWIT_URL", server.URL)
	var wg sync.WaitGroup
	for name, exit := range map[string]int{"done": 0, "mismatch": 4, "unknown": 1} {
		wg.Go(func() {
			var out, diagnostics bytes.Buffer
			if code := cli(t.Context(), []string{"codex", "relogin", name, "-json"}, &out, &diagnostics); code != exit {
				t.Errorf("%s: exit %d: %s", name, code, diagnostics.String())
			}
			if exit != 1 && strings.TrimSpace(out.String()) != replies[name] {
				t.Errorf("%s: terminal answer not printed: %s", name, out.String())
			}
		})
	}
	wg.Wait()
}
