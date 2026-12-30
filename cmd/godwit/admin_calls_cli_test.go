package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func caseBody(t *testing.T, id string) string {
	t.Helper()
	cases, err := admintest.Cases()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if c.ID == id {
			return string(c.Expect.Body)
		}
	}
	t.Fatalf("no case %s", id)
	return ""
}

type seen struct {
	uri, escaped, method, body string
}

func serveOnce(t *testing.T, status int, wire string) (*seen, func(args ...string) (int, string, string)) {
	t.Helper()
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	got := &seen{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*got = seen{uri: r.URL.RequestURI(), escaped: r.URL.EscapedPath(), method: r.Method, body: string(b)}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, wire)
	}))
	t.Cleanup(server.Close)
	t.Setenv("GODWIT_URL", server.URL)
	return got, func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := cli(t.Context(), args, &out, &errOut)
		return code, out.String(), errOut.String()
	}
}

func TestCallsListFlagsMapToQueryParameters(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	op := doc.Paths["/admin/v1/calls"]["get"]
	want := map[string]string{}
	for _, p := range op.Parameters {
		want[p.Name] = ""
	}
	for _, p := range op.CLI.Parameters {
		if p.QueryParam == "" {
			continue
		}
		if p.Name != strings.ReplaceAll(p.QueryParam, "_", "-") {
			t.Errorf("flag %s for %s", p.Name, p.QueryParam)
		}
		delete(want, p.QueryParam)
	}
	if len(want) != 0 {
		t.Fatalf("query parameters without a flag: %v", want)
	}
	got, run := serveOnce(t, 200, caseBody(t, "calls-success"))
	code, _, stderr := run("calls", "list", "-json", "-key-id", "k1", "-start-time", "2026-01-01T00:00:00Z", "-limit", "5", "-stream=false", "-sort-by", "usage", "-measure", "tokens")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	wantURI := "/admin/v1/calls?key_id=k1&limit=5&measure=tokens&sort_by=usage&start_time=2026-01-01T00%3A00%3A00Z&stream=false"
	if got.uri != wantURI || got.method != "GET" || got.body != "" {
		t.Fatalf("request %s %s body %q", got.method, got.uri, got.body)
	}
	if code, _, _ := run("calls", "list", "-json"); code != 0 || got.uri != "/admin/v1/calls" {
		t.Fatalf("a bare list sent %s", got.uri)
	}
}

func TestCallsShowArgumentsAndPathPassing(t *testing.T) {
	got, run := serveOnce(t, 200, caseBody(t, "call_detail-success"))
	id := "17@2026-01-01T22:00:00.123456789Z"
	if code, _, stderr := run("calls", "show", id, "-json"); code != 0 || got.escaped != "/admin/v1/calls/"+id {
		t.Fatalf("exit %d path %q: %s", code, got.escaped, stderr)
	}
	for _, args := range [][]string{{"calls", "show"}, {"calls", "show", "17", "18"}, {"calls", "show", "-limit", "1", "17"}, {"calls", "show", "-nope", "17"}} {
		if code, _, _ := run(args...); code != exitUsage {
			t.Errorf("%v: exit %d want %d", args, code, exitUsage)
		}
	}
	if code, _, _ := run("calls"); code != exitUsage {
		t.Errorf("a bare calls command must be a usage error")
	}
}

func TestCallsTables(t *testing.T) {
	_, run := serveOnce(t, 200, caseBody(t, "calls-running"))
	code, out, stderr := run("calls", "list", "-segment", "running")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	header := strings.Fields(lines[0])
	if strings.Join(header, " ") != "ID STARTED PROJECT MODEL OUTCOME SEGMENT ATTEMPTS DURATION PRICING COST MICROS LIST COST MICROS" || len(lines) != 3 {
		t.Fatalf("table\n%s", out)
	}
	for _, line := range lines[1:] {
		if cells := strings.Fields(line); len(cells) != 10 || cells[4] != "null" {
			t.Fatalf("a running row leaves its outcome empty:\n%s", out)
		}
	}
	_, run = serveOnce(t, 200, caseBody(t, "call_detail-success"))
	if code, out, _ := run("calls", "show", "17"); code != 0 || !strings.Contains(out, "FIELD") || !strings.Contains(out, "attempt_records") {
		t.Fatalf("detail table\n%s", out)
	}
}

