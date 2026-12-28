package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

const answerBody = `{"model":"provider-version"}`

func begin(t *testing.T, answers ...step) *run {
	t.Helper()
	started, err := startRun(t.Context(), scenario{Server: answers})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(started.stop)
	return started
}

func exchange(t *testing.T, target *run) (int, http.Header, string, error) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target.baseURL+"/v1/x?a=b%20c", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Godwit-Project", "项目")
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	response, err := transport.RoundTrip(request)
	if err != nil {
		return 0, nil, "", err //nolint:wrapcheck
	}
	defer func() { _ = response.Body.Close() }()
	content, err := io.ReadAll(response.Body)
	return response.StatusCode, response.Header, string(content), err
}

func TestAnswersFollowTheScript(t *testing.T) {
	past := -60
	target := begin(
		t,
		step{Status: 503, Headers: map[string]string{"X-Godwit-Outcome": "exhausted"}, Body: json.RawMessage(answerBody)},
		step{Status: 200, BodyText: new(text("plain")), DelayHeadersMS: 30, DelayBodyMS: 30, RetryAfterDateS: &past},
		step{Status: 204},
	)
	status, header, content, err := exchange(t, target)
	if err != nil || status != 503 || content != answerBody || header.Get("X-Godwit-Outcome") != "exhausted" || header.Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %v %q %v", status, header, content, err)
	}
	begun := time.Now()
	status, header, content, err = exchange(t, target)
	if err != nil || status != 200 || content != "plain" || header.Get("Content-Type") != "" {
		t.Fatalf("got %d %v %q %v", status, header, content, err)
	}
	if elapsed := time.Since(begun); elapsed < 60*time.Millisecond {
		t.Fatalf("the slow answer took %s", elapsed)
	}
	if when, err := http.ParseTime(header.Get("Retry-After")); err != nil || time.Until(when) > -50*time.Second {
		t.Fatalf("got Retry-After %q", header.Get("Retry-After"))
	}
	if status, _, content, err = exchange(t, target); err != nil || status != 204 || content != "" {
		t.Fatalf("got %d %q %v", status, content, err)
	}
	if _, _, _, err := exchange(t, target); err == nil {
		t.Fatal("an unscripted request was answered")
	}
	target.stop()
	if len(target.requests) != 4 || len(target.failures) != 0 {
		t.Fatalf("got %d requests, failures %v", len(target.requests), target.failures)
	}
	first := target.requests[0]
	if first.method != "POST" || first.target != "/v1/x?a=b%20c" || string(first.body) != "hello" || first.header.Get("X-Godwit-Project") != "项目" {
		t.Fatalf("got %+v", first)
	}
}

