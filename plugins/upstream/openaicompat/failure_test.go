package openaicompat

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const (
	wholeReply = `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`

	openAIError = "{\n  \"error\": {\n    \"message\": \"Invalid value for 'temperature'\",\n    \"type\": \"invalid_request_error\",\n    \"param\": \"temperature\",\n    \"code\": \"invalid_value\"\n  }\n}\n"
)

var upstreamHeaders = http.Header{
	"X-Request-Id": {"req-1"},
	"Retry-After":  {"5"},
	"Set-Cookie":   {"s=1"},
	"Server":       {"upstream/1.0"},
}

var wantHeaders = http.Header{
	"X-Request-Id": {"req-1"},
	"Retry-After":  {"5"},
}

func sameHeader(t *testing.T, what string, got, want http.Header) {
	t.Helper()
	if got == nil {
		t.Errorf("%s: no headers, want %v", what, want)
		return
	}
	if len(got) != len(want) {
		t.Errorf("%s: headers %v, want %v", what, got, want)
		return
	}
	for k, v := range want {
		if len(got[k]) != len(v) || (len(v) > 0 && got[k][0] != v[0]) {
			t.Errorf("%s: header %s = %v, want %v", what, k, got[k], v)
		}
	}
}

func accountKeyed(baseURL, key string) contract.UpstreamAccount {
	a := account(baseURL)
	a.Credential = contract.NewCredential([]byte(key))
	return a
}

func send(t *testing.T, srv *httptest.Server, stream bool) (contract.Reply, error) {
	t.Helper()
	a, _ := testAdapter()
	return a.Send(context.Background(), call(stream), attempt(`{"model":"m"}`, "m"), account(srv.URL))
}

func TestReplyHeader(t *testing.T) {
	t.Run("whole", func(t *testing.T) {
		rep, err := send(t, replyServer(t, 200, upstreamHeaders, wholeReply), false)
		if err != nil {
			t.Fatal(err)
		}
		sameHeader(t, "whole reply", rep.Header, wantHeaders)
	})
	t.Run("stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			for k, vs := range upstreamHeaders {
				w.Header()[k] = vs
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(doneMarker)) //nolint:errcheck,gosec
		}))
		t.Cleanup(srv.Close)
		rep, err := send(t, srv, true)
		if err != nil {
			t.Fatal(err)
		}
		defer rep.Stream.Close() //nolint:errcheck
		sameHeader(t, "stream reply", rep.Header, wantHeaders)
	})
}

func TestFailureHeader(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"400":                    {400, openAIError},
		"429":                    {429, `{"error":{"message":"Rate limit reached","type":"rate_limit_error"}}`},
		"500":                    {500, `{"error":{"message":"down"}}`},
		"an error in a 200":      {200, `{"error":{"message":"bad field","type":"invalid_request_error"}}`},
		"a body that is no JSON": {502, `<html>Bad Gateway</html>`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, tc.status, upstreamHeaders, tc.body), false)
			f := failureOf(t, err)
			sameHeader(t, "failure", f.Header, wantHeaders)
		})
	}
	t.Run("not reached", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		addr := srv.URL
		srv.Close()
		a, _ := testAdapter()
		_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(addr))
		if f := failureOf(t, err); f.Header != nil {
			t.Errorf("a failure with no reply has headers %v", f.Header)
		}
	})
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHeaderIsAClone(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		get    func(*testing.T, contract.Reply, error) http.Header
	}{
		"success": {200, wholeReply, func(t *testing.T, r contract.Reply, err error) http.Header {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			return r.Header
		}},
		"failure": {429, `{"error":{"message":"slow"}}`, func(t *testing.T, _ contract.Reply, err error) http.Header {
			t.Helper()
			return failureOf(t, err).Header
		}},
	} {
		t.Run(name, func(t *testing.T) {
			up := http.Header{
				"X-Request-Id": {"req-1"},
				"Retry-After":  {"5"},
				"X-Debug":      {"echo " + testKey},

				"Set-Cookie":     {"s=1"},
				"Server":         {"upstream/1.0"},
				"Content-Length": {"12"},
			}
			a, _ := testAdapter()
			a.client.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: up, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			})
			rep, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account("http://127.0.0.1:1"))
			got := tc.get(t, rep, err)
			for _, name := range []string{"Set-Cookie", "Server", "Content-Length"} {
				if _, has := got[name]; has {
					t.Errorf("the result holds %s: %v", name, got)
				}
			}
			if got.Get("X-Debug") != "echo [key redacted]" {
				t.Errorf("X-Debug = %q: the key an upstream echoes in a header is not taken out", got.Get("X-Debug"))
			}
			got.Set("X-Request-Id", "changed")
			got["Retry-After"][0] = "changed"
			if up.Get("X-Request-Id") != "req-1" || up.Get("Retry-After") != "5" {
				t.Errorf("changing the result's header changed the response's: %v", up)
			}
			up.Set("X-Request-Id", "req-2")
			up["Retry-After"][0] = "6"
			if got.Get("X-Request-Id") != "changed" || got.Get("Retry-After") != "changed" {
				t.Errorf("changing the response's header changed the result's: %v", got)
			}
		})
	}
}

