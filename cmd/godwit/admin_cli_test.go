package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
)

const fakeAdminKey = "gwa_test-only-management-token-never-deploy-0000"

func replayable(doc admincontract.Document, c admintest.Case) bool {
	return !c.BrowserOnly && !doc.Paths[c.Request.Path][strings.ToLower(c.Request.Method)].BrowserOnly
}

func replayCases(t *testing.T) []admintest.Case {
	t.Helper()
	cases, err := admintest.Cases()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	var kept []admintest.Case
	for _, c := range cases {
		if replayable(doc, c) {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 || len(kept) == len(cases) {
		t.Fatal("browser cases were not filtered", len(kept), len(cases))
	}
	return kept
}

func replayArgs(t *testing.T, c admintest.Case) []string {
	t.Helper()
	args := slices.Clone(c.CLI.Args)
	if len(c.CLI.Files) == 0 {
		return args
	}
	dir := t.TempDir()
	for name, contents := range c.CLI.Files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		for i, arg := range args {
			if arg == "@"+name {
				args[i] = path
			}
		}
	}
	return args
}

func assertClientRequest(t *testing.T, r *http.Request, want admintest.Request) {
	t.Helper()
	address, err := url.ParseRequestURI(want.Path)
	if err != nil {
		t.Error(err)
		return
	}
	if r.Method != want.Method || r.URL.EscapedPath() != address.EscapedPath() || !reflect.DeepEqual(r.URL.Query(), address.Query()) {
		t.Errorf("request %s %s want %s %s", r.Method, r.URL.RequestURI(), want.Method, want.Path)
	}
	if r.Header.Get("Authorization") != "Bearer "+fakeAdminKey {
		t.Error("wrong management authorization")
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
		return
	}
	if bytes.Equal(want.Body, []byte("null")) {
		if len(b) != 0 {
			t.Errorf("unexpected body %s", b)
		}
	} else {
		var actual, expected any
		if json.Unmarshal(b, &actual) != nil || json.Unmarshal(want.Body, &expected) != nil || !reflect.DeepEqual(actual, expected) {
			t.Errorf("body %s want %s", b, want.Body)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Error("missing JSON content type")
		}
	}
}

func TestSharedContractCLIReplay(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, c := range replayCases(t) {
		t.Run(c.ID, func(t *testing.T) {
			var requests atomic.Int32
			wire := append(bytes.Clone(c.Expect.Body), '\n')
			loginStarted := (c.Request.Path == "/admin/v1/codex/login/start" || c.Request.Path == "/admin/v1/codex/login/relogin") && c.Expect.Status == 200
			final := []byte("{\"session\":\"fixture-session\",\"account\":\"a\",\"status\":\"done\",\"plan_type\":\"plus\"}\n")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				if loginStarted && n == 2 {
					if r.Method != "POST" || r.URL.Path != "/admin/v1/codex/login/status" || r.Header.Get("Authorization") != "Bearer "+fakeAdminKey {
						t.Error("incorrect login status request")
					}
					data, err := io.ReadAll(r.Body)
					if err != nil || string(data) != `{"session":"fixture-session"}` {
						t.Error("incorrect status session")
					}
					_, _ = w.Write(final)
					return
				}
				assertClientRequest(t, r, c.Request)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.Expect.Status)
				if _, err := w.Write(wire); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var stdout, stderr bytes.Buffer
			if code := cli(t.Context(), replayArgs(t, c), &stdout, &stderr); code != c.CLI.Exit {
				t.Fatalf("exit %d want %d: %s", code, c.CLI.Exit, &stderr)
			}
			wantRequests := int32(1)
			if loginStarted {
				wire = final
				wantRequests = 2
			}
			if !bytes.Equal(stdout.Bytes(), wire) {
				t.Fatalf("raw output %s want %s", stdout.Bytes(), wire)
			}
			if requests.Load() != wantRequests {
				t.Fatalf("requests %d want %d", requests.Load(), wantRequests)
			}
			if c.Expect.Status >= 300 {
				var wire struct{ Error struct{ Code string } }
				if err := json.Unmarshal(c.Expect.Body, &wire); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(stderr.String(), wire.Error.Code) {
					t.Fatal("missing diagnostic reason")
				}
			}
			if strings.Contains(stdout.String()+stderr.String(), fakeAdminKey) {
				t.Fatal("key escaped to output")
			}
		})
	}
}

