package openairesponses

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

func TestErrorTypeFollowsTheOutcomeThenTheStatus(t *testing.T) {
	for status, want := range map[int]string{
		400: "invalid_request_error", 401: "authentication_error", 403: "permission_error", 404: "invalid_request_error",
		408: "server_error", 413: "invalid_request_error", 429: "rate_limit_error", 500: "server_error", 503: "server_error", 504: "server_error",
	} {
		for typ, wantType := range map[string]string{"": want, "tokens_exceeded": "tokens_exceeded"} {
			o := (&contract.Reject{Status: status, Type: typ, Code: "c", Message: "m"}).Outcome()
			rec := httptest.NewRecorder()
			if err := (ingress{}).WriteOutcome(t.Context(), rec, o); err != nil {
				t.Fatal(err)
			}
			if rec.Code != status || rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("%d: wrote %d %v", status, rec.Code, rec.Header())
			}
			sameJSON(t, rec.Body.Bytes(), `{"error":{"message":"m","type":"`+wantType+`","code":"c"}}`)
		}
	}
}

func TestErrorBodyMessageAndCode(t *testing.T) {
	for _, tc := range []struct {
		o    contract.Outcome
		want string
	}{
		{contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}, `{"error":{"message":"no account can serve this model now","type":"server_error","code":"no_sources"}}`},
		{contract.Outcome{Kind: contract.OutcomeRefused, Status: 404, Code: "model_not_found", Message: "no such model"}, `{"error":{"message":"no such model","type":"invalid_request_error","code":"model_not_found"}}`},
		{contract.Outcome{Kind: contract.OutcomeRefused, Status: 429, Code: "project_full", Message: "full"}, `{"error":{"message":"full","type":"rate_limit_error","code":"project_full"}}`},
		{contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400}, `{"error":{"message":"Bad Request","type":"invalid_request_error"}}`},
		{contract.Outcome{Kind: contract.OutcomeDeadline, Message: "  "}, `{"error":{"message":"call deadline exceeded","type":"server_error","code":"deadline_exceeded"}}`},
	} {
		b, err := errorBody(tc.o)
		if err != nil {
			t.Fatal(err)
		}
		sameJSON(t, b, tc.want)
	}
}

func TestErrorBodyPassesTheUpstreamBodyWhenItIsJSON(t *testing.T) {
	rebuilt := `{"error":{"message":"Bad Request","type":"invalid_request_error"}}`
	for _, tc := range []struct{ raw, protocol, want string }{
		{`{"detail":"Unsupported parameter: top_p"}`, Protocol, `{"detail":"Unsupported parameter: top_p"}`},
		{`{"code":null,"message":"Codex: x","param":null,"type":"invalid_request_error"}`, Protocol, `{"code":null,"message":"Codex: x","param":null,"type":"invalid_request_error"}`},
		{`{"error":{"message":"x","type":"invalid_request_error"}}`, Protocol, `{"error":{"message":"x","type":"invalid_request_error"}}`},
		{`{"detail":"x"}`, "openai-chat", rebuilt},
		{`{"detail":`, Protocol, rebuilt},
	} {
		b, err := errorBody(contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Raw: []byte(tc.raw), Protocol: tc.protocol})
		switch {
		case err != nil:
			t.Fatal(err)
		case tc.want == rebuilt:
			sameJSON(t, b, rebuilt)
		case string(b) != tc.want:
			t.Fatalf("%s: %s, want the upstream body unchanged", tc.raw, b)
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
	for raw, want := range map[string]string{
		`{"type":"response.created","sequence_number":0}`: "event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":0}\n\n",
		"{\"type\":\"x\",\n\"a\":1}":                      "event: x\ndata: {\"type\":\"x\",\ndata: \"a\":1}\n\n",
		"{\"type\":\"x\",\n\n\"a\":1}":                    "event: x\ndata: {\"type\":\"x\",\ndata: \ndata: \"a\":1}\n\n",
		"{\"type\":\"x\",\r\n\"a\":1,\r\"b\":2}":          "event: x\ndata: {\"type\":\"x\",\ndata: \"a\":1,\ndata: \"b\":2}\n\n",
		`{"type":"a\n\nevent: error"}`:                    "data: {\"type\":\"a\\n\\nevent: error\"}\n\n",
		`{"type":5}`:                                      "data: {\"type\":5}\n\n",
		`{"a":1}`:                                         "data: {\"a\":1}\n\n",
	} {
		if got := string(frame([]byte(raw))); got != want {
			t.Errorf("frame(%q) = %q, want %q", raw, got, want)
		}
	}
}

func open(t *testing.T) (*httptest.ResponseRecorder, contract.StreamWriter) {
	t.Helper()
	rec := httptest.NewRecorder()
	sw, err := (ingress{}).OpenStream(t.Context(), rec, &contract.Call{})
	if err != nil {
		t.Fatal(err)
	}
	return rec, sw
}

