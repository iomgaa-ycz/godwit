package anthropic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	accounttable "github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestHTTPFailureCategoriesAndShapes(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		status                   int
		body                     string
		category                 contract.Category
		typ, code                string
		pushback, quota, refused bool
	}{
		{"auth", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid key"}}`, contract.SourceDead, "authentication_error", "", false, false, false},
		{"forbidden", 403, `{"type":"error","error":{"type":"permission_error","message":"not permitted"}}`, contract.SourceDead, "permission_error", "", false, false, false},
		{"rate", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"rate limit"}}`, contract.Transient, "rate_limit_error", "", true, false, false},
		{"quota", 429, `{"error":{"code":"1308","message":"usage limit reached"}}`, contract.SourceDead, "", "1308", false, true, false},
		{"overloaded", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, contract.Transient, "overloaded_error", "", false, false, false},
		{"bad request", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"invalid request"}}`, contract.RequestRejected, "invalid_request_error", "", false, false, false},
		{"too large", 413, `{"type":"error","error":{"type":"request_too_large","message":"request too large"}}`, contract.RequestRejected, "request_too_large", "", false, false, false},
		{"refusal", 400, `{"type":"error","error":{"type":"invalid_request_error","code":"content_filter","message":"filtered"}}`, contract.ResultInvalid, "invalid_request_error", "content_filter", false, false, true},
		{"refusal before quota", 429, `{"error":{"code":"content_policy_violation","message":"usage limit"}}`, contract.ResultInvalid, "", "content_policy_violation", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := send(t, server(t, tc.status, tc.body), false)
			f := failure(t, err)
			if f.Category != tc.category || f.Type != tc.typ || f.Code != tc.code || f.Pushback != tc.pushback || f.Refused != tc.refused || (f.Cooldown != nil) != tc.quota || f.Status != tc.status {
				t.Error("failure classification differs")
			}
			if tc.quota && (f.Cooldown.Scope != contract.CooldownAccount || f.Cooldown.Reason != "quota") {
				t.Error("quota scope differs")
			}
			if string(f.Raw) != tc.body || f.Protocol != Protocol || f.Header.Get("X-Request-Id") != "upstream-request" {
				t.Error("failure wire body/header lost")
			}
		})
	}
}

func TestStreamErrorsMapStatusAndBusinessCodes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		category   contract.Category
		refused    bool
	}{
		{"rate", `{"type":"error","error":{"type":"rate_limit_error","message":"too many requests"}}`, 429, contract.Transient, false},
		{"zhipu window", `{"error":{"code":"1308","message":"用量已用完"}}`, 429, contract.SourceDead, false},
		{"zhipu rate", `{"error":{"code":"1302","message":"rate limit"}}`, 429, contract.Transient, false},
		{"zhipu credit", `{"error":{"code":"1113","message":"余额不足或无可用资源包，请充值"}}`, 429, contract.SourceDead, false},
		{"zhipu week", `{"error":{"code":"1310","message":"weekly usage limit"}}`, 429, contract.SourceDead, false},
		{"overloaded", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, 529, contract.Transient, false},
		{"request", `{"type":"error","error":{"type":"invalid_request_error","message":"bad parameter"}}`, 400, contract.RequestRejected, false},
		{"refusal", `{"type":"error","error":{"code":"content_filter","message":"filtered"}}`, 502, contract.ResultInvalid, true},
		{"explicit status", `{"type":"error","status":413,"error":{"message":"too large"}}`, 413, contract.RequestRejected, false},
		{"string error", `{"type":"error","error":"broken"}`, 502, contract.Transient, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs := events(t, sse(startFrame)+"event: error\ndata: "+tc.body+"\n\n")
			if len(evs) != 2 || evs[1].Class != contract.EventError {
				t.Fatal("stream did not terminate with error")
			}
			f := failure(t, evs[1].Err)
			if f.Status != tc.status || f.Category != tc.category || f.Refused != tc.refused || f.Usage != nil {
				t.Error("stream error status/category differs")
			}
			if tc.name == "overloaded" && f.Cooldown != nil {
				t.Error("overloaded became quota")
			}
		})
	}
}

func TestFailureRedactsKeyEverywhere(t *testing.T) {
	body := `{"type":"error","error":{"message":"echo ` + testKey + `","type":"` + testKey + `","code":"` + testKey + `","param":"` + testKey + `"}}`
	for _, stream := range []bool{false, true} {
		var err error
		if stream {
			evs := events(t, sse(startFrame, body))
			err = evs[len(evs)-1].Err
		} else {
			_, err = send(t, server(t, 401, body), false)
		}
		f := failure(t, err)
		if !strings.Contains(f.Message, "[key redacted]") {
			t.Error("error message was not redacted")
		}
	}
	a := newAdapter()
	a.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection echo " + testKey) })
	_, err := a.Send(context.Background(), testCall(false), attempt(`{}`, "glm"), account(t, "https://relay.example"))
	if f := failure(t, err); f.Category != contract.Transient || strings.Contains(f.Err.Error(), testKey) {
		t.Error("connection error key leaked")
	}
}

