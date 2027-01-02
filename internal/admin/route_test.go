package admin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestRouteCoexistenceOfAccountNames(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts/create", "", nil), 404, "account_not_found")
	wantCode(t, request(t, h, key, "POST", "/admin/v1/accounts/foo", "", nil), 405, "method_not_allowed")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts/create/extra", "", nil), 404, "not_found")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts/", "", nil), 404, "not_found")
	if w := request(t, h, key, "POST", "/admin/v1/accounts/create", "", nil); w.Code == 404 || w.Code == 405 {
		t.Fatalf("POST accounts/create did not reach the write route: %d", w.Code)
	}
	for _, name := range []string{"update", "delete", "clear-cooldown", "reset-breaker", "restore", "refresh-models"} {
		wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts/"+name, "", nil), 404, "account_not_found")
		wantCode(t, request(t, h, key, "PUT", "/admin/v1/accounts/"+name, "", nil), 405, "method_not_allowed")
	}
}

func TestRouteMatchingEdges(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	for _, tc := range []struct {
		method, path string
		status       int
		code         string
	}{
		{"GET", "/admin/v1/accounts/", 404, "not_found"},
		{"GET", "/admin/v1/counters/", 404, "not_found"},
		{"GET", "/admin/v1//accounts", 404, "not_found"},
		{"GET", "/admin/v1/accounts//", 404, "not_found"},
		{"GET", "/admin/v1/accounts//a", 404, "not_found"},
		{"GET", "/admin/v1/./accounts", 404, "not_found"},
		{"GET", "/admin/v1/accounts/.", 404, "account_not_found"},
		{"GET", "/admin/v1/accounts/..", 404, "account_not_found"},
		{"GET", "/admin/v1/", 404, "not_found"},
		{"GET", "/admin/v1", 404, "not_found"},
		{"GET", "/admin/v1/accounts/a%2Fb", 404, "not_found"},
		{"GET", "/admin/v1/accounts/%2e%2e%2faccounts", 404, "not_found"},
		{"GET", "/admin/v1/accounts/a/b", 404, "not_found"},
		{"GET", "/admin/v1/Accounts", 404, "not_found"},
		{"GET", "/admin/v1/accounts/A", 404, "account_not_found"},
		{"GET", "/admin/v1/accounts/a", 200, ""},
		{"GET", "/admin/v1/accounts/none", 200, ""},
		{"DELETE", "/admin/v1/counters", 405, "method_not_allowed"},
		{"HEAD", "/admin/v1/accounts", 405, "method_not_allowed"},
		{"OPTIONS", "/admin/v1/accounts/a", 405, "method_not_allowed"},
		{"GET", "/admin/v1/nonexistent?x=1", 404, "not_found"},
		{"POST", "/admin/v1/counters?x=1", 405, "method_not_allowed"},
		{"GET", "/admin/v1/accounts/tpl", 400, "template_account"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := request(t, h, key, tc.method, tc.path, "", nil)
			if tc.code == "" {
				if w.Code != tc.status {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
				return
			}
			wantCode(t, w, tc.status, tc.code)
		})
	}
}

func TestRoutesDoNotRunBeforeCredentials(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	for _, path := range []string{"/admin/v1/accounts/a", "/admin/v1/nonexistent", "/admin/v1/accounts?x=1"} {
		wantCode(t, request(t, h, "", "GET", path, "", nil), 401, "unauthorized")
		wantCode(t, request(t, h, "wrong-key", "GET", path, "", nil), 401, "unauthorized")
	}
}