func TestStreamWriter(t *testing.T) {
	rec, sw := open(t)
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "text/event-stream; charset=utf-8" || h.Get("Cache-Control") != "no-cache" ||
		h.Get("Connection") != "keep-alive" || h.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream head %d %v", rec.Code, h)
	}
	frames := []string{`{"type":"a","sequence_number":2}`, `{"type":"b","sequence_number":5}`, `{"type":"c","sequence_number":3}`, `{"type":"d","sequence_number":"9"}`}
	want := ": keepalive\n"
	if sw.KeepAlive(t.Context()) != nil || sw.Event(t.Context(), contract.Event{Protocol: Protocol, Raw: []byte(`{"type":"x","sequence_number":7}`)[:0]}) != nil {
		t.Fatal("writing failed")
	}
	for _, f := range frames {
		if sw.Event(t.Context(), contract.Event{Protocol: Protocol, Raw: []byte(f)}) != nil {
			t.Fatal("writing failed")
		}
		want += string(frame([]byte(f)))
	}
	if sw.Event(t.Context(), contract.Event{Protocol: "openai-chat", Raw: []byte(`{"sequence_number":40}`)}) == nil ||
		sw.Event(t.Context(), contract.Event{Class: contract.EventError, Protocol: Protocol, Raw: []byte(`{"sequence_number":40}`)}) == nil {
		t.Fatal("an event in another protocol or an error event was accepted")
	}
	if err := sw.Fail(t.Context(), contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}); err != nil {
		t.Fatal(err)
	}
	want += "event: response.failed\ndata: {\"response\":{\"error\":{\"code\":\"no_sources\",\"message\":\"no account can serve this model now\"},\"status\":\"failed\"},\"sequence_number\":6,\"type\":\"response.failed\"}\n\n"
	if rec.Body.String() != want {
		t.Fatalf("stream body %q\nwant %q", rec.Body.String(), want)
	}
}

func TestStreamWriterFlushesEveryStep(t *testing.T) {
	rec, sw := open(t)
	if !rec.Flushed {
		t.Fatal("OpenStream did not flush")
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

func TestStreamFailure(t *testing.T) {
	failed := `{"type":"response.failed","sequence_number":4,"response":{"status":"failed","error":{"code":"invalid_prompt","message":"bad"}}}`
	for _, tc := range []struct {
		name string
		o    contract.Outcome
		want string
	}{
		{"nothing written yet", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400}, `{"type":"response.failed","sequence_number":0,"response":{"status":"failed","error":{"message":"Bad Request"}}}`},
		{"upstream failure frame", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Raw: []byte(failed), Protocol: Protocol}, failed},
		{"another protocol", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Code: "c", Raw: []byte(failed), Protocol: "openai-chat"}, `{"type":"response.failed","sequence_number":0,"response":{"status":"failed","error":{"code":"c","message":"Bad Request"}}}`},
		{"an error frame", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: "x", Raw: []byte(`{"type":"error","message":"x"}`), Protocol: Protocol}, `{"type":"response.failed","sequence_number":0,"response":{"status":"failed","error":{"message":"x"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, sw := open(t)
			if err := sw.Fail(t.Context(), tc.o); err != nil {
				t.Fatal(err)
			}
			body := rec.Body.String()
			if tc.want == failed {
				if body != string(frame([]byte(failed))) {
					t.Fatalf("stream body %q, want the upstream frame unchanged", body)
				}
				return
			}
			data, ok := cutFrame(body, "response.failed")
			if !ok {
				t.Fatalf("stream body %q", body)
			}
			sameJSON(t, []byte(data), tc.want)
		})
	}
}

func cutFrame(body, event string) (string, bool) {
	rest, ok := cutPrefix(body, "event: "+event+"\ndata: ")
	if !ok || len(rest) < 2 || rest[len(rest)-2:] != "\n\n" {
		return "", false
	}
	return rest[:len(rest)-2], true
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || s[:len(prefix)] != prefix {
		return "", false
	}
	return s[len(prefix):], true
}

func TestWriteResultNeedsItsOwnRawBody(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, &contract.Result{Protocol: "openai-chat", Raw: []byte(`{}`)}); err == nil || rec.Body.Len() != 0 {
		t.Fatalf("a result in another protocol was written: %v %q", err, rec.Body.String())
	}
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, &contract.Result{Protocol: Protocol}); err == nil {
		t.Fatal("an empty result was written")
	}
	if err := (ingress{}).WriteResult(t.Context(), rec, nil, &contract.Result{Protocol: Protocol, Raw: []byte(`{"id":"resp_1"}`)}); err != nil ||
		rec.Code != 200 || rec.Body.String() != `{"id":"resp_1"}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("result: %v %d %q", err, rec.Code, rec.Body.String())
	}
}
