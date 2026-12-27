package admin

import (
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
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

func sharedLoginFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	parts := strings.SplitN(strings.TrimPrefix(name, "login_"), "_", 2)
	action, mode := parts[0], parts[1]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode == "login_upstream_failed" {
			w.WriteHeader(502)
			return
		}
		if strings.HasSuffix(r.URL.Path, "usercode") {
			_, _ = io.WriteString(w, `{"device_auth_id":"d","user_code":"ABCD","interval":5}`)
			return
		}
		w.WriteHeader(403)
	}))
	t.Cleanup(server.Close)
	client := codexauth.NewClient(codexauth.WithBaseURL(server.URL))
	h, key, f := loginFixture(t, client)
	if action == "relogin" {
		switch mode {
		case "account_not_found":
		case "template_account":
			f.put([]byte(`{"adapter":"codex","template":true,"models":["m"]}`))
		case "adapter_not_codex":
			f.put([]byte(originalAccount))
		default:
			f.put(reloginAccount(t, `{"models":["m"]}`, "fixture-identity"))
		}
	}
	switch mode {
	case "internal_error":
		h.logins.config.Factory = nil
		if action == "status" || action == "cancel" {
			h.now = func() time.Time { panic("fixture clock failure") }
		}
	case "reload_unavailable":
		h.StopLogins()
	case "banned":
		h.loopback.bannedUntil = h.now().Add(time.Hour)
	case "adapter_unavailable":
		f.mode = mode
	case "invalid_account":
		f.validate = func(string, json.RawMessage) error { return errors.New("fixed fixture rejection") }
	case "account_exists":
		f.put([]byte(originalAccount))
	case "account_write_failed":
		dir := filepath.Dir(f.path)
		if action == "relogin" {
			if err := os.Remove(f.path); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	add := func(account, status string) *loginSession {
		_, cancel := context.WithCancel(t.Context())
		session := &loginSession{reply: loginStatus{Session: "fixture-session", Account: account, Status: status}, expires: h.now().Add(15 * time.Minute), cancel: cancel}
		h.logins.sessions[session.reply.Session] = session
		if status == "pending" || status == "writing" {
			h.logins.active[account] = session
		} else {
			session.ended = h.now()
		}
		return session
	}
	if action == "start" || action == "relogin" {
		if mode == "login_in_progress" {
			add("a", "pending")
		}
		if mode == "login_sessions_full" {
			for _, id := range []string{"b", "c", "d", "e", "f", "g", "h", "i"} {
				s := add(id, "pending")
				s.reply.Session = id
				h.logins.sessions[id] = s
			}
		}
		return h, key
	}
	switch mode {
	case "pending", "writing", "done", "failed", "expired", "cancelled", "write_internal_error":
		s := add("a", mode)
		if mode == "write_internal_error" {
			s.reply.Status, s.reply.Error = "failed", "internal_error"
		}
		if mode == "done" {
			plan := "plus"
			s.reply.PlanType = &plan
		}
		if mode == "failed" {
			s.reply.Error = "denied"
		}
	case "failed_account_mismatch", "failed_account_changed", "failed_account_refused":
		add("a", "failed").reply.Error = strings.TrimPrefix(mode, "failed_")
	}
	return h, key
}

func TestLoginExplicitProxyDoesNotRequireGlobalSnapshot(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			h, key, _ := loginFixture(t, &fakeLogin{})
			h.logins.config.GlobalProxy = nil
			body := loginRequest
			if explicit {
				body = `{"account":"a","models":["m"],"proxy":"direct"}`
			}
			w := request(t, h, key, "POST", loginStartPath, body, nil)
			if explicit {
				if w.Code != 200 {
					t.Fatal("explicit proxy rejected", w.Code)
				}
			} else {
				wantCode(t, w, 500, "internal_error")
			}
		})
	}
}