func TestFailureFields(t *testing.T) {
	for name, tc := range map[string]struct {
		status           int
		body             string
		typ, code, param string
		category         contract.Category
		wantStatus       int
		raw              bool
	}{
		"OpenAI's own shape, pretty-printed": {400, openAIError, "invalid_request_error", "invalid_value", "temperature", contract.RequestRejected, 400, true},
		"a number for the code":              {400, `{"error":{"message":"x","type":"invalid_request_error","code":1210}}`, "invalid_request_error", "1210", "", contract.RequestRejected, 400, true},
		"null code and param":                {401, `{"error":{"message":"bad","type":"authentication_error","code":null,"param":null}}`, "authentication_error", "", "", contract.SourceDead, 401, true},
		"a param that is an object":          {400, `{"error":{"message":"x","type":"t","param":{"a":1}}}`, "t", "", "", contract.RequestRejected, 400, true},
		"the error is a string":              {400, `{"error":"oops"}`, "", "", "", contract.RequestRejected, 400, true},
		"top-level code and message":         {400, `{"code":"E1","message":"m"}`, "", "E1", "", contract.RequestRejected, 400, true},
		"a rate limit":                       {429, `{"error":{"message":"Rate limit reached","type":"rate_limit_error","code":"rate_limit_exceeded"}}`, "rate_limit_error", "rate_limit_exceeded", "", contract.Transient, 429, true},
		"a server error":                     {500, `{"error":{"message":"boom","type":"server_error"}}`, "server_error", "", "", contract.Transient, 500, true},
		"an HTML page":                       {400, "<html><body>400 Bad Request</body></html>", "", "", "", contract.RequestRejected, 400, false},
		"a line of text":                     {400, "bad request", "", "", "", contract.RequestRejected, 400, false},
		"no body":                            {400, "", "", "", "", contract.RequestRejected, 400, false},
		"an error in a 200":                  {200, `{"error":{"message":"bad field","type":"invalid_request_error","param":"model","code":"bad"}}`, "invalid_request_error", "bad", "model", contract.RequestRejected, 400, true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, tc.status, nil, tc.body), false)
			f := failureOf(t, err)
			if f.Category != tc.category || f.Status != tc.wantStatus {
				t.Errorf("failure %s %d, want %s %d", f.Category, f.Status, tc.category, tc.wantStatus)
			}
			if f.Type != tc.typ || f.Code != tc.code || f.Param != tc.param {
				t.Errorf("type %q code %q param %q, want %q %q %q", f.Type, f.Code, f.Param, tc.typ, tc.code, tc.param)
			}
			if tc.raw {
				if string(f.Raw) != tc.body || f.Protocol != "openai-chat" {
					t.Errorf("Raw %q protocol %q, want the body and openai-chat", f.Raw, f.Protocol)
				}
			} else if f.Raw != nil || f.Protocol != "" {
				t.Errorf("Raw %q protocol %q, want neither", f.Raw, f.Protocol)
			}
		})
	}
}

