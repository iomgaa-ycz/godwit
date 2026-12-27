package failclass

import (
	"testing"
)

func TestResponsesStreamErrorStatus(t *testing.T) {
	for _, tc := range []struct {
		body, event string
		status      int
		error       bool
	}{
		{`{"type":"error","error":{"code":"usage_limit_reached"}}`, "", 429, true},
		{`{"type":"response.failed","response":{"error":{"type":"server_is_overloaded"}}}`, "", 503, true},
		{`{"type":"error","error":{"code":"slow_down"}}`, "", 503, true},
		{`{"type":"response.failed","response":{"error":{"code":"usage_not_included"}}}`, "", 403, true},
		{`{"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","status":504}}}`, "", 504, true},
		{`{"type":"error","status_code":401,"error":{"code":"slow_down"}}`, "", 401, true},
		{`{"error":{"status_code":400}}`, "", 400, true},
		{`{"code":"rate_limit_exceeded","message":"rate limit"}`, "", 429, true},
		{`{}`, "error", 502, true},
		{`{"type":"response.completed"}`, "", 0, false},
	} {
		status, ok := DataError([]byte(tc.body), tc.event)
		if status != tc.status || ok != tc.error {
			t.Errorf("%s: %d %v", tc.body, status, ok)
		}
	}
}
