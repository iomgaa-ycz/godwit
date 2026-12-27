package codex

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

//go:embed prompts/*.json
var promptFiles embed.FS

//go:embed prompts/prompt.md
var fallbackPrompt string

var prompts = sync.OnceValues(func() (map[string]string, error) {
	return loadPrompts(promptFiles)
})

func loadPrompts(files fs.FS) (map[string]string, error) {
	paths, err := fs.Glob(files, "prompts/*.json")
	if err != nil {
		return nil, fmt.Errorf("list bundled Codex prompts: %w", err)
	}
	if len(paths) == 0 {
		return nil, errors.New("no bundled Codex prompt files")
	}
	all := map[string]string{}
	for _, path := range paths {
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return nil, fmt.Errorf("read bundled Codex prompts %s: %w", path, err)
		}
		if err := mergePrompts(data, all); err != nil {
			return nil, fmt.Errorf("decode bundled Codex prompts %s: %w", path, err)
		}
	}
	return all, nil
}

func mergePrompts(data []byte, all map[string]string) error {
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil {
		return fmt.Errorf("read prompt object: %w", err)
	}
	if token != json.Delim('{') {
		return errors.New("prompt file must be an object")
	}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return fmt.Errorf("read prompt model: %w", err)
		}
		slug, ok := token.(string)
		if !ok || slug == "" {
			return errors.New("prompt model name must not be empty")
		}
		if _, duplicate := all[slug]; duplicate {
			return fmt.Errorf("duplicate prompt model %q", slug)
		}
		var prompt string
		if err := d.Decode(&prompt); err != nil {
			return fmt.Errorf("read prompt text for %q: %w", slug, err)
		}
		if prompt == "" {
			return fmt.Errorf("empty prompt for model %q", slug)
		}
		all[slug] = prompt
	}
	if _, err := d.Token(); err != nil {
		return fmt.Errorf("close prompt object: %w", err)
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing prompt data")
	}
	return nil
}

func instructions(model string) (string, error) {
	all, err := prompts()
	if err != nil {
		return "", err
	}
	model = strings.ToLower(model[strings.LastIndex(model, "/")+1:])
	for n := len(model); n > 0; n-- {
		if prompt, ok := all[model[:n]]; ok {
			return prompt, nil
		}
	}
	return fallbackPrompt, nil
}

func upstreamBody(body []byte, model, mode string) ([]byte, string, error) {
	var m map[string]any
	if model == "" || strict(body, &m) != nil || m == nil {
		return nil, "", errors.New("responses request needs an object body and a model")
	}
	m["model"], m["stream"], m["store"] = model, true, false
	input, _ := m["input"].([]any)
	if input == nil {
		input = []any{}
	}
	if own, _ := m["instructions"].(string); own != "" {
		input = append([]any{map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": own}}}}, input...)
	}
	prompt := ""
	var err error
	if mode != "empty" {
		prompt, err = instructions(model)
		if err != nil {
			return nil, "", err
		}
	}
	m["instructions"], m["input"] = prompt, input
	reasoning, _ := m["reasoning"].(map[string]any)
	if reasoning == nil {
		reasoning = map[string]any{}
	}
	reasoning["summary"] = "auto"
	m["reasoning"] = reasoning
	if reasoning["effort"] != "none" {
		m["include"] = []string{"reasoning.encrypted_content"}
	} else {
		delete(m, "include")
	}
	if ts, _ := m["tools"].([]any); len(ts) > 0 {
		if _, ok := m["parallel_tool_calls"]; !ok {
			m["parallel_tool_calls"] = true
		}
	}
	text, _ := m["text"].(map[string]any)
	if text == nil {
		text = map[string]any{}
	}
	if _, ok := text["verbosity"]; !ok {
		text["verbosity"] = "medium"
	}
	m["text"] = text
	key, _ := m["prompt_cache_key"].(string)
	if key == "" {
		key, err = cacheKey(prompt, input)
		if err != nil {
			return nil, "", err
		}
		if key != "" {
			m["prompt_cache_key"] = key
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, "", fmt.Errorf("encode Codex request: %w", err)
	}
	return b, key, nil
}

func cacheKey(prompt string, input []any) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte(prompt))
	for _, it := range input {
		b, err := json.Marshal(it)
		if err != nil {
			return "", fmt.Errorf("encode cache key item: %w", err)
		}
		_, _ = h.Write(b)
		if m, ok := it.(map[string]any); ok && m["role"] == "user" {
			s := hex.EncodeToString(h.Sum(nil))
			return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32], nil
		}
	}
	return "", nil
}

var backendRefused = []string{
	"max_output_tokens", "max_completion_tokens", "temperature", "top_p", "user", "safety_identifier",
	"previous_response_id", "prompt_cache_options", "prompt_cache_retention", "truncation", "context_management",
}

func webSearchAlias(t string) bool {
	return t == "web_search_preview" || t == "web_search_preview_2025_03_11"
}

type field struct {
	key, val string
}

