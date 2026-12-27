package admin

import (
	"errors"
	"fmt"
	"testing"

	"gopkg.in/yaml.v3"
)

func decodeParameter(t *testing.T, text string) (Parameter, error) {
	t.Helper()
	var p Parameter
	if err := yaml.Unmarshal([]byte(text), &p); err != nil {
		return p, fmt.Errorf("decode parameter: %w", err)
	}
	return p, nil
}

func TestParameterTargets(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		kind       TargetKind
		target     string
	}{
		{"request field", "name: a\nkind: positional\nformat: string\nrequest-field: account\n", TargetRequestField, "account"},
		{"path param", "name: a\nkind: positional\nformat: string\npath-param: id\n", TargetPathParam, "id"},
		{"query param", "name: a\nkind: flag\nformat: integer\nquery-param: limit\n", TargetQueryParam, "limit"},
		{"explicit null", "name: a\nkind: flag\nformat: boolean\nrequest-field: null\n", TargetNone, ""},
	} {
		p, err := decodeParameter(t, tc.text)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		target, err := p.Target()
		if err != nil || target.Kind != tc.kind || target.Name != tc.target {
			t.Fatalf("%s: %+v %v", tc.name, target, err)
		}
	}
}

func TestParameterTargetViolations(t *testing.T) {
	for name, text := range map[string]string{
		"absent":                "name: a\nkind: flag\nformat: string\n",
		"two targets":           "name: a\nkind: positional\nformat: string\nrequest-field: x\npath-param: id\n",
		"null and field":        "name: a\nkind: positional\nformat: string\nrequest-field: null\npath-param: id\n",
		"path as flag":          "name: a\nkind: flag\nformat: string\npath-param: id\n",
		"query as positional":   "name: a\nkind: positional\nformat: string\nquery-param: q\n",
		"empty request field":   "name: a\nkind: flag\nformat: string\nrequest-field: ''\n",
		"three targets":         "name: a\nkind: flag\nformat: string\nrequest-field: x\nquery-param: q\npath-param: p\n",
		"request field twice":   "name: a\nkind: flag\nformat: string\nrequest-field: x\nrequest-field: null\n",
		"query and explicit no": "name: a\nkind: flag\nformat: string\nquery-param: q\nrequest-field: null\n",
	} {
		p, err := decodeParameter(t, text)
		if err != nil {
			continue
		}
		if _, err := p.Target(); !errors.Is(err, errParameterTarget) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
}

func TestNullPathAndQueryTargetsAreRefused(t *testing.T) {
	for _, text := range []string{
		"name: a\nkind: positional\nformat: string\npath-param: null\n",
		"name: a\nkind: flag\nformat: string\nquery-param: null\n",
	} {
		if _, err := decodeParameter(t, text); !errors.Is(err, errParameterTarget) {
			t.Fatalf("%q: %v", text, err)
		}
	}
}

func TestSecondTargetKeyIsRefusedEvenWhenEmpty(t *testing.T) {
	for name, text := range map[string]string{
		"empty request field and path param": "name: a\nkind: positional\nrequest-field: ''\npath-param: id\n",
		"empty query param and path param":   "name: a\nkind: positional\nquery-param: ''\npath-param: id\n",
		"empty path param and request field": "name: a\nkind: positional\npath-param: ''\nrequest-field: account\n",
		"empty path param alone":             "name: a\nkind: positional\npath-param: ''\n",
		"empty query param alone":            "name: a\nkind: flag\nquery-param: ''\n",
		"null and empty":                     "name: a\nkind: flag\nrequest-field: null\nquery-param: ''\n",
		"quoted empty and null":              "name: a\nkind: flag\nrequest-field: \"\"\nquery-param: null\n",
	} {
		if p, err := decodeParameter(t, text); err == nil {
			if _, err := p.Target(); err == nil {
				t.Fatalf("%s accepted", name)
			}
		} else if !errors.Is(err, errParameterTarget) {
			t.Fatalf("%s: unexpected error %v", name, err)
		}
	}
}

func TestPublishedContractDeclaresValidTargets(t *testing.T) {
	doc, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	for pattern, methods := range doc.Paths {
		for method, op := range methods {
			for _, p := range op.CLI.Parameters {
				if _, err := p.Target(); err != nil {
					t.Fatalf("%s %s %s: %v", method, pattern, p.Name, err)
				}
			}
		}
	}
}
