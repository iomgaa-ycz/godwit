package openaicompat

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

func kimiHost(base string) bool {
	if strings.ContainsAny(base, "?#") {
		return false
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	switch u.Host {
	case "api.kimi.com", "api.kimi.ai", "api.moonshot.cn", "api.moonshot.ai":
		return true
	}
	return false
}

func kimiBody(body []byte) ([]byte, error) {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return nil, errors.New("a Kimi request must be a JSON object")
	}
	out, err := kimiApply(body, kimiEnumTypes(body))
	if err != nil {
		return nil, err
	}
	if out, err = kimiApply(out, kimiRefTypes(out)); err != nil {
		return nil, err
	}
	if out, err = kimiApply(out, kimiLockedSampling(out)); err != nil {
		return nil, err
	}
	if out, err = kimiApply(out, kimiReasoningDetails(out)); err != nil {
		return nil, err
	}
	return kimiMessages(out)
}

type kimiEdit struct {
	index, length int
	raw           []byte
}

func kimiApply(body []byte, edits []kimiEdit) ([]byte, error) {
	if len(edits) == 0 {
		return body, nil
	}
	slices.SortStableFunc(edits, func(a, b kimiEdit) int { return a.index - b.index })
	seen := make(map[int]bool, len(edits))
	size, last := len(body), 0
	for _, e := range edits {
		if seen[e.index] {
			continue
		}
		seen[e.index] = true
		if e.index < last || e.length < 0 || e.index > len(body)-e.length {
			return nil, errors.New("invalid Kimi edit location")
		}
		size += len(e.raw) - e.length
		last = e.index + e.length
	}
	out := make([]byte, 0, size)
	last = 0
	for _, e := range edits {
		if !seen[e.index] {
			continue
		}
		seen[e.index] = false
		out = append(out, body[last:e.index]...)
		out = append(out, e.raw...)
		last = e.index + e.length
	}
	return append(out, body[last:]...), nil
}

func kimiEnumTypes(body []byte) []kimiEdit {
	if !bytes.Contains(body, []byte(`"enum"`)) && !bytes.Contains(body, []byte(`"const"`)) {
		return nil
	}
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() || tools.Index <= 0 {
		return nil
	}
	var ins []kimiEdit
	kimiCollectUntypedEnums(body, tools, false, &ins)
	return ins
}

func kimiCollectUntypedEnums(body []byte, node gjson.Result, inSchema bool, ins *[]kimiEdit) {
	switch {
	case node.IsArray():
		node.ForEach(func(_, v gjson.Result) bool {
			kimiCollectUntypedEnums(body, v, inSchema, ins)
			return true
		})
	case node.IsObject():
		if inSchema && node.Index > 0 && node.Index < len(body) && body[node.Index] == '{' && !node.Get("type").Exists() {
			var vals []gjson.Result
			if e := node.Get("enum"); e.IsArray() {
				vals = e.Array()
			} else if c := node.Get("const"); c.Exists() {
				vals = []gjson.Result{c}
			}
			if t := kimiEnumType(vals); t != "" {
				*ins = append(*ins, kimiEdit{index: node.Index + 1, raw: []byte(`"type":` + t + `,`)})
			}
		}
		node.ForEach(func(key, v gjson.Result) bool {
			k := key.String()
			if !inSchema {
				switch k {
				case "parameters", "input_schema":
					kimiCollectUntypedEnums(body, v, true, ins)
				case "function":
					kimiCollectUntypedEnums(body, v, false, ins)
				}
				return true
			}
			switch k {
			case "properties", "$defs", "definitions", "dependentSchemas", "patternProperties":
				v.ForEach(func(_, s gjson.Result) bool {
					kimiCollectUntypedEnums(body, s, true, ins)
					return true
				})
			case "items", "additionalProperties", "contains", "propertyNames", "not", "if", "then", "else", "allOf", "anyOf", "oneOf", "prefixItems", "unevaluatedProperties", "unevaluatedItems", "contentSchema":
				kimiCollectUntypedEnums(body, v, true, ins)
			}
			return true
		})
	}
}

func kimiEnumType(vals []gjson.Result) string {
	var rest []gjson.Result
	null := false
	for _, v := range vals {
		if v.Type == gjson.Null {
			null = true
			continue
		}
		rest = append(rest, v)
	}
	t := kimiValuesType(rest)
	switch {
	case t == "":
		return ""
	case null:
		return `["` + t + `","null"]`
	}
	return `"` + t + `"`
}

