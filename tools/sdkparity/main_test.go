package main

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const contractDocument = `openapi: 3.1.0
paths:
  /admin/v1/things:
    get:
      operationId: things
      parameters:
      - {name: limit, in: query}
      - {name: kind, in: query}
      - {name: X-Trace, in: header}
      x-reason-codes: [bad_request, unauthorized]
  /admin/v1/things/{id}:
    get:
      operationId: thing_detail
      x-sdk-name: thing
      parameters:
      - {name: id, in: path}
      x-reason-codes: [thing_not_found, unauthorized]
  /admin/v1/session:
    post:
      operationId: sign_in
      x-browser-only: true
      x-reason-codes: [auth_busy]
`

func contractFiles() map[string]string {
	return map[string]string{
		"admin/openapi.yaml":              contractDocument,
		"admin/cases/things-success.json": `{"id":"things-success","request":{"method":"GET","path":"/admin/v1/things?limit=1"}}`,
		"admin/cases/thing-success.json":  `{"id":"thing-success","request":{"method":"GET","path":"/admin/v1/things/a"}}`,
		"admin/cases/things-cookie.json":  `{"id":"things-cookie","browser_only":true,"request":{"method":"GET","path":"/admin/v1/things"}}`,
		"admin/cases/sign-in.json":        `{"id":"sign-in","request":{"method":"POST","path":"/admin/v1/session"}}`,
		"sdk/scenarios/chat-ok.json":      `{"id":"chat-ok"}`,
		"sdk/scenarios/chat-reset.json":   `{"id":"chat-reset"}`,
	}
}

func complete() report {
	return report{
		Language: "python",
		Operations: map[string]operation{
			"things":       {Method: "GET", Path: "/admin/v1/things", Query: []string{"kind", "limit"}},
			"thing_detail": {Method: "GET", Path: "/admin/v1/things/{id}", Query: []string{}},
		},
		ReasonCodes: []string{"unauthorized", "bad_request", "thing_not_found"},
		Passed:      []string{"thing-success", "things-success"},
		Scenarios:   []string{"chat-reset", "chat-ok"},
		Skipped:     map[string]string{},
	}
}

func writeContract(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		target := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func writeReport(t *testing.T, value any) string {
	t.Helper()
	content, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestCompleteReportHasNoDifferences(t *testing.T) {
	root := writeContract(t, contractFiles())
	second := complete()
	second.Language = "go"
	var out strings.Builder
	total, err := run([]string{root, writeReport(t, complete()), writeReport(t, second)}, &out)
	if err != nil || total != 0 {
		t.Fatalf("got %d differences, %v:\n%s", total, err, out.String())
	}
	want := "contract: 2 operations, 3 reason codes, 2 cases, 2 scenarios\npython: 0 differences, 0 skipped\ngo: 0 differences, 0 skipped\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

func TestEveryKindOfMutationIsReported(t *testing.T) {
	changeThings := func(change func(*operation)) func(*report) {
		return func(got *report) {
			item := got.Operations["things"]
			change(&item)
			got.Operations["things"] = item
		}
	}
	tests := []struct {
		name   string
		mutate func(*report)
		want   string
	}{
		{"operationMissing", func(r *report) { delete(r.Operations, "things") }, "operation missing: things"},
		{"operationExtra", func(r *report) { r.Operations["sign_in"] = operation{} }, "operation not in the contract: sign_in"},
		{"method", changeThings(func(o *operation) { o.Method = "POST" }), "operation things: method POST, want GET"},
		{"path", changeThings(func(o *operation) { o.Path = "/x" }), "operation things: path /x, want /admin/v1/things"},
		{"queryMissing", changeThings(func(o *operation) { o.Query = []string{"kind"} }), "operation things query missing: limit"},
		{"queryExtra", changeThings(func(o *operation) { o.Query = append(o.Query, "X-Trace") }), "operation things query not in the contract: X-Trace"},
		{"queryTwice", changeThings(func(o *operation) { o.Query = append(o.Query, "kind") }), "operation things query reported twice: kind"},
		{"reasonCodeMissing", func(r *report) { r.ReasonCodes = r.ReasonCodes[1:] }, "reason code missing: unauthorized"},
		{"reasonCodeExtra", func(r *report) { r.ReasonCodes = append(r.ReasonCodes, "auth_busy") }, "reason code not in the contract: auth_busy"},
		{"reasonCodeTwice", func(r *report) { r.ReasonCodes = append(r.ReasonCodes, "bad_request") }, "reason code reported twice: bad_request"},
		{"caseMissing", func(r *report) { r.Passed = r.Passed[1:] }, "case missing: thing-success"},
		{"caseExtra", func(r *report) { r.Passed = append(r.Passed, "things-cookie") }, "case not in the contract: things-cookie"},
		{"caseTwice", func(r *report) { r.Passed = append(r.Passed, "things-success") }, "case reported twice: things-success"},
		{"scenarioMissing", func(r *report) { r.Scenarios = r.Scenarios[1:] }, "scenario missing: chat-reset"},
		{"scenarioExtra", func(r *report) { r.Scenarios = append(r.Scenarios, "chat-new") }, "scenario not in the contract: chat-new"},
		{"scenarioTwice", func(r *report) { r.Scenarios = append(r.Scenarios, "chat-ok") }, "scenario reported twice: chat-ok"},
		{"skipped", func(r *report) { r.Skipped["things-success"] = "flaky" }, "skipped: things-success (flaky)"},
	}
	root := writeContract(t, contractFiles())
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := complete()
			test.mutate(&got)
			var out strings.Builder
			total, err := run([]string{root, writeReport(t, got)}, &out)
			if err != nil || total != 1 || !strings.Contains(out.String(), "\n  "+test.want+"\n") {
				t.Fatalf("got %d differences, %v:\n%s", total, err, out.String())
			}
		})
	}
}

