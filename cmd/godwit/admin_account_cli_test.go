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
	"sync/atomic"
	"testing"
	"time"
)

func credentialInput(t *testing.T, text string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = input
	t.Cleanup(func() {
		os.Stdin = previous
		if err := input.Close(); err != nil {
			t.Error(err)
		}
	})
}

func TestAccountCLIAssembly(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	credentialInput(t, "test-only-new-credential\n\n")
	for _, tc := range []struct {
		args       []string
		path, body string
	}{
		{[]string{"accounts", "add", "a", "-preset", "openai", "-adapter", "openai-compat", "-models", "upstream=alias,other", "-settings", `{"base_url":"https://upstream.example/v1"}`, "-proxy", "direct"}, "create", `{"account":"a","preset":"openai","definition":{"adapter":"openai-compat","models":[{"name":"upstream","alias":"alias"},"other"],"settings":{"base_url":"https://upstream.example/v1"},"proxy":"direct","credential":"test-only-new-credential"}}`},
		{[]string{"accounts", "update", "a", "-models", "new", "-credential"}, "update", `{"account":"a","patch":{"models":["new"],"credential":"test-only-new-credential"}}`},
		{[]string{"accounts", "update", "a", "-proxy", "direct"}, "update", `{"account":"a","patch":{"proxy":"direct"}}`},
		{[]string{"accounts", "add", "a", "-adapter", "openai-compat", "-models", "m", "-auto-models", "-exclude-models", "x-*,re:^y$"}, "create", `{"account":"a","definition":{"adapter":"openai-compat","models":["m"],"auto_models":true,"exclude_models":["x-*","re:^y$"],"credential":"test-only-new-credential"}}`},
		{[]string{"accounts", "add", "a", "-adapter", "up", "-auto-models=false"}, "create", `{"account":"a","definition":{"adapter":"up","auto_models":false,"credential":"test-only-new-credential"}}`},
		{[]string{"accounts", "update", "a", "-auto-models=false", "-exclude-models", "a,b"}, "update", `{"account":"a","patch":{"auto_models":false,"exclude_models":["a","b"]}}`},
		{[]string{"accounts", "update", "a", "-exclude-models", "a,,b,"}, "update", `{"account":"a","patch":{"exclude_models":["a","","b",""]}}`},
		{[]string{"accounts", "delete", "a"}, "delete", `{"account":"a"}`},
	} {
		t.Run(tc.path+tc.body, func(t *testing.T) {
			if _, err := os.Stdin.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.URL.Path != "/admin/v1/accounts/"+tc.path {
					t.Error("wrong route")
				}
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				var actual, want any
				if json.Unmarshal(b, &actual) != nil || json.Unmarshal([]byte(tc.body), &want) != nil {
					t.Error("invalid JSON")
				}
				actualJSON, _ := json.Marshal(actual)
				wantJSON, _ := json.Marshal(want)
				if !bytes.Equal(actualJSON, wantJSON) {
					t.Error("wrong body assembly")
				}
				_, _ = io.WriteString(w, `{"account":"a","result":"applied","reload":{"results":[],"watch_errors":[]}}`)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var out, diagnostics bytes.Buffer
			if code := cli(t.Context(), tc.args, &out, &diagnostics); code != 0 {
				t.Fatal("CLI failed", code, diagnostics.String())
			}
			if requests != 1 {
				t.Fatal("request not sent exactly once")
			}
			for _, secret := range []string{"test-only-new-credential", "https://upstream.example/v1"} {
				if strings.Contains(out.String()+diagnostics.String(), secret) {
					t.Fatal("private input escaped")
				}
			}
		})
	}
}

