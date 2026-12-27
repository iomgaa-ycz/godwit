package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

const originalAccount = `{"adapter":"up","models":["m"],"credential":"test-only-credential","settings":{"remove":true,"array":["old"],"keep":true},"proxy":"direct"}`

const watchdogAccount = `{"adapter":"up","models":["m"],"credential":"test-only-credential","first_event_wait":60,"event_gap_wait":120}`

const templateWatchdogAccount = `{"adapter":"up","template":true,"models":["m"]}`

func beforeAccount(mode string) string {
	switch mode {
	case "watchdog":
		return watchdogAccount
	case "template":
		return templateWatchdogAccount
	}
	return originalAccount
}

type writeFixture struct {
	t                  *testing.T
	h                  *Handler
	mode, action, path string
	calls              int
	before             []byte
	validate           func(string, json.RawMessage) error
	lists              func(string) bool
	hash               func(string) (string, bool)
	reload             func(context.Context) (watcher.ReloadResult, error)
}

func (f *writeFixture) ListsModels(adapter string) bool {
	if f.lists != nil {
		return f.lists(adapter)
	}
	return f.mode != "no-listing" && adapter != "unlisted"
}

func (f *writeFixture) ValidateAccountSettings(adapter string, settings json.RawMessage) error {
	if f.validate != nil {
		return f.validate(adapter, settings)
	}
	if f.mode == "adapter_unavailable" {
		return engine.ErrAdapterUnavailable
	}
	if f.mode == "account_changed" {
		f.put([]byte("external-edit"))
	}
	if f.mode == "account_write_failed" {
		if err := os.Chmod(filepath.Dir(f.path), 0o500); err != nil { //nolint:gosec
			f.t.Fatal(err)
		}
	}
	return nil
}

func (f *writeFixture) AccountHash(id string) (string, bool) {
	if f.hash != nil {
		return f.hash(id)
	}
	if f.action == "delete" && f.mode == "account_changed" {
		f.put([]byte("external-edit"))
	}
	if f.calls > 1 || slices.Contains([]string{"success", "event-first", "other-failure", "preset", "merge", "watchdog", "template"}, f.mode) && f.calls > 0 {
		b, err := os.ReadFile(f.path)
		if err != nil {
			return "", false
		}
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:]), true
	}
	sum := sha256.Sum256(f.before)
	return hex.EncodeToString(sum[:]), f.action != "create" && f.mode != "never-loaded"
}

func (f *writeFixture) Reload(ctx context.Context) (watcher.ReloadResult, error) {
	f.calls++
	if f.reload != nil {
		return f.reload(ctx)
	}
	if f.calls > 1 && f.action == "create" {
		f.h.backend = &contractBackend{fixture: "empty"}
	}
	switch f.mode {
	case "reload_unavailable":
		return watcher.ReloadResult{}, watcher.ErrReloadUnavailable
	case "reload_timeout":
		<-ctx.Done()
		return watcher.ReloadResult{}, fmt.Errorf("fixture catch-up: %w", ctx.Err())
	}
	reply := watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}
	if f.mode == "event-first" || f.mode == "never-loaded" {
		return reply, nil
	}
	result := "applied"
	if f.calls == 1 && (f.mode == "account_refused" || f.mode == "changed-after" || f.mode == "rollback-failed" || f.mode == "directory-result") {
		result = "refused"
		if f.mode == "changed-after" {
			f.put([]byte("external-edit"))
		}
		if f.mode == "rollback-failed" {
			if err := os.Chmod(filepath.Dir(f.path), 0o500); err != nil { //nolint:gosec
				f.t.Fatal(err)
			}
		}
	}
	source := "a.json"
	if f.mode == "directory-result" {
		source = "accounts"
		result = "failed"
	}
	reply.Results = []watcher.SourceResult{{Source: source, Result: result}}
	if f.mode == "other-failure" {
		reply.Results = append(reply.Results, watcher.SourceResult{Source: "other.json", Result: "failed"})
	}
	return reply, nil
}