func kimiValuesType(vals []gjson.Result) string {
	t := ""
	for _, v := range vals {
		var vt string
		switch v.Type {
		case gjson.String:
			vt = "string"
		case gjson.True, gjson.False:
			vt = "boolean"
		case gjson.Number:
			vt = "integer"
			if strings.ContainsAny(v.Raw, ".eE") {
				vt = "number"
			}
		default:
			return ""
		}
		switch {
		case t == "" || t == vt:
			t = vt
		case t == "integer" && vt == "number" || t == "number" && vt == "integer":
			t = "number"
		default:
			return ""
		}
	}
	return t
}

func kimiRefTypes(body []byte) []kimiEdit {
	if !bytes.Contains(body, []byte(`"$ref"`)) {
		return nil
	}
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() || tools.Index <= 0 {
		return nil
	}
	var ins []kimiEdit
	tools.ForEach(func(_, tool gjson.Result) bool {
		for _, at := range []string{"function.parameters", "parameters", "input_schema"} {
			if root := tool.Get(at); root.IsObject() {
				kimiCollectRefTargets(body, root, &ins)
			}
		}
		return true
	})
	return ins
}

func kimiCollectRefTargets(body []byte, root gjson.Result, ins *[]kimiEdit) {
	kimiWalkSchema(root, func(s gjson.Result) {
		ref := s.Get(`\$ref`)
		if ref.Type != gjson.String {
			return
		}
		t, ok := kimiRefTarget(root, ref.String())
		if !ok || !t.IsObject() || t.Index <= 0 || t.Index >= len(body) || body[t.Index] != '{' || !kimiUntypedForKimi(t) {
			return
		}
		if typ := kimiSchemaType(root, t); typ != "" {
			*ins = append(*ins, kimiEdit{index: t.Index + 1, raw: []byte(`"type":` + typ + `,`)})
		}
	})
}

func kimiWalkSchema(node gjson.Result, f func(gjson.Result)) {
	switch {
	case node.IsArray():
		node.ForEach(func(_, v gjson.Result) bool {
			kimiWalkSchema(v, f)
			return true
		})
	case node.IsObject():
		f(node)
		node.ForEach(func(key, v gjson.Result) bool {
			switch key.String() {
			case "properties", "$defs", "definitions", "dependentSchemas", "patternProperties":
				v.ForEach(func(_, s gjson.Result) bool {
					kimiWalkSchema(s, f)
					return true
				})
			case "items", "additionalProperties", "contains", "propertyNames", "not", "if", "then", "else", "allOf", "anyOf", "oneOf", "prefixItems", "unevaluatedProperties", "unevaluatedItems", "contentSchema":
				kimiWalkSchema(v, f)
			}
			return true
		})
	}
}

func kimiRefTarget(root gjson.Result, ref string) (gjson.Result, bool) {
	if ref != "#" && !strings.HasPrefix(ref, "#/") {
		return gjson.Result{}, false
	}
	cur := root
	for _, tok := range strings.Split(ref, "/")[1:] {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		if u, err := url.PathUnescape(tok); err == nil {
			tok = u
		}
		if !cur.IsObject() && !cur.IsArray() {
			return gjson.Result{}, false
		}
		cur = cur.Get(gjson.Escape(tok))
		if !cur.Exists() {
			return gjson.Result{}, false
		}
	}
	return cur, true
}

func kimiUntypedForKimi(s gjson.Result) bool {
	if s.Get("type").Exists() || s.Get("anyOf").Exists() {
		return false
	}
	only := true
	n := 0
	s.ForEach(func(k, _ gjson.Result) bool {
		n++
		switch k.String() {
		case "$ref", "description", "title", "default", "examples", "$comment":
		default:
			only = false
		}
		return true
	})
	if n == 0 {
		return false
	}
	return !only || !s.Get(`\$ref`).Exists()
}

const allKimiTypes = `["string","number","integer","boolean","object","array","null"]`

func kimiSchemaType(root, s gjson.Result) string {
	if e := s.Get("enum"); e.IsArray() {
		return kimiEnumType(e.Array())
	}
	if c := s.Get("const"); c.Exists() {
		return kimiEnumType([]gjson.Result{c})
	}
	ts := kimiSchemaTypes(root, s, 0)
	if len(ts) == 0 {
		return allKimiTypes
	}
	if ts["integer"] && ts["number"] {
		delete(ts, "integer")
	}
	var names []string
	for _, t := range []string{"string", "number", "integer", "boolean", "object", "array", "null"} {
		if ts[t] {
			names = append(names, `"`+t+`"`)
		}
	}
	if len(names) == 1 {
		return names[0]
	}
	return "[" + strings.Join(names, ",") + "]"
}

