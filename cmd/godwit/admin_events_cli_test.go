package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

const eventsCLIID = "ev-rate_limited-1767308400000-0123456789abcdef0123456789abcdef"

func TestEventsListFlagsMapToQueryParameters(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	op := doc.Paths["/admin/v1/events"]["get"]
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
	got, run := serveOnce(t, 200, caseBody(t, "events-success"))
	code, _, stderr := run("events", "list", "-json", "-account", "a1", "-model", "m", "-project", "alpha", "-kind", "rate_limited,quota_exhausted", "-ongoing=false",
		"-period", "7d", "-start-time", "2026-01-01T00:00:00Z", "-end-time", "2026-01-01T12:00:00Z", "-sort-by", "end", "-order", "asc", "-offset", "2", "-limit", "5")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	wantURI := "/admin/v1/events?account=a1&end_time=2026-01-01T12%3A00%3A00Z&kind=rate_limited%2Cquota_exhausted&limit=5&model=m&offset=2&ongoing=false&order=asc&period=7d&project=alpha&sort_by=end&start_time=2026-01-01T00%3A00%3A00Z"
	if got.uri != wantURI || got.method != "GET" || got.body != "" {
		t.Fatalf("request %s %s body %q", got.method, got.uri, got.body)
	}
	if code, _, _ := run("events", "list", "-json"); code != 0 || got.uri != "/admin/v1/events" {
		t.Fatalf("a bare list sent %s", got.uri)
	}
}

func TestEventsShowArgumentsAndPathPassing(t *testing.T) {
	got, run := serveOnce(t, 200, caseBody(t, "event_detail-success"))
	if code, _, stderr := run("events", "show", eventsCLIID, "-json"); code != 0 || got.escaped != "/admin/v1/events/"+eventsCLIID || got.uri != got.escaped {
		t.Fatalf("exit %d path %q: %s", code, got.escaped, stderr)
	}
	for _, args := range [][]string{{"events", "show"}, {"events", "show", eventsCLIID, "x"}, {"events", "show", "-limit", "1", eventsCLIID}, {"events"}, {"events", "list", "extra"}} {
		if code, _, _ := run(args...); code != exitUsage {
			t.Errorf("%v: exit %d want %d", args, code, exitUsage)
		}
	}
	var out strings.Builder
	if code := rootUsage(&out); code != exitUsage || !strings.Contains(out.String(), "events list/show") {
		t.Fatalf("usage %q", out.String())
	}
}

func normalized(text string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		out = append(out, strings.Join(strings.Fields(line), " "))
	}
	return out
}

func TestEventsTables(t *testing.T) {
	_, run := serveOnce(t, 200, caseBody(t, "events-success"))
	code, out, stderr := run("events", "list")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	want := []string{
		"ID KIND STARTED ENDED ACCOUNTS MODELS CALLS RECOVERY",
		`"ev-quota_exhausted-1767310200000-fedcba9876543210fedcba9876543210" "quota_exhausted" "2026-01-01T23:30:00.000Z" null ["a3"] ["m"] 2 "open"`,
		`"ev-rate_limited-1767308400000-0123456789abcdef0123456789abcdef" "rate_limited" "2026-01-01T23:00:00.000Z" "2026-01-01T23:10:00.000Z" ["a1","a2"] ["m"] 5 "over"`,
		`"ev-slow_first_token-1767304800000-00112233445566778899aabbccddeeff" "slow_first_token" "2026-01-01T22:00:00.000Z" "2026-01-01T22:05:00.000Z" ["a1"] ["m"] 1 "over"`,
		"partial false",
	}
	if got := normalized(out); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("table\n%s", out)
	}
	var partial map[string]any
	if err := json.Unmarshal([]byte(caseBody(t, "events-partial_clipped")), &partial); err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(partial)
	_, run = serveOnce(t, 200, string(wire))
	code, out, _ = run("events", "list")
	if lines := normalized(out); code != 0 || lines[len(lines)-1] != "partial true" {
		t.Fatalf("a partial answer is not a failure: %d\n%s", code, out)
	}
	_, run = serveOnce(t, 200, caseBody(t, "event_detail-success"))
	code, out, _ = run("events", "show", eventsCLIID)
	lines := normalized(out)
	if code != 0 || lines[0] != "FIELD VALUE" {
		t.Fatalf("detail table\n%s", out)
	}
	var fields []string
	for _, line := range lines[1:] {
		fields = append(fields, strings.Trim(strings.Fields(line)[0], `"`))
	}
	if strings.Join(fields, ",") != "event,events_config,impacts,partial,snapshot_at,totals,window" {
		t.Fatalf("detail table\n%s", out)
	}
}

func mutateBody(t *testing.T, id string, edit func(map[string]any)) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(caseBody(t, id)), &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func firstOf(m map[string]any, key string) map[string]any {
	return m[key].([]any)[0].(map[string]any)
}