func (f *writeFixture) put(b []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.path, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func accountWriteFixture(t *testing.T, action, mode string) (*Handler, string, *writeFixture) {
	t.Helper()
	h, key, _ := adminFixture(t, false)
	dir := t.TempDir()
	accounts := filepath.Join(dir, "accounts")
	if err := os.Mkdir(accounts, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(accounts, 0o700); err != nil { //nolint:gosec
			t.Error(err)
		}
	})
	f := &writeFixture{t: t, h: h, action: action, mode: mode, path: filepath.Join(accounts, "a.json")}
	if action != "create" || mode == "account_exists" {
		f.before = []byte(beforeAccount(mode))
		f.put(f.before)
	}
	if mode == "account_not_found" {
		if err := os.Remove(f.path); err != nil {
			t.Fatal(err)
		}
	}
	h.writes = WriteConfig{DataDir: dir, Validator: f, Hashes: f}
	h.watcher = f
	if action == "delete" && (mode == "success" || mode == "event-first" || mode == "other-failure" || mode == "never-loaded") {
		h.backend = &contractBackend{fixture: "empty"}
	}
	if mode == "internal_error" {
		h.writes.Validator = nil
	}
	if mode == "banned" {
		h.loopback.bannedUntil = h.now().Add(60 * 60 * 1e9)
	}
	if action == "delete" && mode == "account_write_failed" {
		if err := os.Chmod(accounts, 0o500); err != nil { //nolint:gosec
			t.Fatal(err)
		}
	}
	return h, key, f
}

func writeBody(action string) string {
	switch action {
	case "create":
		return `{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"test-only-credential"}}`
	case "update":
		return `{"account":"a","patch":{"models":["n"]}}`
	default:
		return `{"account":"a"}`
	}
}

func TestAccountWriteTransitions(t *testing.T) {
	for _, action := range []string{"create", "update", "delete"} {
		for _, mode := range []string{"success", "account_refused", "changed-after", "rollback-failed", "reload_timeout", "reload_unavailable", "event-first", "never-loaded"} {
			if mode == "never-loaded" && action != "delete" {
				continue
			}
			t.Run(action+"/"+mode, func(t *testing.T) {
				h, key, f := accountWriteFixture(t, action, mode)
				if mode == "reload_timeout" {
					f.reload = func(context.Context) (watcher.ReloadResult, error) {
						return watcher.ReloadResult{}, context.DeadlineExceeded
					}
				}
				if mode == "event-first" && action == "delete" {
					h.backend = &contractBackend{fixture: "empty"}
				}
				w := request(t, h, key, "POST", "/admin/v1/accounts/"+action, writeBody(action), nil)
				status := 200
				switch mode {
				case "account_refused", "changed-after":
					status = 409
				case "rollback-failed":
					status = 500
				case "reload_timeout":
					status = 504
				case "reload_unavailable":
					status = 503
				}
				if w.Code != status {
					t.Fatalf("status %d want %d: %s", w.Code, status, w.Body.String())
				}
				got, err := os.ReadFile(f.path)
				switch mode {
				case "account_refused":
					if action == "create" {
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatal("creation not removed")
						}
					} else if !bytes.Equal(got, f.before) {
						t.Fatal("original bytes not restored")
					}
					if f.calls != 2 {
						t.Fatal("missing recovery catch-up")
					}
				case "changed-after":
					if string(got) != "external-edit" || f.calls != 1 {
						t.Fatal("overwrote external edit")
					}
				default:
					if action == "delete" {
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatal("deleted file returned")
						}
					} else {
						if err != nil {
							t.Fatal(err)
						}
						info, err := os.Stat(f.path)
						if err != nil || info.Mode().Perm() != 0o600 {
							t.Fatal("wrong file mode")
						}
						if !bytes.Contains(got, []byte("\n  \"")) {
							t.Fatal("missing two-space indent")
						}
						entries, err := os.ReadDir(filepath.Dir(f.path))
						if err != nil || len(entries) != 1 || entries[0].Name() != "a.json" {
							t.Fatal("left temporary or backup file")
						}
					}
				}
			})
		}
	}
}