func rawExchange(t *testing.T, target *run) ([]byte, error) {
	t.Helper()
	connection, err := new(net.Dialer).DialContext(t.Context(), "tcp", strings.TrimPrefix(target.baseURL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(connection, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	return io.ReadAll(connection) //nolint:wrapcheck
}

func TestFaultsBreakTheConnectionWhereTheySay(t *testing.T) {
	body := json.RawMessage(answerBody)
	tests := []struct {
		fault string
		reset bool
		check func([]byte) bool
	}{
		{faultCloseBeforeResponse, false, func(got []byte) bool { return len(got) == 0 }},
		{faultResetBeforeResponse, true, func(got []byte) bool { return len(got) == 0 }},
		{faultTornHeaders, false, func(got []byte) bool { return len(got) > 0 && !bytes.Contains(got, []byte("\r\n\r\n")) }},
		{faultTornBody, false, func(got []byte) bool { return bytes.HasSuffix(got, []byte(answerBody[:len(answerBody)/2])) }},
		{faultResetBody, true, func([]byte) bool { return true }},
		{faultTornChunk, false, func(got []byte) bool {
			return bytes.Contains(got, []byte("Transfer-Encoding: chunked")) && !bytes.Contains(got, []byte("\r\n0\r\n"))
		}},
	}
	for _, test := range tests {
		t.Run(test.fault, func(t *testing.T) {
			answer := step{Fault: test.fault}
			if !strings.HasSuffix(test.fault, "_response") && test.fault != faultTornHeaders {
				answer.Status, answer.Body = 200, body
			}
			if err := answer.validate(); err != nil {
				t.Fatal(err)
			}
			target := begin(t, answer, answer)
			got, err := rawExchange(t, target)
			if errors.Is(err, syscall.ECONNRESET) != test.reset || !test.reset && err != nil {
				t.Fatalf("got error %v", err)
			}
			if !test.check(got) {
				t.Fatalf("got %q", got)
			}
			if _, _, _, err := exchange(t, target); err == nil {
				t.Fatal("an HTTP client saw a complete response")
			}
		})
	}
}

func TestRefusedRunHasNoListener(t *testing.T) {
	target, err := startRun(t.Context(), scenario{Refuse: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(target.stop)
	for range 3 {
		if _, _, _, err := exchange(t, target); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatalf("got %v", err)
		}
	}
}

func TestBadRequestsAreRecorded(t *testing.T) {
	for _, content := range []string{"nonsense\r\n\r\n", "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n\r\nshort"} {
		target := begin(t, step{Status: 200})
		connection, err := new(net.Dialer).DialContext(t.Context(), "tcp", strings.TrimPrefix(target.baseURL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(connection, content); err != nil {
			t.Fatal(err)
		}
		if err := connection.Close(); err != nil {
			t.Fatal(err)
		}
		for range 200 {
			target.mu.Lock()
			count := len(target.failures)
			target.mu.Unlock()
			if count > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		target.stop()
		if len(target.failures) != 1 || len(target.requests) != 0 {
			t.Fatalf("%q: got %d requests, failures %v", content, len(target.requests), target.failures)
		}
	}
}

func post(t *testing.T, url string, body any) (int, map[string]any) {
	t.Helper()
	content, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	answer := map[string]any{}
	if response.StatusCode == http.StatusOK {
		if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
			t.Fatal(err)
		}
	}
	return response.StatusCode, answer
}

func TestControlProtocol(t *testing.T) {
	input, stopInput := io.Pipe()
	output, announce := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(context.WithoutCancel(t.Context()), "../../api/sdk/scenarios", input, announce) }()
	line, err := bufio.NewReader(output).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var address struct {
		URL string `json:"control_url"`
	}
	if err := json.Unmarshal(line, &address); err != nil {
		t.Fatal(err)
	}
	if status, _ := post(t, address.URL+"/scenarios/absent/runs", nil); status != http.StatusNotFound {
		t.Fatalf("an unknown scenario answered %d", status)
	}
	_, started := post(t, address.URL+"/scenarios/reload-no-retry-refused/runs", nil)
	verify := address.URL + "/runs/" + started["run"].(string) + "/verify"
	seen := map[string]any{
		"attempts": 1, "sleeps_s": []float64{},
		"error": map[string]any{"kinds": []string{"GodwitTransportError", "GodwitError"}, "status_code": nil, "outcome": nil, "code": nil, "call_id": nil, "body_text": "", "reason": nil, "retry_after_s": nil},
	}
	if _, verdict := post(t, verify, seen); verdict["ok"] != true {
		t.Fatalf("got %v", verdict)
	}
	if status, _ := post(t, verify, seen); status != http.StatusNotFound {
		t.Fatalf("a finished run answered %d", status)
	}
	_, started = post(t, address.URL+"/scenarios/chat-success/runs", nil)
	verify = address.URL + "/runs/" + started["run"].(string) + "/verify"
	if status, _ := post(t, verify, map[string]any{"other": 1}); status != http.StatusBadRequest {
		t.Fatalf("an unknown observation field answered %d", status)
	}
	post(t, address.URL+"/scenarios/chat-success/runs", nil)
	if err := stopInput.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := serve(t.Context(), t.TempDir(), strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("a directory without scenarios was served")
	}
}