func TestStreamErrorFields(t *testing.T) {
	content := `{"choices":[{"index":0,"delta":{"content":"ok"}}]}`
	errBody := `{"error":{"message":"slow down","type":"rate_limit_error","code":"rate_limit_exceeded","param":null}}`
	for name, tc := range map[string]struct {
		body             string
		raw              string
		typ, code, param string
		wantStatus       int
	}{
		"an error frame": {sse(content, errBody), errBody, "rate_limit_error", "rate_limit_exceeded", "", 429},

		"an error frame with a type beside the error object": {
			sse(content, `{"type":"error","error":{"type":"server_error","code":"E9","message":"m"}}`),
			`{"type":"error","error":{"type":"server_error","code":"E9","message":"m"}}`, "server_error", "E9", "", 502,
		},
		"a frame with its event name but no error object": {
			"data: " + content + "\n\nevent: error\ndata: {\"message\":\"x\"}\n\n", "", "", "", "", 502,
		},

		"a bare body with a top-level code and message": {
			`{"message":"x","code":429}`, "", "", "429", "", 502,
		},
		"a data frame with a top-level code and message": {
			sse(content, `{"message":"x","code":429}`), "", "", "429", "", 502,
		},
		"a frame of the response.failed shape": {
			sse(content, `{"type":"response.failed","response":{"error":{"type":"server_error","code":"E9","message":"m"}}}`),
			"", "server_error", "E9", "", 502,
		},
		"an empty error object, which the SDK reads as no error": {
			sse(content, `{"error":{}}`), "", "", "", "", 502,
		},

		"a bare body": {
			"{\n  \"error\": {\n    \"message\": \"m\",\n    \"type\": \"invalid_request_error\",\n    \"param\": \"model\"\n  }\n}\n",
			"{\n  \"error\": {\n    \"message\": \"m\",\n    \"type\": \"invalid_request_error\",\n    \"param\": \"model\"\n  }\n}", "invalid_request_error", "", "model", 400,
		},

		"an incomplete frame": {sse(content, `{"choices":[{"index":0,"delta":{"content":"o`), "", "", "", "", 502},
		"an unreadable chunk": {sse(content, `{"choices":[{"index":0,"finish_reason":7}]}`), "", "", "", "", 502},
	} {
		t.Run(name, func(t *testing.T) {
			evs := drain(t, must(openStream(t, streamServer(t, tc.body))))
			last := evs[len(evs)-1]
			if last.Class != contract.EventError {
				t.Fatalf("classes %s, want an error last", classes(evs))
			}
			f := failureOf(t, last.Err)
			if f.Status != tc.wantStatus {
				t.Errorf("status %d, want %d", f.Status, tc.wantStatus)
			}
			if f.Type != tc.typ || f.Code != tc.code || f.Param != tc.param {
				t.Errorf("type %q code %q param %q, want %q %q %q", f.Type, f.Code, f.Param, tc.typ, tc.code, tc.param)
			}
			if tc.raw != "" {
				if string(f.Raw) != tc.raw || f.Protocol != Protocol {
					t.Errorf("Raw %q protocol %q, want %q and %q", f.Raw, f.Protocol, tc.raw, Protocol)
				}
				if bytes.Contains(f.Raw, []byte("data:")) {
					t.Errorf("Raw holds the frame: %q", f.Raw)
				}
			} else if f.Raw != nil || f.Protocol != "" {
				t.Errorf("Raw %q protocol %q, want neither", f.Raw, f.Protocol)
			}
			if f.Header != nil {
				t.Errorf("an error event carries headers: %v", f.Header)
			}
		})
	}
}

