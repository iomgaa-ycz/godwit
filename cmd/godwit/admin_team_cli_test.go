package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
)

func teamCase(t *testing.T, id string) admintest.Case {
	t.Helper()
	cases := replayCases(t)
	i := slices.IndexFunc(cases, func(c admintest.Case) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("no shared case %s", id)
	}
	return cases[i]
}

func answering(t *testing.T, status int, body []byte) *[]string {
	t.Helper()
	t.Setenv("GODWIT_ADMIN_TOKEN", fakeAdminKey)
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		sent = append(sent, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	t.Setenv("GODWIT_URL", server.URL)
	return &sent
}

func tableLines(t *testing.T, id string) []string {
	t.Helper()
	c := teamCase(t, id)
	answering(t, c.Expect.Status, c.Expect.Body)
	args := slices.DeleteFunc(slices.Clone(c.CLI.Args), func(s string) bool { return s == "-json" })
	var stdout, stderr bytes.Buffer
	if code := cli(t.Context(), args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("%v: exit %d %s", args, code, &stderr)
	}
	return strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
}

func TestTeamTables(t *testing.T) {
	for id, want := range map[string]struct {
		header string
		rows   map[string][]string
	}{
		"users-success": {"ID USERNAME ROLE STATUS GROUPS PROJECTS EXTRA SOURCES RESTRICT SOURCES EXTRA MODELS RESTRICT MODELS", map[string][]string{
			`"usr_alice"`: {`"alice"`, `"member"`, `"active"`, `["research"]`, `["eval","shared"]`, `{"accounts":["own-1"]}`},
			`"usr_carol"`: {`"disabled"`},
		}},
		"groups-success": {"NAME DESCRIPTION SOURCES MODELS MEMBERS", map[string][]string{
			`"research"`: {`"Research team"`, `{"source_tags":["standard"]}`, `{"models":["m","n"]}`, `["alice"]`},
		}},
		"projects-success": {"NAME ORIGIN PERSONAL POLICY DEADLINE MODELS ACCOUNTS CONCURRENCY QUEUE LIMIT QUEUE WAIT MEMBERS", map[string][]string{
			`"eval"`:   {`"config"`, `"patient"`, `"6h0m0s"`, `["alpha-pro","Beta-Lite"]`, `["b-2","A-1"]`, `["alice"]`},
			`"~alice"`: {`"store"`, "true"},
		}},
		"keys-success-owner-archived": {"ID PREFIX NAME OWNER PARENT BOUND PROJECT PROJECTS NO PROJECT SOURCES MODELS STATUS EXPIRES", map[string][]string{
			`"key_ci"`:     {`"gwk_ci000000"`, `"alice"`, `"key_laptop"`, `["shared"]`, `"reject"`},
			`"key_laptop"`: {`"personal"`, `{"accounts":["own-1"],"source_tags":["standard"]}`},
			`"key_old"`:    {`"shared"`, `"disabled"`},
		}},
		"my-sources-success": {"ID PRESET SOURCE TAGS MODELS STATE CALLABLE COOLDOWN BREAKER ADMISSION ACTIVE ADMISSION QUEUED", map[string][]string{
			`"std-1"`: {`["standard"]`, `["m","n"]`, `"normal"`, "true", `"closed"`, "2", "1"},
			"summary": {`{"scoped_callable":2,"total":2}`},
		}},
		"my-projects-success": {"NAME ORIGIN PERSONAL POLICY DEADLINE MODELS CONCURRENCY QUEUE LIMIT QUEUE WAIT CALLS RECOVERED NOT RECOVERED LIST COST MICROS", map[string][]string{
			`"shared"`: {`"store"`, `"standard"`, `"1m30s"`, `["m","n"]`, "3", "1"},
			`"~alice"`: {`"store"`, "true", "0"},
		}},
		"my-projects-success-ledger-unavailable": {"NAME ORIGIN PERSONAL POLICY DEADLINE MODELS CONCURRENCY QUEUE LIMIT QUEUE WAIT CALLS RECOVERED NOT RECOVERED LIST COST MICROS", map[string][]string{
			`"shared"`: {`"store"`, "null"},
		}},
		"my-calls-success": {"ID STARTED PROJECT KEY MODEL ACCOUNT OUTCOME SEGMENT ATTEMPTS DURATION LIST COST MICROS", map[string][]string{
			`"17"`: {`"shared"`, `"key_laptop"`, `"own-1"`, `"success"`, `"recovered"`, "1830"},
			`"19"`: {`"departed"`, "null", `"exhausted"`},
		}},
		"my-keys-success": {"ID NAME PARENT BOUND PROJECT PROJECTS NO PROJECT SOURCES MODELS REVOKED ENTRIES STATUS EXPIRES", map[string][]string{
			`"key_laptop"`: {`"laptop"`, `["shared"]`, `"personal"`, "false", `"active"`},
		}},
		"accounts-active": {"ID ADAPTER SOURCE TAGS MODELS COOLDOWN LOCKED BREAKER ADMISSION ACTIVE ADMISSION QUEUED BALANCES", nil},
	} {
		t.Run(id, func(t *testing.T) {
			lines := tableLines(t, id)
			if got := strings.Join(strings.Fields(lines[0]), " "); got != want.header {
				t.Errorf("header %q, want %q", got, want.header)
			}
			for key, cells := range want.rows {
				i := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, key+" ") })
				if i < 0 {
					t.Errorf("no row %s in %q", key, lines)
					continue
				}
				for _, cell := range cells {
					if !slices.Contains(strings.Fields(lines[i]), cell) && !strings.Contains(lines[i], cell) {
						t.Errorf("row %q has no %s", lines[i], cell)
					}
				}
			}
		})
	}
}

