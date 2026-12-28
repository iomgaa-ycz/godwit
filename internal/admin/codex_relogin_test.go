package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

const (
	reloginPath    = "/admin/v1/codex/login/relogin"
	reloginRequest = `{"account":"a"}`
)

func reloginJWT(accountID, email string) string {
	auth := map[string]string{}
	if accountID != "" {
		auth["chatgpt_account_id"] = accountID
	}
	claims := map[string]any{"https://api.openai.com/auth": auth}
	if email != "" {
		claims["email"] = email
	}
	raw, _ := json.Marshal(claims)
	return "e30." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

func reloginSeed(accountID, email, refresh string) string {
	raw, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]string{"id_token": reloginJWT(accountID, email), "access_token": "old-access", "refresh_token": refresh}, "last_refresh": "2026-01-01T00:00:00Z"})
	return string(raw)
}

func reloginFile(t *testing.T, extra, seed string) []byte {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal([]byte(extra), &object); err != nil {
		t.Fatal(err)
	}
	object["adapter"], object["credential"] = "codex", seed
	raw, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func reloginAccount(t *testing.T, extra, accountID string) []byte {
	t.Helper()
	return reloginFile(t, extra, reloginSeed(accountID, accountID+"@example.test", "old-refresh"))
}

func reloginRecord(t *testing.T, accountID, email, refresh string) codexauth.Record {
	t.Helper()
	record, err := codexauth.ParseSeed([]byte(reloginSeed(accountID, email, refresh)))
	if err != nil {
		t.Fatal(err)
	}
	return record
}

type reloginComplete = func(context.Context, string, codexauth.Device) (codexauth.Record, string, error)

func reloginOutcome(record codexauth.Record) reloginComplete {
	return func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
		return record, "plus", nil
	}
}

func reloginFixture(t *testing.T, account []byte, complete reloginComplete) (*Handler, string, *writeFixture, *atomic.Int32) {
	t.Helper()
	var starts atomic.Int32
	h, key, f := accountWriteFixture(t, "update", "success")
	f.put(account)
	f.before = bytes.Clone(account)
	h.ConfigureLogins(LoginConfig{Factory: func(func() string) LoginClient {
		return &fakeLogin{complete: complete, start: func(context.Context, string) (codexauth.Device, error) {
			starts.Add(1)
			return codexauth.Device{VerificationURL: "https://example.test/device", UserCode: "CODE"}, nil
		}}
	}, GlobalProxy: func() string { return "direct" }})
	return h, key, f, &starts
}