func TestWriteValidationAndConflicts(t *testing.T) {
	for _, tc := range []struct{ body, mode, code, message string }{
		{`{"account":".hidden","definition":{}}`, "success", "bad_request", ""},
		{`{"account":"../bad","definition":{}}`, "success", "bad_request", ""},
		{`{"account":"a","definition":{"adapter":"up","models":[],"auto_models":false}}`, "success", "invalid_account", "models: required"},
		{`{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"test-only-secret\u000a"}}`, "success", "invalid_account", "definition: invalid"},
		{writeBody("create"), "adapter_unavailable", "adapter_unavailable", ""},
		{writeBody("create"), "account_changed", "account_changed", ""},
		{writeBody("create"), "account_write_failed", "account_write_failed", ""},
		{`{"account":"a","preset":"missing","definition":{}}`, "success", "unknown_preset", ""},
		{`{"account":"a","preset":"openai","definition":{"adapter":"other"}}`, "success", "bad_request", ""},
		{`{"account":"a","definition":{"adapter":"codex","models":["m"],"credential":"test-only-secret"}}`, "success", "invalid_account", "credential: invalid seed"},
		{`{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"test-only-secret","credential":"second"}}`, "success", "bad_request", ""},
	} {
		t.Run(tc.mode+tc.code+tc.message, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "create", tc.mode)
			w := request(t, h, key, "POST", "/admin/v1/accounts/create", tc.body, nil)
			status := 400
			if tc.code == "account_changed" {
				status = 409
			}
			if tc.code == "account_write_failed" {
				status = 500
			}
			wantCode(t, w, status, tc.code)
			if tc.message != "" && !strings.Contains(w.Body.String(), tc.message) {
				t.Fatal(w.Body.String())
			}
			if f.calls != 0 {
				t.Fatal("invalid file sent to watcher")
			}
			_, err := os.Stat(f.path)
			if tc.mode != "account_changed" && !errors.Is(err, os.ErrNotExist) {
				t.Fatal("file written before validation")
			}
		})
	}
}

func TestAccountWritesAreSerialized(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	entered, release := make(chan struct{}), make(chan struct{})
	var validations atomic.Int32
	f.validate = func(string, json.RawMessage) error {
		if validations.Add(1) == 1 {
			close(entered)
		}
		<-release
		return nil
	}
	outcomes := make(chan int, 2)
	go func() {
		outcomes <- request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil).Code
	}()
	<-entered
	secondStarted := make(chan struct{})
	go func() {
		close(secondStarted)
		outcomes <- request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil).Code
	}()
	<-secondStarted
	select {
	case <-outcomes:
		close(release)
		t.Fatal("second write returned while first held the lock")
	case <-time.After(20 * time.Millisecond):
	}
	if validations.Load() != 1 {
		close(release)
		t.Fatal("second writer entered validation")
	}
	close(release)
	codes := []int{<-outcomes, <-outcomes}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409}) || f.calls != 1 || validations.Load() != 1 {
		t.Fatal("writes interleaved", codes)
	}
}

func TestAccountWriteOutputBoundary(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	var logs bytes.Buffer
	h.log = slog.New(slog.NewJSONHandler(&logs, nil))
	//nolint:gosec
	credential, proxy, setting := "test-only-secret-fragment", "https://test-only-proxy.example:444", "test-only-setting-value"
	f.validate = func(string, json.RawMessage) error { return errors.New(credential + proxy + setting) }
	body := `{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"` + credential + `","proxy":"` + proxy + `","settings":{"base_url":"` + setting + `"}}}`
	w := request(t, h, key, "POST", "/admin/v1/accounts/create", body, nil)
	wantCode(t, w, 400, "invalid_account")
	for _, secret := range []string{credential, proxy, setting, `"settings"`} {
		if strings.Contains(w.Body.String()+logs.String(), secret) {
			t.Fatal("private input escaped")
		}
	}
	if strings.Count(logs.String(), `"level":"INFO"`) != 1 || !strings.Contains(logs.String(), `"result":"invalid_account"`) {
		t.Fatal("missing operation audit")
	}
}

