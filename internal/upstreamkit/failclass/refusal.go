package failclass

import (
	"encoding/json"
	"regexp"
	"strings"
)

var filterReasons = map[string]string{
	"refusal":                  "refusal",
	"content_filter":           "content_filter",
	"content_policy_violation": "content_filter",
	"SAFETY":                   "safety",
	"PROHIBITED_CONTENT":       "safety",
	"BLOCKLIST":                "safety",
	"SPII":                     "safety",
	"IMAGE_SAFETY":             "safety",
}

func refusedNote(reason string) string {
	return "safety filter: " + reason
}

var policyCode = regexp.MustCompile(`^[a-z]+_policy$`)

var flaggedWords = regexp.MustCompile(`(?i)flagged|usage polic`)

func PolicyRefusal(raw []byte) (string, bool) {
	var e struct {
		Code    any    `json:"code"`
		Type    string `json:"type"`
		Message string `json:"message"`
		Error   *struct {
			Code    any    `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return "", false
	}
	code, typ, msg := e.Code, e.Type, e.Message
	if e.Error != nil {
		code, typ, msg = e.Error.Code, e.Error.Type, e.Error.Message
	}
	c, _ := code.(string)
	if c == "" {
		c = typ
	}
	note := func(reason string) (string, bool) {
		if msg = strings.TrimSpace(msg); msg != "" {
			if len(msg) > 300 {
				msg = msg[:300] + "…"
			}
			return refusedNote(reason) + " — " + msg, true
		}
		return refusedNote(reason), true
	}
	switch r, ok := filterReasons[c]; {
	case ok:
		return note(r)
	case policyCode.MatchString(c):
		return note(c)
	case c == "invalid_prompt" && flaggedWords.MatchString(msg):
		return note(c)
	case strings.TrimSpace(msg) == highRiskRefusal:
		return note("high risk")
	}
	return "", false
}

const highRiskRefusal = "The request was rejected because it was considered high risk"
