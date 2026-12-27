package main

import (
	"crypto/rand"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func zeroRequest(t *testing.T, addr, method, path, body, key string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw), res.Header
}

func TestRunZeroAccounts(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "ignored entries"}[ignored], func(t *testing.T) {
			d := deploy(t, "127.0.0.1:0", allPlugins, nil)
			if ignored {
				for _, name := range []string{".hidden.json", "README.md", "upper.JSON"} {
					write(t, filepath.Join(d.accounts, name), "invalid account content")
				}
				if err := os.Mkdir(filepath.Join(d.accounts, "sub.json"), 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(d.accounts, "sub.json", "nested.json"), "invalid")
			}
			key := rand.Text() + rand.Text()
			t.Setenv("GODWIT_TEST_ZERO_ADMIN", key)
			write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_ZERO_ADMIN\nmodels:\n  test-model: {}\n")
			r := start(t, d.config)
			addr := r.started(t)
			status, body, headers := zeroRequest(t, addr, "POST", "/v1/chat/completions", chatRequest, callerKey)
			if status != 404 || gjson.Get(body, "error.code").Str != "model_not_found" || headers.Get("X-Godwit-Outcome") != "refused" {
				t.Fatalf("empty Chat: %d %s %v", status, body, headers)
			}
			status, body, _ = zeroRequest(t, addr, "GET", "/admin/v1/accounts", "", key)
			if status != 200 || gjson.Get(body, "accounts.#").Int() != 0 || gjson.Get(body, "discovery_storage").Str != "memory" || !gjson.Get(body, "snapshot_at").Exists() {
				t.Fatalf("empty management list: %d %s", status, body)
			}
			warns := r.records("WARN", "no accounts loaded")
			if len(warns) != 1 || warns[0].Get("dir").Str != d.accounts || strings.Index(r.logs.String(), "no accounts loaded") > strings.Index(r.logs.String(), "godwit started") {
				t.Fatalf("startup warning missing or late: %s", r.logs)
			}
			if len(r.records("WARN", "models configuration names a model no account serves")) != 1 {
				t.Fatalf("unserved model warning missing: %s", r.logs)
			}
			if err := r.stop(t, 3*time.Second); err != nil {
				t.Fatal(err)
			}
			if errors := r.records("ERROR", ""); len(errors) != 0 {
				t.Fatalf("empty background workers or shutdown failed: %v", errors)
			}
		})
	}
}

func TestRunZeroAccountsPreservesState(t *testing.T) {
	d := deployWith(t, "127.0.0.1:0", allPlugins, nil, stateInFile)

	original := "{\n  \"version\":2,\"cooldowns\":[{\"account_id\":\"old\",\"until\":\"2099-01-01T00:00:00Z\"}],\"quotas\":[],\"affinities\":[]\n}\n"
	write(t, stateFile(d), original)
	write(t, stateFile(d)+".bak", original+" ")
	r := start(t, d.config)
	r.started(t)
	if rec := readBack(t, r); rec.Get("placed").Int() != 0 || rec.Get("skipped.cooldown_unknown_account").Int() != 1 {
		t.Fatalf("unknown saved account not skipped: %s", rec)
	}
	if err := r.stop(t, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if string(readState(t, d)) != original || readFile(t, stateFile(d)+".bak") != original+" " {
		t.Fatal("zero-account startup/shutdown changed the state file or backup")
	}
}

func TestRunRefusesMissingOrUnreadableAccountsDirectory(t *testing.T) {
	for _, missing := range []bool{true, false} {
		t.Run(map[bool]string{true: "missing", false: "unreadable"}[missing], func(t *testing.T) {
			if !missing && os.Geteuid() == 0 {
				t.Skip("root can read directories without read permission")
			}
			addr := freeAddr(t)
			d := deploy(t, addr, allPlugins, nil)
			if missing {
				if err := os.Remove(d.accounts); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Chmod(d.accounts, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.Chmod(d.accounts, 0o700); err != nil { //nolint:gosec
						t.Error(err)
					}
				})
			}
			r := start(t, d.config)
			err := r.wait(t, 3*time.Second)
			if err == nil || !strings.Contains(err.Error(), d.accounts) || startRecord(r) != "" || dials(addr) {
				t.Fatalf("unreadable accounts directory accepted: %v; %s", err, r.logs)
			}
		})
	}
}
