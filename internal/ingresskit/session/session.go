package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

var sessionHeaders = []string{
	"x-opencode-session", "x-session-affinity", "x-session-id",
	"session_id", "session-id", "x-claude-code-session-id",
	"x-conversation-id", "x-deepseek-harness-session-id",
}

const sessionPrefix = "godwit-"

const maxSessionBytes = 256

func explicitID(raw string) string {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return ""
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxSessionBytes {
		return ""
	}
	return raw
}

func ID(h http.Header, body []byte) string {
	for _, name := range sessionHeaders {
		if v := explicitID(h.Get(name)); v != "" {
			return v
		}
	}
	first, err := firstTurn(body)
	if err != nil {
		first = body
	}
	sum := sha256.Sum256(first)
	return sessionPrefix + hex.EncodeToString(sum[:12])
}

func firstTurn(body []byte) ([]byte, error) {
	var m struct {
		Messages json.RawMessage `json:"messages"`
		Input    json.RawMessage `json:"input"`
		Contents json.RawMessage `json:"contents"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("decode the body's turns: %w", err)
	}
	items, err := elementsOf(m.Messages)
	if err != nil {
		return nil, err
	}
	contents, err := elementsOf(m.Contents)
	if err != nil {
		return nil, err
	}
	geminiContents := len(items) == 0 && len(contents) > 0
	if geminiContents {
		items = contents
	}
	if len(items) == 0 {
		if items, err = elementsOf(m.Input); err != nil {
			return nil, err
		}
	}
	first := []byte(m.Input)
	if len(items) > 0 {
		first = items[0]
	}
	for _, it := range items {
		var r struct {
			Role string `json:"role"`
		}

		if json.Unmarshal(it, &r) == nil && (r.Role == "user" || (geminiContents && r.Role == "")) {
			first = it
			break
		}
	}
	if len(first) == 0 {
		first = body
	}
	return first, nil
}

func elementsOf(raw json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return nil, nil
	}
	var out []json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode an array of turns: %w", err)
	}
	return out, nil
}