func TestCallsResponsesAreStrictlyChecked(t *testing.T) {
	detail := caseBody(t, "call_detail-success")
	var base map[string]any
	if err := json.Unmarshal([]byte(detail), &base); err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func(map[string]any)) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(detail), &m)
		fn(m)
		b, _ := json.Marshal(m)
		return string(b)
	}
	for name, wire := range map[string]string{
		"missing field":        mutate(func(m map[string]any) { delete(m, "stats") }),
		"extra field":          mutate(func(m map[string]any) { m["extra"] = 1 }),
		"wrong enum":           mutate(func(m map[string]any) { m["segment"] = "nope" }),
		"wrong type":           mutate(func(m map[string]any) { m["attempts"] = "2" }),
		"unknown path kind":    mutate(func(m map[string]any) { m["attempt_path"] = []any{map[string]any{"kind": "other"}} }),
		"short snapshot":       mutate(func(m map[string]any) { m["snapshot_at"] = "2026-01-02T00:00:00Z" }),
		"null where not null":  mutate(func(m map[string]any) { m["stream"] = nil }),
		"attempt without keys": mutate(func(m map[string]any) { m["attempt_records"] = []any{map[string]any{"seq": 1}} }),
	} {
		_, run := serveOnce(t, 200, wire)
		if code, out, stderr := run("calls", "show", "17", "-json"); code != exitFailure || out != "" || !strings.Contains(stderr, "invalid management response") {
			t.Errorf("%s: exit %d out %q err %q", name, code, out, stderr)
		}
	}
	list := caseBody(t, "calls-success")
	var listBody map[string]any
	_ = json.Unmarshal([]byte(list), &listBody)
	delete(listBody["rows"].([]any)[0].(map[string]any), "usage")
	bad, _ := json.Marshal(listBody)
	_, run := serveOnce(t, 200, string(bad))
	if code, _, _ := run("calls", "list", "-json"); code != exitFailure {
		t.Fatalf("a list row without usage was accepted: %d", code)
	}
}

func TestCallsShowTolerantOfRecordedTextButNotOfTheKey(t *testing.T) {
	text := func(message, header string) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(caseBody(t, "call_detail-success")), &m)
		m["message"] = message
		m["sent_headers"] = map[string]any{"X-Godwit-Account": header}
		m["attempt_records"].([]any)[0].(map[string]any)["error"] = message
		b, _ := json.Marshal(m)
		return string(b)
	}
	_, run := serveOnce(t, 200, text("upstream said [REDACTED] and Authorization: [REDACTED] X-Godwit-Account", "a2"))
	if code, _, stderr := run("calls", "show", "17", "-json"); code != 0 {
		t.Fatalf("a redacted error text was treated as a reflection: %d %s", code, stderr)
	}
	for _, wire := range []string{text("echo "+fakeAdminKey, "a2"), text("fine", fakeAdminKey)} {
		_, run := serveOnce(t, 200, wire)
		code, out, stderr := run("calls", "show", "17", "-json")
		if code != exitFailure || strings.Contains(out+stderr, fakeAdminKey) || !strings.Contains(stderr, "management token") {
			t.Fatalf("reflected key: exit %d %q", code, stderr)
		}
	}
}

func TestCallsErrorCodesExitThree(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		args   []string
	}{
		{503, "ledger_unavailable", []string{"calls", "list"}},
		{503, "ledger_not_ready", []string{"calls", "list"}},
		{503, "ledger_failed", []string{"calls", "show", "17"}},
		{404, "call_not_found", []string{"calls", "show", "17"}},
		{401, "unauthorized", []string{"calls", "list"}},
	} {
		_, run := serveOnce(t, tc.status, fmt.Sprintf(`{"error":{"code":%q,"message":"x"}}`, tc.code))
		if code, _, stderr := run(tc.args...); code != 3 || !strings.Contains(stderr, tc.code) {
			t.Errorf("%s: exit %d %s", tc.code, code, stderr)
		}
	}
	_, run := serveOnce(t, 404, `{"error":{"code":"call_not_found","message":"x"}}`)
	if code, _, _ := run("calls", "list"); code != exitFailure {
		t.Errorf("call_not_found is not a reason of the list route: exit %d", code)
	}
}

func TestMissingLedgerServiceIdentityIsShared(t *testing.T) {
	if !errors.Is(errLedgerUnavailable, admin.ErrLedgerUnavailable) {
		t.Fatal("the host and the management routes disagree about the missing-service error")
	}
	log := slog.New(slog.DiscardHandler)
	m := contract.Manifest{ID: "host-no-ledger", Slots: []string{}, Apply: func(contract.Ctx) error { return nil }}
	rt, err := pluginrt.New([]contract.Manifest{m}, hook.NewGuard(log), log, ledgerapi.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	_, err = ledgerQuery(rt)(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"})
	if !errors.Is(fmt.Errorf("outer: %w", err), admin.ErrLedgerUnavailable) {
		t.Fatalf("a runtime without the ledger service answered %v", err)
	}
}