func startRelogin(t *testing.T, h *Handler, key string) string {
	t.Helper()
	w := request(t, h, key, "POST", reloginPath, reloginRequest, nil)
	var reply struct{ Session string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Session == "" {
		t.Fatalf("relogin: %d %s", w.Code, w.Body.String())
	}
	return reply.Session
}

func currentFile(t *testing.T, f *writeFixture) []byte {
	t.Helper()
	raw, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func fileObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	return object
}

func TestReloginPreflight(t *testing.T) {
	const codexModels = `{"models":["m"]}`
	for _, tt := range []struct {
		name, body string
		file       []byte
		setup      func(*Handler, *writeFixture)
		status     int
		code, text string
	}{
		{name: "bad id", body: `{"account":"../x"}`, status: 400, code: "bad_request"},
		{name: "duplicate", body: `{"account":"a","account":"a"}`, status: 400, code: "bad_request"},
		{name: "not an object", body: `[]`, status: 400, code: "bad_request"},
		{name: "models", body: `{"account":"a","models":["m"]}`, status: 400, code: "bad_request"},
		{name: "settings", body: `{"account":"a","settings":{}}`, status: 400, code: "bad_request"},
		{name: "proxy", body: `{"account":"a","proxy":"direct"}`, status: 400, code: "bad_request"},
		{name: "credential", body: `{"account":"a","credential":"x"}`, status: 400, code: "bad_request"},
		{name: "preset", body: `{"account":"a","preset":"codex"}`, status: 400, code: "bad_request"},
		{name: "missing account", body: `{}`, status: 400, code: "bad_request"},
		{name: "no file", body: reloginRequest, status: 404, code: "account_not_found"},
		{name: "none", body: `{"account":"none"}`, file: reloginAccount(t, codexModels, "x"), status: 404, code: "account_not_found"},
		{name: "case variant", body: `{"account":"A"}`, file: reloginAccount(t, codexModels, "x"), status: 404, code: "account_not_found"},
		{name: "dotted", body: `{"account":"a.b"}`, file: reloginAccount(t, codexModels, "x"), status: 404, code: "account_not_found"},
		{name: "broken file", body: reloginRequest, file: []byte("{"), status: 400, code: "invalid_account"},
		{name: "unknown field", body: reloginRequest, file: reloginFile(t, `{"models":["m"],"nope":1}`, "s"), status: 400, code: "invalid_account"},
		{name: "credential name variant", body: reloginRequest, file: []byte(`{"adapter":"codex","models":["m"],"Credential":"s"}`), status: 400, code: "invalid_account"},
		{name: "ambiguous names", body: reloginRequest, file: []byte(`{"adapter":"codex","Adapter":"codex","models":["m"],"credential":"s"}`), status: 400, code: "invalid_account"},
		{name: "template", body: reloginRequest, file: []byte(`{"adapter":"codex","template":true,"models":["m"]}`), status: 400, code: "template_account"},
		{name: "not codex", body: reloginRequest, file: []byte(originalAccount), status: 400, code: "invalid_account", text: "adapter: not codex"},
		{name: "unavailable", body: reloginRequest, file: reloginAccount(t, codexModels, "x"), setup: func(_ *Handler, f *writeFixture) { f.mode = "adapter_unavailable" }, status: 400, code: "adapter_unavailable"},
		{name: "unavailable with auto", body: reloginRequest, file: reloginAccount(t, `{"auto_models":true}`, "x"), setup: func(_ *Handler, f *writeFixture) { f.lists = func(string) bool { return false } }, status: 400, code: "invalid_account", text: "auto_models: unsupported by adapter"},
		{name: "settings rejected", body: reloginRequest, file: reloginAccount(t, codexModels, "x"), setup: func(_ *Handler, f *writeFixture) {
			f.validate = func(string, json.RawMessage) error { return errors.New("private") }
		}, status: 400, code: "invalid_account", text: "settings: rejected by adapter"},
		{name: "stopped", body: reloginRequest, file: reloginAccount(t, codexModels, "x"), setup: func(h *Handler, _ *writeFixture) { h.StopLogins() }, status: 503, code: "reload_unavailable"},
		{name: "no global proxy", body: reloginRequest, file: reloginAccount(t, codexModels, "x"), setup: func(h *Handler, _ *writeFixture) { h.logins.config.GlobalProxy = nil }, status: 500, code: "internal_error"},
		{name: "no login config", body: reloginRequest, file: reloginAccount(t, codexModels, "x"), setup: func(h *Handler, _ *writeFixture) { h.logins.config.Factory = nil }, status: 500, code: "internal_error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, key, f, starts := reloginFixture(t, tt.file, nil)
			if tt.file == nil {
				if err := os.Remove(f.path); err != nil {
					t.Fatal(err)
				}
			}
			if tt.setup != nil {
				tt.setup(h, f)
			}
			w := request(t, h, key, "POST", reloginPath, tt.body, nil)
			wantCode(t, w, tt.status, tt.code)
			if tt.text != "" && !strings.Contains(w.Body.String(), tt.text) {
				t.Fatal("wrong message", w.Body.String())
			}
			if starts.Load() != 0 {
				t.Fatal("authentication server contacted before preflight passed")
			}
		})
	}
}

