package chatanthropic

import (
	"encoding/json"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

func TestRequestObjectSchema(t *testing.T) {
	for _, tc := range []struct{ name, schema, want string }{
		{"ordinary object", `{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`, `{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`},
		{"allOf", `{"allOf":[{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]},{"type":"object","properties":{"b":{"type":"number"}},"required":["b"]}]}`, `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"number"}},"required":["a","b"]}`},
		{"anyOf", `{"anyOf":[{"type":"object","properties":{"kind":{"const":"a"},"a":{"type":"string"}},"required":["kind","a"]},{"type":"object","properties":{"kind":{"const":"b"},"b":{"type":"number"}},"required":["kind","b"]},{"type":"null"}]}`, `{"type":"object","properties":{"kind":{"anyOf":[{"const":"a"},{"const":"b"}]},"a":{"type":"string"},"b":{"type":"number"}},"required":["kind"]}`},
		{"oneOf deduplicated", `{"oneOf":[{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]},{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}]}`, `{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}`},
		{"root properties win", `{"properties":{"x":{"type":"integer"}},"required":["x"],"oneOf":[{"type":"object","properties":{"x":{"type":"string"},"y":{"type":"boolean"}},"required":["x","y"]}]}`, `{"type":"object","properties":{"x":{"type":"integer"},"y":{"type":"boolean"}},"required":["x","y"]}`},
		{"nested union", `{"anyOf":[{"oneOf":[{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]},{"type":"object","properties":{"x":{"type":"string"},"y":{"type":"number"}},"required":["x","y"]}]}]}`, `{"type":"object","properties":{"x":{"type":"string"},"y":{"type":"number"}},"required":["x"]}`},
		{"defs ref", `{"$defs":{"item":{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}},"oneOf":[{"$ref":"#/$defs/item"}]}`, `{"$defs":{"item":{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}},"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}`},
		{"definitions ref", `{"definitions":{"item":{"type":"object","properties":{"x":{"type":"string"}}}},"allOf":[{"$ref":"#/definitions/item"}]}`, `{"definitions":{"item":{"type":"object","properties":{"x":{"type":"string"}}}},"type":"object","properties":{"x":{"type":"string"}}}`},
		{"unresolved ref", `{"anyOf":[{"$ref":"https://example.com/schema"}]}`, `{"type":"object","properties":{}}`},
		{"nested property union untouched", `{"type":"object","properties":{"x":{"anyOf":[{"type":"string"},{"type":"null"}]}}}`, `{"type":"object","properties":{"x":{"anyOf":[{"type":"string"},{"type":"null"}]}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ir.Request{Tools: []ir.Tool{{Name: "f", Schema: json.RawMessage(tc.schema)}}}
			b := translated(t, r, "messages-model")
			equalJSON(t, b.Get("tools.0.input_schema"), tc.want)
			if string(r.Tools[0].Schema) != tc.schema {
				t.Error("schema adaptation mutated IR")
			}
		})
	}
}
