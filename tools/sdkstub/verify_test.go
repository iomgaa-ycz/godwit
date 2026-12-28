package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const (
	testKey   = `test"key/\+x`
	testAdmin = "gwa_test-admin-token"
	sentBody  = `{"model":"m","messages":[]}`
)

func modelRequest(deadline string) received {
	return received{"POST", "/v1/chat/completions?a=b%20c", http.Header{
		"Authorization":    {"Bearer " + testKey},
		"Content-Type":     {"application/json"},
		"X-Godwit-Project": {"项目"},
		deadlineHeader:     {deadline},
	}, []byte(sentBody)}
}

func expectedRun(expect expectation, last step) *run {
	expect.Request = &expectedCall{
		"POST", "/v1/chat/completions",
		map[string]string{"a": "b c"},
		map[string]string{"X-Godwit-Project": "项目"},
		map[string]any{"model": "m", "messages": []any{}},
	}
	expect.Requests, expect.DeadlinesS, expect.SleepsS = 2, []float64{10, 5.5}, []float64{1.5}
	return &run{
		scenario: scenario{
			Client: client{APIKey: testKey, AdminToken: testAdmin},
			Call:   call{Operation: "chat"},
			Server: []step{{Fault: faultCloseBeforeResponse}, last},
			Expect: expect,
		},
		requests: []received{modelRequest("10"), modelRequest("5.5")},
	}
}

func successfulRun() (*run, observation) {
	target := expectedRun(expectation{Result: map[string]any{"text": "answer", "call_id": "1001"}}, step{Status: 200, Body: json.RawMessage(answerBody)})
	result := map[string]any{"text": "answer", "call_id": "1001", "body": map[string]any{"model": "provider-version"}}
	for _, key := range resultKeys["chat"] {
		if _, ok := result[key]; !ok {
			result[key] = nil
		}
	}
	return target, observation{Result: result, Attempts: new(2), SleepsS: []float64{1.5}}
}

func failedRun() (*run, observation) {
	target := expectedRun(
		expectation{Error: &expectedError{
			Kind: "ProjectFullError", StatusCode: new(429), Outcome: new("refused"), Code: new("project_full"), CallID: new("5678"), RetryAfterS: &between{1, 2},
		}},
		step{Status: 429, Body: json.RawMessage(answerBody)},
	)
	return target, observation{
		Error: map[string]any{
			"kinds":       []any{"ProjectFullError", "RequestRejectedError", "GodwitError"},
			"status_code": 429.0, "outcome": "refused", "code": "project_full", "call_id": "5678",
			"body_text": answerBody, "reason": nil, "retry_after_s": 1.5,
		},
		Attempts: new(2), SleepsS: []float64{1.5}, Text: "ProjectFullError (HTTP 429)",
	}
}

func TestFaithfulObservationsPass(t *testing.T) {
	for name, build := range map[string]func() (*run, observation){"result": successfulRun, "error": failedRun} {
		target, seen := build()
		if failures := target.verify(seen); len(failures) != 0 {
			t.Errorf("%s: %v", name, failures)
		}
	}
}