func TestReloginPreflightAcceptsUnparseableSeedAndRejectsUpstreamFailure(t *testing.T) {
	h, key, _, starts := reloginFixture(t, reloginFile(t, `{"models":["m"]}`, "not a seed"), nil)
	startRelogin(t, h, key)
	if starts.Load() != 1 {
		t.Fatal("device code not requested")
	}
	h, key, _, _ = reloginFixture(t, reloginAccount(t, `{"models":["m"]}`, "x"), nil)
	h.ConfigureLogins(LoginConfig{Factory: func(func() string) LoginClient {
		return &fakeLogin{start: func(context.Context, string) (codexauth.Device, error) {
			return codexauth.Device{}, errors.New("private")
		}}
	}, GlobalProxy: func() string { return "direct" }})
	wantCode(t, request(t, h, key, "POST", reloginPath, reloginRequest, nil), 502, "login_upstream_failed")
	h.logins.mu.Lock()
	defer h.logins.mu.Unlock()
	if len(h.logins.active) != 0 || len(h.logins.sessions) != 0 {
		t.Fatal("failed start retained state")
	}
}

func TestReloginWithoutCredential(t *testing.T) {
	for _, file := range []string{`{"adapter":"codex","models":["m"]}`, `{"adapter":"codex","models":["m"],"credential":null}`, `{"adapter":"codex","models":["m"],"credential":""}`} {
		for _, filled := range []bool{false, true} {
			entered, release := make(chan struct{}), make(chan struct{})
			h, key, f, _ := reloginFixture(t, []byte(file), func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
				close(entered)
				<-release
				return reloginRecord(t, "x", "x@example.test", "new-refresh"), "plus", nil
			})
			id := startRelogin(t, h, key)
			<-entered
			if filled {
				f.put(reloginAccount(t, `{"models":["m"]}`, "x"))
			}
			close(release)
			if !filled {
				waitSession(t, h, key, id, "done")
				credential, _ := fileObject(t, currentFile(t, f))["credential"].(string)
				if _, err := codexauth.ParseSeed([]byte(credential)); err != nil {
					t.Fatal("credential was not written", file)
				}
			} else if reply := waitSession(t, h, key, id, "failed"); reply.Error != "account_changed" {
				t.Fatal(file, reply)
			}
		}
	}
}

func TestReloginSessionLimits(t *testing.T) {
	h, key, f, starts := reloginFixture(t, reloginAccount(t, `{"models":["m"]}`, "x"), nil)
	for i := range 8 {
		startSession(t, h, key, fmt.Sprintf(`{"account":"s%d","models":["m"]}`, i))
	}
	before := starts.Load()
	wantCode(t, request(t, h, key, "POST", reloginPath, reloginRequest, nil), 429, "login_sessions_full")
	if starts.Load() != before {
		t.Fatal("device code requested past the limit")
	}
	h.StopLogins()
	if f.calls != 0 {
		t.Fatal("limit check wrote")
	}
}

func TestReloginMutualExclusionWithStartAndItself(t *testing.T) {
	h, key, f, starts := reloginFixture(t, reloginAccount(t, `{"models":["m"]}`, "x"), nil)
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	startSession(t, h, key, loginRequest)
	f.put(reloginAccount(t, `{"models":["m"]}`, "x"))
	before := starts.Load()
	wantCode(t, request(t, h, key, "POST", reloginPath, reloginRequest, nil), 409, "login_in_progress")
	if starts.Load() != before {
		t.Fatal("device code requested for a busy account")
	}
	h.StopLogins()

	h, key, _, starts = reloginFixture(t, reloginAccount(t, `{"models":["m"]}`, "x"), nil)
	startRelogin(t, h, key)
	wantCode(t, request(t, h, key, "POST", reloginPath, reloginRequest, nil), 409, "login_in_progress")
	if starts.Load() != 1 {
		t.Fatal("second device code requested")
	}
	wantCode(t, request(t, h, key, "POST", loginStartPath, loginRequest, nil), 409, "account_exists")
}

