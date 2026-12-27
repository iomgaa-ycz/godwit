package failclass

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestMiniMaxErrors(t *testing.T) {
	for _, tc := range []struct {
		code     int
		msg      string
		status   int
		category contract.Category
	}{
		{1004, "login fail", 401, contract.SourceDead},
		{2049, "invalid api key", 401, contract.SourceDead},
		{9999, "insufficient balance", 402, contract.SourceDead},
		{9999, "套餐额度已用完", 429, contract.SourceDead},
		{9999, "rate limit per minute", 429, contract.Transient},
		{9999, "context window exceeds limit", 400, contract.RequestRejected},
		{9999, "authentication failed", 401, contract.SourceDead},
		{9999, "unexpected problem", 502, contract.Transient},
	} {
		b, err := json.Marshal(map[string]any{"base_resp": map[string]any{"status_code": tc.code, "status_msg": tc.msg}})
		if err != nil {
			t.Fatal(err)
		}
		status, ok := DataError(b, "")
		if !ok || status != tc.status {
			t.Fatalf("code %d: status=%d error=%v", tc.code, status, ok)
		}
		f := Classify(status, nil, b, "m", time.Now())
		if f.Category != tc.category {
			t.Fatalf("code %d message %q: %+v", tc.code, tc.msg, f)
		}
		_, code, _ := ErrorFields(b)
		if code != strconv.Itoa(tc.code) {
			t.Fatal("lost business code")
		}
	}
	for _, msg := range []string{`null`, `42`, `{}`, `[]`} {
		if status, ok := DataError([]byte(`{"base_resp":{"status_code":1004,"status_msg":`+msg+`}}`), ""); !ok || status != 401 {
			t.Fatal("malformed optional message hid an explicit error")
		}
	}

	for _, code := range []string{`0`, `null`, `"1004"`, `1004.5`, `true`, `{}`, `[]`} {
		if _, ok := DataError([]byte(`{"base_resp":{"status_code":`+code+`,"status_msg":"login fail"}}`), ""); ok {
			t.Errorf("non-error code recognized: %s", code)
		}
	}
	for _, body := range []string{`{}`, `{"base_resp":null}`, `{"base_resp":{}}`, `{"x":{"base_resp":{"status_code":1004}}}`, `[{"base_resp":{"status_code":1004}}]`} {
		if _, ok := DataError([]byte(body), ""); ok {
			t.Errorf("non-error recognized: %s", body)
		}
	}
	f := Classify(http.StatusBadRequest, nil, []byte(`{"base_resp":{"status_code":1004,"status_msg":"bad parameter"}}`), "m", time.Now())
	if f.Status != 400 || f.Category != contract.RequestRejected {
		t.Fatalf("non-2xx status replaced: %+v", f)
	}
	f = Classify(500, nil, []byte(`{"base_resp":{"status_code":9999,"status_msg":"insufficient balance"}}`), "m", time.Now())
	if f.Category != contract.SourceDead {
		t.Fatalf("non-2xx status_msg not classified: %+v", f)
	}
}

func TestMiniMaxPreservesHTTPErrorDetails(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		name, body string
		status     int
		wait       time.Duration
	}{
		{"quota code", `{"error":{"code":"usage_limit_reached","message":"x"},"base_resp":{"status_code":9999,"status_msg":"retry later"}}`, 503, 15 * time.Minute},
		{"structured reset", `{"error":{"resets_in_seconds":600},"base_resp":{"status_code":9999,"status_msg":"quota exhausted"}}`, 429, 10 * time.Minute},
		{"absolute reset", `{"error":{"resets_at":1800000300},"base_resp":{"status_code":9999,"status_msg":"quota exhausted"}}`, 429, 5 * time.Minute},
		{"decoded message", `{"base_resp":{"status_code":9999,"status_msg":"\u989d\u5ea6\u5df2\u7528\u5b8c"}}`, 429, 15 * time.Minute},
		{"newline reset", `{"base_resp":{"status_code":9999,"status_msg":"quota exhausted (resets in 0h\n10min)"}}`, 429, 10 * time.Minute},
		{"partial raw reset", `{"base_resp":{"status_code":9999,"status_msg":"quota exhausted (resets in 1h\n10min)"}}`, 429, 70 * time.Minute},
		{"tab reset", `{"base_resp":{"status_code":9999,"status_msg":"quota exhausted (resets in 0h\t10min)"}}`, 429, 10 * time.Minute},
		{"structured before text", `{"error":{"resets_in_seconds":600},"base_resp":{"status_code":9999,"status_msg":"quota exhausted (resets in 0h\n20min)"}}`, 429, 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Classify(tc.status, nil, []byte(tc.body), "m", now)
			if f.Status != tc.status || f.Category != contract.SourceDead || f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownAccount || !f.Cooldown.Until.Equal(now.Add(tc.wait)) {
				t.Fatalf("lost HTTP error details: %+v", f)
			}
			if tc.wait != 15*time.Minute {
				f = Classify(tc.status, http.Header{"Retry-After": {"60"}}, []byte(tc.body), "m", now)
				if f.Cooldown == nil || !f.Cooldown.Until.Equal(now.Add(tc.wait)) {
					t.Fatal("header overrode the body's reset")
				}
			}
		})
	}
}

func TestMiniMaxMixedErrorPrecedence(t *testing.T) {
	for _, fields := range []string{
		`"error":{"type":"bad_request_error","code":"original","param":"temperature"}`,
		`"response":{"error":{"type":"bad_request_error","code":"original","param":"temperature"}}`,
	} {
		body := []byte(`{` + fields + `,"base_resp":{"status_code":9999}}`)
		typ, code, param := ErrorFields(body)
		if typ != "bad_request_error" || code != "9999" || param != "temperature" {
			t.Errorf("mixed error fields lost: %q %q %q", typ, code, param)
		}
	}
	for _, path := range []string{"status", "status_code", "error.status", "error.status_code", "response.error.status", "response.error.status_code"} {
		for _, status := range []int{400, 401, 503} {
			for _, code := range []int{1004, 2049, 9999} {
				t.Run(fmt.Sprintf("%s/%d/%d", path, status, code), func(t *testing.T) {
					parts := strings.Split(path, ".")
					var field any = status
					for i := len(parts) - 1; i >= 0; i-- {
						field = map[string]any{parts[i]: field}
					}
					obj := field.(map[string]any)
					obj["base_resp"] = map[string]any{"status_code": code, "status_msg": "request denied"}
					body, err := json.Marshal(obj)
					if err != nil {
						t.Fatal(err)
					}
					if got, ok := DataError(body, ""); !ok || got != status {
						t.Fatalf("explicit status lost: %d %t", got, ok)
					}
					want := contract.RequestRejected
					switch status {
					case 401:
						want = contract.SourceDead
					case 503:
						want = contract.Transient
					}
					f := Classify(200, nil, body, "m", time.Now())
					if f.Status != status || f.Category != want {
						t.Fatalf("wrong mixed classification: %+v", f)
					}
				})
			}
		}
	}
}
