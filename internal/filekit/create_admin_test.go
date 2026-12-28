package filekit_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

func TestAccountCreateCleanupFailureDaily(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "applied"
		if refused {
			name = "account_refused"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "accounts"), 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "accounts", "a.json")
			fixture := &cleanupWriteFixture{path: path, refused: refused}
			var logs bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			st := store.OpenMemory()
			hash, err := store.HashPassword("test-password-1")
			if err != nil {
				t.Fatal(err)
			}
			actor := store.AuditActor{AuthMethod: store.AuthCLIOffline}
			user, err := st.InitFirstAdminWithHash("admin", hash, actor, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			key, _, err := st.CreateToken(user.ID, "test", nil, nil, actor, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			h := admin.New(st, false, fixture, nil, fixture, hook.NewGuard(log), log, admin.WriteConfig{DataDir: dir, Validator: fixture, Hashes: fixture})
			t.Cleanup(h.Close)
			removals := 0
			t.Cleanup(filekit.SetCreateTempRemoveForTest(func(string) error {
				removals++
				return os.ErrPermission
			}))
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/admin/v1/accounts/create", strings.NewReader(`{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"test-only-input"}}`))
			r.RemoteAddr = "127.0.0.1:1234"
			r.Host = "localhost"
			r.Header.Set("Authorization", "Bearer "+key)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var result struct {
				Account, Result string
				Error           struct{ Code string }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if refused {
				if w.Code != 409 || result.Error.Code != "account_refused" || fixture.calls != 2 {
					t.Fatal("refused publication did not recover", w.Code, fixture.calls)
				}
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused publication remains", err)
				}
			} else {
				if w.Code != 200 || result.Account != "a" || result.Result != "applied" || fixture.calls != 1 {
					t.Fatal("published file did not apply", w.Code, fixture.calls)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatal("published file missing or permissions changed", err)
				}
			}
			if removals != 1 || !strings.Contains(logs.String(), "remove temporary file") || !strings.Contains(logs.String(), `"published":true`) || !strings.Contains(logs.String(), `"level":"ERROR"`) {
				t.Fatal("cleanup failure or publication status was not reported")
			}
			if strings.Contains(logs.String(), "account rollback failed") || strings.Contains(w.Body.String()+logs.String(), "test-only-input") {
				t.Fatal("recovery failed or private input leaked")
			}
			temps, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".a.json.*"))
			if err != nil || len(temps) != 1 {
				t.Fatal("injected cleanup did not leave exactly one temporary name", err)
			}
		})
	}
}

type cleanupWriteFixture struct {
	admin.Backend
	path    string
	refused bool
	calls   int
}

func (*cleanupWriteFixture) ValidateAccountSettings(string, json.RawMessage) error { return nil }

func (*cleanupWriteFixture) ListsModels(string) bool { return true }

func (*cleanupWriteFixture) AdminAccounts(time.Time) []engine.AdminAccount { return nil }

func (f *cleanupWriteFixture) AccountHash(string) (string, bool) {
	if f.calls == 0 {
		return "", false
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), true
}

func (f *cleanupWriteFixture) Reload(context.Context) (watcher.ReloadResult, error) {
	f.calls++
	result := "applied"
	if f.refused && f.calls == 1 {
		result = "refused"
	}
	return watcher.ReloadResult{Results: []watcher.SourceResult{{Source: "a.json", Result: result}}, WatchErrors: []string{}}, nil
}