func TestReloginReplacesOnlyCredentialThroughTheUpdatePath(t *testing.T) {
	const extra = `{"models":["m",{"name":"n","alias":"x"}],"auto_models":true,"exclude_models":["re:^z"],"proxy":"direct","settings":{"base_url":"https://example.test"},"weight":3,"priority":2,"max_concurrency":4,"queue_limit":5,"queue_wait":6,"max_rpm":7,"first_event_wait":60,"event_gap_wait":120}`
	original := reloginAccount(t, extra, "x")
	fresh := reloginRecord(t, "x", "x@example.test", "new-refresh")
	h, key, f, _ := reloginFixture(t, original, reloginOutcome(fresh))
	waitSession(t, h, key, startRelogin(t, h, key), "done")
	got := currentFile(t, f)
	want, after := fileObject(t, original), fileObject(t, got)
	credential, _ := after["credential"].(string)
	if _, err := codexauth.ParseSeed([]byte(credential)); err != nil || credential == want["credential"] {
		t.Fatal("credential was not replaced with a valid seed")
	}
	want["credential"] = credential
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(after)
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Fatalf("other fields changed: %s", got)
	}
	h2, key2, f2, _ := reloginFixture(t, original, nil)
	patch, _ := json.Marshal(map[string]any{"account": "a", "patch": map[string]string{"credential": credential}})
	if w := request(t, h2, key2, "POST", "/admin/v1/accounts/update", string(patch), nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if !bytes.Equal(got, currentFile(t, f2)) {
		t.Fatal("relogin and accounts/update wrote different bytes")
	}
}

func TestReloginIdentityChecks(t *testing.T) {
	const marker = "chatgpt-marker"
	for _, tt := range []struct {
		name, oldID, oldEmail, newID, newEmail string
		seed                                   string
		want                                   string
		unverified                             bool
	}{
		{name: "same", oldID: marker, oldEmail: "u@example.test", newID: marker, newEmail: "u@example.test", want: "done"},
		{name: "email case", oldID: marker, oldEmail: "u@example.test", newID: marker, newEmail: "U@Example.TEST", want: "done"},
		{name: "same workspace other seat", oldID: marker, oldEmail: "u@example.test", newID: marker, newEmail: "v@example.test", want: "account_mismatch"},
		{name: "old without email", oldID: marker, newID: marker, newEmail: "u@example.test", want: "done"},
		{name: "new without email", oldID: marker, oldEmail: "u@example.test", newID: marker, want: "done"},
		{name: "other account", oldID: marker, oldEmail: "u@example.test", newID: "other-marker", newEmail: "u@example.test", want: "account_mismatch"},
		{name: "new without id", oldID: marker, oldEmail: "u@example.test", newEmail: "u@example.test", want: "account_mismatch"},
		{name: "email only same", oldEmail: "u@example.test", newID: marker, newEmail: "U@example.test", want: "done"},
		{name: "email only different", oldEmail: "u@example.test", newID: marker, newEmail: "v@example.test", want: "account_mismatch"},
		{name: "email only new without email", oldEmail: "u@example.test", newID: marker, want: "account_mismatch"},
		{name: "unverifiable id token", seed: reloginSeed("", "", "old-refresh"), newID: marker, newEmail: "u@example.test", want: "done", unverified: true},
		{name: "unparseable seed", seed: "not a seed", newID: marker, want: "done", unverified: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			seed := tt.seed
			if seed == "" {
				seed = reloginSeed(tt.oldID, tt.oldEmail, "old-refresh")
			}
			original := reloginFile(t, `{"models":["m"]}`, seed)
			h, key, f, _ := reloginFixture(t, original, reloginOutcome(reloginRecord(t, tt.newID, tt.newEmail, "new-refresh")))
			var logs safeLoginLog
			h.log = slog.New(slog.NewTextHandler(&logs, nil))
			id := startRelogin(t, h, key)
			reply := waitSession(t, h, key, id, map[bool]string{true: "done", false: "failed"}[tt.want == "done"])
			if tt.want != "done" && reply.Error != tt.want {
				t.Fatal(reply)
			}
			if strings.Contains(logs.String(), "原登录身份无法核对") != tt.unverified {
				t.Fatal("identity log mismatch", logs.String())
			}
			if tt.want == "done" {
				return
			}
			if !bytes.Equal(currentFile(t, f), original) || f.calls != 0 {
				t.Fatal("rejected login touched the account")
			}
			wire, _ := json.Marshal(reply)
			for _, private := range []string{marker, "other-marker", "example.test", "new-refresh", "old-refresh"} {
				if strings.Contains(string(wire)+logs.String(), private) {
					t.Fatalf("identity value escaped: %s", private)
				}
			}
		})
	}
}