func TestAdminUsage(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, args := range [][]string{
		{"accounts"},
		{"accounts", "unknown"},
		{"accounts", "list", "extra"},
		{"accounts", "restore"},
		{"accounts", "restore", "a", "extra"},
		{"accounts", "clear-cooldown"},
		{"accounts", "reset-breaker"},
		{"accounts", "reset-breaker", "a", "extra"},
		{"counters", "extra"},
		{"reload", "extra"},
		{"reload", "-admin-key", fakeAdminKey},
		{"reload", "-secret", fakeAdminKey},
		{"reload", "-log-level", "warn"},
		{"reload", "-url"},
		{"reload", "-url", "ftp://service.example"},
		{"reload", "-url", "http://user:pass@service.example"},
		{"reload", "-url", "http://service.example?key=example"},
		{"reload", "-url", "http://service.example#fragment"},
	} {
		var stdout, stderr bytes.Buffer
		if code := cli(t.Context(), args, &stdout, &stderr); code != 2 {
			t.Fatalf("%v: exit %d want 2", args, code)
		}
		if stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), fakeAdminKey) {
			t.Fatalf("bad usage streams %q %q", &stdout, &stderr)
		}
	}
	t.Setenv("GODWIT_ADMIN_TOKEN", "")
	for _, args := range [][]string{{"accounts", "list"}, {"accounts", "restore", "a"}, {"accounts", "clear-cooldown", "a"}, {"accounts", "reset-breaker", "a"}, {"reload"}, {"counters"}} {
		var stderr bytes.Buffer
		if code := cli(t.Context(), args, io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), "GODWIT_ADMIN_TOKEN") {
			t.Fatalf("missing key exit %d: %s", code, &stderr)
		}
	}
}

func TestAdminURLPrecedenceAndConnectionFailure(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	var first, second atomic.Int32
	newServer := func(count *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			count.Add(1)
			_, _ = io.WriteString(w, `{"counters":[]}`)
		}))
	}
	a, b := newServer(&first), newServer(&second)
	defer a.Close()
	defer b.Close()
	t.Setenv("GODWIT_URL", a.URL)
	if code := cli(t.Context(), []string{"counters", "-url", b.URL}, io.Discard, io.Discard); code != 0 {
		t.Fatal(code)
	}
	if code := cli(t.Context(), []string{"counters"}, io.Discard, io.Discard); code != 0 {
		t.Fatal(code)
	}
	if first.Load() != 1 || second.Load() != 1 {
		t.Fatal("wrong URL precedence")
	}
	t.Setenv("GODWIT_URL", "false")
	if code := cli(t.Context(), []string{"counters", "-url", b.URL}, io.Discard, io.Discard); code != 0 {
		t.Fatal("explicit URL must override an invalid environment value", code)
	}
	t.Setenv("GODWIT_URL", a.URL)
	b.Close()
	if code := cli(t.Context(), []string{"counters", "-url", b.URL}, io.Discard, io.Discard); code != 1 {
		t.Fatal("connection failure", code)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := cli(ctx, []string{"counters"}, io.Discard, io.Discard); code != 1 {
		t.Fatal("cancelled request", code)
	}
}

func TestAdminMalformedResponsesAndSecretOutput(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, tc := range []struct {
		operation, body string
		status, exit    int
	}{
		{"reload", "not JSON", 200, 1},
		{"reload", "null", 200, 1},
		{"reload", "{}", 200, 1},
		{"reload", `{"results":null,"watch_errors":[]}`, 200, 1},
		{"reload", `{"results":[{"source":"x","result":"unknown","reason":null}],"watch_errors":[]}`, 200, 1},
		{"accounts", `{"accounts":[null]}`, 200, 1},
		{"accounts", `{"accounts":[{}]}`, 200, 1},
		{"accounts", `{"accounts":[{"id":17}]}`, 200, 1},
		{"counters", `{"counters":{}}`, 200, 1},
		{"counters", `{"counters":[{"slot":"s","plugin":"p","event":"e","count":"broken"}]}`, 200, 1},
		{"restore", `{"account":"a","result":"restored","quota":{}}`, 200, 1},
		{"restore", `{"account":"a","result":"unknown","quota":null}`, 200, 1},
		{"restore", `{"account":"a","result":"restored"}`, 200, 1},
		{"clear-cooldown", `{"account":"a","cleared":{},"remaining":{}}`, 200, 1},
		{"reset-breaker", `{"account":"a","reset":true,"breaker":"open"}`, 200, 1},
		{"reset-breaker", `{"error":{"code":"internal_error","message":"failed"}}`, 500, 3},
		{"reload", `{"error":{"code":"bad_request"}}`, 400, 1},
		{"reload", `{"error":{"code":"` + fakeAdminKey + `","message":"rejected"}}`, 400, 1},
		{"reload", `{"error":{"code":"bad_request","message":"gwa_test-only-management-token-never-deploy-000\u0030"}}`, 400, 1},
		{"reload", `{"results":[],"watch_errors":[null]}`, 200, 1},
	} {
		t.Run(tc.operation+"/"+tc.body, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				count.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			args := []string{tc.operation, "-json"}
			if tc.operation == "accounts" {
				args = []string{"accounts", "list", "-json"}
			}
			if slices.Contains([]string{"restore", "clear-cooldown", "reset-breaker"}, tc.operation) {
				args = []string{"accounts", tc.operation, "a", "-json"}
			}
			var stdout, stderr bytes.Buffer
			if code := cli(t.Context(), args, &stdout, &stderr); code != tc.exit {
				t.Fatalf("exit %d want %d: %s", code, tc.exit, &stderr)
			}
			if count.Load() != 1 {
				t.Fatal("request retried")
			}
			if strings.Contains(stdout.String()+stderr.String(), fakeAdminKey) {
				t.Fatal("key escaped")
			}
		})
	}
}