func kimiSchemaTypes(root, s gjson.Result, depth int) map[string]bool {
	if depth > 16 || !s.IsObject() {
		return nil
	}
	ts := map[string]bool{}
	if t := s.Get("type"); t.Exists() {
		for _, v := range t.Array() {
			ts[v.String()] = true
		}
		return ts
	}
	if ref := s.Get(`\$ref`); ref.Type == gjson.String {
		if t, ok := kimiRefTarget(root, ref.String()); ok {
			return kimiSchemaTypes(root, t, depth+1)
		}
		return nil
	}
	if e := s.Get("enum"); e.IsArray() || s.Get("const").Exists() {
		vals := e.Array()
		if c := s.Get("const"); c.Exists() {
			vals = []gjson.Result{c}
		}
		for _, v := range vals {
			switch v.Type {
			case gjson.String:
				ts["string"] = true
			case gjson.True, gjson.False:
				ts["boolean"] = true
			case gjson.Null:
				ts["null"] = true
			case gjson.Number:
				if strings.ContainsAny(v.Raw, ".eE") {
					ts["number"] = true
				} else {
					ts["integer"] = true
				}
			default:
				if v.IsArray() {
					ts["array"] = true
				} else {
					ts["object"] = true
				}
			}
		}
		return ts
	}
	for _, k := range []string{"oneOf", "anyOf", "allOf"} {
		bs := s.Get(k)
		if !bs.IsArray() {
			continue
		}
		known := false
		for _, b := range bs.Array() {
			bt := kimiSchemaTypes(root, b, depth+1)
			if len(bt) == 0 && k != "allOf" {
				return nil
			}
			for t := range bt {
				ts[t] = true
				known = true
			}
		}
		if known {
			return ts
		}
	}
	has := func(keys ...string) bool {
		for _, k := range keys {
			if s.Get(k).Exists() {
				return true
			}
		}
		return false
	}
	switch {
	case has("properties", "required", "additionalProperties", "patternProperties", "minProperties", "maxProperties", "propertyNames", "dependentRequired", "dependentSchemas", "unevaluatedProperties"):
		ts["object"] = true
	case has("items", "prefixItems", "minItems", "maxItems", "uniqueItems", "contains", "unevaluatedItems"):
		ts["array"] = true
	case has("minLength", "maxLength", "pattern", "format", "contentEncoding", "contentMediaType"):
		ts["string"] = true
	case has("minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"):
		ts["number"] = true
	default:
		return nil
	}
	return ts
}

func kimiLockedSampling(body []byte) []kimiEdit {
	root := gjson.ParseBytes(body)
	if !kimiLockedSamplingModel(root.Get("model").String()) {
		return nil
	}
	return kimiDropKeys(body, root, "temperature", "top_p")
}

func kimiLockedSamplingModel(model string) bool {
	m := strings.ToLower(model)
	if i := strings.LastIndexByte(m, '/'); i >= 0 {
		m = m[i+1:]
	}
	if strings.HasPrefix(m, "kimi-for-coding") {
		return true
	}
	v, ok := strings.CutPrefix(m, "kimi-k")
	if !ok {
		if v, ok = strings.CutPrefix(m, "k"); !ok {
			return false
		}
	}
	major, rest := kimiLeadingInt(v)
	if major < 0 {
		return false
	}
	if major != 2 {
		return major >= 3
	}
	if !strings.HasPrefix(rest, ".") {
		return false
	}
	minor, _ := kimiLeadingInt(rest[1:])
	return minor >= 5
}

func kimiLeadingInt(s string) (int, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return -1, s
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return -1, s
	}
	return n, s[i:]
}