func TestReloginUnsuccessfulEndingsLeaveAccountUntouched(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error
		act   func(*Handler, string, string)
		want  string
		state string
	}{
		{name: "denied", err: codexauth.ErrDenied, want: "denied", state: "failed"},
		{name: "exchange", err: codexauth.ErrTokenExchange, want: "token_exchange_failed", state: "failed"},
		{name: "upstream", err: errors.New("private"), want: "upstream_failed", state: "failed"},
		{name: "expired", err: codexauth.ErrExpired, state: "expired"},
		{name: "cancel", act: func(h *Handler, key, id string) { sessionRequest(t, h, key, id, loginCancelPath) }, state: "cancelled"},
		{name: "shutdown", act: func(h *Handler, _, _ string) { h.StopLogins() }, state: "cancelled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := reloginAccount(t, `{"models":["m"]}`, "x")
			complete := func(ctx context.Context, _ string, _ codexauth.Device) (codexauth.Record, string, error) {
				if tt.err != nil {
					return codexauth.Record{}, "", tt.err
				}
				<-ctx.Done()
				return codexauth.Record{}, "", fmt.Errorf("stopped: %w", ctx.Err())
			}
			h, key, f, _ := reloginFixture(t, original, complete)
			id := startRelogin(t, h, key)
			if tt.act != nil {
				tt.act(h, key, id)
			}
			if reply := waitSession(t, h, key, id, tt.state); reply.Error != tt.want {
				t.Fatal(reply)
			}
			if !bytes.Equal(currentFile(t, f), original) || f.calls != 0 {
				t.Fatal("account touched")
			}
		})
	}
}

