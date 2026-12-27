package admin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

func TestAccountCreateCleanupFailure(t *testing.T) {
	for _, mode := range []string{"success", "account_refused", "changed-after", "reload_timeout", "reload_unavailable", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "create", mode)
			var logs bytes.Buffer
			h.log = slog.New(slog.NewJSONHandler(&logs, nil))
			if mode == "reload_timeout" {
				f.reload = func(context.Context) (watcher.ReloadResult, error) {
					return watcher.ReloadResult{}, context.DeadlineExceeded
				}
			}
			external := filepath.Join(filepath.Dir(f.path), "not-created")
			if mode == "conflict" {
				if err := os.Symlink(external, f.path); err != nil {
					t.Fatal(err)
				}
			}
			w := request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil)
			calls := 1
			switch mode {
			case "account_refused", "changed-after":
				wantCode(t, w, 409, "account_refused")
				if mode == "account_refused" {
					calls = 2
					if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("refused publication not removed", err)
					}
				} else if b, err := os.ReadFile(f.path); err != nil || string(b) != "external-edit" {
					t.Fatal("external change overwritten", err)
				}
			case "reload_timeout":
				wantCode(t, w, 504, "reload_timeout")
			case "reload_unavailable":
				wantCode(t, w, 503, "reload_unavailable")
			case "conflict":
				calls = 0
				wantCode(t, w, 409, "account_exists")
				if got, err := os.Readlink(f.path); err != nil || got != external {
					t.Fatal("conflicting entry replaced", err)
				}
			default:
				if w.Code != 200 {
					t.Fatalf("published account was not applied: %d %s", w.Code, w.Body.String())
				}
			}
			if mode == "success" || mode == "reload_timeout" || mode == "reload_unavailable" {
				info, err := os.Stat(f.path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatal("published file missing or permissions changed", err)
				}
				retry := request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil)
				wantCode(t, retry, 409, "account_exists")
			}
			if f.calls != calls {
				t.Fatalf("catch-up calls = %d, want %d", f.calls, calls)
			}
			injected := os.Getenv("GODWIT_TEST_CREATE_CLEANUP_FAILURE") == "1"
			if strings.Contains(logs.String(), "remove temporary file") != injected {
				t.Fatal("cleanup failure diagnostic missing or unexpected")
			}
			if injected {
				if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), `"published":`+fmt.Sprint(mode != "conflict")) {
					t.Fatal("publication status missing from cleanup error")
				}
				if mode == "conflict" && (!strings.Contains(logs.String(), "file exists") || !strings.Contains(logs.String(), "permission denied")) {
					t.Fatal("conflict or cleanup error lost")
				}
			}
			entries, err := os.ReadDir(filepath.Dir(f.path))
			if err != nil {
				t.Fatal(err)
			}
			temps := 0
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".a.json.") {
					temps++
				}
			}
			if (temps == 1) != injected || temps > 1 {
				t.Fatal("unexpected temporary-file state", temps)
			}
			if strings.Contains(w.Body.String()+logs.String(), "test-only-credential") || strings.Contains(logs.String(), "account rollback failed") {
				t.Fatal("private input leaked or recovery failed")
			}
		})
	}
}