func TestEveryContractEntryIsCompared(t *testing.T) {
	tests := []struct {
		name string
		edit func(map[string]string)
		want []string
	}{
		{"operation", func(files map[string]string) {
			files["admin/openapi.yaml"] += "  /admin/v1/new:\n    post:\n      operationId: new\n      x-reason-codes: [brand_new]\n"
		}, []string{"operation missing: new", "reason code missing: brand_new"}},
		{"query", func(files map[string]string) {
			files["admin/openapi.yaml"] = strings.Replace(contractDocument, "{name: X-Trace, in: header}", "{name: fresh, in: query}", 1)
		}, []string{"operation things query missing: fresh"}},
		{"case", func(files map[string]string) {
			files["admin/cases/things-new.json"] = `{"id":"things-new","request":{"method":"GET","path":"/admin/v1/things"}}`
		}, []string{"case missing: things-new"}},
		{"scenario", func(files map[string]string) {
			files["sdk/scenarios/chat-new.json"] = `{"id":"chat-new"}`
		}, []string{"scenario missing: chat-new"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := contractFiles()
			test.edit(files)
			var out strings.Builder
			total, err := run([]string{writeContract(t, files), writeReport(t, complete())}, &out)
			if err != nil || total != len(test.want) {
				t.Fatalf("got %d differences, %v:\n%s", total, err, out.String())
			}
			for _, want := range test.want {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("no %q in:\n%s", want, out.String())
				}
			}
		})
	}
}

func TestSameLanguageTwiceIsADifference(t *testing.T) {
	root := writeContract(t, contractFiles())
	total, err := run([]string{root, writeReport(t, complete()), writeReport(t, complete())}, io.Discard)
	if err != nil || total != 1 {
		t.Fatalf("got %d differences, %v", total, err)
	}
}

func TestBrokenContractIsAnError(t *testing.T) {
	replace := func(from, to string) func(map[string]string) {
		return func(files map[string]string) {
			files["admin/openapi.yaml"] = strings.Replace(contractDocument, from, to, 1)
		}
	}
	without := func(prefix string) func(map[string]string) {
		return func(files map[string]string) {
			maps.DeleteFunc(files, func(name, _ string) bool { return strings.HasPrefix(name, prefix) })
		}
	}
	tests := map[string]func(map[string]string){
		"noDocument":        without("admin/openapi.yaml"),
		"noCases":           without("admin/cases/"),
		"noScenarios":       without("sdk/"),
		"noPaths":           func(files map[string]string) { files["admin/openapi.yaml"] = "openapi: 3.1.0\n" },
		"noOperationID":     replace("operationId: thing_detail", "summary: x"),
		"operationTwice":    replace("operationId: thing_detail", "operationId: things"),
		"caseName":          func(files map[string]string) { files["admin/cases/x.json"] = `{"id":"y"}` },
		"caseNotJSON":       func(files map[string]string) { files["admin/cases/x.json"] = `{` },
		"caseUnknownPath":   replace("/admin/v1/things/{id}:", "/admin/v1/other/{id}:"),
		"scenarioName":      func(files map[string]string) { files["sdk/scenarios/x.json"] = `{"id":"y"}` },
		"documentNotMapped": func(files map[string]string) { files["admin/openapi.yaml"] = "- 1\n" },
	}
	for _, name := range slices.Sorted(maps.Keys(tests)) {
		t.Run(name, func(t *testing.T) {
			files := contractFiles()
			tests[name](files)
			if _, err := run([]string{writeContract(t, files), writeReport(t, complete())}, io.Discard); err == nil {
				t.Fatal("a broken contract passed")
			}
		})
	}
}

func TestBrokenReportIsAnError(t *testing.T) {
	whole, err := json.Marshal(complete())
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(whole, &fields); err != nil {
		t.Fatal(err)
	}
	broken := map[string]string{
		"empty":    "",
		"notJSON":  "{",
		"trailing": string(whole) + "{}",
		"unknown":  strings.Replace(string(whole), "{", `{"extra":1,`, 1),
		"language": strings.Replace(string(whole), `"python"`, `""`, 1),
	}
	for name := range fields {
		partial := maps.Clone(fields)
		delete(partial, name)
		content, err := json.Marshal(partial)
		if err != nil {
			t.Fatal(err)
		}
		broken["without_"+name] = string(content)
	}
	root := writeContract(t, contractFiles())
	for _, name := range slices.Sorted(maps.Keys(broken)) {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(file, []byte(broken[name]), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := run([]string{root, file}, io.Discard); err == nil {
				t.Fatal("a broken report passed")
			}
		})
	}
	if _, err := run([]string{root, filepath.Join(t.TempDir(), "absent.json")}, io.Discard); err == nil {
		t.Fatal("an absent report passed")
	}
}

func TestReportsAreRequired(t *testing.T) {
	for _, args := range [][]string{nil, {writeContract(t, contractFiles())}} {
		if _, err := run(args, io.Discard); err == nil {
			t.Fatalf("%v passed", args)
		}
	}
}

func TestRepositoryContractLoads(t *testing.T) {
	want, err := readContract(os.DirFS("../../api"))
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Operations) != 58 || len(want.ReasonCodes) != 44 {
		t.Fatalf("got %d operations and %d reason codes", len(want.Operations), len(want.ReasonCodes))
	}
	for _, name := range []string{"set_price_override", "delete_price_override", "live_stream", "my_live_stream"} {
		if _, ok := want.Operations[name]; ok {
			t.Errorf("%s belongs to the browser", name)
		}
	}
	if detail := want.Operations["call_detail"]; detail.Path != "/admin/v1/calls/{id}" {
		t.Fatalf("got %+v", detail)
	}
}