func TestAtomicWriteUsesHiddenTemporaryFileAndCodexDeleteKeepsTokens(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	events, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := events.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := events.Add(filepath.Dir(f.path)); err != nil {
		t.Fatal(err)
	}
	w := request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	found := false
	for !found {
		select {
		case event := <-events.Events:
			if event.Op.Has(fsnotify.Create) && strings.HasPrefix(filepath.Base(event.Name), ".a.json.") {
				if _, accountFile := config.AccountID(filepath.Base(event.Name)); accountFile {
					t.Fatal("temporary file seen as an account")
				}
				found = true
			}
		case err := <-events.Errors:
			t.Fatal(err)
		case <-deadline.C:
			t.Fatal("no hidden temporary creation observed")
		}
	}
	h, key, f = accountWriteFixture(t, "delete", "success")
	f.put([]byte(`{"adapter":"codex","models":["m"],"credential":"test-only-seed"}`))
	token := filepath.Join(t.TempDir(), "test-only.token")
	if err := os.WriteFile(token, []byte("test-only-token-record"), 0o600); err != nil {
		t.Fatal(err)
	}
	w = request(t, h, key, "POST", "/admin/v1/accounts/delete", writeBody("delete"), nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	raw, err := os.ReadFile(token) //nolint:gosec
	if err != nil || string(raw) != "test-only-token-record" {
		t.Fatal("token record altered")
	}
}

func TestAccountAppliedRequiresWrittenIdentity(t *testing.T) {
	for _, action := range []string{"create", "update", "delete"} {
		t.Run(action, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, action, "success")
			external := []byte(`{"adapter":"up","models":["external"],"credential":"test-only-external"}`)
			f.hash = func(string) (string, bool) {
				if f.calls == 0 {
					return "previous", action != "create"
				}
				sum := sha256.Sum256(external)
				return hex.EncodeToString(sum[:]), true
			}
			f.reload = func(context.Context) (watcher.ReloadResult, error) {
				f.put(external)
				return watcher.ReloadResult{Results: []watcher.SourceResult{{Source: "a.json", Result: "applied"}}, WatchErrors: []string{}}, nil
			}
			w := request(t, h, key, "POST", "/admin/v1/accounts/"+action, writeBody(action), nil)
			wantCode(t, w, 409, "account_refused")
			got, err := os.ReadFile(f.path)
			if err != nil || !bytes.Equal(got, external) || f.calls != 1 {
				t.Fatal("external version overwritten or mistaken for this request")
			}
		})
	}
}

func TestAccountAppliedWithWrongHashRestores(t *testing.T) {
	for _, action := range []string{"create", "update"} {
		t.Run(action, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, action, "success")
			f.hash = func(string) (string, bool) {
				if f.calls == 1 {
					return "different-version", true
				}
				sum := sha256.Sum256(f.before)
				return hex.EncodeToString(sum[:]), action != "create"
			}
			w := request(t, h, key, "POST", "/admin/v1/accounts/"+action, writeBody(action), nil)
			wantCode(t, w, 409, "account_refused")
			got, err := os.ReadFile(f.path)
			if action == "create" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unapplied create not removed")
				}
			} else if err != nil || !bytes.Equal(got, f.before) {
				t.Fatal("unapplied update not restored")
			}
			if f.calls != 2 {
				t.Fatal("missing recovery catch-up")
			}
		})
	}
	h, key, f := accountWriteFixture(t, "delete", "success")
	h.backend = &contractBackend{fixture: "normal"}
	f.hash = func(string) (string, bool) {
		if f.calls == 1 {
			return "previous", true
		}
		sum := sha256.Sum256(f.before)
		return hex.EncodeToString(sum[:]), true
	}
	w := request(t, h, key, "POST", "/admin/v1/accounts/delete", writeBody("delete"), nil)
	wantCode(t, w, 409, "account_refused")
	got, err := os.ReadFile(f.path)
	if err != nil || !bytes.Equal(got, f.before) || f.calls != 2 {
		t.Fatal("delete with live account not restored")
	}
}