func TestConnectionFailureAndCanceledRequest(t *testing.T) {
	s := server(t, 200, textStream())
	s.Close()
	_, err := send(t, s, false)
	if failure(t, err).Category != contract.Transient {
		t.Error("connection failure not transient")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = newAdapter().Send(ctx, testCall(false), attempt(`{}`, "glm"), account(t, s.URL))
	if !errors.Is(err, context.Canceled) {
		t.Error("cancellation not preserved")
	}
}

func TestErrorBodyReadFailureAndBareError(t *testing.T) {
	a := newAdapter()
	a.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Header: http.Header{}, Body: io.NopCloser(errorReader{})}, nil
	})
	_, err := a.Send(context.Background(), testCall(false), attempt(`{}`, "glm"), account(t, "https://relay.example"))
	if f := failure(t, err); f.Category != contract.Transient || strings.Contains(f.Err.Error(), testKey) {
		t.Error("read error leaked key")
	}
	evs := events(t, `{"error":{"code":"1308","message":"usage limit reached"}}`)
	if f := failure(t, evs[len(evs)-1].Err); f.Status != 429 || f.Category != contract.SourceDead {
		t.Error("bare JSON error not classified")
	}
}

func TestFailureRetryAfterAndFallbackMessage(t *testing.T) {
	now := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	f := classify(429, http.Header{"Retry-After": {"17"}}, []byte(`{"error":{"type":"rate_limit_error","message":"rate limit"}}`), "glm", now)
	if f.RetryAfter != 17*time.Second || !f.Pushback {
		t.Error("retry header lost")
	}
	for _, body := range []string{`{"error":{}}`, `not-json`} {
		f := classify(529, nil, []byte(body), "glm", now)
		if f.Message == "" || f.Category != contract.Transient || f.Cooldown != nil {
			t.Error("fallback message or overloaded classification wrong")
		}
	}
	if f := classify(400, nil, []byte(`{"error":{"code":1308,"message":"bad parameter"}}`), "glm", now); f.Code != "1308" {
		t.Error("numeric error code lost")
	}
}

func TestBusinessCodesOverridePlanWords(t *testing.T) {
	for _, tc := range []struct {
		name, code, message string
		modelOnly, refused  bool
	}{
		{"model plain", "1311", "model permission denied", true, false},
		{"model plan", "1311", "当前订阅套餐暂未开放该模型权限", true, false},
		{"fair use", "1313", "使用模式不符合公平使用策略，请求频率已受到限制，请查看编程套餐总览", false, false},
		{"model safety first", "1311", "The request was rejected because it was considered high risk", false, true},
		{"fair use safety first", "1313", "The request was rejected because it was considered high risk", false, true},
	} {
		for _, stream := range []bool{false, true} {
			path := "http"
			if stream {
				path = "frame"
			}
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				body := `{"error":{"code":"` + tc.code + `","message":"` + tc.message + `"}}`
				before := time.Now()
				var f *contract.Failure
				if stream {
					evs := events(t, sse(startFrame, body))
					f = failure(t, evs[len(evs)-1].Err)
					if f.Usage != nil {
						t.Error("stream error carried usage")
					}
				} else {
					_, err := send(t, server(t, 429, body), false)
					f = failure(t, err)
				}
				if f.Code != tc.code || f.Status != 429 || f.Refused != tc.refused {
					t.Fatal("business code/status/refusal lost")
				}
				if tc.refused {
					if f.Category != contract.ResultInvalid || f.Cooldown != nil || f.Pushback {
						t.Error("business code overrode safety refusal")
					}
					return
				}
				if !tc.modelOnly {
					if f.Category != contract.Transient || !f.Pushback || f.Cooldown != nil {
						t.Error("fair-use limit became quota")
					}
					return
				}
				c := f.Cooldown
				if f.Category != contract.SourceDead || f.Pushback || c == nil {
					t.Fatal("model permission not classified as model failure")
				}
				if c.Scope != contract.CooldownModel || c.Model != "glm-5.3" || c.Reason != "model_unserved" || c.Until.Before(before.Add(12*time.Hour)) || c.Until.After(time.Now().Add(12*time.Hour)) {
					t.Fatal("model cooldown differs from existing unserved policy")
				}
				table, err := accounttable.New([]accounttable.Account{{ID: "a", Adapter: Name, Models: []string{"glm-5.3", "other"}, Credential: contract.NewCredential([]byte(testKey))}})
				if err != nil {
					t.Fatal(err)
				}
				candidates, _ := table.Candidates("glm-5.3", before, nil, nil)
				if err := table.Fail("a", candidates[0].Generation, "glm-5.3", f, false, before); err != nil {
					t.Fatal(err)
				}
				target, _ := table.Candidates("glm-5.3", before, nil, nil)
				other, back := table.Candidates("other", before, nil, nil)
				if len(target) != 0 || len(other) != 1 || !back.IsZero() {
					t.Error("model permission cooled another model")
				}
			})
		}
	}

	for _, status := range []int{403, 429} {
		body := []byte(`{"status":` + fmt.Sprint(status) + `,"error":{"code":1311,"message":"model permission denied"}}`)
		now := time.Now()
		for _, f := range []*contract.Failure{classify(status, nil, body, "glm", now), classifyFrame(body, "glm", now)} {
			if f.Status != status || f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownModel {
				t.Error("explicit status or model scope changed")
			}
		}
	}
}