func TestKeyEchoedInError(t *testing.T) {
	const (
		key     = "tok-1+a/b=c&d<e"
		keyURL  = `tok-1%2Ba%2Fb%3Dc%26d%3Ce`
		keyJSON = `tok-1+a/b=c\u0026d\u003ce`
	)

	if !strings.Contains(keyJSON, string(rune(92))+"u0026") || !strings.Contains(keyJSON, string(rune(92))+"u003c") {
		t.Fatalf("keyJSON %q is not the JSON-escaped form of the key", keyJSON)
	}
	body := `{"error":{"message":"Incorrect key ` + key + ` at /v1?key=` + keyURL + ` json ` + keyJSON + `","type":"invalid_request_error","param":"` + key + `","code":"c-` + key + `"}}`
	wantRaw := `{"error":{"message":"Incorrect key [key redacted] at /v1?key=[key redacted] json [key redacted]","type":"invalid_request_error","param":"[key redacted]","code":"c-[key redacted]"}}`
	wantMsg := "Incorrect key [key redacted] at /v1?key=[key redacted] json [key redacted]"
	check := func(t *testing.T, f *contract.Failure) {
		t.Helper()
		if string(f.Raw) != wantRaw {
			t.Errorf("Raw\n got %s\nwant %s", f.Raw, wantRaw)
		}
		if f.Message != wantMsg || f.Param != "[key redacted]" || f.Code != "c-[key redacted]" || f.Type != "invalid_request_error" {
			t.Errorf("message %q type %q code %q param %q", f.Message, f.Type, f.Code, f.Param)
		}
		for _, form := range []string{key, keyURL, keyJSON} {
			for what, text := range map[string]string{"Raw": string(f.Raw), "Message": f.Message, "Type": f.Type, "Code": f.Code, "Param": f.Param, "Error()": f.Error()} {
				if strings.Contains(text, form) {
					t.Errorf("%s holds the key as %q", what, form)
				}
			}
		}
	}
	t.Run("an error status", func(t *testing.T) {
		srv := replyServer(t, 400, nil, body)
		a, _ := testAdapter()
		_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), accountKeyed(srv.URL, key))
		check(t, mustFailure(t, err))
	})
	t.Run("an error in a 200", func(t *testing.T) {
		srv := replyServer(t, 200, nil, body)
		a, _ := testAdapter()
		_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), accountKeyed(srv.URL, key))
		check(t, mustFailure(t, err))
	})
	t.Run("an error frame", func(t *testing.T) {
		a, _ := testAdapter()
		rep, err := a.Send(context.Background(), call(true), attempt(`{"model":"m"}`, "m"), accountKeyed(streamServer(t, sse(body)).URL, key))
		if err != nil {
			t.Fatal(err)
		}
		evs := drain(t, contract.CheckStream(rep.Stream))
		if len(evs) != 1 || evs[0].Class != contract.EventError {
			t.Fatalf("classes %s", classes(evs))
		}
		check(t, mustFailure(t, evs[0].Err))
	})
}

func mustFailure(t *testing.T, err error) *contract.Failure {
	t.Helper()
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v (%T) is not a *contract.Failure", err, err)
	}
	if verr := f.Validate(); verr != nil {
		t.Fatalf("failure %v does not validate: %v", f, verr)
	}
	return f
}

func TestOversizedErrorBody(t *testing.T) {
	jsonBody := `{"error":{"message":"` + strings.Repeat("a", httpsend.ErrorBodyMost) + `","type":"server_error"}}`
	for name, body := range map[string]string{
		"JSON, cut":    jsonBody,
		"an HTML page": "<html><body>" + strings.Repeat("a", httpsend.ErrorBodyMost) + "</body></html>",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, 500, nil, body), false)
			f := failureOf(t, err)
			if f.Status != 500 || f.Category != contract.Transient {
				t.Errorf("status %d category %s", f.Status, f.Category)
			}
			if f.Raw != nil || f.Protocol != "" {
				t.Errorf("Raw is %d bytes, protocol %q, want neither", len(f.Raw), f.Protocol)
			}

			if f.Type != "" || f.Code != "" || f.Param != "" {
				t.Errorf("type %q code %q param %q, want none", f.Type, f.Code, f.Param)
			}
		})
	}
}