func TestTeamSingleObjectsAreShownFieldByField(t *testing.T) {
	for id, want := range map[string]string{
		"users-show-success": `"alice"`, "users-disable-success": `"disabled"`, "groups-show-success": `"Research team"`,
		"groups-delete-success": `"deleted"`, "projects-show-success-personal": `"~alice"`, "projects-members-grant-success": `"granted"`,
		"projects-members-revoke-success": `"revoked"`, "keys-show-success": `"gwk_laptop00"`, "keys-disable-success": `"disabled"`,
		"my-projects-show-success": `"1m30s"`, "my-calls-show-success": `"17"`, "my-calls-stats-success": "bucket_ms",
		"my-keys-show-success": `"laptop"`, "my-keys-disable-success": `"disabled"`,
	} {
		lines := tableLines(t, id)
		if strings.Join(strings.Fields(lines[0]), " ") != "FIELD VALUE" || !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("%s: %q has no %s", id, lines, want)
		}
	}
}

func TestTeamTablesEscapeControlCharacters(t *testing.T) {
	for operation, body := range map[string]string{
		"team_groups": `{"groups":[{"name":"g","description":"a\n\u001b[31m","source_access":{"all":true},"model_access":{"models":["m\n\u001b[31m"]},"members":[{"username":"u\n\u001b[31m"}]}]}`,
		"my_sources":  `{"sources":[{"id":"a\n\u001b[31m"}],"summary":{"\u001b[31m":1}}`,
	} {
		var out bytes.Buffer
		if err := adminTable(&out, operation, []byte(body)); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(out.String(), '\x1b') || strings.Count(out.String(), "\n") > 3 {
			t.Errorf("%s: raw control characters in %q", operation, out.String())
		}
	}
}

func TestAccessCells(t *testing.T) {
	for raw, want := range map[string]string{
		`null`: `null`,
		`{"all":true,"source_tags":[],"accounts":[]}`:     `"all"`,
		`{"all":false,"source_tags":[],"accounts":[]}`:    `{}`,
		`{"all":false,"source_tags":["a"],"accounts":[]}`: `{"source_tags":["a"]}`,
	} {
		var row map[string]any
		if err := json.Unmarshal([]byte(`{"x":`+raw+`}`), &row); err != nil {
			t.Fatal(err)
		}
		if got, err := json.Marshal(accessCell("x")(row)); err != nil || string(got) != want {
			t.Errorf("%s: %s, want %s", raw, got, want)
		}
	}
}

func TestTeamFlagValues(t *testing.T) {
	for _, tc := range []struct {
		format, text, want string
	}{
		{"string", "null", `"null"`},
		{"string", "", `""`},
		{"string or null", "null", `null`},
		{"string or null", "standard", `"standard"`},
		{"duration, none or null", "none", `"none"`},
		{"duration, none or null", "null", `null`},
		{"duration, none or null", "90s", `"90s"`},
		{"integer or null", "null", `null`},
		{"integer or null", "0", `0`},
		{"integer or null", "-1", `-1`},
		{"integer or null", "1.5", ""},
		{"integer or null", "", ""},
		{"name[,name,...] or null", "null", `null`},
		{"name[,name,...] or null", "a,B", `["a","B"]`},
		{"id[,id,...] or null", "a", `["a"]`},
		{"id[,id,...]", "", `[]`},
		{"id[,id,...]", "null", `["null"]`},
		{"JSON object", `{"all":true}`, `{"all":true}`},
		{"JSON object", "null", ""},
		{"JSON object", "[]", ""},
		{"JSON object", `{"all":true,"all":false}`, ""},
		{"JSON object or null", "null", `null`},
		{"JSON object or null", `{"models":["m"]}`, `{"models":["m"]}`},
		{"JSON object or null", "nul", ""},
		{"boolean", "true", ""},
	} {
		value, ok := adminFlagValue(tc.format, tc.text)
		if ok != (tc.want != "") {
			t.Errorf("%s %q: accepted %t", tc.format, tc.text, ok)
			continue
		}
		if got, err := json.Marshal(value); ok && (err != nil || string(got) != tc.want) {
			t.Errorf("%s %q: %s, want %s", tc.format, tc.text, got, tc.want)
		}
	}
}