func TestAccountCLIConflictsAndSafeUsage(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	dir := t.TempDir()
	definition := filepath.Join(dir, "definition.json")
	write(t, definition, `{"adapter":"up","models":["m"],"settings":{},"proxy":"direct","credential":"test-only-private"}`)
	for _, name := range []string{"adapter", "models", "settings", "proxy", "credential"} {
		args := []string{"accounts", "update", "a", "-patch", definition, "-" + name}
		if name != "credential" {
			args = append(args, "test-only-invalid-argument")
		}
		var out, diagnostics bytes.Buffer
		if code := cli(t.Context(), args, &out, &diagnostics); code != 2 || out.Len() != 0 || strings.Count(diagnostics.String(), "Usage of") != 1 || !strings.Contains(diagnostics.String(), "-"+name) {
			t.Fatal("incorrect conflict diagnostic", name, code)
		}
		if strings.Contains(diagnostics.String(), "test-only") {
			t.Fatal("argument leaked")
		}
	}
	auto := filepath.Join(dir, "auto.json")
	write(t, auto, `{"auto_models":true,"exclude_models":["x"]}`)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"auto-models", []string{"accounts", "update", "a", "-patch", auto, "-auto-models"}},
		{"exclude-models", []string{"accounts", "update", "a", "-patch", auto, "-exclude-models", "test-only-invalid-argument"}},
	} {
		var out, diagnostics bytes.Buffer
		if code := cli(t.Context(), tc.args, &out, &diagnostics); code != 2 || out.Len() != 0 || strings.Count(diagnostics.String(), "Usage of") != 1 || !strings.Contains(diagnostics.String(), "-"+tc.name) {
			t.Fatal("incorrect conflict diagnostic", tc.name, code)
		}
		if strings.Contains(diagnostics.String(), "test-only") {
			t.Fatal("argument leaked")
		}
	}
	for _, args := range [][]string{{"accounts", "add", "a", "-definition", definition, "-models", "m"}, {"accounts", "update", "a", "-settings", "test-only-invalid-json"}, {"presets", "-json=test-only-invalid-bool"}, {"accounts", "add", "a", "-adapter"}} {
		var out, diagnostics bytes.Buffer
		if code := cli(t.Context(), args, &out, &diagnostics); code != 2 || strings.Count(diagnostics.String(), "Usage of") != 1 || strings.Contains(diagnostics.String(), "test-only") {
			t.Fatal("unsafe or repeated usage", code, diagnostics.String())
		}
	}
}

func TestAdminErrorStreamsAndIntegerSpellings(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, raw := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(409)
			_, _ = io.WriteString(w, `{"error":{"code":"account_exists","message":"Conflict"}}`)
		}))
		t.Setenv("GODWIT_URL", server.URL)
		file := filepath.Join(t.TempDir(), "definition.json")
		write(t, file, `{"credential":"test-only-private"}`)
		args := []string{"accounts", "add", "a", "-definition", file}
		if raw {
			args = append(args, "-json")
		}
		var out, diagnostics bytes.Buffer
		code := cli(t.Context(), args, &out, &diagnostics)
		server.Close()
		if code != 3 || !strings.Contains(diagnostics.String(), "account_exists") || (!raw && out.Len() != 0) || (raw && !strings.Contains(out.String(), "account_exists")) {
			t.Fatal("incorrect error streams", code)
		}
	}
	for _, number := range []string{"1", "1.0", "1e0", "100e-2", "-0", "0.000e99999999", "2e99999999999999999999", "18446744073709551616"} {
		if !adminInteger(json.RawMessage(number)) {
			t.Fatal("contract integer rejected", number)
		}
	}
	for _, number := range []string{`"1"`, "1.5", "-1", "1e-99999999999999999999", "null"} {
		if adminInteger(json.RawMessage(number)) {
			t.Fatal("invalid integer accepted", number)
		}
	}
	var out bytes.Buffer
	if err := adminTable(&out, "reload", []byte(`{"results":[],"watch_errors":["x\t\ncontrol"]}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `["x\t\ncontrol"]`) {
		t.Fatal("watch errors cell not JSON escaped")
	}
}

func TestAccountCLIRejectsDuplicateJSONNames(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	credentialInput(t, "test-only-private-stdin\n")
	for _, input := range []struct{ name, raw string }{
		{"top-level", `{"credential":"test-only-private-first","credential":"test-only-private-last"}`},
		{"nested", `{"settings":{"test-only-private-name":1,"test-only-private-name":2}}`},
		{"array", `{"settings":{"items":[{"test-only-private-name":1,"test-only-private-name":2}]}}`},
		{"escaped", `{"settings":{"test-only-private-name":1,"test-only-private-\u006eame":2}}`},
	} {
		for _, flagName := range []string{"definition", "patch", "settings"} {
			t.Run(input.name+"/"+flagName, func(t *testing.T) {
				requests := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					requests++
					_, _ = io.WriteString(w, `{"account":"a","result":"applied","reload":{"results":[],"watch_errors":[]}}`)
				}))
				defer server.Close()
				t.Setenv("GODWIT_URL", server.URL)
				operation := "update"
				if flagName == "definition" {
					operation = "add"
				}
				value := input.raw
				if flagName != "settings" {
					value = filepath.Join(t.TempDir(), "input.json")
					write(t, value, input.raw)
				}
				var out, diagnostics bytes.Buffer
				code := cli(t.Context(), []string{"accounts", operation, "a", "-" + flagName, value}, &out, &diagnostics)
				if code != 2 || requests != 0 || out.Len() != 0 || strings.Count(diagnostics.String(), "Usage of") != 1 {
					t.Fatal("duplicate JSON input was not rejected before dispatch")
				}
				if !strings.Contains(diagnostics.String(), "-"+flagName) || strings.Contains(diagnostics.String(), "test-only-private") {
					t.Fatal("duplicate JSON diagnostic omitted flag or exposed input")
				}
			})
		}
	}
}

func TestAccountCLIPropagatesReloadFailures(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	credentialInput(t, "test-only-input\n")
	for _, operation := range []string{"add", "update", "delete"} {
		for _, outcome := range []string{"invalid", "refused", "failed", "skipped", "watch_errors"} {
			for _, raw := range []bool{false, true} {
				t.Run(operation+outcome+fmt.Sprint(raw), func(t *testing.T) {
					nested := `{"results":[{"source":"other.json","result":"` + outcome + `","reason":null}],"watch_errors":[]}`
					if outcome == "watch_errors" {
						nested = `{"results":[],"watch_errors":["accounts"]}`
					}
					wire := `{"account":"a","result":"applied","reload":` + nested + `}`
					requests := 0
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { requests++; _, _ = io.WriteString(w, wire) }))
					defer server.Close()
					t.Setenv("GODWIT_URL", server.URL)
					args := []string{"accounts", operation, "a"}
					if raw {
						args = append(args, "-json")
					}
					var out, diagnostic bytes.Buffer
					if code := cli(t.Context(), args, &out, &diagnostic); code != 4 {
						t.Fatal("missing reload failure exit", code)
					}
					if requests != 1 || !strings.Contains(diagnostic.String(), "account operation applied; reload still has failures") {
						t.Fatal("missing partial-success diagnostic")
					}
					if raw && out.String() != wire || !raw && (out.Len() == 0 || !strings.Contains(out.String(), outcome)) {
						t.Fatal("missing result output")
					}
				})
			}
		}
	}
}

func TestAdminLargeIntegerFullResponsePath(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, number := range []string{"1e400", "2e99999999999999999999", "0.000e99999999"} {
		for _, raw := range []bool{false, true} {
			wire := `{"counters":[{"slot":"upstream","plugin":"up","event":"panic","count":` + number + `}]}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, wire) }))
			t.Setenv("GODWIT_URL", server.URL)
			args := []string{"counters"}
			if raw {
				args = append(args, "-json")
			}
			var out, diagnostic bytes.Buffer
			code := cli(t.Context(), args, &out, &diagnostic)
			server.Close()
			if code != 0 || !strings.Contains(out.String(), number) || diagnostic.Len() != 0 {
				t.Fatal("contract integer rejected in complete response path", number, code)
			}
		}
	}
}