func passBody(body []byte, model string) ([]byte, string, error) {
	root := gjson.ParseBytes(body)
	if model == "" || !root.IsObject() || !gjson.ValidBytes(body) {
		return nil, "", errors.New("responses request needs an object body and a model")
	}
	var fields []field
	at := map[string]int{}
	put := func(name, val string) {
		if i, ok := at[name]; ok {
			fields[i].val = val
			return
		}
		at[name] = len(fields)
		fields = append(fields, field{`"` + name + `"`, val})
	}
	root.ForEach(func(k, v gjson.Result) bool {
		if val, keep := passField(k.Str, v); keep {
			if _, ok := at[k.Str]; !ok {
				at[k.Str] = len(fields)
			}
			fields = append(fields, field{k.Raw, val})
		}
		return true
	})
	put("model", jsonString(model))
	put("stream", "true")
	put("store", "false")
	if _, ok := at["instructions"]; !ok {
		put("instructions", `""`)
	}
	key := ""
	if i, ok := at["prompt_cache_key"]; ok {
		key = gjson.Parse(fields[i].val).Str
	}
	if key == "" {
		var input []any
		if i, ok := at["input"]; ok {
			_ = json.Unmarshal([]byte(fields[i].val), &input)
		}
		var err error
		if key, err = cacheKey(gjson.Parse(fields[at["instructions"]].val).String(), input); err != nil {
			return nil, "", err
		}
		if key != "" {
			put("prompt_cache_key", jsonString(key))
		}
	}
	return []byte(joinFields(fields)), key, nil
}

func passField(name string, v gjson.Result) (string, bool) {
	if slices.Contains(backendRefused, name) {
		return "", false
	}
	switch name {
	case "conversation", "background":
		return v.Raw, v.Type != gjson.Null && v.Type != gjson.False
	case "stream_options":
		d := v.Get("reasoning_summary_delivery")
		return `{"reasoning_summary_delivery":` + d.Raw + `}`, d.Exists()
	case "service_tier":
		return v.Raw, v.Type == gjson.String && (v.Str == "priority" || v.Str == "ultrafast")
	case "instructions":
		if v.Type == gjson.Null {
			return `""`, true
		}
	case "input":
		return passInput(v), true
	case "tools":
		return webSearchTools(v), true
	case "tool_choice":
		return rewriteObject(v, func(name string, f gjson.Result) (string, bool) {
			switch {
			case name == "type" && webSearchAlias(f.Str):
				return `"web_search"`, true
			case name == "tools":
				return webSearchTools(f), true
			}
			return f.Raw, true
		}), true
	}
	return v.Raw, true
}

func passInput(v gjson.Result) string {
	if v.Type == gjson.String {
		return `[{"type":"message","role":"user","content":[{"type":"input_text","text":` + jsonString(v.Str) + `}]}]`
	}
	return rewriteArray(v, passItem)
}

func passItem(it gjson.Result) (string, bool) {
	typ := it.Get("type").Str
	if typ == "item_reference" {
		return "", false
	}
	keepID := (typ == "function_call_output" || typ == "custom_tool_call_output") && it.Get("call_id").Str == ""
	return rewriteObject(it, func(name string, f gjson.Result) (string, bool) {
		switch name {
		case "id":
			return f.Raw, keepID
		case "prompt_cache_breakpoint":
			return "", false
		case "role":
			if f.Str == "system" {
				return `"developer"`, true
			}
		case "content", "output":
			return rewriteArray(f, dropBreakpoint), true
		case "arguments":
			if typ == "function_call" && f.Type == gjson.String && strings.TrimSpace(f.Str) == "" {
				return `"{}"`, true
			}
		}
		return f.Raw, true
	}), true
}

func dropBreakpoint(part gjson.Result) (string, bool) {
	return rewriteObject(part, func(name string, f gjson.Result) (string, bool) {
		return f.Raw, name != "prompt_cache_breakpoint"
	}), true
}

func webSearchTools(v gjson.Result) string {
	return rewriteArray(v, func(t gjson.Result) (string, bool) {
		if !webSearchAlias(t.Get("type").Str) {
			return t.Raw, true
		}
		return rewriteObject(t, func(name string, f gjson.Result) (string, bool) {
			if name == "type" {
				return `"web_search"`, true
			}
			return f.Raw, true
		}), true
	})
}

func rewriteObject(obj gjson.Result, edit func(name string, v gjson.Result) (string, bool)) string {
	if !obj.IsObject() {
		return obj.Raw
	}
	var fields []field
	changed := false
	obj.ForEach(func(k, v gjson.Result) bool {
		val, keep := edit(k.Str, v)
		changed = changed || !keep || val != v.Raw
		if keep {
			fields = append(fields, field{k.Raw, val})
		}
		return true
	})
	if !changed {
		return obj.Raw
	}
	return joinFields(fields)
}

func rewriteArray(arr gjson.Result, edit func(v gjson.Result) (string, bool)) string {
	if !arr.IsArray() {
		return arr.Raw
	}
	var vals []string
	changed := false
	arr.ForEach(func(_, v gjson.Result) bool {
		val, keep := edit(v)
		changed = changed || !keep || val != v.Raw
		if keep {
			vals = append(vals, val)
		}
		return true
	})
	if !changed {
		return arr.Raw
	}
	return "[" + strings.Join(vals, ",") + "]"
}

func joinFields(fields []field) string {
	var b strings.Builder
	n := 2
	for _, f := range fields {
		n += len(f.key) + len(f.val) + 2
	}
	b.Grow(n)
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(f.key)
		b.WriteByte(':')
		b.WriteString(f.val)
	}
	b.WriteByte('}')
	return b.String()
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