func kimiOnlySeparator(body []byte, from, to int) bool {
	commas := 0
	for i := from; i < to; i++ {
		switch body[i] {
		case ' ', '\t', '\n', '\r':
		case ',':
			commas++
			if commas > 1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func kimiDropKeys(body []byte, node gjson.Result, keys ...string) []kimiEdit {
	type span struct{ start, end int }
	var spans []span
	node.ForEach(func(k, v gjson.Result) bool {
		if slices.Contains(keys, k.Str) {
			spans = append(spans, span{k.Index, v.Index + len(v.Raw)})
		}
		return true
	})
	if len(spans) == 0 {
		return nil
	}
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	runs := []span{spans[0]}
	for _, s := range spans[1:] {
		last := &runs[len(runs)-1]
		if kimiOnlySeparator(body, last.end, s.start) {
			last.end = s.end
			continue
		}
		runs = append(runs, s)
	}
	edits := make([]kimiEdit, 0, len(runs))
	for _, r := range runs {
		start, end := r.start, r.end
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
		edits = append(edits, kimiEdit{index: start, length: end - start})
	}
	return edits
}

func kimiReasoningDetails(body []byte) []kimiEdit {
	if !bytes.Contains(body, []byte(`"reasoning_details"`)) {
		return nil
	}
	msgs := gjson.GetBytes(body, "messages")
	if !msgs.IsArray() {
		return nil
	}
	var edits []kimiEdit
	msgs.ForEach(func(_, m gjson.Result) bool {
		if !m.IsObject() || m.Index <= 0 || m.Index >= len(body) {
			return true
		}
		drops := kimiDropKeys(body, m, "reasoning_details")
		if len(drops) == 0 {
			return true
		}
		own := m.Get("reasoning_content")
		if own.Type != gjson.String || own.Str == "" {
			if think := kimiReasoningText(m); think != "" {
				encoded := kimiEncodeString(think)
				if own.Exists() {
					edits = append(edits, kimiEdit{index: own.Index, length: len(own.Raw), raw: encoded})
				} else {
					prefix := `,"reasoning_content":`
					if kimiOtherKeyCount(m) == 0 {
						prefix = `"reasoning_content":`
					}
					edits = append(edits, kimiEdit{index: m.Index + len(m.Raw) - 1, raw: append([]byte(prefix), encoded...)})
				}
			}
		}
		edits = append(edits, drops...)
		return true
	})
	return edits
}

func kimiOtherKeyCount(m gjson.Result) int {
	n := 0
	m.ForEach(func(k, _ gjson.Result) bool {
		if k.Str != "reasoning_details" {
			n++
		}
		return true
	})
	return n
}

func kimiReasoningText(m gjson.Result) string {
	for _, f := range []string{"reasoning_content", "reasoning"} {
		if v := m.Get(f); v.Type == gjson.String && v.Str != "" {
			return v.Str
		}
	}
	var details []struct {
		Text    string `json:"text"`
		Summary string `json:"summary"`
	}
	if d := m.Get("reasoning_details"); d.IsArray() {
		_ = json.Unmarshal([]byte(d.Raw), &details)
	}
	var b strings.Builder
	for _, d := range details {
		if d.Text != "" {
			b.WriteString(d.Text)
		} else {
			b.WriteString(d.Summary)
		}
	}
	return b.String()
}

func kimiEncodeString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return []byte(`""`)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

func kimiMessages(body []byte) ([]byte, error) {
	if !bytes.Contains(body, []byte(`"messages"`)) {
		return body, nil
	}
	msgs := gjson.GetBytes(body, "messages")
	if !msgs.IsArray() || msgs.Index <= 0 || msgs.Index >= len(body) {
		return body, nil
	}
	var raw []json.RawMessage
	msgs.ForEach(func(_, v gjson.Result) bool {
		raw = append(raw, json.RawMessage(v.Raw))
		return true
	})
	out, changed := kimiMendMessages(raw)
	if !changed {
		return body, nil
	}
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, m := range out {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(m.bytes())
	}
	buf.WriteByte(']')
	return kimiApply(body, []kimiEdit{{index: msgs.Index, length: len(msgs.Raw), raw: buf.Bytes()}})
}

type kimiMessage struct {
	raw   json.RawMessage
	order []string
	keys  map[string]json.RawMessage
	dirty bool
}

func kimiNewMessage() *kimiMessage {
	return &kimiMessage{keys: map[string]json.RawMessage{}, dirty: true}
}

func (m *kimiMessage) fields() map[string]json.RawMessage {
	if m.keys != nil {
		return m.keys
	}
	m.keys = map[string]json.RawMessage{}
	if parsed := gjson.ParseBytes(m.raw); parsed.IsObject() {
		parsed.ForEach(func(k, v gjson.Result) bool {
			m.order = append(m.order, k.Str)
			m.keys[k.Str] = json.RawMessage(v.Raw)
			return true
		})
	}
	return m.keys
}

func (m *kimiMessage) role() string {
	var s string
	if v, ok := m.fields()["role"]; ok && json.Unmarshal(v, &s) == nil {
		return s
	}
	return ""
}

func (m *kimiMessage) set(key string, value json.RawMessage) {
	if _, ok := m.fields()[key]; !ok {
		m.order = append(m.order, key)
	}
	m.fields()[key] = value
	m.dirty = true
}

func (m *kimiMessage) bytes() []byte {
	if !m.dirty {
		return m.raw
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	written := 0
	for _, k := range m.order {
		v, ok := m.keys[k]
		if !ok {
			continue
		}
		if written > 0 {
			buf.WriteByte(',')
		}
		buf.Write(kimiEncodeString(k))
		buf.WriteByte(':')
		buf.Write(v)
		written++
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

func kimiRawNull(v json.RawMessage) bool {
	return len(v) == 0 || string(bytes.TrimSpace(v)) == "null"
}

func kimiRawTrue(v json.RawMessage) bool {
	return string(bytes.TrimSpace(v)) == "true"
}

func kimiRawNonEmptyString(v json.RawMessage) bool {
	var s string
	return json.Unmarshal(v, &s) == nil && s != ""
}

func kimiMendMessages(raw []json.RawMessage) ([]*kimiMessage, bool) {
	msgs := make([]*kimiMessage, 0, len(raw))
	for _, r := range raw {
		msgs = append(msgs, &kimiMessage{raw: r})
	}
	out, dropped := kimiWithoutSilentAssistants(msgs)
	paired, mended := kimiPairToolMessages(out)
	return paired, dropped || mended
}

func kimiSilentAssistant(m *kimiMessage) bool {
	if m.role() != "assistant" {
		return false
	}
	f := m.fields()
	if kimiRawTrue(f["prefix"]) || kimiRawTrue(f["partial"]) {
		return false
	}
	if v, ok := f["function_call"]; ok && !kimiRawNull(v) {
		return false
	}
	if v, ok := f["audio"]; ok && !kimiRawNull(v) {
		return false
	}
	if v, ok := f["refusal"]; ok && kimiRawNonEmptyString(v) {
		return false
	}
	if v, ok := f["tool_calls"]; ok && !kimiRawNull(v) {
		var calls []json.RawMessage
		if json.Unmarshal(v, &calls) != nil || len(calls) > 0 {
			return false
		}
	}
	return kimiBlankContent(f["content"])
}

func kimiBlankContent(v json.RawMessage) bool {
	if kimiRawNull(v) {
		return true
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s) == ""
	}
	var parts []json.RawMessage
	if json.Unmarshal(v, &parts) != nil {
		return false
	}
	for _, p := range parts {
		var pm map[string]json.RawMessage
		if json.Unmarshal(p, &pm) != nil {
			return false
		}
		typ := ""
		if raw, ok := pm["type"]; ok && json.Unmarshal(raw, &typ) != nil {
			return false
		}
		if typ != "text" {
			return false
		}
		t := ""
		if raw, ok := pm["text"]; ok && json.Unmarshal(raw, &t) != nil {
			t = ""
		}
		if strings.TrimSpace(t) != "" {
			return false
		}
	}
	return true
}

func kimiWithoutSilentAssistants(msgs []*kimiMessage) ([]*kimiMessage, bool) {
	if !slices.ContainsFunc(msgs, kimiSilentAssistant) {
		return msgs, false
	}
	out := make([]*kimiMessage, 0, len(msgs))
	dropped := false
	for _, m := range msgs {
		if kimiSilentAssistant(m) {
			dropped = true
			continue
		}
		if n := len(out); dropped && n > 0 && m.role() == "user" && out[n-1].role() == "user" {
			if joined, ok := kimiJoinedUserContent(out[n-1], m); ok {
				out[n-1] = joined
				continue
			}
		}
		dropped = false
		out = append(out, m)
	}
	return out, true
}

func kimiJoinedUserContent(a, b *kimiMessage) (*kimiMessage, bool) {
	av, bv := a.fields()["content"], b.fields()["content"]
	var as, bs string
	if json.Unmarshal(av, &as) == nil && json.Unmarshal(bv, &bs) == nil {
		joined := kimiNewMessage()
		for _, k := range a.order {
			if v, ok := a.keys[k]; ok {
				joined.set(k, v)
			}
		}
		joined.set("content", kimiEncodeString(as+"\n\n"+bs))
		return joined, true
	}
	ap, aok := kimiContentParts(av)
	bp, bok := kimiContentParts(bv)
	if !aok || !bok {
		return nil, false
	}
	joined := kimiNewMessage()
	for _, k := range a.order {
		if v, ok := a.keys[k]; ok {
			joined.set(k, v)
		}
	}
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, p := range append(ap, bp...) {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(p)
	}
	buf.WriteByte(']')
	joined.set("content", buf.Bytes())
	return joined, true
}

func kimiContentParts(c json.RawMessage) ([]json.RawMessage, bool) {
	if kimiRawNull(c) {
		return nil, false
	}
	var s string
	if json.Unmarshal(c, &s) == nil {
		if strings.TrimSpace(s) == "" {
			return nil, true
		}
		var buf bytes.Buffer
		buf.WriteString(`{"type":"text","text":`)
		buf.Write(kimiEncodeString(s))
		buf.WriteByte('}')
		return []json.RawMessage{buf.Bytes()}, true
	}
	var parts []json.RawMessage
	if json.Unmarshal(c, &parts) == nil {
		return parts, true
	}
	return nil, false
}

func kimiToolCalls(m *kimiMessage) []json.RawMessage {
	v, ok := m.fields()["tool_calls"]
	if !ok || kimiRawNull(v) {
		return nil
	}
	var calls []json.RawMessage
	if json.Unmarshal(v, &calls) != nil {
		return nil
	}
	return calls
}

func kimiCallID(c json.RawMessage) string {
	var call struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(c, &call) != nil {
		return ""
	}
	return call.ID
}

func kimiToolMsgID(m *kimiMessage) string {
	var id string
	if v, ok := m.fields()["tool_call_id"]; ok && json.Unmarshal(v, &id) == nil {
		return id
	}
	return ""
}

func kimiSyntheticTool(id string) *kimiMessage {
	m := kimiNewMessage()
	m.set("role", json.RawMessage(`"tool"`))
	m.set("tool_call_id", kimiEncodeString(id))
	m.set("content", kimiEncodeString("[The result of this tool call is unavailable: the turn was interrupted.]"))
	return m
}

func kimiPairToolMessages(msgs []*kimiMessage) ([]*kimiMessage, bool) {
	changed := false
	out := make([]*kimiMessage, 0, len(msgs))
	var pending []string
	order := map[string]int{}
	answered := map[string]bool{}
	var tools []*kimiMessage

	flushTools := func() {
		if len(tools) == 0 {
			return
		}
		sorted := make([]*kimiMessage, len(tools))
		copy(sorted, tools)
		sort.SliceStable(sorted, func(i, j int) bool {
			return order[kimiToolMsgID(sorted[i])] < order[kimiToolMsgID(sorted[j])]
		})
		for i := range sorted {
			if sorted[i] != tools[i] {
				changed = true
				break
			}
		}
		out = append(out, sorted...)
		tools = nil
	}
	flushPending := func() {
		flushTools()
		for _, id := range pending {
			if !answered[id] {
				out = append(out, kimiSyntheticTool(id))
				changed = true
			}
		}
		pending, order, answered = nil, map[string]int{}, map[string]bool{}
	}
	toolAsUser := func(m *kimiMessage) {
		var content json.RawMessage
		if v := m.fields()["content"]; !kimiBlankContent(v) {
			var s string
			if json.Unmarshal(v, &s) == nil {
				content = kimiEncodeString(s)
			} else if _, ok := kimiContentParts(v); ok {
				content = v
			}
		}
		if content == nil {
			content = kimiEncodeString("Tool result received.")
		}
		u := kimiNewMessage()
		u.set("role", json.RawMessage(`"user"`))
		u.set("content", content)
		if n := len(out); n > 0 && out[n-1].role() == "user" {
			if joined, ok := kimiJoinedUserContent(out[n-1], u); ok {
				out[n-1] = joined
				changed = true
				return
			}
		}
		out = append(out, u)
		changed = true
	}

	for _, m := range msgs {
		switch m.role() {
		case "assistant":
			flushPending()
			out = append(out, m)
			for i, c := range kimiToolCalls(m) {
				id := kimiCallID(c)
				pending = append(pending, id)
				order[id] = i
			}
		case "tool":
			id := kimiToolMsgID(m)
			if _, ok := order[id]; !ok {
				flushPending()
				toolAsUser(m)
				continue
			}
			if answered[id] {
				changed = true
				continue
			}
			answered[id] = true
			tools = append(tools, m)
		default:
			flushPending()
			out = append(out, m)
		}
	}
	flushPending()
	return out, changed
}
