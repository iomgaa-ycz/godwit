package openaicompat

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func near(got, want time.Duration) bool {
	d := got - want
	return d > -5*time.Second && d < 5*time.Second
}

func TestClassifyMessage(t *testing.T) {
	now := time.Now()
	if f := classify(400, nil, []byte(`{"error":{"message":"messages: field required","type":"invalid_request_error"}}`), "m", now); f.Message != "messages: field required" {
		t.Errorf("message %q", f.Message)
	}
	if f := classify(400, nil, []byte(`<html>bad</html>`), "m", now); f.Message != "Bad Request" {
		t.Errorf("message %q", f.Message)
	}
}

func TestQuotaCooldownAdapter(t *testing.T) {
	srv := replyServer(t, 404, nil, `{"error":{"message":"Not Found"}}`)
	a, _ := testAdapter()
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "glm-x"), account(srv.URL))
	f := failureOf(t, err)
	if f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownModel || f.Cooldown.Model != "glm-x" || !near(time.Until(f.Cooldown.Until), 12*time.Hour) {
		t.Errorf("404 cooldown %+v", f.Cooldown)
	}
}

func TestRetryAfterAdapter(t *testing.T) {
	srv := replyServer(t, 429, http.Header{"Retry-After": {"30"}}, `{"error":{"message":"Rate limit reached"}}`)
	a, _ := testAdapter()
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if f := failureOf(t, err); !f.Pushback || f.RetryAfter != 30*time.Second {
		t.Errorf("failure %+v, want pushback with 30s", f)
	}
}

func TestSafetyRefusalClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		category contract.Category
		refused  bool
	}{
		{"HTTP 400", 400, `{"error":{"code":"content_filter"}}`, contract.ResultInvalid, true},
		{"HTTP 403", 403, `{"error":{"code":"content_policy_violation"}}`, contract.ResultInvalid, true},
		{"HTTP 200 error", 200, `{"error":{"code":"content_policy_violation"}}`, contract.ResultInvalid, true},
		{"HTTP 429", 429, `{"error":{"code":"content_filter"}}`, contract.ResultInvalid, true},
		{"HTTP 200 nested error", 200, `{"type":"response.failed","response":{"error":{"code":"content_policy_violation"}}}`, contract.ResultInvalid, true},
		{"HTTP 429 nested error", 429, `{"response":{"error":{"code":"content_policy_violation"}}}`, contract.ResultInvalid, true},
		{"ordinary HTTP 400", 400, `{"error":{"type":"invalid_request_error","message":"missing field"}}`, contract.RequestRejected, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := replyServer(t, tc.status, http.Header{"Retry-After": {"30"}}, tc.body)
			a, _ := testAdapter()
			_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
			f := failureOf(t, err)
			if f.Category != tc.category || f.Refused != tc.refused {
				t.Fatal("failure category or refusal mark differs from expectation")
			}
			if f.Cooldown != nil || f.Pushback || (tc.refused && f.RetryAfter != 0) {
				t.Fatal("safety refusal inherited ordinary cooldown, pushback or wait")
			}
			if err := f.Validate(); err != nil {
				t.Fatal(err)
			}
			if string(f.Raw) != tc.body || f.Protocol != Protocol {
				t.Fatal("error body or protocol was not preserved")
			}
			if tc.refused {
				if f.Message != "safety filter: content_filter" || f.Code == "" {
					t.Fatal("refusal note or code differs from expectation")
				}
			}
		})
	}
}

func TestSafetyRefusalNestedStreamError(t *testing.T) {
	body := `{"type":"response.failed","response":{"error":{"code":"content_policy_violation","type":"invalid_request_error","param":"prompt"}}}`
	for _, tc := range []struct {
		name string
		body string
	}{
		{"data frame", sse(body)},
		{"named event", "event: response.failed\ndata: " + body + "\n\n"},
		{"body instead of stream", body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openStream(t, streamServer(t, tc.body))
			evs := drain(t, s)
			last := evs[len(evs)-1]
			if last.Class != contract.EventError {
				t.Fatal("stream did not end with an error event")
			}
			f := failureOf(t, last.Err)
			if f.Category != contract.ResultInvalid || !f.Refused {
				t.Errorf("category %s refused %t, want ResultInvalid and refused", f.Category, f.Refused)
			}
			if f.Cooldown != nil || f.Pushback || f.RetryAfter != 0 {
				t.Error("stream refusal inherited ordinary cooldown, pushback or wait")
			}
			if f.Message != "safety filter: content_filter" || f.Code != "content_policy_violation" || f.Type != "invalid_request_error" || f.Param != "prompt" {
				t.Error("nested stream refusal details were not preserved")
			}
			if f.Raw != nil || f.Protocol != "" {
				t.Error("nested stream error must be rewritten for the caller's SDK")
			}
			if err := f.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOrdinaryNestedStreamError(t *testing.T) {
	body := `{"type":"response.failed","response":{"error":{"type":"server_error","code":"E9","param":"prompt"}}}`
	s, _ := openStream(t, streamServer(t, sse(body)))
	evs := drain(t, s)
	last := evs[len(evs)-1]
	if last.Class != contract.EventError {
		t.Fatal("stream did not end with an error event")
	}
	f := failureOf(t, last.Err)
	if f.Category != contract.Transient || f.Refused || f.Status != http.StatusBadGateway || f.Message != "Bad Gateway" {
		t.Error("ordinary nested stream error classification changed")
	}
	if f.Type != "server_error" || f.Code != "E9" || f.Param != "prompt" || f.Raw != nil || f.Protocol != "" {
		t.Error("ordinary nested stream error fields changed")
	}
}

func TestSafetyRefusalStreamError(t *testing.T) {
	body := `{"error":{"code":"content_policy_violation","type":"invalid_request_error"}}`
	s, _ := openStream(t, streamServer(t, sse(body)))
	evs := drain(t, s)
	last := evs[len(evs)-1]
	if last.Class != contract.EventError {
		t.Fatal("stream did not end with an error event")
	}
	f := failureOf(t, last.Err)
	if f.Category != contract.ResultInvalid || !f.Refused || f.Cooldown != nil || f.Pushback || f.RetryAfter != 0 {
		t.Fatal("stream refusal classification differs from expectation")
	}
	if f.Message != "safety filter: content_filter" || f.Code != "content_policy_violation" || f.Type != "invalid_request_error" || string(f.Raw) != body || f.Protocol != Protocol {
		t.Fatal("stream refusal details were not preserved")
	}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
}
