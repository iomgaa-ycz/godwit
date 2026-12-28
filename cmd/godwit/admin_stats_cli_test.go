package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func statsAccepted(t *testing.T, body map[string]any) bool {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	code, err := adminResult("calls_stats", value)
	return code == 0 && err == nil
}

func statsWithout(t *testing.T, body map[string]any, path ...string) map[string]any {
	t.Helper()
	root := callApply(t, body, "")
	var current any = root
	for _, step := range path[:len(path)-1] {
		current = callStep(t, current, step)
	}
	delete(current.(map[string]any), path[len(path)-1])
	return root
}

var statsMutations = []callEdit{
	{"total.outcomes.bogus", `1`},
	{"total.outcomes.success", `0`},
	{"total.blocked_by_category.bogus", `1`},
	{"total.blocked_by_category.transient", `0`},
	{"total.codes.upstream_unavailable", `0`},
	{"total.waits.bogus", `{"count":1,"total_ms":1,"median_ms":1,"p95_ms":1,"max_ms":1}`},
	{"total.waits.round.count", `0`},
	{"total.waits.round.median_ms", `-1`},
	{"total.waits.round.extra", `1`},
	{"total.call_hours", `-0.5`},
	{"total.call_hours", `"1"`},
	{"total.calls", `-1`},
	{"total.segments.bogus", `1`},
	{"total.segments.first_try", `-1`},
	{"total.waits_partial", `null`},
	{"total.last_call_at", `"2026-01-01T23:00:00.4Z"`},
	{"total.usage.tokens.source", `"guessed"`},
	{"total.extra", `1`},
	{"buckets.0.calls", `0`},
	{"buckets.0.from", `"2026-01-01T00:00:00.000Z"`},
	{"buckets.0.extra", `1`},
	{"bucket_ms", `59999`},
	{"bucket_ms", `1.5`},
	{"extra", `1`},
	{"groups", `null`},
	{"groups", `[1]`},
	{"groups.0.outcomes.bogus", `1`},
	{"groups.0.outcomes.success", `0`},
	{"groups.0.blocked_by_category.bogus", `1`},
	{"groups.0.waits.bogus", `{"count":1,"total_ms":1,"median_ms":1,"p95_ms":1,"max_ms":1}`},
	{"groups.1.waits.round.count", `0`},
	{"groups.0.call_hours", `-1`},
	{"groups.0.buckets.0.calls", `0`},
	{"groups.0.key", `1`},
	{"groups.0.extra", `1`},
}

func TestStatsValidatorAcceptsTheSharedBodiesAndFreeCodeKeys(t *testing.T) {
	for _, name := range []string{"calls_stats-success", "calls_stats-dimension", "calls_stats-category", "calls_stats-adapter", "calls_stats-codes", "calls_stats-empty", "calls_stats-empty_groups"} {
		if !statsAccepted(t, callTree(t, name)) {
			t.Errorf("%s rejected", name)
		}
	}
	if !statsAccepted(t, callApply(t, callTree(t, "calls_stats-dimension"), "", callEdit{"total.codes.any-free_key", `2`}, callEdit{"groups.0.codes.free", `1`})) {
		t.Error("a free code key was rejected")
	}
	adapter := callTree(t, "calls_stats-adapter")
	for _, group := range adapter["groups"].([]any) {
		if _, ok := group.(map[string]any)["waits"]; ok {
			t.Fatal("the adapter case must not carry group waits")
		}
	}
	if !statsAccepted(t, callApply(t, callTree(t, "calls_stats-success"), "", callEdit{"total.call_hours", `0`})) {
		t.Error("zero call_hours was rejected")
	}
}

func TestStatsValidatorRejectsMutations(t *testing.T) {
	base := callTree(t, "calls_stats-dimension")
	for _, edit := range statsMutations {
		t.Run(edit.path+"="+edit.raw, func(t *testing.T) {
			if statsAccepted(t, callApply(t, base, "", edit)) {
				t.Fatal("mutated body accepted")
			}
		})
	}
	for _, path := range [][]string{{"total", "waits"}, {"total", "calls"}, {"groups", "0", "key"}, {"bucket_ms"}, {"buckets"}, {"total", "waits_partial"}} {
		root := callApply(t, base, "")
		var current any = root
		for _, step := range path[:len(path)-1] {
			current = callStep(t, current, step)
		}
		switch container := current.(type) {
		case map[string]any:
			delete(container, path[len(path)-1])
		case []any:
			continue
		}
		if statsAccepted(t, root) {
			t.Errorf("a body without %v was accepted", path)
		}
	}
	if !statsAccepted(t, statsWithout(t, base, "groups", "0", "waits")) {
		t.Error("a group without waits was rejected")
	}
	if statsAccepted(t, statsWithout(t, base, "groups", "0", "calls")) {
		t.Error("a group without calls was accepted")
	}
}

func TestStatsTablesShowEveryField(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	empty := callApply(t, callTree(t, "calls_stats-success"), "", callEdit{"groups", `[]`})
	for name, tc := range map[string]struct {
		body map[string]any
		args []string
		want []string
		deny []string
	}{
		"dimension":    {callTree(t, "calls_stats-dimension"), []string{"-dimension", "project"}, []string{"FIELD", "VALUE", "bucket_ms", "buckets", "groups", "snapshot_at", "total", "window", "alpha"}, nil},
		"no dimension": {callTree(t, "calls_stats-success"), nil, []string{"FIELD", "VALUE", "bucket_ms", "buckets", "snapshot_at", "total", "window", "usage"}, []string{"groups"}},
		"empty groups": {empty, []string{"-dimension", "project"}, []string{"FIELD", "VALUE", "groups", "[]", "total", "buckets"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
			defer server.Close()
			t.Setenv("GODWIT_URL", server.URL)
			var stdout, stderr bytes.Buffer
			if code := cli(t.Context(), append([]string{"calls", "stats"}, tc.args...), &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, &stderr)
			}
			for _, field := range tc.want {
				if !strings.Contains(stdout.String(), field) {
					t.Errorf("missing %q in\n%s", field, &stdout)
				}
			}
			for _, field := range tc.deny {
				if strings.Contains(stdout.String(), field) {
					t.Errorf("unexpected %q", field)
				}
			}
		})
	}
}

func statsWithHours(t *testing.T, where, literal string) bool {
	t.Helper()
	base := callTree(t, "calls_stats-dimension")
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatal(err)
	}
	patch := func(raw json.RawMessage) json.RawMessage {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil {
			t.Fatal(err)
		}
		object["call_hours"] = json.RawMessage(literal)
		out, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if where == "total" {
		top["total"] = patch(top["total"])
	} else {
		var groups []json.RawMessage
		if err := json.Unmarshal(top["groups"], &groups); err != nil {
			t.Fatal(err)
		}
		groups[0] = patch(groups[0])
		if top["groups"], err = json.Marshal(groups); err != nil {
			t.Fatal(err)
		}
	}
	code, err := adminResult("calls_stats", top)
	return code == 0 && err == nil
}

func TestStatsValidatorChecksTheSignOfCallHoursOnTheRawLiteral(t *testing.T) {
	for _, where := range []string{"total", "group"} {
		for _, literal := range []string{"-1e-400", "-0", "-0.0", "-0e0", "-0.5", "-1"} {
			if statsWithHours(t, where, literal) {
				t.Errorf("%s: call_hours %s was accepted", where, literal)
			}
		}
		for _, literal := range []string{"0", "0.0", "1e-400", "2.5", "1e2"} {
			if !statsWithHours(t, where, literal) {
				t.Errorf("%s: call_hours %s was rejected", where, literal)
			}
		}
	}
}
