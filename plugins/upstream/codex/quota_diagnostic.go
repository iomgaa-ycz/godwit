package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

func quotaExcerpt(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) > 64 {
		s = s[:64]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

type quotaHeaderError struct {
	window string
	reason string
}

func (e *quotaHeaderError) Error() string {
	return "invalid codex quota: " + e.window + ": " + e.reason
}

type quotaNumberError struct {
	window, field, value string
}

func (e *quotaNumberError) Error() string {
	return fmt.Sprintf("invalid codex quota: window=%s field=%s type=number", e.window, e.field)
}

func quotaFieldError(window, field string, raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	kind := "missing"
	if len(raw) > 0 {
		switch raw[0] {
		case '"':
			kind = "string"
		case '{':
			kind = "object"
		case '[':
			kind = "array"
		case 't', 'f':
			kind = "boolean"
		case 'n':
			kind = "null"
		default:
			return &quotaNumberError{window: window, field: field, value: string(raw)}
		}
	}
	return fmt.Errorf("invalid codex quota: window=%s field=%s type=%s", window, field, kind)
}
