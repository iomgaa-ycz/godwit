package openairesponses

import (
	"context"
	"net/http"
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
	r := &chat.Request{Model: model, Stream: stream}
	return contract.Decoded{IR: r, Model: model, Stream: stream, Session: session.ID(h, body)}, nil
}

func invalid(msg string) error {
	return &contract.Reject{Status: http.StatusBadRequest, Message: "not a Responses request: " + msg}
}

func stateless(field string) error {
	return &contract.Reject{
		Status: http.StatusBadRequest, Type: "invalid_request_error", Code: "unsupported_parameter",
		Message: field + " is not supported: Godwit keeps no response state, so send the whole conversation in input",
	}
}

var stateful = []struct {
	name string
	kept func(gjson.Result) bool
}{
	{"previous_response_id", func(v gjson.Result) bool { return v.Type == gjson.Null || v.Type == gjson.String && v.Str == "" }},
	{"conversation", func(v gjson.Result) bool { return v.Type == gjson.Null }},
	{"background", func(v gjson.Result) bool { return v.Type == gjson.Null || v.Type == gjson.False }},
}

const maxDepth = 10000

func tooDeep(body []byte) bool {
	depth := 0
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '"':
			for i++; i < len(body) && body[i] != '"'; i++ {
				if body[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			depth++
			if depth > maxDepth {
				return true
			}
		case '}', ']':
			depth--
		}
	}
	return false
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
	fields := map[string]gjson.Result{}
	dup, found := "", false
	doc.ForEach(func(k, v gjson.Result) bool {
		if _, ok := fields[k.Str]; ok {
			dup, found = k.Str, true
			return false
		}
		fields[k.Str] = v
		return true
	})
	if found {
		return "", false, invalid("the top-level key " + strconv.Quote(redact.Text(dup, 64)) + " appears more than once")
	}
	model := fields["model"]
	name := strings.Clone(strings.TrimSpace(model.Str))
	if model.Type != gjson.String || name == "" {
		return "", false, invalid(`"model" is missing or not a non-empty string`)
	}
	stream, given := fields["stream"]
	if given && stream.Type != gjson.True && stream.Type != gjson.False {
		return "", false, invalid(`"stream" must be true or false`)
	}
	for _, f := range stateful {
		if v, ok := fields[f.name]; ok && !f.kept(v) {
			return "", false, stateless(f.name)
		}
	}
	return name, stream.Type == gjson.True, nil
}