func TestAccountWriteRejectsCaseAliasesBeforeRewriting(t *testing.T) {
	for _, action := range []string{"create", "update"} {
		for _, raw := range []string{
			`{"adapter":"up","models":["m"],"credential":"test-only-first","CREDENTIAL":"test-only-last"}`,
			`{"adapter":"up","models":[{"name":"m","NAME":"n"}],"credential":"test-only-first"}`,
			`{"adapter":"up","models":["m"],"settings":{"base_url":"test-only-first","BASE_URL":"test-only-last"}}`,
			`{"adapter":"up","models":["m"],"settings":{"items":[{"s":1,"ſ":2}]}}`,
		} {
			t.Run(action+raw, func(t *testing.T) {
				h, key, f := accountWriteFixture(t, action, "success")
				body := `{"account":"a","definition":` + raw + `}`
				if action == "update" {
					f.put([]byte(raw))
					body = writeBody(action)
				}
				w := request(t, h, key, "POST", "/admin/v1/accounts/"+action, body, nil)
				wantCode(t, w, 400, "invalid_account")
				if !strings.Contains(w.Body.String(), "definition: invalid") || strings.Contains(w.Body.String(), "test-only") || f.calls != 0 {
					t.Fatal("unsafe ambiguity rejection")
				}
				got, err := os.ReadFile(f.path)
				if action == "update" && (err != nil || string(got) != raw) {
					t.Fatal("ambiguous original changed")
				}
				if action == "create" && !errors.Is(err, os.ErrNotExist) {
					t.Fatal("ambiguous create written")
				}
			})
		}
	}
	h, key, f := accountWriteFixture(t, "update", "success")
	w := request(t, h, key, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"credential":"test-only-first","CREDENTIAL":"test-only-last"}}`, nil)
	wantCode(t, w, 400, "invalid_account")
	got, err := os.ReadFile(f.path)
	if err != nil || !bytes.Equal(got, f.before) {
		t.Fatal("ambiguous patch changed file")
	}
}

func TestAccountCreateExclusivePublicationConflict(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	var logs bytes.Buffer
	h.log = slog.New(slog.NewJSONHandler(&logs, nil))
	target := filepath.Join(filepath.Dir(f.path), "not-created")
	if err := os.Symlink(target, f.path); err != nil {
		t.Fatal(err)
	}
	w := request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil)
	wantCode(t, w, 409, "account_exists")
	got, err := os.Readlink(f.path)
	if err != nil || got != target || f.calls != 0 {
		t.Fatal("publication overwrote external entry")
	}
	entries, err := os.ReadDir(filepath.Dir(f.path))
	if err != nil || len(entries) != 1 {
		t.Fatal("temporary file leaked")
	}
	if !strings.Contains(logs.String(), `"msg":"account file write failed"`) || strings.Contains(logs.String(), "test-only-credential") {
		t.Fatal("publication error missing or unsafe")
	}
}

func TestDeleteInitiallyUnknownAccountRestoresOriginalFileIdentity(t *testing.T) {
	for _, result := range []string{"applied", "refused", "event-first"} {
		for _, template := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/template=%t", result, template), func(t *testing.T) {
				h, key, f := accountWriteFixture(t, "delete", "never-loaded")
				var logs bytes.Buffer
				h.log = slog.New(slog.NewJSONHandler(&logs, nil))

				queries := 0
				f.hash = func(string) (string, bool) {
					queries++
					if f.calls > 1 {
						sum := sha256.Sum256(f.before)
						return hex.EncodeToString(sum[:]), true
					}
					return "late-applied", queries > 1
				}
				f.reload = func(context.Context) (watcher.ReloadResult, error) {
					if !template {
						h.backend = &contractBackend{fixture: "normal"}
					}
					reply := watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}
					if result != "event-first" {
						reply.Results = []watcher.SourceResult{{Source: "a.json", Result: result}}
					}
					return reply, nil
				}
				w := request(t, h, key, "POST", "/admin/v1/accounts/delete", writeBody("delete"), nil)

				wantCode(t, w, 409, "account_refused")
				if strings.Contains(logs.String(), "account rollback failed") {
					t.Fatal("restored original identity was reported as failure")
				}
				got, err := os.ReadFile(f.path)
				if err != nil || !bytes.Equal(got, f.before) || f.calls != 2 {
					t.Fatal("failed deletion was not restored and rescanned")
				}
			})
		}
	}
}