func syntheticHandler(t *testing.T, seen *[]routeArgs) (*Handler, string) {
	t.Helper()
	h, key, _ := adminFixture(t, false)
	minimum, maximum := int64(1), int64(10)
	record := func(name string) routeHandler {
		return func(_ *Handler, w http.ResponseWriter, _ *http.Request, args routeArgs) {
			*seen = append(*seen, args)
			writeJSON(w, 200, map[string]string{"route": name})
		}
	}
	table, err := newRouteTable([]route{
		{Method: "GET", Pattern: routePrefix + "things/{id}", Open: true, Handle: record("param"), Query: []queryParam{{Name: "s", Kind: queryString}}},
		{Method: "GET", Pattern: routePrefix + "things/stats", Open: true, Handle: record("exact"), Query: []queryParam{
			{Name: "n", Kind: queryInteger, Min: &minimum, Max: &maximum},
			{Name: "e", Kind: queryEnum, Enum: []string{"asc", "desc"}},
			{Name: "b", Kind: queryBool},
			{Name: "s", Kind: queryString},
		}},
		{Method: "POST", Pattern: routePrefix + "things/{id}", Open: true, Handle: record("post-param")},
		{Method: "DELETE", Pattern: routePrefix + "things/{id}", Open: true, Handle: record("delete-param")},
		{Method: "GET", Pattern: routePrefix + "things/{id}/parts/{part}", Open: true, Handle: record("two")},
		{Method: "GET", Pattern: routePrefix + "things/{id}/parts/special", Open: true, Handle: record("two-exact")},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.routes = table
	return h, key
}

func TestSyntheticRoutesExactBeforeParameter(t *testing.T) {
	var seen []routeArgs
	h, key := syntheticHandler(t, &seen)
	for path, want := range map[string]string{
		"/admin/v1/things/stats":           "exact",
		"/admin/v1/things/other":           "param",
		"/admin/v1/things/x/parts/special": "two-exact",
		"/admin/v1/things/x/parts/other":   "two",
	} {
		w := request(t, h, key, "GET", path, "", nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"`+want+`"`) {
			t.Fatalf("%s: %d %s, want %s", path, w.Code, w.Body.String(), want)
		}
	}
	if w := request(t, h, key, "POST", "/admin/v1/things/stats", "", nil); !strings.Contains(w.Body.String(), "post-param") {
		t.Fatalf("a method the exact route lacks must fall to the parameter route: %s", w.Body.String())
	}
	if w := request(t, h, key, "DELETE", "/admin/v1/things/stats", "", nil); !strings.Contains(w.Body.String(), "delete-param") {
		t.Fatalf("%s", w.Body.String())
	}
	wantCode(t, request(t, h, key, "PUT", "/admin/v1/things/stats", "", nil), 405, "method_not_allowed")
	wantCode(t, request(t, h, key, "POST", "/admin/v1/things/x/parts/y", "", nil), 405, "method_not_allowed")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/things", "", nil), 404, "not_found")
}

func TestSyntheticRouteOrderIsIndependentOfDeclarationOrder(t *testing.T) {
	handler := func(*Handler, http.ResponseWriter, *http.Request, routeArgs) {}
	for _, patterns := range [][]string{{"things/stats", "things/{id}"}, {"things/{id}", "things/stats"}} {
		var routes []route
		for _, p := range patterns {
			routes = append(routes, route{Method: "GET", Pattern: routePrefix + p, Handle: handler})
		}
		table, err := newRouteTable(routes)
		if err != nil {
			t.Fatal(err)
		}
		rt, args, status := table.match("GET", routePrefix+"things/stats")
		if status != 200 || rt.Pattern != routePrefix+"things/stats" || len(args) != 0 {
			t.Fatalf("%v: matched %v", patterns, rt)
		}
	}
}

func TestRoutePathParameterArrivesDecodedAndUnchanged(t *testing.T) {
	var seen []routeArgs
	h, key := syntheticHandler(t, &seen)
	for raw, want := range map[string]string{
		"ABC":         "ABC",
		"a.b":         "a.b",
		"a@b":         "a@b",
		"a:b":         "a:b",
		"a%25b":       "a%b",
		"a%20b":       "a b",
		"MiXeD-Case1": "MiXeD-Case1",
	} {
		seen = nil
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/things/"+raw, nil)
		r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1"
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || len(seen) != 1 || seen[0].Path("id") != want {
			t.Fatalf("%s: %d %v", raw, w.Code, seen)
		}
	}
}

func TestSyntheticQuerySpecs(t *testing.T) {
	var seen []routeArgs
	h, key := syntheticHandler(t, &seen)
	good := []string{
		"", "?", "?n=1", "?n=10", "?n=5&e=asc&b=true&s=x", "?b=false", "?e=desc", "?s=a%20b", "?s=%E4%BD%A0", "?&", "?n=1&&e=asc",
	}
	for _, q := range good {
		if w := request(t, h, key, "GET", "/admin/v1/things/stats"+q, "", nil); w.Code != 200 {
			t.Fatalf("%q: %d %s", q, w.Code, w.Body.String())
		}
	}
	bad := []string{
		"?n=0", "?n=11", "?n=-1", "?n=abc", "?n=1.5", "?n=+1", "?n=99999999999999999999", "?n=",
		"?e=up", "?e=ASC", "?e=", "?b=True", "?b=1", "?b=yes", "?b=TRUE", "?b=",
		"?unknown=1", "?n=1&n=2", "?s", "?s=", "?s=%FF", "?s=%", "?s=%zz", "?%FF=1", "?n=1;e=asc",
		"?period=1", "?offset=1", "?limit=1", "?sort_by=x", "?order=asc", "?page=1", "?page_size=1", "?start_time=x", "?end_time=x", "?dimension=x",
	}
	for _, q := range bad {
		if w := request(t, h, key, "GET", "/admin/v1/things/stats"+q, "", nil); w.Code != 400 {
			t.Fatalf("%q: %d", q, w.Code)
		}
	}
	if len(seen) != len(good) {
		t.Fatalf("handler ran %d times for %d accepted requests", len(seen), len(good))
	}
}

func TestSyntheticQueryValuesReachTheHandler(t *testing.T) {
	var seen []routeArgs
	h, key := syntheticHandler(t, &seen)
	if w := request(t, h, key, "GET", "/admin/v1/things/stats?n=7&e=desc&b=false&s=hello", "", nil); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	q := seen[0].query
	n, nok := q.Integer("n")
	b, bok := q.Bool("b")
	e, eok := q.String("e")
	s, sok := q.String("s")
	if !nok || n != 7 || !bok || b || !eok || e != "desc" || !sok || s != "hello" {
		t.Fatalf("%v", q)
	}
	seen = nil
	request(t, h, key, "GET", "/admin/v1/things/stats", "", nil)
	if _, ok := seen[0].query.Bool("b"); ok {
		t.Fatal("an absent boolean reads as given")
	}
	if _, ok := seen[0].query.Integer("n"); ok {
		t.Fatal("an absent integer reads as given")
	}
}

func TestEveryGetRouteRejectsBadQueriesAndBodies(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	for _, path := range []string{"/admin/v1/accounts", "/admin/v1/accounts/a", "/admin/v1/counters", "/admin/v1/presets"} {
		for _, q := range []string{"?x=1", "?x", "?x=", "?%FF=1", "?%", "?period=1", "?limit=1", "?a=1&a=2"} {
			wantCode(t, request(t, h, key, "GET", path+q, "", nil), 400, "bad_request")
		}
		wantCode(t, request(t, h, key, "GET", path, "x", nil), 400, "bad_request")
		wantCode(t, request(t, h, key, "GET", path, "{}", nil), 400, "bad_request")
		for _, q := range []string{"", "?"} {
			if w := request(t, h, key, "GET", path+q, "", nil); w.Code != 200 {
				t.Fatalf("%s%s: %d", path, q, w.Code)
			}
		}
	}
}

func TestRouteTableRejectsInvalidDeclarations(t *testing.T) {
	handler := func(*Handler, http.ResponseWriter, *http.Request, routeArgs) {}
	for name, routes := range map[string][]route{
		"no prefix":       {{Method: "GET", Pattern: "/other/x", Handle: handler}},
		"empty rest":      {{Method: "GET", Pattern: routePrefix, Handle: handler}},
		"empty segment":   {{Method: "GET", Pattern: routePrefix + "a//b", Handle: handler}},
		"trailing slash":  {{Method: "GET", Pattern: routePrefix + "a/", Handle: handler}},
		"empty name":      {{Method: "GET", Pattern: routePrefix + "{}", Handle: handler}},
		"half brace":      {{Method: "GET", Pattern: routePrefix + "a{id}", Handle: handler}},
		"repeated name":   {{Method: "GET", Pattern: routePrefix + "{id}/{id}", Handle: handler}},
		"no handler":      {{Method: "GET", Pattern: routePrefix + "a"}},
		"no method":       {{Pattern: routePrefix + "a", Handle: handler}},
		"duplicate route": {{Method: "GET", Pattern: routePrefix + "a", Handle: handler}, {Method: "GET", Pattern: routePrefix + "a", Handle: handler}},
	} {
		if _, err := newRouteTable(routes); !errors.Is(err, errRoutePattern) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
	if _, err := newRouteTable([]route{{Method: "GET", Pattern: routePrefix + "a", Handle: handler}, {Method: "POST", Pattern: routePrefix + "a", Handle: handler}}); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultRoutesAreFixed(t *testing.T) {
	var got []string
	for _, r := range defaultRoutes() {
		got = append(got, r.Method+" "+r.Pattern)
	}
	want := []string{
		"GET /admin/v1/status", "GET /admin/v1/config", "GET /admin/v1/plugins", "GET /admin/v1/capabilities",
		"GET /admin/v1/accounts", "GET /admin/v1/accounts/{id}", "GET /admin/v1/counters", "GET /admin/v1/presets", "GET /admin/v1/pricing",
		"GET /admin/v1/calls", "GET /admin/v1/calls/stats", "GET /admin/v1/calls/{id}", "GET /admin/v1/live/stream",
		"GET /admin/v1/events", "GET /admin/v1/events/{id}",
		"POST /admin/v1/accounts/clear-cooldown", "POST /admin/v1/accounts/reset-breaker", "POST /admin/v1/accounts/restore", "POST /admin/v1/accounts/refresh-models",
		"POST /admin/v1/accounts/create", "POST /admin/v1/accounts/update", "POST /admin/v1/accounts/delete", "POST /admin/v1/reload",
		"POST /admin/v1/codex/login/start", "POST /admin/v1/codex/login/relogin", "POST /admin/v1/codex/login/status", "POST /admin/v1/codex/login/cancel",
		"POST /admin/v1/my/password", "GET /admin/v1/my/tokens", "POST /admin/v1/my/tokens", "POST /admin/v1/my/tokens/revoke",
		"GET /admin/v1/users", "GET /admin/v1/users/{id}", "POST /admin/v1/users", "POST /admin/v1/users/role", "POST /admin/v1/users/reset-password", "POST /admin/v1/users/enable", "POST /admin/v1/users/disable", "POST /admin/v1/users/access",
		"GET /admin/v1/groups", "GET /admin/v1/groups/{name}", "POST /admin/v1/groups/create", "POST /admin/v1/groups/update", "POST /admin/v1/groups/delete",
		"GET /admin/v1/projects", "GET /admin/v1/projects/{name}", "POST /admin/v1/projects/create", "POST /admin/v1/projects/update", "POST /admin/v1/projects/delete", "POST /admin/v1/projects/members/grant", "POST /admin/v1/projects/members/revoke",
		"GET /admin/v1/keys", "GET /admin/v1/keys/{id}", "POST /admin/v1/keys", "POST /admin/v1/keys/derive", "POST /admin/v1/keys/rotate", "POST /admin/v1/keys/access", "POST /admin/v1/keys/disable",
		"GET /admin/v1/budgets", "POST /admin/v1/budgets/create", "POST /admin/v1/budgets/update", "POST /admin/v1/budgets/delete", "POST /admin/v1/budgets/reset", "POST /admin/v1/pricing/overrides/set", "POST /admin/v1/pricing/overrides/delete",
		"GET /admin/v1/my/sources", "GET /admin/v1/my/projects", "GET /admin/v1/my/projects/{name}", "GET /admin/v1/my/calls", "GET /admin/v1/my/calls/stats", "GET /admin/v1/my/calls/{id}", "GET /admin/v1/my/live/stream",
		"GET /admin/v1/my/keys", "GET /admin/v1/my/keys/{id}", "POST /admin/v1/my/keys", "POST /admin/v1/my/keys/derive", "POST /admin/v1/my/keys/rotate", "POST /admin/v1/my/keys/narrow", "POST /admin/v1/my/keys/disable",
		"GET /admin/v1/my/budgets", "POST /admin/v1/my/budgets/create", "POST /admin/v1/my/budgets/update", "POST /admin/v1/my/budgets/delete", "POST /admin/v1/my/budgets/reset",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%v", got)
	}
	for _, r := range defaultRoutes() {
		if r.Method == "GET" && r.Query != nil && !slices.Contains([]string{"calls", "calls/stats", "events", "keys", "my/calls", "my/calls/stats", "my/keys"}, strings.TrimPrefix(r.Pattern, routePrefix)) {
			t.Fatalf("%s declares queries", r.Pattern)
		}
	}
}