func TestAdminReloadRequiresEverySourceApplied(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, tc := range []struct {
		name, body string
		exit       int
		table      []string
	}{
		{"skipped", `{"results":[{"source":"config.yaml","result":"skipped","reason":null}],"watch_errors":[]}`, 4, []string{"config.yaml", "skipped"}},
		{"mixed-skipped", `{"results":[{"source":"0.yaml","result":"applied","reason":null},{"source":"1.yaml","result":"skipped","reason":null}],"watch_errors":[]}`, 4, []string{"0.yaml", "1.yaml", "skipped"}},
		{"skipped-watch-errors", `{"results":[{"source":"config.yaml","result":"skipped","reason":null}],"watch_errors":["accounts"]}`, 4, []string{"config.yaml", "skipped", "accounts"}},
		{"applied", `{"results":[{"source":"config.yaml","result":"applied","reason":null}],"watch_errors":[]}`, 0, []string{"config.yaml", "applied"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.body) }))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var stdout, stderr bytes.Buffer
			if code := cli(t.Context(), []string{"reload", "-json"}, &stdout, &stderr); code != tc.exit {
				t.Fatalf("exit %d want %d: %s", code, tc.exit, &stderr)
			}
			if stdout.String() != tc.body {
				t.Fatalf("raw output %s want %s", &stdout, tc.body)
			}
			var table bytes.Buffer
			if code := cli(t.Context(), []string{"reload"}, &table, &stderr); code != tc.exit {
				t.Fatalf("table exit %d want %d: %s", code, tc.exit, &stderr)
			}
			for _, want := range tc.table {
				if !strings.Contains(table.String(), want) {
					t.Fatalf("table %s missing %s", &table, want)
				}
			}
		})
	}
}

func TestAdminRedirectDoesNotForwardKey(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	var forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	if code := cli(t.Context(), []string{"reload"}, io.Discard, io.Discard); code != 1 {
		t.Fatal(code)
	}
	if forwarded.Load() != 0 {
		t.Fatal("key forwarded on redirect")
	}
}

func TestAdminHumanTables(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, id := range []string{"accounts-balances", "accounts-active", "reload-result-applied", "reload-result-invalid"} {
		c := replayCases(t)[0]
		for _, item := range replayCases(t) {
			if item.ID == id {
				c = item
				break
			}
		}
		if c.ID != id {
			t.Fatal("missing table example", id)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(c.Expect.Body) }))
		t.Setenv("GODWIT_URL", server.URL)
		var stdout, stderr bytes.Buffer
		args := slices.DeleteFunc(slices.Clone(c.CLI.Args), func(s string) bool { return s == "-json" })
		code := cli(t.Context(), args, &stdout, &stderr)
		server.Close()
		if code != c.CLI.Exit {
			t.Fatalf("exit %d: %s", code, &stderr)
		}
		if id == "accounts-balances" {
			for _, amount := range []string{"BALANCES", "USD 001.2300", "CNY 2.50"} {
				if !strings.Contains(stdout.String(), amount) {
					t.Fatal("missing balance", amount)
				}
			}
		}
		if strings.HasPrefix(id, "accounts") {
			for _, field := range []string{"ID", "ADAPTER", "MODELS", "LOCKED", "BREAKER", "QUEUED", "up"} {
				if !strings.Contains(stdout.String(), field) {
					t.Fatal("missing account column", field)
				}
			}
		} else {
			for _, field := range []string{"SOURCE", "RESULT", "REASON", "config.yaml", "watch_errors"} {
				if !strings.Contains(stdout.String(), field) {
					t.Fatal("missing reload column", field)
				}
			}
		}
	}
}

