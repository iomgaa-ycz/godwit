package anthropicmessages

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/session"
	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

func (ingress) Decode(_ context.Context, env *contract.Envelope, body []byte) (contract.Decoded, error) {
	model, stream, err := top(body)
	if err != nil {
		return contract.Decoded{}, err
	}
	var h http.Header
	if env != nil {
		h = env.Header
	}
	r := &chat.Request{Model: model, Stream: stream, Header: anthropicHeaders(h)}
	return contract.Decoded{IR: r, Model: model, Stream: stream, Session: session.ID(h, body)}, nil
}

const maxDepth = 10000

func tooDeep(body []byte) bool {
	depth := 0
	inString, escaped := false, false
	for _, c := range body {
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '[', '{':
			depth++
			if depth > maxDepth {
				return true
			}
		case ']', '}':
			depth--
		}
	}
	return false
}

func invalid(msg string) error {
	return &contract.Reject{Status: http.StatusBadRequest, Message: "not a Messages request: " + msg}
}

func top(body []byte) (string, bool, error) {
	if tooDeep(body) {
		return "", false, invalid("the body nests deeper than " + strconv.Itoa(maxDepth) + " levels")
	}
	if !gjson.ValidBytes(body) {
		return "", false, invalid("the body is not a JSON object")
	}
	doc := gjson.ParseBytes(body)
	if !doc.IsObject() {
		return "", false, invalid("the body is not a JSON object")
	}
	seen := map[string]struct{}{}
	var model, stream gjson.Result
	dup, found := "", false
	doc.ForEach(func(k, v gjson.Result) bool {
		if _, ok := seen[k.Str]; ok {
			dup, found = k.Str, true
			return false
		}
		seen[k.Str] = struct{}{}
		switch k.Str {
		case "model":
			model = v
		case "stream":
			stream = v
		}
		return true
	})
	if found {
		return "", false, invalid("the top-level key " + strconv.Quote(redact.Text(dup, 64)) + " appears more than once")
	}
	name := strings.Clone(strings.TrimSpace(model.Str))
	if model.Type != gjson.String || name == "" {
		return "", false, invalid(`"model" is missing or not a non-empty string`)
	}
	switch {
	case !stream.Exists():
		return name, false, nil
	case stream.Type == gjson.True, stream.Type == gjson.False:
		return name, stream.Bool(), nil
	}
	return "", false, invalid(`"stream" must be true or false`)
}

func anthropicHeaders(h http.Header) http.Header {
	var out http.Header
	for _, key := range slices.Sorted(maps.Keys(h)) {
		name := http.CanonicalHeaderKey(key)
		if len(h[key]) == 0 || !strings.HasPrefix(name, "Anthropic-") || contract.SensitiveHeader(name) {
			continue
		}
		if out == nil {
			out = http.Header{}
		}
		out[name] = append(out[name], h[key]...)
	}
	return out
}
