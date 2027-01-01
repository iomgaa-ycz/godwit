package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var browserOnlyRoutes = []string{
	"post /admin/v1/my/password", "post /admin/v1/my/tokens",
	"post /admin/v1/users", "post /admin/v1/users/role", "post /admin/v1/users/reset-password", "post /admin/v1/users/enable",
	"post /admin/v1/keys", "post /admin/v1/keys/derive", "post /admin/v1/keys/rotate", "post /admin/v1/keys/access",
	"post /admin/v1/my/keys", "post /admin/v1/my/keys/derive", "post /admin/v1/my/keys/rotate", "post /admin/v1/my/keys/narrow",
	"post /admin/v1/budgets/create", "post /admin/v1/budgets/update", "post /admin/v1/budgets/delete", "post /admin/v1/budgets/reset",
	"post /admin/v1/my/budgets/create", "post /admin/v1/my/budgets/update", "post /admin/v1/my/budgets/delete", "post /admin/v1/my/budgets/reset",
	"post /admin/v1/pricing/overrides/set", "post /admin/v1/pricing/overrides/delete", "get /admin/v1/live/stream", "get /admin/v1/my/live/stream",
}

func TestOpenAPIStructureAndRequests(t *testing.T) {
	doc := contractDocument(t)
	info := doc["info"].(map[string]any)
	if info["title"] == "" || info["version"] == "" {
		t.Fatal("OpenAPI info requires title and version")
	}
	components := doc["components"].(map[string]any)
	security := components["securitySchemes"].(map[string]any)
	session, _ := security["AdminSession"].(map[string]any)
	if len(security) != 2 || security["AdminBearer"].(map[string]any)["scheme"] != "bearer" || session["type"] != "apiKey" || session["in"] != "cookie" || session["name"] != "godwit_admin_session" {
		t.Fatal("incorrect management authentication schemes")
	}
	top := doc["security"].([]any)
	if len(top) != 2 || top[0].(map[string]any)["AdminBearer"] == nil || top[1].(map[string]any)["AdminSession"] == nil || len(doc["x-authentication-order"].([]any)) != 7 || doc["x-browser-credential"] == "" {
		t.Fatal("incorrect top-level authentication description")
	}
	var walk func(any)
	walk = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if key == "$ref" {
					ref, ok := child.(string)
					if !ok || !strings.HasPrefix(ref, "#/components/") {
						t.Fatal("unexpected OpenAPI reference", child)
					}
					jsonPointer(t, doc, strings.TrimPrefix(ref, "#"))
				}
				walk(child)
			}
		case []any:
			for _, child := range value {
				walk(child)
			}
		}
	}
	walk(doc)
	compile := func(name string, schema any) *jsonschema.Schema {
		t.Helper()
		compiler := jsonschema.NewCompiler()
		compiler.AssertFormat()
		resource := "urn:godwit:" + name
		if err := compiler.AddResource(resource, map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "components": components, "allOf": []any{schema}}); err != nil {
			t.Fatal(err)
		}
		compiled, err := compiler.Compile(resource)
		if err != nil {
			t.Fatal(err)
		}
		return compiled
	}
	for name, schema := range components["schemas"].(map[string]any) {
		compile(name, schema)
	}
	if err := compile("login-null", components["schemas"].(map[string]any)["CodexLoginRequest"]).Validate(map[string]any{"account": "a", "auto_models": nil, "exclude_models": nil}); err != nil {
		t.Fatal("codex login request must accept explicit nulls", err)
	}
	paths := doc["paths"].(map[string]any)
	browserOnly := map[string]bool{}
	for _, name := range browserOnlyRoutes {
		browserOnly[name] = true
	}
	for path, methods := range paths {
		if !strings.HasPrefix(path, "/admin/v1/") {
			t.Fatal("invalid management path", path)
		}
		for method, operation := range methods.(map[string]any) {
			if method != "get" && method != "post" {
				t.Fatal("unexpected method", method)
			}
			op := operation.(map[string]any)
			if op["operationId"] == nil || op["x-cli"] == nil || op["responses"] == nil {
				t.Fatal("missing OpenAPI operation fields", path)
			}
			owned := browserOnly[method+" "+path]
			if marked := op["x-browser-only"] == true; marked != (isBrowserRoute(path) || owned) {
				t.Fatal("unexpected browser-only marker", path)
			} else if marked {
				list, ok := op["security"].([]any)
				if !ok || op["x-origin-check"] != "same-origin" {
					t.Fatal("browser route security or origin check", path)
				}
				if owned && (len(list) != 1 || list[0].(map[string]any)["AdminSession"] == nil) || !owned && len(list) != 0 {
					t.Fatal("browser route security", path, list)
				}
			}
			for status, response := range op["responses"].(map[string]any) {
				if len(status) != 3 || response == nil {
					t.Fatal("invalid OpenAPI response", status)
				}
			}
		}
	}
	for _, c := range sharedCases(t) {
		op := paths[casePattern(t, doc, c.Request)].(map[string]any)[strings.ToLower(c.Request.Method)].(map[string]any)
		request, ok := op["requestBody"].(map[string]any)
		if !ok {
			if !bytes.Equal(c.Request.Body, []byte("null")) {
				t.Fatal("unexpected client request body", c.ID)
			}
			continue
		}
		var body any
		if err := json.Unmarshal(c.Request.Body, &body); err != nil {
			t.Fatal(err)
		}
		schema := request["content"].(map[string]any)["application/json"].(map[string]any)["schema"]
		if err := compile("request", schema).Validate(body); err != nil {
			t.Fatal(fmt.Errorf("case %s request: %w", c.ID, err))
		}
	}
}
