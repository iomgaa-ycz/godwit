package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

func TestAccountCLIShortCredentialMatchesIdentifiers(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, operation := range []string{"add", "update"} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprint(operation, raw), func(t *testing.T) {
				fileFlag := "definition"
				if operation == "update" {
					fileFlag = "patch"
				}
				path := filepath.Join(t.TempDir(), "input.json")
				write(t, path, `{"adapter":"up","models":["m"],"credential":"x","proxy":"direct"}`)
				wire := `{"account":"x","result":"applied","reload":{"results":[{"source":"x.json","result":"applied","reason":null}],"watch_errors":[]}}`
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, wire) }))
				defer server.Close()
				t.Setenv("GODWIT_URL", server.URL)
				args := []string{"accounts", operation, "x", "-" + fileFlag, path}
				if raw {
					args = append(args, "-json")
				}
				var out, diagnostic bytes.Buffer
				if code := cli(t.Context(), args, &out, &diagnostic); code != 0 || diagnostic.Len() != 0 || !strings.Contains(out.String(), "x.json") || raw && out.String() != wire {
					t.Fatal("short credential suppressed contract identifiers", code, diagnostic.String())
				}
			})
		}
	}
}

func TestAdminResponseReflectionUsesFullPaths(t *testing.T) {
	credential := "test-only-input"
	writeReply := func(account, reload string) string {
		return fmt.Sprintf(`{"account":%q,"result":"applied","reload":%s}`, account, reload)
	}
	for _, tc := range []struct {
		name, operation, wire, diagnostic string
		status                            int
	}{
		{"duplicate-results-object", "update_account", writeReply("x", `{"results":{"evil":{"source":"test-only-input"}},"results":[],"watch_errors":[]}`), "format", 1},
		{"source-identifier", "update_account", writeReply(credential, `{"results":[{"source":"test-only-input.json","result":"applied","reason":null}],"watch_errors":[]}`), "", 0},
		{"directory-identifier", "update_account", writeReply("x", `{"results":[],"watch_errors":["test-only-input"]}`), "account operation applied", 4},
		{"reason-substring", "update_account", writeReply("x", `{"results":[{"source":"x.json","result":"invalid","reason":"prefix test-only-input suffix"}],"watch_errors":[]}`), "credential or proxy", 1},
		{"reason-escaped", "update_account", writeReply("x", `{"results":[{"source":"x.json","result":"invalid","reason":"test-only-\u0069nput"}],"watch_errors":[]}`), "credential or proxy", 1},
		{"reason-duplicate", "update_account", writeReply("x", `{"results":[{"source":"x.json","result":"invalid","reason":"test-only-input","reason":null}],"watch_errors":[]}`), "credential or proxy", 1},
		{"error-message", "update_account", `{"error":{"code":"invalid_account","message":"test-only-input"}}`, "credential or proxy", 1},
		{"nested-account-name", "presets", `{"presets":[{"id":"up","adapter":"up","description":"public","settings":{"items":[{"account":"test-only-input"}]}}]}`, "credential or proxy", 1},
		{"nested-source-name", "presets", `{"presets":[{"id":"up","adapter":"up","description":"public","settings":{"source":"test-only-input"}}]}`, "credential or proxy", 1},
		{"proxy-value", "update_account", writeReply("x", `{"results":[{"source":"x.json","result":"invalid","reason":"prefix https://proxy.example suffix"}],"watch_errors":[]}`), "credential or proxy", 1},
		{"direct-proxy-value", "update_account", writeReply("x", `{"results":[{"source":"x.json","result":"invalid","reason":"direct"}],"watch_errors":[]}`), "credential or proxy", 1},
		{"key-identifier", "update_account", writeReply(fakeAdminKey, `{"results":[],"watch_errors":[]}`), "management token", 1},
		{"key-source", "update_account", writeReply("x", fmt.Sprintf(`{"results":[{"source":%q,"result":"applied","reason":null}],"watch_errors":[]}`, fakeAdminKey+".json")), "management token", 1},
		{"key-directory", "update_account", writeReply("x", fmt.Sprintf(`{"results":[],"watch_errors":[%q]}`, fakeAdminKey)), "management token", 1},
		{"key-field-name", "presets", fmt.Sprintf(`{"presets":[{"id":"up","adapter":"up","description":"public","settings":{%q:0}}]}`, fakeAdminKey), "management token", 1},
		{"key-escaped-field-name", "presets", fmt.Sprintf(`{"presets":[{"id":"up","adapter":"up","description":"public","settings":{"%s":0}}]}`, strings.ReplaceAll(fakeAdminKey, "t", `\u0074`)), "management token", 1},
	} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprint(tc.name, raw), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.wire) }))
				defer server.Close()
				body := map[string]any{"account": "x", "patch": map[string]any{"credential": credential, "proxy": "https://proxy.example"}}
				if tc.name == "direct-proxy-value" {
					body["patch"].(map[string]any)["proxy"] = "direct"
				}
				var out, diagnostic bytes.Buffer
				code := adminRequest(context.Background(), "POST", server.URL, admincontract.Operation{ID: tc.operation}, fakeAdminKey, body, raw, &out, &diagnostic)
				if code != tc.status || tc.diagnostic != "" && !strings.Contains(diagnostic.String(), tc.diagnostic) {
					t.Fatal("incorrect reflection classification", code, diagnostic.String())
				}
				if tc.status == 1 && (out.Len() != 0 || strings.Contains(diagnostic.String(), credential) || strings.Contains(diagnostic.String(), fakeAdminKey) || strings.Contains(diagnostic.String(), "https://proxy.example")) {
					t.Fatal("private reflection reached output")
				}
				if tc.status == 0 && raw && out.String() != tc.wire {
					t.Fatal("identifier response was changed")
				}
			})
		}
	}
}
