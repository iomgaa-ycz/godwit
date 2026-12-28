package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAccountCLIDirectProxyResponse(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	credentialInput(t, "test-only-input\n")
	for _, operation := range []string{"add", "update"} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprint(operation, raw), func(t *testing.T) {
				if _, err := os.Stdin.Seek(0, 0); err != nil {
					t.Fatal(err)
				}
				wire := `{"account":"direct","result":"applied","reload":{"results":[{"source":"direct.json","result":"applied","reason":null}],"watch_errors":[]}}`
				requests := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests++
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["account"] != "direct" {
						t.Error("wrong account request")
					}
					_, _ = io.WriteString(w, wire)
				}))
				defer server.Close()
				t.Setenv("GODWIT_URL", server.URL)
				args := []string{"accounts", operation, "direct", "-proxy", "direct"}
				if raw {
					args = append(args, "-json")
				}
				var out, diagnostic bytes.Buffer
				code := cli(t.Context(), args, &out, &diagnostic)
				if code != 0 || requests != 1 || diagnostic.Len() != 0 || !strings.Contains(out.String(), "direct.json") || raw && out.String() != wire {
					t.Fatal("public direct sentinel suppressed a successful account response", code)
				}
			})
		}
	}
}

func TestAccountCLIStillRejectsReflectedPrivateInputs(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, tc := range []struct{ name, patch, marker string }{
		{"key", `{"proxy":"direct"}`, fakeAdminKey},
		{"credential", `{"credential":"direct","proxy":"direct"}`, "direct"},
		{"proxy", `{"proxy":"https://test-only-proxy.example:444"}`, "https://test-only-proxy.example:444"},
	} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprint(tc.name, raw), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "patch.json")
				write(t, path, tc.patch)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = fmt.Fprintf(w, `{"account":"a","result":"applied","reload":{"results":[{"source":"other.json","result":"invalid","reason":%q}],"watch_errors":[]}}`, tc.marker)
				}))
				defer server.Close()
				t.Setenv("GODWIT_URL", server.URL)
				args := []string{"accounts", "update", "a", "-patch", path}
				if raw {
					args = append(args, "-json")
				}
				var out, diagnostic bytes.Buffer
				if code := cli(t.Context(), args, &out, &diagnostic); code != 1 || out.Len() != 0 || strings.Contains(diagnostic.String(), tc.marker) {
					t.Fatal("private input reflection was exposed")
				}
			})
		}
	}
}

func TestAccountCLIValidatesConnectionBeforeCredentialInput(t *testing.T) {
	for _, tc := range []struct{ name, key, url, diagnostic string }{
		{"missing-key", "", "http://127.0.0.1:1", "GODWIT_ADMIN_TOKEN"},
		{"short-key", "short", "http://127.0.0.1:1", "GODWIT_ADMIN_TOKEN"},
		{"whitespace-key", fakeAdminKey + " ", "http://127.0.0.1:1", "GODWIT_ADMIN_TOKEN"},
		{"invalid-url", fakeAdminKey, "test-only-invalid-url", "-url must"},
	} {
		for _, operation := range []string{"add", "update"} {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				t.Setenv("GODWIT_ADMIN_TOKEN", tc.key)
				t.Setenv("GODWIT_URL", tc.url)
				input, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := input.Close(); err != nil {
						t.Error(err)
					}
					if err := writer.Close(); err != nil {
						t.Error(err)
					}
				}()
				previous := os.Stdin
				os.Stdin = input
				defer func() { os.Stdin = previous }()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				args := []string{"accounts", operation, "a"}
				if operation == "update" {
					args = append(args, "-credential")
				}
				var out, diagnostic bytes.Buffer
				done := make(chan int, 1)
				go func() { done <- cli(ctx, args, &out, &diagnostic) }()
				select {
				case code := <-done:
					if code != 2 || out.Len() != 0 || !strings.Contains(diagnostic.String(), tc.diagnostic) || strings.Contains(diagnostic.String(), "cannot read credential") || strings.Count(diagnostic.String(), "Usage of") != 1 {
						t.Fatal("wrong configuration error before credential input", code)
					}
				case <-time.After(time.Second):
					cancel()
					<-done
					t.Fatal("known connection error blocked on an open credential pipe")
				}
			})
		}
	}
}
