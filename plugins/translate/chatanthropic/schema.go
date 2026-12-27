package chatanthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type outputFormat struct{ schemaJSON json.RawMessage }

func (f *outputFormat) schema() json.RawMessage {
	if f == nil {
		return nil
	}
	return f.schemaJSON
}

func openAIFormat(raw json.RawMessage) *outputFormat {
	var f struct {
		Type       string          `json:"type"`
		Schema     json.RawMessage `json:"schema"`
		JSONSchema *struct {
			Schema json.RawMessage `json:"schema"`
		} `json:"json_schema"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return nil
	}
	switch f.Type {
	case "json_object":
		return &outputFormat{}
	case "json_schema":
		if f.JSONSchema != nil {
			f.Schema = f.JSONSchema.Schema
		}
		if s := strings.TrimSpace(string(f.Schema)); s == "" || s == "null" {
			return &outputFormat{}
		}
		return &outputFormat{schemaJSON: f.Schema}
	}
	return nil
}

func objectSchema(schema json.RawMessage) (json.RawMessage, error) {
	if !bytes.Contains(schema, []byte(`Of"`)) {
		return schema, nil
	}
	var m map[string]any
	if err := json.Unmarshal(schema, &m); err != nil {
		return nil, fmt.Errorf("decode tool schema: %w", err)
	}
	changed, err := objectRootIn(m, m, 0)
	if err != nil {
		return nil, err
	}
	if !changed {
		return schema, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode object tool schema: %w", err)
	}
	return b, nil
}

func objectRootIn(root, ps map[string]any, depth int) (bool, error) {
	_, any1 := ps["anyOf"]
	_, one := ps["oneOf"]
	_, all := ps["allOf"]
	if ps["type"] == "object" && !any1 && !one && !all {
		return false, nil
	}
	props, _ := ps["properties"].(map[string]any)
	if props == nil {
		props = map[string]any{}
	}
	var required []any
	if r, ok := ps["required"].([]any); ok {
		required = r
	}
	list, _ := ps["allOf"].([]any)
	for _, b := range list {
		bm, _ := b.(map[string]any)
		if bm = schemaRef(root, bm); bm == nil {
			continue
		}
		bp, _ := bm["properties"].(map[string]any)
		for k, v := range bp {
			if _, ok := props[k]; !ok {
				props[k] = v
			}
		}
		br, _ := bm["required"].([]any)
		required = append(required, br...)
	}
	delete(ps, "allOf")
	var branches []map[string]any
	for _, k := range []string{"anyOf", "oneOf"} {
		list, _ := ps[k].([]any)
		for _, b := range list {
			bm, _ := b.(map[string]any)
			if bm = schemaRef(root, bm); bm == nil {
				continue
			}
			if nestedUnion(bm) && depth < 8 {

				bm = maps.Clone(bm)
				if _, err := objectRootIn(root, bm, depth+1); err != nil {
					return false, err
				}
			}
			if _, has := bm["properties"]; bm["type"] != "object" && !has {
				continue
			}
			branches = append(branches, bm)
		}
		delete(ps, k)
	}

	var common []any

	from := map[string][]any{}
	var order []string
	for i, b := range branches {
		bp, _ := b["properties"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(bp)) {
			if _, own := props[k]; own {
				continue
			}
			if _, seen := from[k]; !seen {
				order = append(order, k)
			}
			var err error
			from[k], err = appendDistinct(from[k], bp[k])
			if err != nil {
				return false, err
			}
		}
		br, _ := b["required"].([]any)
		if i == 0 {
			common = append(common, br...)
			continue
		}
		in := map[any]bool{}
		for _, r := range br {
			in[r] = true
		}
		kept := common[:0]
		for _, r := range common {
			if in[r] {
				kept = append(kept, r)
			}
		}
		common = kept
	}
	for _, k := range order {
		if vs := from[k]; len(vs) == 1 {
			props[k] = vs[0]
		} else {
			props[k] = map[string]any{"anyOf": vs}
		}
	}
	seen := map[string]bool{}
	var merged []any
	for _, r := range append(required, common...) {
		if name, ok := r.(string); ok {
			if seen[name] {
				continue
			}
			seen[name] = true
		}
		merged = append(merged, r)
	}
	required = merged
	ps["type"] = "object"
	ps["properties"] = props
	if len(required) > 0 {
		ps["required"] = required
	} else {
		delete(ps, "required")
	}
	return true, nil
}

func nestedUnion(b map[string]any) bool {
	for _, k := range []string{"anyOf", "oneOf", "allOf"} {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func appendDistinct(vs []any, v any) ([]any, error) {
	vb, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode schema branch: %w", err)
	}
	for _, w := range vs {
		wb, err := json.Marshal(w)
		if err != nil {
			return nil, fmt.Errorf("encode previous schema branch: %w", err)
		}
		if bytes.Equal(vb, wb) {
			return vs, nil
		}
	}
	return append(vs, v), nil
}

func schemaRef(root, b map[string]any) map[string]any {
	ref, _ := b["$ref"].(string)
	if ref == "" {
		return b
	}
	for _, k := range []string{"$defs", "definitions"} {
		if name, ok := strings.CutPrefix(ref, "#/"+k+"/"); ok {
			defs, _ := root[k].(map[string]any)
			d, _ := defs[name].(map[string]any)
			return d
		}
	}
	return nil
}