func TestReloginChangesDuringTheWait(t *testing.T) {
	original := reloginAccount(t, `{"models":["m"],"settings":{"keep":true}}`, "x")
	other := reloginFile(t, `{"models":["m"],"settings":{"keep":true}}`, reloginSeed("x", "x@example.test", "someone-else"))
	escaped := bytes.ReplaceAll(original, []byte(`\"`), []byte(`\`+"u0022"))
	for _, tt := range []struct {
		name, state, want string
		change            func(*Handler, string, *writeFixture)
		check             func(*testing.T, []byte)
	}{
		{name: "other fields", state: "done", change: func(h *Handler, key string, _ *writeFixture) {
			if w := request(t, h, key, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"models":["n"],"settings":{"keep":false}}}`, nil); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		}, check: func(t *testing.T, raw []byte) {
			if o := fileObject(t, raw); fmt.Sprint(o["models"]) != "[n]" || fmt.Sprint(o["settings"]) != "map[keep:false]" || o["credential"] == fileObject(t, original)["credential"] {
				t.Fatal("concurrent edit lost", string(raw))
			}
		}},
		{name: "credential replaced", state: "failed", want: "account_changed", change: func(h *Handler, key string, _ *writeFixture) {
			patch, _ := json.Marshal(map[string]any{"account": "a", "patch": map[string]string{"credential": reloginSeed("x", "x@example.test", "another")}})
			if w := request(t, h, key, "POST", "/admin/v1/accounts/update", string(patch), nil); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		}},
		{name: "credential edited by hand", state: "failed", want: "account_changed", change: func(_ *Handler, _ string, f *writeFixture) { f.put(other) }},
		{name: "credential removed", state: "failed", want: "account_changed", change: func(_ *Handler, _ string, f *writeFixture) { f.put([]byte(`{"adapter":"codex","models":["m"]}`)) }},
		{name: "credential not a string", state: "failed", want: "account_changed", change: func(_ *Handler, _ string, f *writeFixture) {
			f.put([]byte(`{"adapter":"codex","models":["m"],"credential":5}`))
		}},
		{name: "deleted", state: "failed", want: "account_changed", change: func(h *Handler, key string, _ *writeFixture) {
			h.backend = &contractBackend{fixture: "empty"}
			if w := request(t, h, key, "POST", "/admin/v1/accounts/delete", `{"account":"a"}`, nil); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		}, check: func(t *testing.T, raw []byte) {
			if raw != nil {
				t.Fatal("deleted account was recreated")
			}
		}},
		{name: "renamed", state: "failed", want: "account_changed", change: func(_ *Handler, _ string, f *writeFixture) {
			if err := os.Rename(f.path, f.path+".moved"); err != nil {
				t.Fatal(err)
			}
		}, check: func(t *testing.T, raw []byte) {
			if raw != nil {
				t.Fatal("renamed account was recreated")
			}
		}},
		{name: "unparseable", state: "failed", want: "invalid_account", change: func(_ *Handler, _ string, f *writeFixture) { f.put([]byte("{")) }, check: func(t *testing.T, raw []byte) {
			if string(raw) != "{" {
				t.Fatal("foreign content overwritten")
			}
		}},
		{name: "ambiguous names", state: "failed", want: "invalid_account", change: func(_ *Handler, _ string, f *writeFixture) {
			f.put([]byte(`{"adapter":"codex","Adapter":"codex","models":["m"],"credential":"x"}`))
		}},
		{name: "adapter replaced", state: "failed", want: "account_changed", change: func(_ *Handler, _ string, f *writeFixture) {
			f.put(bytes.Replace(original, []byte(`"adapter":"codex"`), []byte(`"adapter":"openai"`), 1))
		}},
		{name: "turned into a template", state: "failed", want: "account_changed", change: func(_ *Handler, _ string, f *writeFixture) {
			f.put(bytes.Replace(original, []byte(`"adapter":"codex"`), []byte(`"adapter":"codex","template":true`), 1))
		}},
		{name: "same credential escaped differently", state: "done", change: func(_ *Handler, _ string, f *writeFixture) { f.put(escaped) }},
		{name: "recreated with same credential", state: "done", change: func(_ *Handler, _ string, f *writeFixture) {
			if err := os.Remove(f.path); err != nil {
				t.Fatal(err)
			}
			f.put(reloginFile(t, `{"models":["recreated"]}`, fileObject(t, original)["credential"].(string)))
		}, check: func(t *testing.T, raw []byte) {
			if o := fileObject(t, raw); fmt.Sprint(o["models"]) != "[recreated]" || o["credential"] == fileObject(t, original)["credential"] {
				t.Fatal("recreated account did not get the new credential", string(raw))
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			fresh := reloginRecord(t, "x", "x@example.test", "new-refresh")
			h, key, f, _ := reloginFixture(t, original, func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
				close(entered)
				<-release
				return fresh, "plus", nil
			})
			id := startRelogin(t, h, key)
			<-entered
			tt.change(h, key, f)
			foreign, _ := os.ReadFile(f.path)
			close(release)
			reply := waitSession(t, h, key, id, tt.state)
			if reply.Error != tt.want {
				t.Fatal(reply)
			}
			final, err := os.ReadFile(f.path)
			if tt.state == "failed" && !bytes.Equal(final, foreign) {
				t.Fatal("failed login changed the file")
			}
			if tt.check != nil {
				if err != nil {
					final = nil
				}
				tt.check(t, final)
			}
		})
	}
}