func TestEventsResponsesAreStrictlyChecked(t *testing.T) {
	list := map[string]func(map[string]any){
		"extra field":         func(m map[string]any) { m["bucket_ms"] = 1 },
		"missing partial":     func(m map[string]any) { delete(m, "partial") },
		"unknown kind":        func(m map[string]any) { firstOf(m, "events")["kind"] = "quota" },
		"nine digit started":  func(m map[string]any) { firstOf(m, "events")["started_at"] = "2026-01-01T23:30:00.000000000Z" },
		"short started":       func(m map[string]any) { firstOf(m, "events")["started_at"] = "2026-01-01T23:30:00Z" },
		"bad id":              func(m map[string]any) { firstOf(m, "events")["id"] = "ev-rate_limited-1" },
		"config shape":        func(m map[string]any) { m["events_config"].(map[string]any)["extra"] = 1 },
		"config missing":      func(m map[string]any) { delete(m, "events_config") },
		"zero limit":          func(m map[string]any) { m["limit"] = 0 },
		"null events":         func(m map[string]any) { m["events"] = nil },
		"unknown span":        func(m map[string]any) { firstOf(firstOf(m, "events"), "account_spans")["channel"] = "other" },
		"extra event field":   func(m map[string]any) { firstOf(m, "events")["undetermined_running"] = 0 },
		"recovery":            func(m map[string]any) { firstOf(m, "events")["recovery"] = "gone" },
		"null accounts":       func(m map[string]any) { firstOf(m, "events")["accounts"] = nil },
		"window extra":        func(m map[string]any) { m["window"].(map[string]any)["coverage"] = 1 },
		"negative affected":   func(m map[string]any) { firstOf(m, "events")["affected_calls"] = -1 },
		"snapshot short":      func(m map[string]any) { m["snapshot_at"] = "2026-01-02T00:00:00Z" },
		"partial not boolean": func(m map[string]any) { m["partial"] = "no" },
	}
	for name, edit := range list {
		_, run := serveOnce(t, 200, mutateBody(t, "events-success", edit))
		if code, out, stderr := run("events", "list", "-json"); code != exitFailure || out != "" || !strings.Contains(stderr, "invalid management response") {
			t.Errorf("list %s: exit %d out %q err %q", name, code, out, stderr)
		}
	}
	detail := map[string]func(map[string]any){
		"extra field":          func(m map[string]any) { m["coverage"] = 1 },
		"missing totals":       func(m map[string]any) { delete(m, "totals") },
		"totals extra":         func(m map[string]any) { m["totals"].(map[string]any)["other_calls"] = 1 },
		"totals missing":       func(m map[string]any) { delete(m["totals"].(map[string]any), "moved") },
		"unknown impact":       func(m map[string]any) { firstOf(m, "impacts")["impact"] = "lost" },
		"zero calls":           func(m map[string]any) { firstOf(m, "impacts")["calls"] = 0 },
		"empty policy":         func(m map[string]any) { firstOf(m, "impacts")["policy"] = "" },
		"numeric code":         func(m map[string]any) { firstOf(m, "impacts")["code"] = 5 },
		"filter extra":         func(m map[string]any) { firstOf(m, "impacts")["filter"].(map[string]any)["limit"] = "1" },
		"filter missing":       func(m map[string]any) { delete(firstOf(m, "impacts")["filter"].(map[string]any), "event") },
		"filter period value":  func(m map[string]any) { firstOf(m, "impacts")["filter"].(map[string]any)["period"] = "7d" },
		"filter segment value": func(m map[string]any) { firstOf(m, "impacts")["filter"].(map[string]any)["segment"] = "ended" },
		"filter not text":      func(m map[string]any) { firstOf(m, "impacts")["filter"].(map[string]any)["code"] = 1 },
		"filter impact":        func(m map[string]any) { firstOf(m, "impacts")["filter"].(map[string]any)["event_impact"] = "lost" },
		"event kind":           func(m map[string]any) { m["event"].(map[string]any)["kind"] = "quota" },
		"event null":           func(m map[string]any) { m["event"] = nil },
	}
	for name, edit := range detail {
		_, run := serveOnce(t, 200, mutateBody(t, "event_detail-success", edit))
		if code, out, stderr := run("events", "show", eventsCLIID, "-json"); code != exitFailure || out != "" || !strings.Contains(stderr, "invalid management response") {
			t.Errorf("detail %s: exit %d out %q err %q", name, code, out, stderr)
		}
	}
}

func TestEventsErrorCodesExitThree(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		args   []string
		exit   int
	}{
		{404, "event_not_found", []string{"events", "show", eventsCLIID}, 3},
		{503, "ledger_failed", []string{"events", "list"}, 3},
		{503, "ledger_not_ready", []string{"events", "show", eventsCLIID}, 3},
		{400, "bad_request", []string{"events", "list"}, 3},
		{404, "event_not_found", []string{"events", "list"}, exitFailure},
		{404, "call_not_found", []string{"events", "show", eventsCLIID}, exitFailure},
	} {
		_, run := serveOnce(t, tc.status, fmt.Sprintf(`{"error":{"code":%q,"message":"x"}}`, tc.code))
		code, _, stderr := run(tc.args...)
		if code != tc.exit || tc.exit == 3 && !strings.Contains(stderr, tc.code+" (HTTP") {
			t.Errorf("%d %s %v: exit %d %s", tc.status, tc.code, tc.args, code, stderr)
		}
	}
}