func TestEveryDeviationIsReported(t *testing.T) {
	header := func(index int, name string, values ...string) func(*run, *observation) {
		return func(r *run, _ *observation) { r.requests[index].header[name] = values }
	}
	both := func(name string, values ...string) func(*run, *observation) {
		return func(r *run, _ *observation) {
			for index := range r.requests {
				r.requests[index].header[name] = values
			}
		}
	}
	each := func(change func(*received)) func(*run, *observation) {
		return func(r *run, _ *observation) {
			for index := range r.requests {
				change(&r.requests[index])
			}
		}
	}
	field := func(name string, value any) func(*run, *observation) {
		return func(_ *run, seen *observation) {
			if seen.Result != nil {
				seen.Result[name] = value
			} else {
				seen.Error[name] = value
			}
		}
	}
	tests := []struct {
		name  string
		build func() (*run, observation)
		edit  func(*run, *observation)
		want  string
	}{
		{"serverFailure", successfulRun, func(r *run, _ *observation) { r.fail("broken pipe") }, "broken pipe"},
		{"requestMissing", successfulRun, func(r *run, _ *observation) { r.requests = r.requests[:1] }, "number of requests"},
		{"noRequest", successfulRun, func(r *run, _ *observation) { r.requests = nil }, "number of requests"},
		{"method", successfulRun, each(func(got *received) { got.method = "PUT" }), "method"},
		{"path", successfulRun, each(func(got *received) { got.target = "/v1/other?a=b%20c" }), "path"},
		{"query", successfulRun, each(func(got *received) { got.target = "/v1/chat/completions?a=b" }), "query"},
		{"badQuery", successfulRun, each(func(got *received) { got.target = "/v1/chat/completions?a=%zz" }), "query"},
		{"wrongToken", successfulRun, both("Authorization", "Bearer "+testAdmin), "Authorization"},
		{"twoTokens", successfulRun, both("Authorization", "Bearer "+testKey, "Bearer "+testKey), "Authorization"},
		{"cookie", successfulRun, both("Cookie", "a=b"), "Cookie"},
		{"extraControl", successfulRun, both("X-Godwit-Admin", "1"), "control headers"},
		{"wrongControl", successfulRun, both("X-Godwit-Project", "x"), "control headers"},
		{"contentType", successfulRun, both("Content-Type", "text/plain"), "Content-Type"},
		{"body", successfulRun, each(func(got *received) { got.body = []byte(`{"model":"m"}`) }), "body"},
		{"bodyNotJSON", successfulRun, each(func(got *received) { got.body = []byte(`{`) }), "body"},
		{"unexpectedBody", successfulRun, func(r *run, _ *observation) { r.scenario.Expect.Request.Body = nil }, "body length"},
		{"retryHeader", successfulRun, header(1, "X-Retry", "1"), "request 2 differs"},
		{"retryBody", successfulRun, func(r *run, _ *observation) { r.requests[1].body = []byte(sentBody + " ") }, "request 2 differs"},
		{"deadline", successfulRun, header(1, deadlineHeader, "10"), deadlineHeader},
		{"deadlineText", successfulRun, header(1, deadlineHeader, "soon"), "is not a number"},
		{"sleeps", successfulRun, func(_ *run, seen *observation) { seen.SleepsS = []float64{1.6} }, "sleeps_s"},
		{"sleepCount", successfulRun, func(_ *run, seen *observation) { seen.SleepsS = nil }, "sleeps_s"},
		{"attempts", successfulRun, func(_ *run, seen *observation) { seen.Attempts = new(1) }, "attempts"},
		{"noAttempts", failedRun, func(_ *run, seen *observation) { seen.Attempts = nil }, "attempts"},
		{"invalidArgument", successfulRun, func(_ *run, seen *observation) { seen.InvalidArgument = true }, "invalid argument"},
		{"errorInsteadOfResult", successfulRun, func(_ *run, seen *observation) { seen.Result, seen.Error = nil, map[string]any{} }, "has an error"},
		{"resultField", successfulRun, field("text", "other"), "result text"},
		{"resultNotNull", successfulRun, field("policy", "p"), "result policy"},
		{"resultBody", successfulRun, field("body", map[string]any{}), "result body"},
		{"resultExtraField", successfulRun, field("extra", nil), "result fields"},
		{"resultMissingField", successfulRun, func(_ *run, seen *observation) { delete(seen.Result, "policy") }, "result fields"},
		{"kinds", failedRun, field("kinds", []any{"ProjectFullError", "GodwitError"}), "error kinds"},
		{"status", failedRun, field("status_code", 428.0), "error status_code"},
		{"outcome", failedRun, field("outcome", nil), "error outcome"},
		{"code", failedRun, field("code", "other"), "error code"},
		{"callID", failedRun, field("call_id", nil), "error call_id"},
		{"reason", failedRun, field("reason", "x"), "error reason"},
		{"waitTooLong", failedRun, field("retry_after_s", 3.0), "error retry_after_s"},
		{"waitMissing", failedRun, field("retry_after_s", nil), "error retry_after_s"},
		{"waitUnexpected", failedRun, func(r *run, _ *observation) { r.scenario.Expect.Error.RetryAfterS = nil }, "error retry_after_s"},
		{"bodyText", failedRun, field("body_text", "{}"), "error body_text"},
		{"bodyTextNull", failedRun, field("body_text", nil), "error body_text"},
		{"bodyTextLong", failedRun, field("body_text", strings.Repeat("字", bodyTextLimit+1)), "code points"},
		{"bodyTextExpected", failedRun, func(r *run, _ *observation) { r.scenario.Expect.Error.BodyText = new(text("x")) }, "error body_text"},
		{"bodyJSONExpected", failedRun, func(r *run, _ *observation) { r.scenario.Expect.Error.BodyJSON = map[string]any{"a": 1.0} }, "error body_text"},
		{"bodyNotJSON", failedRun, func(r *run, seen *observation) {
			r.scenario.Expect.Error.BodyJSON = map[string]any{}
			seen.Error["body_text"] = "x"
		}, "is not JSON"},
		{"secretRaw", failedRun, func(_ *run, seen *observation) { seen.Text = "x" + testKey }, "secret 1"},
		{"secretEscaped", failedRun, func(_ *run, seen *observation) { seen.Text = `test\"key/\\+x` }, "secret 1"},
		{"secretEncoded", failedRun, func(_ *run, seen *observation) { seen.Text = "test%22key%2F%5C%2Bx" }, "secret 1"},
		{"adminSecret", failedRun, field("kinds", []any{testAdmin}), "secret 2"},
		{"extraSecret", failedRun, func(r *run, seen *observation) { r.scenario.Secrets, seen.Text = []string{"hidden"}, "a hidden b" }, "secret 3"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			target, seen := test.build()
			test.edit(target, &seen)
			failures := strings.Join(target.verify(seen), "\n")
			if !strings.Contains(failures, test.want) {
				t.Fatalf("no %q in:\n%s", test.want, failures)
			}
			for _, secret := range []string{testKey, testAdmin} {
				if test.name != "adminSecret" && strings.Contains(failures, secret) {
					t.Fatalf("the failures print a secret:\n%s", failures)
				}
			}
		})
	}
}

func TestAdminScenariosUseTheAdminToken(t *testing.T) {
	target := &run{
		scenario: scenario{
			Client: client{APIKey: testKey, AdminToken: testAdmin},
			Call:   call{Operation: "accounts"},
			Server: []step{{Status: 200, Body: json.RawMessage(`{}`)}},
			Expect: expectation{Result: map[string]any{}, Request: &expectedCall{Method: "GET", Path: "/admin/v1/accounts"}, Requests: 1},
		},
		requests: []received{{"GET", "/admin/v1/accounts", http.Header{"Authorization": {"Bearer " + testAdmin}}, nil}},
	}
	seen := observation{Result: map[string]any{"body": map[string]any{}}}
	if failures := target.verify(seen); len(failures) != 0 {
		t.Fatal(failures)
	}
	seen.Attempts = new(1)
	if failures := target.verify(seen); len(failures) != 1 {
		t.Fatalf("got %v", failures)
	}
}