func TestAccountCLICredentialPipeCancellation(t *testing.T) {
	for _, action := range []string{"add", "update"} {
		t.Run(action, func(t *testing.T) {
			t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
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
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &credentialReadContext{Context: base, entered: make(chan struct{})}
			args := []string{"accounts", action, "a", "-models", "m"}
			if action == "update" {
				args = append(args, "-credential")
			}
			var out, diagnostic bytes.Buffer
			done := make(chan int, 1)
			go func() { done <- cli(ctx, args, &out, &diagnostic) }()
			select {
			case <-ctx.entered:
			case <-time.After(time.Second):
				t.Fatal("credential read did not start")
			}
			select {
			case <-done:
				t.Fatal("credential read ended before cancellation")
			case <-time.After(30 * time.Millisecond):
			}
			cancel()
			select {
			case code := <-done:
				if code != 1 || out.Len() != 0 || diagnostic.String() != "godwit: cannot read credential from standard input\n" || requests.Load() != 0 {
					t.Fatal("cancelled credential input was not classified as other failure", code)
				}
			case <-time.After(time.Second):
				t.Fatal("credential pipe read ignored cancellation")
			}
		})
	}
}

func TestAccountCLICredentialInputFailure(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = input
	defer func() {
		os.Stdin = previous
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, args := range [][]string{{"accounts", "add", "a"}, {"accounts", "update", "a", "-credential"}} {
		var out, diagnostic bytes.Buffer
		code := cli(t.Context(), args, &out, &diagnostic)
		if code != 1 || out.Len() != 0 || diagnostic.String() != "godwit: cannot read credential from standard input\n" || requests.Load() != 0 {
			t.Fatal("credential I/O failure was not classified as other failure", code)
		}
	}
}