func TestReloginWriteOutcomes(t *testing.T) {
	original := reloginAccount(t, `{"models":["m"],"weight":2}`, "x")
	handEdited := reloginAccount(t, `{"models":["m"],"weight":9}`, "x")
	fresh := reloginRecord(t, "x", "x@example.test", "new-refresh")
	for _, tt := range []struct {
		name, mode, state, want string
		reload                  func(*writeFixture) func(context.Context) (watcher.ReloadResult, error)
	}{
		{name: "refused", state: "failed", want: "account_refused", mode: "account_refused"},
		{name: "timeout", state: "failed", want: "write_uncertain", reload: func(*writeFixture) func(context.Context) (watcher.ReloadResult, error) {
			return func(context.Context) (watcher.ReloadResult, error) {
				return watcher.ReloadResult{}, context.DeadlineExceeded
			}
		}},
		{name: "watcher stopped", state: "failed", want: "write_uncertain", reload: func(*writeFixture) func(context.Context) (watcher.ReloadResult, error) {
			return func(context.Context) (watcher.ReloadResult, error) {
				return watcher.ReloadResult{}, watcher.ErrReloadUnavailable
			}
		}},
		{name: "recovery fails", state: "failed", want: "internal_error", reload: func(f *writeFixture) func(context.Context) (watcher.ReloadResult, error) {
			return func(context.Context) (watcher.ReloadResult, error) {
				if f.calls == 1 {
					return watcher.ReloadResult{Results: []watcher.SourceResult{{Source: "a.json", Result: "refused"}}}, nil
				}
				return watcher.ReloadResult{}, errors.New("recovery failure")
			}
		}},
		{name: "directory read only", state: "failed", want: "account_write_failed", mode: "account_write_failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			h, key, f, _ := reloginFixture(t, original, func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
				close(entered)
				<-release
				return fresh, "plus", nil
			})
			f.mode = tt.mode
			id := startRelogin(t, h, key)
			<-entered
			f.put(handEdited)
			if tt.reload != nil {
				f.reload = tt.reload(f)
			}
			close(release)
			if reply := waitSession(t, h, key, id, tt.state); reply.Error != tt.want {
				t.Fatal(reply)
			}
			got := currentFile(t, f)
			if tt.want == "write_uncertain" {
				if fileObject(t, got)["credential"] == fileObject(t, handEdited)["credential"] {
					t.Fatal("uncertain write did not leave the new credential")
				}
			} else if !bytes.Equal(got, handEdited) {
				t.Fatal("failed write did not leave the bytes from before the write")
			}
		})
	}
}

func TestReloginAppliesPendingEditsAndLoadsUnloadedAccounts(t *testing.T) {
	original := reloginAccount(t, `{"models":["m"],"weight":2}`, "x")
	unapplied := reloginAccount(t, `{"models":["m"],"weight":9}`, "x")
	fresh := reloginRecord(t, "x", "x@example.test", "new-refresh")
	stale := func(f *writeFixture, registered string, known bool) {
		f.hash = func(string) (string, bool) {
			if f.calls == 0 {
				return registered, known
			}
			sum := sha256.Sum256(currentFile(f.t, f))
			return hex.EncodeToString(sum[:]), true
		}
	}
	for _, tt := range []struct {
		name, mode, want string
		file             []byte
		registered       string
		known            bool
	}{
		{name: "unapplied edit applied together", file: unapplied, registered: "stale", known: true, want: "done"},
		{name: "unapplied edit rejected", mode: "account_refused", file: unapplied, registered: "stale", known: true, want: "account_refused"},
		{name: "unloaded account loaded", file: original, want: "done"},
		{name: "unloaded account refused", mode: "account_refused", file: original, want: "account_refused"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, key, f, _ := reloginFixture(t, tt.file, reloginOutcome(fresh))
			f.mode = tt.mode
			if !tt.known {
				h.backend = &contractBackend{fixture: "empty"}
			}
			stale(f, tt.registered, tt.known)
			state := map[bool]string{true: "done", false: "failed"}[tt.want == "done"]
			if reply := waitSession(t, h, key, startRelogin(t, h, key), state); reply.Error != strings.TrimPrefix(tt.want, "done") {
				t.Fatal(reply)
			}
			got := currentFile(t, f)
			if tt.want != "done" {
				if !bytes.Equal(got, tt.file) {
					t.Fatal("refused write was not restored")
				}
				return
			}
			h2, key2, f2, _ := reloginFixture(t, tt.file, nil)
			patch, _ := json.Marshal(map[string]any{"account": "a", "patch": map[string]string{"credential": fileObject(t, got)["credential"].(string)}})
			if w := request(t, h2, key2, "POST", "/admin/v1/accounts/update", string(patch), nil); w.Code != 200 || !bytes.Equal(got, currentFile(t, f2)) {
				t.Fatal("result differs from accounts/update", w.Code)
			}
		})
	}
}