func TestContractCLIParametersBidirectional(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, methods := range doc.Paths {
		for _, op := range methods {
			if op.BrowserOnly {
				continue
			}
			fs, _ := adminFlags(op, io.Discard)
			var declared, accepted []string
			var args []string
			for _, p := range op.CLI.Parameters {
				if p.Kind == "flag" {
					declared = append(declared, p.Name)
					args = append(args, "-"+p.Name)
					if p.Format != "boolean" {
						args = append(args, "https://service.example")
					}
				} else if target, err := p.Target(); err == nil && p.Kind == "positional" && p.Format == "string" &&
					(target.Kind == admincontract.TargetRequestField && slices.Contains([]string{"account", "session", "id", "name", "user_id", "project"}, target.Name) ||
						target.Kind == admincontract.TargetPathParam) {
					args = append(args, "a")
				} else {
					t.Fatal("unknown CLI contract parameter", p)
				}
			}
			fs.VisitAll(func(f *flag.Flag) { accepted = append(accepted, f.Name) })
			slices.Sort(declared)
			slices.Sort(accepted)
			if !slices.Equal(declared, accepted) {
				t.Fatalf("declared %v accepted %v", declared, accepted)
			}
			if _, err := parseAdminArgs(fs, args); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestAdminDiagnosticsDoNotEchoArguments(t *testing.T) {
	for _, suffix := range []string{"plain", `quote"`, `slash\`, `both"\`} {
		t.Run(suffix, func(t *testing.T) {
			key := fakeAdminKey + suffix
			t.Setenv("GODWIT_ADMIN_TOKEN", key)

			t.Setenv("GODWIT_URL", "https://example.invalid/"+strconv.Quote(key))
			var reference bytes.Buffer
			if code := cli(t.Context(), []string{"counters", "-json=invalid"}, io.Discard, &reference); code != 2 {
				t.Fatal("reference usage exit", code)
			}
			for _, value := range []string{key, strconv.Quote(key)} {
				var stdout, stderr bytes.Buffer
				code := cli(t.Context(), []string{"counters", "-json=" + value}, &stdout, &stderr)
				if code != 2 || stdout.Len() != 0 || stderr.Len() == 0 || stderr.String() != reference.String() {
					t.Fatal("argument-dependent diagnostic or incorrect usage exit")
				}
			}
			for _, args := range [][]string{{"counters", "-" + key}, {"counters", "-h"}, {"counters", "extra"}} {
				var stdout, stderr bytes.Buffer
				code := cli(t.Context(), args, &stdout, &stderr)
				if code != 0 && code != 2 {
					t.Fatal("unexpected usage exit", code)
				}
				for _, value := range []string{key, strconv.Quote(key), strings.Trim(strconv.Quote(key), `"`)} {
					if strings.Contains(stdout.String()+stderr.String(), value) {
						t.Fatal("diagnostic or usage reflected the key")
					}
				}
			}
		})
	}
}

func TestIssuedTokenWorksThroughTheCommandLine(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins, nil)
	adminYAML, key := adminConfig(t)
	t.Setenv("GODWIT_ADMIN_TOKEN", key)
	write(t, d.config, readFile(t, d.config)+adminYAML)
	running := start(t, d.config)
	t.Setenv("GODWIT_URL", "http://"+running.started(t))
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := cli(t.Context(), args, &stdout, &stderr)
		if strings.Contains(stdout.String()+stderr.String(), key) {
			t.Fatal("token reflected in output")
		}
		return code, stdout.String(), stderr.String()
	}
	for _, args := range [][]string{{"counters", "-json"}, {"capabilities"}, {"my", "tokens", "list"}} {
		if code, _, stderr := run(args...); code != 0 {
			t.Fatal(args, code, stderr)
		}
	}
	_, raw, _ := run("my", "tokens", "list", "-json")
	var list struct {
		Tokens []struct{ ID, Name, Status string }
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil || len(list.Tokens) != 1 || list.Tokens[0].Name != "test" || list.Tokens[0].Status != "active" {
		t.Fatal(raw, err)
	}
	if code, _, stderr := run("my", "tokens", "revoke", "tok_missing"); code != 3 || !strings.Contains(stderr, "not_found (HTTP 404)") {
		t.Fatal(code, stderr)
	}
	if code, out, stderr := run("my", "tokens", "revoke", list.Tokens[0].ID); code != 0 || !strings.Contains(out, "revoked") {
		t.Fatal(code, out, stderr)
	}
	if code, _, stderr := run("counters"); code != 3 || !strings.Contains(stderr, "unauthorized (HTTP 401)") {
		t.Fatal(code, stderr)
	}
	if err := running.stop(t, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(running.logs.String(), key) {
		t.Fatal("token reached the log")
	}
}

func TestAdminCounterTablePreservesIntegers(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	for _, count := range []string{"9007199254740993", "18446744073709551615"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"counters":[{"slot":"s","plugin":"p","event":"e","count":`+count+`}]}`)
		}))
		t.Setenv("GODWIT_URL", server.URL)
		for _, args := range [][]string{{"counters"}, {"counters", "-json"}} {
			var stdout, stderr bytes.Buffer
			if code := cli(t.Context(), args, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), count) {
				t.Error("counter lost integer precision or failed", code)
			}
		}
		server.Close()
	}
}

func TestAdminBalanceTableEscapesControlCharacters(t *testing.T) {
	var out bytes.Buffer
	err := adminTable(&out, "accounts", []byte(`{"accounts":[{"id":"a","quota":{"balances":[{"currency":"CNY\n\t\u001b[31m","total":"1.00"}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "CNY\n") || strings.ContainsRune(out.String(), '\x1b') || !strings.Contains(out.String(), `CNY\n\t\u001b[31m 1.00`) {
		t.Fatal("balance table contains raw terminal control characters")
	}
}

func TestAdminAccountTableShowsAdmission(t *testing.T) {
	var out bytes.Buffer
	if err := adminTable(&out, "accounts", []byte(`{"accounts":[{"id":"a","admission":{"active":3,"queued":2}}]}`)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "ADMISSION ACTIVE") || !strings.Contains(lines[0], "ADMISSION QUEUED") || strings.Contains(lines[0], "IN FLIGHT") {
		t.Fatalf("header %q", lines)
	}
	cells := strings.Fields(lines[1])
	if !slices.Contains(cells, "3") || !slices.Contains(cells, "2") {
		t.Fatalf("row %q lost the admission counts", lines[1])
	}
}

func TestBrowserCasesAreFilteredAtBothLayers(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	cases, err := admintest.Cases()
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, c := range replayCases(t) {
		kept[c.ID] = true
	}
	var routeOnly, caseOnly, transport int
	for _, c := range cases {
		route := doc.Paths[c.Request.Path][strings.ToLower(c.Request.Method)]
		switch {
		case route.BrowserOnly && !c.BrowserOnly:
			routeOnly++
		case !route.BrowserOnly && c.BrowserOnly:
			caseOnly++
		case strings.HasSuffix(c.ID, "-insecure_transport") && !route.BrowserOnly:
			transport++
			if !kept[c.ID] || len(c.CLI.Args) == 0 {
				t.Fatalf("%s must replay through the CLI", c.ID)
			}
		}
		if (route.BrowserOnly || c.BrowserOnly) && kept[c.ID] {
			t.Fatalf("%s was not filtered", c.ID)
		}
	}
	if routeOnly != 705 || caseOnly != 11 || transport != 58 {
		t.Fatalf("filter populations: route-level %d, case-level %d, insecure_transport %d", routeOnly, caseOnly, transport)
	}
	plain := cases[slices.IndexFunc(cases, func(c admintest.Case) bool { return c.ID == "counters-success" })]
	marked, unmarked := plain, plain
	marked.BrowserOnly = true
	if replayable(doc, marked) || !replayable(doc, unmarked) {
		t.Fatal("the case-level marker is not honoured on an ordinary route")
	}
	signIn := cases[slices.IndexFunc(cases, func(c admintest.Case) bool { return c.ID == "sign-in-success" })]
	signIn.BrowserOnly = false
	if replayable(doc, signIn) {
		t.Fatal("the route-level marker is not honoured without a case marker")
	}
}

func TestAdminCLIMatchingIgnoresBrowserOperationsInAnyOrder(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	var paths []string
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"counters":[]}`)
	}))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	for range 120 {
		var stdout, stderr bytes.Buffer
		if code := cli(t.Context(), []string{"counters", "-json"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, &stderr)
		}
	}
	if len(paths) != 120 || slices.ContainsFunc(paths, func(p string) bool { return p != "/admin/v1/counters" }) {
		t.Fatalf("requests %v", paths)
	}
	for _, args := range [][]string{{"sign-in"}, {"sign-out"}, {"sign", "in"}, {}, {"", ""}} {
		var stderr bytes.Buffer
		if code := cli(t.Context(), args, io.Discard, &stderr); code != 2 {
			t.Fatalf("%q: exit %d", args, code)
		}
	}
	if len(paths) != 120 {
		t.Fatal("a browser operation was reachable from the command line")
	}
}