func TestEveryContractBodyFlagHasAValueFormat(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	samples := []string{"1", "{}"}
	checked := 0
	for _, methods := range doc.Paths {
		for _, op := range methods {
			if slices.Contains([]string{"create_account", "update_account", "codex_login_start"}, op.ID) {
				continue
			}
			for _, p := range op.CLI.Parameters {
				if p.Kind != "flag" || p.RequestField == "" {
					continue
				}
				checked++
				if !slices.ContainsFunc(samples, func(text string) bool { _, ok := adminFlagValue(p.Format, text); return ok }) {
					t.Errorf("%s -%s: format %q is not known", op.ID, p.Name, p.Format)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no body flags were checked")
	}
}

func TestTeamBodies(t *testing.T) {
	for id, runs := range map[string][]struct {
		args []string
		want string
	}{
		"projects-update-success": {
			{[]string{"projects", "update", "shared", "-policy", "null", "-deadline", "none", "-models", "null", "-accounts", "a,b", "-queue-limit", "null"}, `{"accounts":["a","b"],"deadline":"none","models":null,"name":"shared","policy":null,"queue_limit":null}`},
			{[]string{"projects", "update", "~alice", "-max-concurrency=0"}, `{"max_concurrency":0,"name":"~alice"}`},
		},
		"groups-update-success": {
			{[]string{"groups", "update", "-members", "", "-description", "", "vip"}, `{"description":"","members":[],"name":"vip"}`},
			{[]string{"groups", "update", "vip"}, `{"name":"vip"}`},
		},
		"users-access-success": {
			{[]string{"users", "access", "usr_a", "-restrict-models", "null", "-extra-sources", `{"all":true}`}, `{"extra_sources":{"all":true},"id":"usr_a","restrict_models":null}`},
		},
	} {
		c := teamCase(t, id)
		sent := answering(t, c.Expect.Status, c.Expect.Body)
		for i, run := range runs {
			var stderr bytes.Buffer
			if code := cli(t.Context(), run.args, io.Discard, &stderr); code != 0 {
				t.Fatalf("%v: exit %d %s", run.args, code, &stderr)
			}
			if want := c.Request.Method + " " + c.Request.Path + " " + run.want; len(*sent) != i+1 || (*sent)[i] != want {
				t.Errorf("%v sent %q, want %q", run.args, *sent, want)
			}
		}
	}
}

func TestTeamUsageErrorsSendNothing(t *testing.T) {
	sent := answering(t, http.StatusOK, []byte("{}"))
	const private = "test-only-private"
	for _, args := range [][]string{
		{"users"},
		{"users", "show"},
		{"users", "disable"},
		{"users", "access", "u", "-extra-sources", private},
		{"users", "access", "u", "-extra-models", "[]"},
		{"groups", "create"},
		{"groups", "create", "g", "-source-access", "null"},
		{"groups", "delete", "g", "extra"},
		{"projects", "create", "p", "-max-concurrency", private},
		{"projects", "members", "grant", "u"},
		{"projects", "members", "revoke", "u", "p", "extra"},
		{"keys", "show"},
		{"my", "calls", "show"},
		{"my", "calls", "list", "-while-full"},
		{"my", "calls", "list", "-account", "a"},
		{"my", "sources"},
		{"my", "keys", "disable"},
	} {
		var stdout, stderr bytes.Buffer
		if code := cli(t.Context(), args, &stdout, &stderr); code != exitUsage || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("%v: exit %d %q %q", args, code, &stdout, &stderr)
		}
		if strings.Contains(stderr.String(), private) {
			t.Errorf("%v: the diagnostic repeats an argument", args)
		}
	}
	if len(*sent) != 0 {
		t.Fatalf("requests %q", *sent)
	}
}

func TestBrowserOnlyOperationsAreNotCommands(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	sent := answering(t, http.StatusOK, []byte("{}"))
	browser := 0
	for path, methods := range doc.Paths {
		for method, op := range methods {
			_, validated := adminResponseFields[op.ID]
			if !op.BrowserOnly {
				if len(op.CLI.Command) == 0 {
					t.Errorf("%s %s has no command", method, path)
				}
				if !validated && !strings.HasPrefix(op.ID, "codex_login_") {
					t.Errorf("%s has no response validator", op.ID)
				}
				continue
			}
			browser++
			if len(op.CLI.Command) != 0 || validated {
				t.Errorf("%s is a browser operation with command %v, validator %t", op.ID, op.CLI.Command, validated)
			}
		}
	}
	if browser != 29 {
		t.Errorf("%d browser operations, want 29", browser)
	}
	for _, args := range [][]string{
		{"budgets", "create", "--metric", "requests"},
		{"budgets", "update", "bud_1"},
		{"budgets", "delete", "bud_1"},
		{"budgets", "reset", "bud_1"},
		{"my", "budgets", "create", "--metric", "requests"},
		{"my", "budgets", "update", "bud_1"},
		{"my", "budgets", "delete", "bud_1"},
		{"my", "budgets", "reset", "bud_1"},
		{"users", "create", "dave"},
		{"users", "add", "dave"},
		{"users", "role", "usr_alice", "admin"},
		{"users", "reset-password", "usr_alice"},
		{"users", "enable", "usr_carol"},
		{"keys", "create", "ci"},
		{"keys", "derive", "key_laptop"},
		{"keys", "rotate", "key_laptop"},
		{"keys", "access", "key_laptop"},
		{"my", "keys", "create", "ci"},
		{"my", "keys", "derive", "key_laptop"},
		{"my", "keys", "rotate", "key_laptop"},
		{"my", "keys", "narrow", "key_laptop"},
		{"my", "password"},
		{"pricing", "set", "m"},
		{"pricing", "delete", "m"},
		{"pricing", "overrides", "set"},
		{"pricing", "overrides", "delete"},
		{"live"},
		{"live", "stream"},
		{"my", "live"},
		{"my", "live", "stream"},
	} {
		if code := cli(t.Context(), args, io.Discard, io.Discard); code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if len(*sent) != 0 {
		t.Fatalf("requests %q", *sent)
	}
}

func TestRootUsageNamesTheTeamCommands(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rootUsage(&out)
	for _, methods := range doc.Paths {
		for _, op := range methods {
			n := len(op.CLI.Command)
			if n < 2 {
				continue
			}
			group, verb := strings.Join(op.CLI.Command[:n-1], " "), op.CLI.Command[n-1]
			_, list, found := strings.Cut(out.String(), " "+group+" ")
			for found && !slices.Contains(strings.FieldsFunc(strings.SplitN(list, " ", 2)[0], func(r rune) bool { return r == '/' }), verb) {
				_, list, found = strings.Cut(list, " "+group+" ")
			}
			if !found {
				t.Errorf("the usage does not name %v", op.CLI.Command)
			}
		}
	}
}

func TestAccountFilesCarrySourceTags(t *testing.T) {
	sent := answering(t, http.StatusOK, []byte(`{"account":"a","result":"applied","reload":{"results":[],"watch_errors":[]}}`))
	file := filepath.Join(t.TempDir(), "account.json")
	for _, tc := range []struct{ contents, want string }{
		{`{"source_tags":["vip","eu"]}`, `POST /admin/v1/accounts/update {"account":"a","patch":{"models":["m"],"source_tags":["vip","eu"]}}`},
		{`{"source_tags":null}`, `POST /admin/v1/accounts/update {"account":"a","patch":{"models":["m"],"source_tags":null}}`},
	} {
		if err := os.WriteFile(file, []byte(tc.contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if code := cli(t.Context(), []string{"accounts", "update", "a", "-patch", file, "-models", "m"}, io.Discard, io.Discard); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if got := (*sent)[len(*sent)-1]; got != tc.want {
			t.Errorf("sent %s, want %s", got, tc.want)
		}
	}
	if err := os.WriteFile(file, []byte(`{"adapter":"up","models":["m"],"credential":"test-only","source_tags":["vip"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := cli(t.Context(), []string{"accounts", "add", "a", "-definition", file}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := (*sent)[len(*sent)-1]; !strings.Contains(got, `"source_tags":["vip"]`) {
		t.Errorf("sent %s", got)
	}
}