func TestReloginOutputBoundary(t *testing.T) {
	const account, email = "chatgpt-marker", "marker@example.test"
	for _, other := range []bool{false, true} {
		t.Run(fmt.Sprint(other), func(t *testing.T) {
			proxy := ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/accounts/deviceauth/usercode":
					_, _ = io.WriteString(w, `{"device_auth_id":"device-marker","user_code":"CODE","interval":1}`)
				case "/api/accounts/deviceauth/token":
					_, _ = io.WriteString(w, `{"authorization_code":"code-marker","code_verifier":"verifier-marker"}`)
				case "/oauth/token":
					id := account
					if other {
						id = "other-marker"
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"id_token": reloginJWT(id, email), "access_token": "access-marker", "refresh_token": "refresh-marker"})
				default:
					t.Error("unexpected authentication path")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			proxy = strings.Replace(server.URL, "http://", "http://proxy-user:proxy-pass@", 1)
			seed := reloginSeed(account, email, "old-refresh-marker")
			original := reloginFile(t, `{"models":["m"],"proxy":`+fmt.Sprintf("%q", proxy)+`}`, seed)
			h, key, f, _ := reloginFixture(t, original, nil)
			var logs safeLoginLog
			h.log = slog.New(slog.NewJSONHandler(&logs, nil))
			h.ConfigureLogins(LoginConfig{Factory: func(current func() string) LoginClient {
				return codexauth.NewClient(codexauth.WithBaseURL("http://auth.invalid"), codexauth.WithGlobalProxy(current), codexauth.WithClock(time.Now, func(context.Context, time.Duration) error { return nil }))
			}, GlobalProxy: func() string { return "direct" }})
			started := request(t, h, key, "POST", reloginPath, reloginRequest, nil)
			var begun struct{ Session string }
			if json.Unmarshal(started.Body.Bytes(), &begun) != nil {
				t.Fatal(started.Body.String())
			}
			state := map[bool]string{true: "failed", false: "done"}[other]
			waitSession(t, h, key, begun.Session, state)
			cancel := request(t, h, key, "POST", loginCancelPath, fmt.Sprintf(`{"session":%q}`, begun.Session), nil)
			status := request(t, h, key, "POST", loginStatusPath, fmt.Sprintf(`{"session":%q}`, begun.Session), nil)
			baseline := sha256.Sum256([]byte(seed))
			all := started.Body.String() + cancel.Body.String() + status.Body.String() + logs.String()
			for _, private := range []string{account, "other-marker", email, "device-marker", "code-marker", "verifier-marker", "access-marker", "refresh-marker", "old-refresh-marker", "proxy-user", "proxy-pass", proxy, strings.TrimPrefix(server.URL, "http://"), hex.EncodeToString(baseline[:])} {
				if strings.Contains(all, private) {
					t.Fatalf("private value escaped: %s", private)
				}
			}
			if other && !bytes.Equal(currentFile(t, f), original) {
				t.Fatal("mismatched login changed the file")
			}
			var fields []string
			for line := range strings.SplitSeq(logs.String(), "\n") {
				var record map[string]any
				if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "management login start" {
					for name := range record {
						fields = append(fields, name)
					}
					if record["operation"] != "codex_login_relogin" || record["account"] != "a" || record["status"] != "pending" {
						t.Fatal("wrong start log", line)
					}
				}
			}
			if len(fields) != 3+3+3 {
				t.Fatalf("start log fields: %v", fields)
			}
		})
	}
}

func TestReloginStopAndCancelDuringWriting(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	fresh := reloginRecord(t, "x", "x@example.test", "new-refresh")
	h, key, f, _ := reloginFixture(t, reloginAccount(t, `{"models":["m"]}`, "x"), reloginOutcome(fresh))
	f.reload = func(context.Context) (watcher.ReloadResult, error) {
		close(entered)
		<-release
		return watcher.ReloadResult{}, nil
	}
	id := startRelogin(t, h, key)
	<-entered
	if reply := sessionRequest(t, h, key, id, loginCancelPath); reply.Status != "writing" {
		t.Fatal(reply)
	}
	h.StopLogins()
	if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "writing" {
		t.Fatal(reply)
	}
	close(release)
	waitSession(t, h, key, id, "done")

	h, key, _, _ = reloginFixture(t, reloginAccount(t, `{"models":["m"]}`, "x"), nil)
	id = startRelogin(t, h, key)
	h.StopLogins()
	if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "cancelled" {
		t.Fatal(reply)
	}
}
