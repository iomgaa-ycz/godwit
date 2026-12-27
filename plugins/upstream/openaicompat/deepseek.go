package openaicompat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

func deepSeekHost(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && u.Host == "api.deepseek.com"
}

func deepSeekBody(body []byte) ([]byte, error) {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return nil, errors.New("DeepSeek request must be a JSON object")
	}
	root := gjson.ParseBytes(body)
	type replacement struct {
		index, length int
		raw           []byte
	}
	var edits []replacement
	previous := ""
	root.Get("messages").ForEach(func(_, m gjson.Result) bool {
		role := m.Get("role").String()
		reasoning := m.Get("reasoning_content")
		if role == "assistant" && (len(m.Get("tool_calls").Array()) > 0 || previous == "tool") && (reasoning.Type != gjson.String || reasoning.Str == "") {
			if reasoning.Exists() {
				edits = append(edits, replacement{reasoning.Index, len(reasoning.Raw), []byte(`" "`)})
			} else {
				edits = append(edits, replacement{m.Index + len(m.Raw) - 1, 0, []byte(`,"reasoning_content":" "`)})
			}
		}
		previous = role
		return true
	})
	if root.Get("max_completion_tokens").Exists() {
		hasMax := root.Get("max_tokens").Exists()
		root.ForEach(func(k, v gjson.Result) bool {
			if k.Str != "max_completion_tokens" {
				return true
			}
			if !hasMax {
				edits = append(edits, replacement{k.Index, len(k.Raw), []byte(`"max_tokens"`)})
			} else {
				start, end := k.Index, v.Index+len(v.Raw)

				before := start - 1
				for before >= 0 && body[before] <= ' ' {
					before--
				}
				if before >= 0 && body[before] == ',' {
					start = before
				} else {
					for end < len(body) && body[end] <= ' ' {
						end++
					}
					if end < len(body) && body[end] == ',' {
						end++
					}
				}
				edits = append(edits, replacement{start, end - start, nil})
			}
			return false
		})
	}
	var patternErr error
	var schema func(gjson.Result)
	schema = func(node gjson.Result) {
		if node.IsArray() {
			node.ForEach(func(_, v gjson.Result) bool { schema(v); return true })
			return
		}
		if !node.IsObject() {
			return
		}
		node.ForEach(func(k, v gjson.Result) bool {
			switch k.Str {
			case "pattern":
				if v.Type == gjson.String {
					normalized := unicodeNullEscape(v.Str)
					if normalized != v.Str {
						var b bytes.Buffer
						enc := json.NewEncoder(&b)
						enc.SetEscapeHTML(false)

						if err := enc.Encode(normalized); err != nil {
							patternErr = fmt.Errorf("encode tool pattern: %w", err)
							return false
						}
						edits = append(edits, replacement{v.Index, len(v.Raw), bytes.TrimSuffix(b.Bytes(), []byte("\n"))})
					}
				}
			case "properties", "$defs", "definitions", "dependencies", "dependentSchemas", "patternProperties":
				if v.IsObject() {
					v.ForEach(func(_, child gjson.Result) bool { schema(child); return true })
				}
			case "items", "additionalItems", "additionalProperties", "contains", "propertyNames", "not", "if", "then", "else", "allOf", "anyOf", "oneOf", "prefixItems", "unevaluatedProperties", "unevaluatedItems", "contentSchema":
				schema(v)
			}
			return true
		})
	}
	root.Get("tools").ForEach(func(_, tool gjson.Result) bool {
		schema(tool.Get("function.parameters"))
		return true
	})
	if patternErr != nil {
		return nil, patternErr
	}
	if len(edits) == 0 {
		return body, nil
	}

	slices.SortFunc(edits, func(a, b replacement) int { return a.index - b.index })
	size, last := len(body), 0
	for _, e := range edits {
		if e.index < last || e.length < 0 || e.index > len(body)-e.length {
			return nil, errors.New("invalid DeepSeek edit location")
		}
		size += len(e.raw) - e.length
		last = e.index + e.length
	}
	out := make([]byte, 0, size)
	last = 0
	for _, e := range edits {
		out = append(out, body[last:e.index]...)
		out = append(out, e.raw...)
		last = e.index + e.length
	}
	return append(out, body[last:]...), nil
}

func unicodeNullEscape(pattern string) string {
	var out strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '\\' || i+1 == len(pattern) {
			out.WriteByte(pattern[i])
			continue
		}
		next := pattern[i+1]
		if next == '0' && (i+2 == len(pattern) || pattern[i+2] < '0' || pattern[i+2] > '9') {
			out.WriteString(`\u0000`)
		} else {
			out.WriteByte('\\')
			out.WriteByte(next)
		}
		i++
	}
	return out.String()
}
