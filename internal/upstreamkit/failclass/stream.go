package failclass

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

func scalar(r gjson.Result) string {
	switch r.Type {
	case gjson.String:
		return r.Str
	case gjson.Number:
		return r.Raw
	}
	return ""
}

func ErrorFields(body []byte) (typ, code, param string) {
	e := gjson.GetBytes(body, "error")
	if !e.IsObject() {
		e = gjson.GetBytes(body, "response.error")
	}
	if e.IsObject() {
		typ, code, param = scalar(e.Get("type")), scalar(e.Get("code")), scalar(e.Get("param"))
	} else if gjson.GetBytes(body, "message").Exists() {
		code = scalar(gjson.GetBytes(body, "code"))
	}
	if c, _, ok := MiniMaxError(body); ok {
		code = strconv.Itoa(c)
	}
	return typ, code, param
}

func DataError(payload []byte, event string) (int, bool) {
	miniMaxCode, miniMaxMsg, miniMax := MiniMaxError(payload)
	typ := gjson.GetBytes(payload, "type").String()
	has := false
	for _, path := range []string{"error", "response.error"} {
		if n := gjson.GetBytes(payload, path); n.Exists() && n.Raw != "null" {
			has = true
			break
		}
	}
	topLevel := gjson.GetBytes(payload, "code").Exists() && gjson.GetBytes(payload, "message").Exists()
	if !miniMax && !has && !strings.EqualFold(typ, "error") && !strings.EqualFold(typ, "response.error") && !strings.EqualFold(typ, "response.failed") &&
		!errorEvent(event) && !topLevel {
		return 0, false
	}
	for _, path := range []string{"status", "status_code", "error.status", "error.status_code", "response.error.status", "response.error.status_code"} {
		if s := int(gjson.GetBytes(payload, path).Int()); s >= 400 && s <= 599 {
			return s, true
		}
	}
	if miniMax {
		return MiniMaxStatus(miniMaxCode, miniMaxMsg), true
	}
	typ, code, _ := ErrorFields(payload)
	return StreamErrorStatus(code, typ), true
}

func errorEvent(name string) bool {
	return strings.EqualFold(name, "error") || strings.EqualFold(name, "response.error") || strings.EqualFold(name, "response.failed")
}

func StreamErrorStatus(code, typ string) int {
	match := func(want ...string) bool {
		for _, w := range want {
			if code == w || typ == w {
				return true
			}
		}
		return false
	}
	switch {
	case match("rate_limit_exceeded", "rate_limit_error", "too_many_requests", "insufficient_quota", "usage_limit_reached"):
		return http.StatusTooManyRequests
	case match("server_is_overloaded", "slow_down"):
		return http.StatusServiceUnavailable
	case match("usage_not_included"):
		return http.StatusForbidden
	case match("context_length_exceeded", "invalid_prompt", "invalid_request_error"):
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}
