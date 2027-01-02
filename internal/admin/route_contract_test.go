package admin

import (
	"maps"
	"slices"
	"strings"
	"testing"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

var baselinePaths = []string{
	"/admin/v1/accounts", "/admin/v1/counters", "/admin/v1/accounts/clear-cooldown", "/admin/v1/accounts/restore",
	"/admin/v1/accounts/refresh-models", "/admin/v1/reload", "/admin/v1/accounts/create", "/admin/v1/accounts/update",
	"/admin/v1/accounts/delete", "/admin/v1/presets", "/admin/v1/codex/login/start", "/admin/v1/codex/login/relogin", "/admin/v1/codex/login/status",
	"/admin/v1/codex/login/cancel", "/admin/v1/sign-in", "/admin/v1/sign-out",
}

var teamPaths = []string{
	"/admin/v1/users", "/admin/v1/users/{id}", "/admin/v1/users/role", "/admin/v1/users/reset-password", "/admin/v1/users/enable", "/admin/v1/users/disable", "/admin/v1/users/access",
	"/admin/v1/groups", "/admin/v1/groups/{name}", "/admin/v1/groups/create", "/admin/v1/groups/update", "/admin/v1/groups/delete",
	"/admin/v1/projects", "/admin/v1/projects/{name}", "/admin/v1/projects/create", "/admin/v1/projects/update", "/admin/v1/projects/delete",
	"/admin/v1/projects/members/grant", "/admin/v1/projects/members/revoke",
	"/admin/v1/keys", "/admin/v1/keys/{id}", "/admin/v1/keys/derive", "/admin/v1/keys/rotate", "/admin/v1/keys/access", "/admin/v1/keys/disable",
	"/admin/v1/my/sources", "/admin/v1/my/projects", "/admin/v1/my/projects/{name}", "/admin/v1/my/calls", "/admin/v1/my/calls/stats", "/admin/v1/my/calls/{id}",
	"/admin/v1/my/keys", "/admin/v1/my/keys/{id}", "/admin/v1/my/keys/derive", "/admin/v1/my/keys/rotate", "/admin/v1/my/keys/narrow", "/admin/v1/my/keys/disable",
	"/admin/v1/budgets", "/admin/v1/budgets/create", "/admin/v1/budgets/update", "/admin/v1/budgets/delete", "/admin/v1/budgets/reset",
	"/admin/v1/my/budgets", "/admin/v1/my/budgets/create", "/admin/v1/my/budgets/update", "/admin/v1/my/budgets/delete", "/admin/v1/my/budgets/reset",
	"/admin/v1/accounts/reset-breaker", "/admin/v1/pricing/overrides/set", "/admin/v1/pricing/overrides/delete", "/admin/v1/live/stream", "/admin/v1/my/live/stream",
}

func pathNames(pattern string) []string {
	var names []string
	for part := range strings.SplitSeq(pattern, "/") {
		if name, ok := strings.CutPrefix(part, "{"); ok {
			names = append(names, strings.TrimSuffix(name, "}"))
		}
	}
	slices.Sort(names)
	return names
}

func specType(p queryParam) (string, []string) {
	switch p.Kind {
	case queryBool:
		return "boolean", nil
	case queryInteger:
		return "integer", nil
	case queryEnum:
		return "string", slices.Sorted(slices.Values(p.Enum))
	}
	return "string", nil
}

func sameBound(a, b *int64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func routeProblems(doc admincontract.Document, routes []route) []string {
	var problems []string
	declared := map[string]bool{}
	for _, r := range routes {
		key := strings.ToLower(r.Method) + " " + r.Pattern
		declared[key] = true
		op, ok := doc.Paths[r.Pattern][strings.ToLower(r.Method)]
		if !ok {
			problems = append(problems, "route without contract operation: "+key)
			continue
		}
		if op.BrowserOnly != r.BrowserOnly {
			problems = append(problems, "browser-only marker differs: "+key)
		}
		var contractPaths, contractQuery []string
		queries := map[string]admincontract.RouteParameter{}
		for _, p := range op.Parameters {
			switch p.In {
			case "path":
				contractPaths = append(contractPaths, p.Name)
			case "query":
				contractQuery = append(contractQuery, p.Name)
				queries[p.Name] = p
			}
		}
		slices.Sort(contractPaths)
		if !slices.Equal(contractPaths, pathNames(r.Pattern)) {
			problems = append(problems, "path parameter names differ: "+key)
		}
		var routeQuery []string
		for _, q := range r.Query {
			routeQuery = append(routeQuery, q.Name)
			c, ok := queries[q.Name]
			if !ok {
				continue
			}
			kind, enum := specType(q)
			switch {
			case c.Schema.Type != kind:
				problems = append(problems, "query type differs: "+key+" "+q.Name)
			case !slices.Equal(slices.Sorted(slices.Values(c.Schema.Enum)), enum):
				problems = append(problems, "query enum differs: "+key+" "+q.Name)
			case !sameBound(c.Schema.Minimum, q.Min) || !sameBound(c.Schema.Maximum, q.Max):
				problems = append(problems, "query bounds differ: "+key+" "+q.Name)
			}
		}
		slices.Sort(contractQuery)
		slices.Sort(routeQuery)
		if !slices.Equal(contractQuery, routeQuery) {
			problems = append(problems, "query parameter names differ: "+key)
		}
	}
	for pattern, methods := range doc.Paths {
		for method := range methods {
			if !isBrowserRoute(pattern) && !declared[method+" "+pattern] {
				problems = append(problems, "contract operation without route: "+method+" "+pattern)
			}
		}
	}
	return problems
}

func targetProblems(doc admincontract.Document, routes []route) []string {
	var problems []string
	byKey := map[string]route{}
	for _, r := range routes {
		byKey[strings.ToLower(r.Method)+" "+r.Pattern] = r
	}
	for pattern, methods := range doc.Paths {
		for method, op := range methods {
			if op.BrowserOnly {
				continue
			}
			key := method + " " + pattern
			r := byKey[key]
			var paths, queries []string
			for _, p := range op.CLI.Parameters {
				target, err := p.Target()
				if err != nil {
					problems = append(problems, "target: "+key+" "+p.Name)
					continue
				}
				switch target.Kind {
				case admincontract.TargetPathParam:
					paths = append(paths, target.Name)
				case admincontract.TargetQueryParam:
					queries = append(queries, target.Name)
				}
			}
			slices.Sort(paths)
			slices.Sort(queries)
			var specNames []string
			for _, q := range r.Query {
				specNames = append(specNames, q.Name)
			}
			slices.Sort(specNames)
			if !slices.Equal(paths, pathNames(pattern)) {
				problems = append(problems, "cli path parameters differ: "+key)
			}
			if !slices.Equal(queries, specNames) {
				problems = append(problems, "cli query parameters differ: "+key)
			}
		}
	}
	return problems
}

func cloneDocument(doc admincontract.Document) admincontract.Document {
	out := admincontract.Document{Version: doc.Version, Paths: map[string]map[string]admincontract.Operation{}}
	for pattern, methods := range doc.Paths {
		out.Paths[pattern] = map[string]admincontract.Operation{}
		for method, op := range methods {
			op.Parameters = slices.Clone(op.Parameters)
			op.CLI.Parameters = slices.Clone(op.CLI.Parameters)
			out.Paths[pattern][method] = op
		}
	}
	return out
}

func TestRouteTableMatchesContract(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	if problems := routeProblems(doc, defaultRoutes()); len(problems) != 0 {
		t.Fatal(problems)
	}
	if problems := targetProblems(doc, defaultRoutes()); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestContractPathSetIsTheBaselinePlusReadsAndOwnAccountRoutes(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	want := append(slices.Clone(baselinePaths), "/admin/v1/accounts/{id}", "/admin/v1/calls", "/admin/v1/calls/stats", "/admin/v1/calls/{id}", "/admin/v1/status", "/admin/v1/config", "/admin/v1/plugins", "/admin/v1/capabilities", "/admin/v1/pricing", "/admin/v1/events", "/admin/v1/events/{id}", "/admin/v1/bootstrap", "/admin/v1/my/password", "/admin/v1/my/tokens", "/admin/v1/my/tokens/revoke")
	want = append(want, teamPaths...)
	slices.Sort(want)
	got := slices.Sorted(maps.Keys(doc.Paths))
	if !slices.Equal(got, want) {
		t.Fatalf("contract paths %v want %v", got, want)
	}
	for _, path := range baselinePaths {
		if _, ok := doc.Paths[path]; !ok {
			t.Fatalf("baseline path %s missing", path)
		}
	}
}

func queryRoute(name string, mutate func(*queryParam)) []route {
	minimum, maximum := int64(1), int64(5)
	q := queryParam{Name: name, Kind: queryInteger, Min: &minimum, Max: &maximum}
	if mutate != nil {
		mutate(&q)
	}
	return []route{{Method: "GET", Pattern: routePrefix + "q", Query: []queryParam{q}}}
}

func queryDocument() admincontract.Document {
	minimum, maximum := int64(1), int64(5)
	return admincontract.Document{Paths: map[string]map[string]admincontract.Operation{
		routePrefix + "q": {"get": {Parameters: []admincontract.RouteParameter{{Name: "n", In: "query", Schema: admincontract.ParameterSchema{Type: "integer", Minimum: &minimum, Maximum: &maximum}}}}},
	}}
}

func TestRouteContractComparisonCatchesEveryDifference(t *testing.T) {
	if problems := routeProblems(queryDocument(), queryRoute("n", nil)); len(problems) != 0 {
		t.Fatal(problems)
	}
	other := int64(9)
	for name, routes := range map[string][]route{
		"name":    queryRoute("m", nil),
		"type":    queryRoute("n", func(q *queryParam) { q.Kind = queryBool }),
		"minimum": queryRoute("n", func(q *queryParam) { q.Min = &other }),
		"maximum": queryRoute("n", func(q *queryParam) { q.Max = nil }),
		"enum":    queryRoute("n", func(q *queryParam) { q.Kind, q.Enum = queryEnum, []string{"a"} }),
	} {
		if len(routeProblems(queryDocument(), routes)) == 0 {
			t.Fatalf("difference in %s not found", name)
		}
	}
	enumDoc := queryDocument()
	op := enumDoc.Paths[routePrefix+"q"]["get"]
	op.Parameters[0].Schema = admincontract.ParameterSchema{Type: "string", Enum: []string{"a", "b"}}
	good := []route{{Method: "GET", Pattern: routePrefix + "q", Query: []queryParam{{Name: "n", Kind: queryEnum, Enum: []string{"b", "a"}}}}}
	if problems := routeProblems(enumDoc, good); len(problems) != 0 {
		t.Fatal(problems)
	}
	bad := []route{{Method: "GET", Pattern: routePrefix + "q", Query: []queryParam{{Name: "n", Kind: queryEnum, Enum: []string{"a", "c"}}}}}
	if len(routeProblems(enumDoc, bad)) == 0 {
		t.Fatal("enum values not compared")
	}
}

func TestRouteContractComparisonCatchesRouteSetAndPathDifferences(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	routes := defaultRoutes()
	if len(routeProblems(doc, routes[1:])) == 0 {
		t.Fatal("missing route not found")
	}
	extra := append(slices.Clone(routes), route{Method: "GET", Pattern: routePrefix + "extra", Handle: routes[0].Handle})
	if len(routeProblems(doc, extra)) == 0 {
		t.Fatal("extra route not found")
	}
	wrongMethod := slices.Clone(routes)
	wrongMethod[0].Method = "POST"
	if len(routeProblems(doc, wrongMethod)) == 0 {
		t.Fatal("method difference not found")
	}
	wrongChannel := slices.Clone(routes)
	wrongChannel[0].BrowserOnly = true
	if len(routeProblems(doc, wrongChannel)) == 0 {
		t.Fatal("browser-only difference not found")
	}
	wrongName := slices.Clone(routes)
	wrongName[1].Pattern = routePrefix + "accounts/{name}"
	if len(routeProblems(doc, wrongName)) == 0 {
		t.Fatal("path parameter name difference not found")
	}
	undeclared := slices.Clone(routes)
	undeclared[2].Query = []queryParam{{Name: "x", Kind: queryString}}
	if len(routeProblems(doc, undeclared)) == 0 {
		t.Fatal("undeclared query parameter not found")
	}
}

func TestCLITargetChecksCatchViolations(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	routes := defaultRoutes()
	for name, mutate := range map[string]func(*admincontract.Operation){
		"two targets": func(op *admincontract.Operation) {
			op.CLI.Parameters[len(op.CLI.Parameters)-1].RequestField = "x"
		},
		"no target": func(op *admincontract.Operation) {
			p := &op.CLI.Parameters[len(op.CLI.Parameters)-1]
			p.PathParam = ""
		},
		"path parameter as flag": func(op *admincontract.Operation) {
			op.CLI.Parameters[len(op.CLI.Parameters)-1].Kind = "flag"
		},
		"wrong path name": func(op *admincontract.Operation) {
			op.CLI.Parameters[len(op.CLI.Parameters)-1].PathParam = "other"
		},
		"unknown query": func(op *admincontract.Operation) {
			op.CLI.Parameters = append(op.CLI.Parameters, admincontract.Parameter{Name: "q", Kind: "flag", Format: "string", QueryParam: "q"})
		},
		"query as positional": func(op *admincontract.Operation) {
			op.CLI.Parameters = append(op.CLI.Parameters, admincontract.Parameter{Name: "q", Kind: "positional", Format: "string", QueryParam: "q"})
		},
	} {
		broken := cloneDocument(doc)
		op := broken.Paths["/admin/v1/accounts/{id}"]["get"]
		mutate(&op)
		broken.Paths["/admin/v1/accounts/{id}"]["get"] = op
		if len(targetProblems(broken, routes)) == 0 {
			t.Fatalf("%s not found", name)
		}
	}
	missing := cloneDocument(doc)
	op := missing.Paths["/admin/v1/accounts/{id}"]["get"]
	op.CLI.Parameters = op.CLI.Parameters[:len(op.CLI.Parameters)-1]
	missing.Paths["/admin/v1/accounts/{id}"]["get"] = op
	if len(targetProblems(missing, routes)) == 0 {
		t.Fatal("path parameter without CLI target not found")
	}
	withQuery := slices.Clone(routes)
	withQuery[2].Query = []queryParam{{Name: "x", Kind: queryString}}
	if len(targetProblems(doc, withQuery)) == 0 {
		t.Fatal("query spec without CLI flag not found")
	}
}

func TestExplicitNullRequestFieldIsDistinguishedFromAbsent(t *testing.T) {
	doc, err := admincontract.Read()
	if err != nil {
		t.Fatal(err)
	}
	for pattern, methods := range doc.Paths {
		for method, op := range methods {
			if op.BrowserOnly {
				continue
			}
			for _, p := range op.CLI.Parameters {
				target, err := p.Target()
				if err != nil {
					t.Fatalf("%s %s %s: %v", method, pattern, p.Name, err)
				}
				if (p.Name == "url" || p.Name == "json") && target.Kind != admincontract.TargetNone {
					t.Fatalf("%s %s %s: shared flag must carry an explicit null request field", method, pattern, p.Name)
				}
			}
		}
	}
}
