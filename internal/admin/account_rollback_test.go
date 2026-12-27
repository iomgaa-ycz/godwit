package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

func TestAccountRollbackConfirmsTargetState(t *testing.T) {
	for _, action := range []string{"create", "update", "delete"} {
		for _, outcome := range []string{"failed", "refused", "invalid", "directory-failed", "event-first", "applied", "other-failure", "watch-errors"} {
			for _, restored := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/restored=%t", action, outcome, restored), func(t *testing.T) {
					h, key, f := accountWriteFixture(t, action, "success")
					var logs bytes.Buffer
					h.log = slog.New(slog.NewJSONHandler(&logs, nil))
					sum := sha256.Sum256(f.before)
					hash, known := hex.EncodeToString(sum[:]), action != "create"
					f.hash = func(string) (string, bool) { return hash, known }
					f.reload = func(context.Context) (watcher.ReloadResult, error) {
						reply := watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}
						if f.calls == 1 {

							if action == "delete" {
								hash, known = "", false
								h.backend = &contractBackend{fixture: "empty"}
							} else {
								data, err := os.ReadFile(f.path)
								if err != nil {
									t.Fatal(err)
								}
								sum := sha256.Sum256(data)
								hash, known = hex.EncodeToString(sum[:]), true
								h.backend = &contractBackend{fixture: "normal"}
							}
							reply.Results = []watcher.SourceResult{{Source: "a.json", Result: "refused"}}
							return reply, nil
						}
						if restored {
							sum := sha256.Sum256(f.before)
							hash, known = hex.EncodeToString(sum[:]), action != "create"
							fixture := "normal"
							if action == "create" {
								fixture = "empty"
							}
							h.backend = &contractBackend{fixture: fixture}
						}
						switch outcome {
						case "event-first":
						case "directory-failed":
							reply.Results = []watcher.SourceResult{{Source: "accounts", Result: "failed"}}
						case "other-failure":
							reply.Results = []watcher.SourceResult{{Source: "other.json", Result: "failed"}}
						case "watch-errors":
							reply.WatchErrors = []string{"accounts"}
						default:
							reply.Results = []watcher.SourceResult{{Source: "a.json", Result: outcome}}
						}
						return reply, nil
					}
					w := request(t, h, key, "POST", "/admin/v1/accounts/"+action, writeBody(action), nil)
					if restored {
						wantCode(t, w, 409, "account_refused")
					} else {
						wantCode(t, w, 500, "internal_error")
					}
					if strings.Contains(logs.String(), "account rollback failed") == restored || f.calls != 2 {
						t.Fatal("recovery failure was not classified and logged correctly")
					}
					data, err := os.ReadFile(f.path)
					if action == "create" {
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatal("created file was not removed")
						}
					} else if err != nil || !bytes.Equal(data, f.before) {
						t.Fatal("original file bytes were not restored")
					}
					if strings.Contains(w.Body.String()+logs.String(), "test-only-credential") {
						t.Fatal("recovery exposed private account data")
					}
				})
			}
		}
	}
}

func TestCreateRollbackRequiresRuntimeAccountAbsence(t *testing.T) {
	h, key, f := accountWriteFixture(t, "create", "success")
	f.hash = func(string) (string, bool) { return "", false }
	f.reload = func(context.Context) (watcher.ReloadResult, error) {
		return watcher.ReloadResult{Results: []watcher.SourceResult{{Source: "a.json", Result: "refused"}}}, nil
	}

	w := request(t, h, key, "POST", "/admin/v1/accounts/create", writeBody("create"), nil)
	wantCode(t, w, 500, "internal_error")
	if f.calls != 2 {
		t.Fatal("missing recovery catch-up")
	}
}

func TestAccountRollbackPreservesPreviouslyAppliedIdentity(t *testing.T) {
	for _, prior := range []string{"never-loaded", "older-version"} {
		for _, outcome := range []string{"refused", "invalid", "directory-failed", "event-first"} {
			t.Run(prior+"/"+outcome, func(t *testing.T) {
				h, key, f := accountWriteFixture(t, "update", "success")
				var logs bytes.Buffer
				h.log = slog.New(slog.NewJSONHandler(&logs, nil))
				hash, known := "", prior == "older-version"
				if known {
					sum := sha256.Sum256([]byte("previously applied version"))
					hash = hex.EncodeToString(sum[:])
				} else {
					h.backend = &contractBackend{fixture: "empty"}
				}
				f.hash = func(string) (string, bool) { return hash, known }
				f.reload = func(context.Context) (watcher.ReloadResult, error) {
					source, result := "a.json", "refused"
					if f.calls > 1 {
						result = outcome
						if outcome == "directory-failed" {
							source, result = "accounts", "failed"
						}
					}
					reply := watcher.ReloadResult{Results: []watcher.SourceResult{{Source: source, Result: result}}}
					if f.calls > 1 && outcome == "event-first" {
						reply.Results = nil
					}
					return reply, nil
				}
				w := request(t, h, key, "POST", "/admin/v1/accounts/update", writeBody("update"), nil)
				wantCode(t, w, 409, "account_refused")
				data, err := os.ReadFile(f.path)
				if err != nil || !bytes.Equal(data, f.before) || f.calls != 2 {
					t.Fatal("original bytes were not restored and rescanned")
				}
				if strings.Contains(logs.String(), "account rollback failed") {
					t.Fatal("unchanged prior identity was reported as rollback failure")
				}
			})
		}
	}
}

func TestAccountRollbackAcceptsOriginalFileHashOnlyWithRestoredBytes(t *testing.T) {
	for _, prior := range []string{"never-loaded", "older-version"} {
		for _, restoredBytes := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/restored-bytes=%t", prior, restoredBytes), func(t *testing.T) {
				h, key, f := accountWriteFixture(t, "update", "success")
				f.hash = func(string) (string, bool) {
					if f.calls == 0 {
						return "older-identity", prior == "older-version"
					}
					if f.calls == 1 {
						return "unrelated-identity", true
					}
					sum := sha256.Sum256(f.before)
					return hex.EncodeToString(sum[:]), true
				}
				f.reload = func(context.Context) (watcher.ReloadResult, error) {
					if f.calls == 2 && !restoredBytes {
						f.put([]byte("external-edit"))
					}
					return watcher.ReloadResult{Results: []watcher.SourceResult{{Source: "a.json", Result: "refused"}}}, nil
				}
				w := request(t, h, key, "POST", "/admin/v1/accounts/update", writeBody("update"), nil)
				if restoredBytes {
					wantCode(t, w, 409, "account_refused")
				} else {
					wantCode(t, w, 500, "internal_error")
				}
				data, err := os.ReadFile(f.path)
				want := f.before
				if !restoredBytes {
					want = []byte("external-edit")
				}
				if err != nil || !bytes.Equal(data, want) || f.calls != 2 {
					t.Fatal("unexpected recovery file or catch-up count")
				}
			})
		}
	}
}
