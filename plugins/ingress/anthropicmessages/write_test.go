package anthropicmessages

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var a, b any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(want), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("body %s, want %s", got, want)
	}
}

func TestErrorTypeComesFromTheStatusOnly(t *testing.T) {
	for status, want := range map[int]string{
		400: "invalid_request_error", 401: "authentication_error", 402: "billing_error", 403: "permission_error",
		404: "not_found_error", 408: "timeout_error", 409: "conflict_error", 413: "request_too_large",
		422: "invalid_request_error", 429: "rate_limit_error", 500: "api_error", 502: "api_error",
		503: "api_error", 504: "timeout_error", 529: "overloaded_error",
	} {
		o := (&contract.Reject{Status: status, Type: "server_error", Code: "c", Message: "m"}).Outcome()
		rec := httptest.NewRecorder()
		if err := (ingress{}).WriteOutcome(t.Context(), rec, o); err != nil {
			t.Fatal(err)
		}
		if rec.Code != status || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%d: wrote %d %v", status, rec.Code, rec.Header())
		}
		sameJSON(t, rec.Body.Bytes(), `{"type":"error","error":{"type":"`+want+`","message":"m","details":{"error_code":"c"}}}`)
	}
}

func TestErrorBodyMessageAndCode(t *testing.T) {
	for _, tc := range []struct {
		o    contract.Outcome
		want string
	}{
		{contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}, `{"type":"error","error":{"type":"api_error","message":"no account can serve this model now","details":{"error_code":"no_sources"}}}`},
		{contract.Outcome{Kind: contract.OutcomeRefused, Status: 404, Code: "model_not_found", Message: "no such model"}, `{"type":"error","error":{"type":"not_found_error","message":"no such model","details":{"error_code":"model_not_found"}}}`},
		{contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400}, `{"type":"error","error":{"type":"invalid_request_error","message":"Bad Request"}}`},
		{contract.Outcome{Kind: contract.OutcomeDeadline, Message: "  "}, `{"type":"error","error":{"type":"timeout_error","message":"call deadline exceeded","details":{"error_code":"deadline_exceeded"}}}`},
	} {
		b, err := errorBody(tc.o, false)
		if err != nil {
			t.Fatal(err)
		}
		sameJSON(t, b, tc.want)
	}
}

func TestErrorBodyPassesTheUpstreamBodyOnlyWhenItMay(t *testing.T) {
	withError := `{"type":"error","error":{"type":"invalid_request_error","message":"x"},"request_id":"req_1"}`
	noError := `{"detail":"x"}`
	rebuilt := `{"type":"error","error":{"type":"invalid_request_error","message":"Bad Request"}}`
	for _, tc := range []struct {
		raw, protocol string
		stream        bool
		want          string
	}{
		{withError, Protocol, false, withError},
		{withError, Protocol, true, withError},
		{noError, Protocol, false, noError},
		{noError, Protocol, true, rebuilt},
		{`{"type":"error","error":{}}`, Protocol, true, rebuilt},
		{withError, "openai-chat", false, rebuilt},
		{`{"type":"error"`, Protocol, false, rebuilt},
	} {
		o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Raw: []byte(tc.raw), Protocol: tc.protocol}
		b, err := errorBody(o, tc.stream)
		switch {
		case err != nil:
			t.Fatal(err)
		case tc.want == rebuilt:
			sameJSON(t, b, rebuilt)
		case string(b) != tc.want:
			t.Fatalf("%s stream=%v: %s, want the upstream body unchanged", tc.raw, tc.stream, b)
		}
	}
}

func TestRetryAfterRoundsUpToSeconds(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Millisecond: "1", time.Second: "1", 1500 * time.Millisecond: "2", 30 * time.Second: "30"} {
		rec := httptest.NewRecorder()
		o := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: d}
		if err := (ingress{}).WriteOutcome(t.Context(), rec, o); err != nil || rec.Header().Get("Retry-After") != want {
			t.Errorf("%v: Retry-After %q, want %s (%v)", d, rec.Header().Get("Retry-After"), want, err)
		}
	}
	rec := httptest.NewRecorder()
	if err := (ingress{}).WriteOutcome(t.Context(), rec, contract.Outcome{Kind: contract.OutcomeStalled}); err != nil || rec.Header().Values("Retry-After") != nil {
		t.Errorf("no wait: Retry-After %v (%v)", rec.Header().Values("Retry-After"), err)
	}
}

func TestFrameWritesEveryLineAsData(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"ping", `{"type":"ping"}`, "event: ping\ndata: {\"type\":\"ping\"}\n\n"},
		{"x", "{\"type\":\"x\",\n\"a\":1}", "event: x\ndata: {\"type\":\"x\",\ndata: \"a\":1}\n\n"},
		{"", `{"a":1}`, "data: {\"a\":1}\n\n"},
		{"error", "{\"type\":\"error\",\n\n\"e\":{}}", "event: error\ndata: {\"type\":\"error\",\ndata: \ndata: \"e\":{}}\n\n"},
		{"x", "{\"a\":1}\n", "event: x\ndata: {\"a\":1}\ndata: \n\n"},
		{"x", "{\"a\":\r\n1,\r\"b\":2}", "event: x\ndata: {\"a\":\ndata: 1,\ndata: \"b\":2}\n\n"},
		{"error", `{"error":{"code":"1210"}}`, "event: error\ndata: {\"error\":{\"code\":\"1210\"}}\n\n"},
	} {
		if got := string(frame(tc.name, []byte(tc.raw))); got != tc.want {
			t.Errorf("frame(%q, %q) = %q, want %q", tc.name, tc.raw, got, tc.want)
		}
	}
}

func TestStreamWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	sw, err := (ingress{}).OpenStream(t.Context(), rec, &contract.Call{})
	if err != nil {
		t.Fatal(err)
	}
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "text/event-stream; charset=utf-8" || h.Get("Cache-Control") != "no-cache" ||
		h.Get("Connection") != "keep-alive" || h.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream head %d %v", rec.Code, h)
	}
	if sw.KeepAlive(t.Context()) != nil ||
		sw.Event(t.Context(), contract.Event{Protocol: Protocol}) != nil ||
		sw.Event(t.Context(), contract.Event{Protocol: Protocol, Raw: []byte(`{"type":"ping"}`)}) != nil {
		t.Fatal("writing failed")
	}
	if sw.Event(t.Context(), contract.Event{Protocol: "openai-chat", Raw: []byte(`{}`)}) == nil ||
		sw.Event(t.Context(), contract.Event{Class: contract.EventError, Protocol: Protocol, Raw: []byte(`{}`)}) == nil {
		t.Fatal("an event in another protocol or an error event was accepted")
	}
	if err := sw.Fail(t.Context(), contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}); err != nil {
		t.Fatal(err)
	}
	zhipu := `{"error":{"code":"1210","message":"bad parameter"}}`
	if err := sw.Fail(t.Context(), contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Raw: []byte(zhipu), Protocol: Protocol}); err != nil {
		t.Fatal(err)
	}
	want := ": keepalive\nevent: ping\ndata: {\"type\":\"ping\"}\n\n" +
		"event: error\ndata: {\"error\":{\"details\":{\"error_code\":\"no_sources\"},\"message\":\"no account can serve this model now\",\"type\":\"api_error\"},\"type\":\"error\"}\n\n" +
		"event: error\ndata: " + zhipu + "\n\n"
	if rec.Body.String() != want {
		t.Fatalf("stream body %q", rec.Body.String())
	}
}

func TestStreamWriterFlushesEveryStep(t *testing.T) {
	rec := httptest.NewRecorder()
	sw, err := (ingress{}).OpenStream(t.Context(), rec, &contract.Call{})
	if err != nil || !rec.Flushed {
		t.Fatalf("OpenStream: flushed %v, %v", rec.Flushed, err)
	}
	if _, err := (ingress{}).OpenStream(t.Context(), httptest.NewRecorder(), nil); err == nil {
		t.Error("OpenStream accepted no call")
	}
	out := httptest.NewRecorder()
	if err := (ingress{}).WriteOutcome(t.Context(), out, contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}); err != nil || !out.Flushed {
		t.Errorf("WriteOutcome: flushed %v, %v", out.Flushed, err)
	}
	for name, step := range map[string]func() error{
		"KeepAlive": func() error { return sw.KeepAlive(t.Context()) },
		"Event": func() error {
			return sw.Event(t.Context(), contract.Event{Protocol: Protocol, Raw: []byte(`{"type":"a"}`)})
		},
		"Fail": func() error {
			return sw.Fail(t.Context(), contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources})
		},
	} {
		rec.Flushed = false
		if err := step(); err != nil || !rec.Flushed {
			t.Errorf("%s: flushed %v, %v", name, rec.Flushed, err)
		}
	}
}

func TestEventNameComesOnlyFromAStringTypeWithoutLineBreaks(t *testing.T) {
	for _, raw := range []string{`{"type":"a\n\nevent: error"}`, `{"type":"a\rb"}`, `{"type":{"x":1}}`, `{"type":5}`, `{"x":1}`} {
		rec := httptest.NewRecorder()
		sw, err := (ingress{}).OpenStream(t.Context(), rec, &contract.Call{})
		if err != nil {
			t.Fatal(err)
		}
		if err := sw.Event(t.Context(), contract.Event{Protocol: Protocol, Raw: []byte(raw)}); err != nil || rec.Body.String() != "data: "+raw+"\n\n" {
			t.Errorf("%s: %v, wrote %q", raw, err, rec.Body.String())
		}
	}
}

func TestWriteResultNeedsItsOwnRawBody(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, &contract.Result{Protocol: "openai-chat", Raw: []byte(`{}`)}); err == nil || rec.Body.Len() != 0 {
		t.Fatalf("a result in another protocol was written: %v %q", err, rec.Body.String())
	}
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, &contract.Result{Protocol: Protocol}); err == nil {
		t.Fatal("an empty result was written")
	}
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, nil); err == nil {
		t.Fatal("no result was written")
	}
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, &contract.Result{Protocol: Protocol, Raw: []byte(`{"id":"msg_1"}`)}); err != nil ||
		!rec.Flushed || rec.Code != 200 || rec.Body.String() != `{"id":"msg_1"}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("result: %v %d %q", err, rec.Code, rec.Body.String())
	}
}
