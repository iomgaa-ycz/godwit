package typesafe

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const testKey = "not-a-real-key-not-a-real-key"

const (
	okRequest = `{"model":"jev-latest","state":{"message":"今天天气很好，我很开心"},"questions":{"positive":{"type":"noul","instructions":"Does ` + "`message`" + ` express a positive mood?"}}}`
	okAnswer  = `{"model":"jev-1.14.0","answers":{"positive":{"type":"noul","noul":0.98}},"usage":{"input_tokens":292,"output_tokens":20}}`
	bad400    = `{"detail":"Noul question must have criteria or instructions: positive"}`

	bad422 = `{"detail":[{"type":"model_attributes_type","loc":["body","questions","positive","noul","criteria"],"msg":"Input should be a valid dictionary or object to extract fields from","input":"is it positive"}]}`
)

var systemoneMeasures = []contract.Measure{
	{Name: "input_tokens", Unit: contract.UnitToken},
	{Name: "output_tokens", Unit: contract.UnitToken},
}

type tracked struct {
	inner  http.RoundTripper
	opened atomic.Int32
	closed atomic.Int32
}

type trackedBody struct {
	io.ReadCloser
	t    *tracked
	once sync.Once
}

func (b *trackedBody) Close() error {
	b.once.Do(func() { b.t.closed.Add(1) })
	return b.ReadCloser.Close() //nolint:wrapcheck
}

func (t *tracked) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.inner.RoundTrip(r)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	t.opened.Add(1)
	res.Body = &trackedBody{ReadCloser: res.Body, t: t}
	return res, nil
}

func testAdapter(t *testing.T) *adapter {
	t.Helper()
	a := newAdapter()
	tr := &tracked{inner: a.client.Transport}
	a.client.Transport = tr
	t.Cleanup(func() {
		if tr.opened.Load() != tr.closed.Load() {
			t.Errorf("opened %d response bodies, closed %d", tr.opened.Load(), tr.closed.Load())
		}
	})
	return a
}

func settings(t *testing.T, baseURL string) any {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"base_url": baseURL})
	if err != nil {
		t.Fatal(err)
	}
	s, err := (&adapter{}).ParseAccount(raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func account(t *testing.T, baseURL string) contract.UpstreamAccount {
	t.Helper()
	return contract.UpstreamAccount{ID: "a1", Adapter: Name, Credential: contract.NewCredential([]byte(testKey)), Settings: settings(t, baseURL)}
}

func attempt(body, model string) *contract.Attempt {
	return &contract.Attempt{
		CallID: "1", Seq: 1,
		Target:  contract.Target{AccountID: "a1", Adapter: Name, Model: model},
		Request: contract.AttemptRequest{Body: []byte(body), Protocol: Protocol},
	}
}

func call() *contract.Call {
	return &contract.Call{ID: "1", Kind: "systemone", Protocol: Protocol, Model: "jev-latest"}
}

func send(t *testing.T, srv *httptest.Server) (contract.Reply, error) {
	t.Helper()
	return testAdapter(t).Send(context.Background(), call(), attempt(okRequest, "jev-latest"), account(t, srv.URL+"/v1"))
}

func replyServer(t *testing.T, status int, h http.Header, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for k, vs := range h {
			w.Header()[k] = vs
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck,gosec
	}))
	t.Cleanup(srv.Close)
	return srv
}

func failureOf(t *testing.T, err error) *contract.Failure {
	t.Helper()
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v (%T) is not a *contract.Failure", err, err)
	}
	if verr := f.Validate(); verr != nil {
		t.Fatalf("failure %v does not validate: %v", f, verr)
	}
	if strings.Contains(f.Error(), testKey) || strings.Contains(f.Message, testKey) {
		t.Fatalf("failure text holds the key")
	}

	for name, v := range map[string]string{"Raw": string(f.Raw), "Type": f.Type, "Code": f.Code, "Param": f.Param, "Header": fmt.Sprint(f.Header)} {
		if strings.Contains(v, testKey) {
			t.Fatalf("failure %s holds the key", name)
		}
	}
	return f
}

type captured struct {
	path, auth, ctype string
	body              []byte
}

func TestSendRequest(t *testing.T) {
	got := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the request: %v", err)
		}
		got <- captured{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), b}
		io.WriteString(w, okAnswer) //nolint:errcheck,gosec
	}))
	t.Cleanup(srv.Close)

	body := `{"state":{"message":"<b>&好"}, "model" : "jev-latest","questions":{},"extra":[1, 2]}`
	for name, tc := range map[string]struct{ base, model, want string }{
		"same model, base without /": {srv.URL + "/v1", "jev-latest", body},
		"same model, base with /":    {srv.URL + "/v1/", "jev-latest", body},
		"other model":                {srv.URL + "/v1", "jev-preview", `{"state":{"message":"<b>&好"}, "model" : "jev-preview","questions":{},"extra":[1, 2]}`},
	} {
		t.Run(name, func(t *testing.T) {
			a := testAdapter(t)
			if _, err := a.Send(context.Background(), call(), attempt(body, tc.model), account(t, tc.base)); err != nil {
				t.Fatalf("Send: %v", err)
			}
			c := <-got
			if c.path != "/v1/systemone" {
				t.Errorf("path %q, want /v1/systemone", c.path)
			}
			if c.auth != "Bearer "+testKey {
				t.Errorf("Authorization header is not the account's key")
			}
			if c.ctype != "application/json" {
				t.Errorf("Content-Type %q", c.ctype)
			}
			if string(c.body) != tc.want {
				t.Errorf("body\n got %s\nwant %s", c.body, tc.want)
			}
		})
	}
}

func TestParseAccount(t *testing.T) {
	a := newAdapter()
	for name, raw := range map[string]string{
		"no settings":    ``,
		"null":           `null`,
		"no base_url":    `{}`,
		"not an address": `{"base_url":"api.typesafe.ai/v1"}`,
		"unknown field":  `{"base_url":"http://127.0.0.1:1/v1","region":"eu"}`,
		"trailing data":  `{"base_url":"http://127.0.0.1:1/v1"} {}`,
		"wrong type":     `{"base_url":["http://127.0.0.1:1/v1"]}`,
		"user info":      `{"base_url":"http://user:` + testKey + `@127.0.0.1:1/v1"}`,
		"a query":        `{"base_url":"http://127.0.0.1:1/v1?k=` + testKey + `"}`,
		"a fragment":     `{"base_url":"http://127.0.0.1:1/v1#` + testKey + `"}`,

		"key in an unknown field": `{"base_url":"http://127.0.0.1:1/v1","token":"` + testKey + `"}`,
		"key as the address":      `{"base_url":"` + testKey + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := a.ParseAccount(json.RawMessage(raw))
			if err == nil {
				t.Fatalf("ParseAccount(%q) = %v, want an error", raw, got)
			}
			if got != nil {
				t.Errorf("ParseAccount gave %v with an error", got)
			}
			if !strings.HasPrefix(err.Error(), ID+": ") {
				t.Errorf("error %q does not say which plugin", err)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("error text holds the key")
			}
		})
	}
	got, err := a.ParseAccount(json.RawMessage(`{"base_url":"https://api.typesafe.ai/v1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := (httpsend.Settings{BaseURL: "https://api.typesafe.ai/v1"}); got != want {
		t.Errorf("ParseAccount = %#v, want %#v", got, want)
	}
}

func TestSendBadAccount(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		io.WriteString(w, okAnswer) //nolint:errcheck,gosec
	}))
	t.Cleanup(srv.Close)
	key := contract.NewCredential([]byte(testKey))
	for name, acc := range map[string]contract.UpstreamAccount{
		"empty key":            {ID: "a1", Adapter: Name, Settings: settings(t, srv.URL+"/v1")},
		"empty key bytes":      {ID: "a1", Adapter: Name, Credential: contract.NewCredential(nil), Settings: settings(t, srv.URL+"/v1")},
		"no settings":          {ID: "a1", Adapter: Name, Credential: key},
		"raw JSON settings":    {ID: "a1", Adapter: Name, Credential: key, Settings: json.RawMessage(`{"base_url":"` + srv.URL + `/v1"}`)},
		"settings by pointer":  {ID: "a1", Adapter: Name, Credential: key, Settings: &httpsend.Settings{BaseURL: srv.URL + "/v1"}},
		"settings of another":  {ID: "a1", Adapter: Name, Credential: key, Settings: map[string]string{"base_url": srv.URL + "/v1"}},
		"settings that are it": {ID: "a1", Adapter: Name, Credential: key, Settings: srv.URL + "/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := testAdapter(t).Send(context.Background(), call(), attempt(okRequest, "jev-latest"), acc)
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Fatalf("error %v (%T), want an internal error", err, err)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Fatalf("error holds the key")
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the upstream got %d requests, want 0", n)
	}
}

func TestSendSuccess(t *testing.T) {
	rep, err := send(t, replyServer(t, http.StatusOK, nil, okAnswer))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	r := rep.Result
	if r == nil || rep.Stream != nil {
		t.Fatalf("Send gave %+v, want a result", rep)
	}
	if string(r.Raw) != okAnswer {
		t.Errorf("Raw %s, want the upstream's bytes", r.Raw)
	}
	p, ok := r.Payload.([]byte)
	if !ok || string(p) != okAnswer {
		t.Errorf("Payload %#v, want the upstream's bytes", r.Payload)
	}
	if r.Protocol != "typesafe-systemone" || r.FinishReason != "" || r.Quota != nil {
		t.Errorf("Protocol %q, FinishReason %q, Quota %v", r.Protocol, r.FinishReason, r.Quota)
	}
	want := contract.Usage{
		"input_tokens":  {Value: 292, Source: contract.SourceMeasured},
		"output_tokens": {Value: 20, Source: contract.SourceMeasured},
	}
	if len(r.Usage) != 2 || r.Usage["input_tokens"] != want["input_tokens"] || r.Usage["output_tokens"] != want["output_tokens"] {
		t.Errorf("Usage %v, want %v", r.Usage, want)
	}
	if err := contract.ValidateUsage(systemoneMeasures, r.Usage); err != nil {
		t.Errorf("ValidateUsage: %v", err)
	}
}

func TestSendUsage(t *testing.T) {
	t.Run("no usage", func(t *testing.T) {
		rep, err := send(t, replyServer(t, http.StatusOK, nil, `{"model":"jev-1.14.0","answers":{"positive":{"type":"noul","noul":0.98}}}`))
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		if rep.Result.Usage != nil {
			t.Errorf("Usage %v, want none", rep.Result.Usage)
		}
	})
	for name, tc := range map[string]struct {
		usage string
		want  contract.Usage
	}{
		"input not finite": {`{"input_tokens":1e999,"output_tokens":20}`, contract.Usage{"output_tokens": {Value: 20, Source: contract.SourceMeasured}}},

		"input negative": {`{"input_tokens":-5,"output_tokens":20}`, contract.Usage{
			"input_tokens":  {Value: 0, Source: contract.SourceMeasured},
			"output_tokens": {Value: 20, Source: contract.SourceMeasured},
		}},
		"neither a number": {`{"input_tokens":"292","output_tokens":null}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			rep, err := send(t, replyServer(t, http.StatusOK, nil, `{"model":"jev-1.14.0","answers":{},"usage":`+tc.usage+`}`))
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			u := rep.Result.Usage
			if (u == nil) != (tc.want == nil) || len(u) != len(tc.want) {
				t.Fatalf("Usage %v, want %v", u, tc.want)
			}
			for k, q := range tc.want {
				if u[k] != q {
					t.Errorf("Usage[%s] %v, want %v", k, u[k], q)
				}
			}
			if err := contract.ValidateUsage(systemoneMeasures, u); err != nil {
				t.Errorf("ValidateUsage: %v", err)
			}
		})
	}
	t.Run("input not a number", func(t *testing.T) {
		rep, err := send(t, replyServer(t, http.StatusOK, nil, `{"model":"jev-1.14.0","answers":{},"usage":{"input_tokens":"292","output_tokens":20}}`))
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		u := rep.Result.Usage
		if _, has := u["input_tokens"]; has || len(u) != 1 || u["output_tokens"] != (contract.Quantity{Value: 20, Source: contract.SourceMeasured}) {
			t.Errorf("Usage %v, want output_tokens 20 alone", u)
		}
		if err := contract.ValidateUsage(systemoneMeasures, u); err != nil {
			t.Errorf("ValidateUsage: %v", err)
		}
	})
}

func TestSendBadAnswer(t *testing.T) {
	check := func(t *testing.T, rep contract.Reply, err error) {
		t.Helper()
		if rep.Result != nil {
			t.Fatalf("a result was handed on: %d bytes", len(rep.Result.Raw))
		}
		f := failureOf(t, err)
		if f.Category != contract.Transient || f.Status != http.StatusBadGateway {
			t.Errorf("got %s %d, want transient 502", f.Category, f.Status)
		}
	}
	t.Run("over the limit", func(t *testing.T) {
		big := `"` + strings.Repeat("a", httpsend.ReplyBodyMost-1) + `"`
		rep, err := send(t, replyServer(t, http.StatusOK, nil, big))
		check(t, rep, err)
	})
	t.Run("not JSON", func(t *testing.T) {
		rep, err := send(t, replyServer(t, http.StatusOK, nil, `{"model":"jev-1.14.0","answers":`))
		check(t, rep, err)
	})
	t.Run("cut off", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			defer func() {
				if err := conn.Close(); err != nil {
					t.Errorf("close: %v", err)
				}
			}()

			writeRaw(t, buf, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n"+okAnswer[:40])
		}))
		t.Cleanup(srv.Close)
		rep, err := send(t, srv)
		check(t, rep, err)
	})
}

func writeRaw(t *testing.T, buf *bufio.ReadWriter, s string) {
	t.Helper()
	if _, err := buf.WriteString(s); err != nil {
		t.Errorf("write: %v", err)
	}
	if err := buf.Flush(); err != nil {
		t.Errorf("flush: %v", err)
	}
}

func TestSendFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status     int
		h          http.Header
		body       string
		category   contract.Category
		wantStatus int
		message    string
		pushback   bool
		retryAfter time.Duration
	}{
		"recorded 400": {
			status: 400, body: bad400,
			category: contract.RequestRejected, wantStatus: 400,
			message: "Noul question must have criteria or instructions: positive",
		},
		"recorded 422": {
			status: 422, body: bad422,
			category: contract.RequestRejected, wantStatus: 422,
			message: "questions.positive.noul.criteria: Input should be a valid dictionary or object to extract fields from",
		},

		"401": {
			status: 401, body: `{"detail":"Invalid API key"}`,
			category: contract.SourceDead, wantStatus: 401, message: "Invalid API key",
		},
		"429 too many requests": {
			status: 429, h: http.Header{"Retry-After": {"3"}}, body: `{"detail":"Too Many Requests"}`,
			category: contract.Transient, wantStatus: 429, message: "Too Many Requests",
			pushback: true, retryAfter: 3 * time.Second,
		},
		"529": {
			status: 529, body: `{"detail":{"error_type":"overloaded_error","message":"Overloaded"}}`,
			category: contract.Transient, wantStatus: 529, message: "Overloaded",
		},
		"500": {
			status: 500, body: `{"detail":"Internal Server Error"}`,
			category: contract.Transient, wantStatus: 500, message: "Internal Server Error",
		},
		"403 unapproved channel": {
			status: 403, body: `{"detail":"Illegal API invocation from an unapproved channel"}`,
			category: contract.RequestRejected, wantStatus: 403,
			message: "Illegal API invocation from an unapproved channel",
		},
		"302": {
			status: 302, body: `{}`,
			category: contract.Transient, wantStatus: 302, message: "Found",
		},

		"400 question named credit_risk": {
			status: 400, body: `{"detail":"Noul question must have criteria or instructions: credit_risk"}`,
			category: contract.RequestRejected, wantStatus: 400,
			message: "Noul question must have criteria or instructions: credit_risk",
		},
		"400 question named quota_check": {
			status: 400, body: `{"detail":"Noul question must have criteria or instructions: quota_check"}`,
			category: contract.RequestRejected, wantStatus: 400,
			message: "Noul question must have criteria or instructions: quota_check",
		},
		"400 question named billing_issue": {
			status: 400, body: `{"detail":"Noul question must have criteria or instructions: billing_issue"}`,
			category: contract.RequestRejected, wantStatus: 400,
			message: "Noul question must have criteria or instructions: billing_issue",
		},
		"400 question named model_invalid": {
			status: 400, body: `{"detail":"Noul question must have criteria or instructions: model_invalid"}`,
			category: contract.RequestRejected, wantStatus: 400,
			message: "Noul question must have criteria or instructions: model_invalid",
		},
		"422 question named is_invalid_claim": {
			status: 422, body: `{"detail":[{"type":"model_attributes_type","loc":["body","questions","is_invalid_claim","noul","criteria"],"msg":"Input should be a valid dictionary or object to extract fields from","input":"is it positive"}]}`,
			category: contract.RequestRejected, wantStatus: 422,
			message: "questions.is_invalid_claim.noul.criteria: Input should be a valid dictionary or object to extract fields from",
		},

		"422 echoing choice options": {
			status: 422, body: `{"detail":[{"type":"model_attributes_type","loc":["body","questions","category","choice","criteria"],"msg":"Input should be a valid dictionary or object to extract fields from","input":["billing","bug","other"]}]}`,
			category: contract.RequestRejected, wantStatus: 422,
			message: "questions.category.choice.criteria: Input should be a valid dictionary or object to extract fields from",
		},
		"422 missing questions": {
			status: 422, body: `{"detail":[{"type":"missing","loc":["body","questions"],"msg":"Field required","input":{"model":"jev-latest","state":{"message":"unknown sender"}}}]}`,
			category: contract.RequestRejected, wantStatus: 422,
			message: "questions: Field required",
		},

		"413 image over the limit": {
			status: 413, body: `{"detail":"Image exceeds the size limit"}`,
			category: contract.RequestRejected, wantStatus: 413,
			message: "Image exceeds the size limit",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, tc.status, tc.h, tc.body))
			f := failureOf(t, err)
			if f.Category != tc.category || f.Status != tc.wantStatus {
				t.Errorf("got %s %d, want %s %d", f.Category, f.Status, tc.category, tc.wantStatus)
			}
			if f.Message != tc.message {
				t.Errorf("Message %q, want %q", f.Message, tc.message)
			}
			if f.Pushback != tc.pushback || f.RetryAfter != tc.retryAfter {
				t.Errorf("Pushback %v RetryAfter %v, want %v %v", f.Pushback, f.RetryAfter, tc.pushback, tc.retryAfter)
			}
			if f.Cooldown != nil {
				t.Errorf("cooldown advice %+v, want none", f.Cooldown)
			}
			if f.Usage != nil {
				t.Errorf("Usage %v, want none", f.Usage)
			}
		})
	}

	t.Run("Bifrost 429 quota", func(t *testing.T) {
		start := time.Now()
		_, err := send(t, replyServer(t, 429, http.Header{"Retry-After": {"7"}, "Retry-After-Ms": {"7000"}},
			`{"detail":{"error_type":"quota_exceeded","message":"Daily evaluation limit reached"},"billing":{"charged":false}}`))
		end := time.Now()
		f := failureOf(t, err)
		if f.Category != contract.SourceDead || f.Status != 429 || f.Message != "Daily evaluation limit reached" {
			t.Errorf("got %s %d %q, want source_dead 429 with TypeSafe's message", f.Category, f.Status, f.Message)
		}
		c := f.Cooldown
		if c == nil || c.Scope != contract.CooldownAccount {
			t.Fatalf("cooldown %+v, want the account's", c)
		}
		if c.Until.Before(start.Add(7*time.Second)) || c.Until.After(end.Add(7*time.Second)) {
			t.Errorf("cooldown until %v, want 7 s after the reply (%v to %v)", c.Until, start, end)
		}
	})
}

func TestSendFailureUsage(t *testing.T) {
	_, err := send(t, replyServer(t, http.StatusTooManyRequests, nil, `{"model":"jev","usage":{"input_tokens":120,"output_tokens":2}}`))
	f := failureOf(t, err)
	want := contract.Usage{
		"input_tokens":  {Value: 120, Source: contract.SourceMeasured},
		"output_tokens": {Value: 2, Source: contract.SourceMeasured},
	}
	if len(f.Usage) != 2 || f.Usage["input_tokens"] != want["input_tokens"] || f.Usage["output_tokens"] != want["output_tokens"] {
		t.Errorf("Usage %v, want %v", f.Usage, want)
	}
	if err := contract.ValidateUsage(systemoneMeasures, f.Usage); err != nil {
		t.Errorf("ValidateUsage: %v", err)
	}
}

func TestFailureMessage(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"top-level message":      {`{"message":"top","error":{"message":"inner"},"detail":"detail"}`, "top"},
		"error.message":          {`{"error":{"message":"inner"},"detail":"detail"}`, "inner"},
		"detail string":          {`{"detail":"the detail"}`, "the detail"},
		"detail object":          {`{"detail":{"error_type":"invalid_request_error","message":"from the object"}}`, "from the object"},
		"detail array":           {`{"detail":[{"loc":["body","state"],"msg":"field required"},{"loc":[],"msg":"no path"},{"loc":["body",3,"q"],"msg":"numbers dropped"},{"msg":"no loc"},{"loc":["x"]},"not an object"]}`, "state: field required; no path; q: numbers dropped; no loc"},
		"errors array":           {`{"success":false,"errors":[{"code":5006,"message":"first"},{"code":1},{"message":"second"}]}`, "first; second"},
		"none, status text":      {`{"detail":null}`, "Bad Request"},
		"not JSON, status text":  {`<html>bad</html>`, "Bad Request"},
		"wrong types fall back":  {`{"message":5,"error":"text","detail":{"message":7}}`, "Bad Request"},
		"key echoed is redacted": {`{"detail":"Invalid key ` + testKey + `"}`, "Invalid key [key redacted]"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, http.StatusBadRequest, nil, tc.body))
			f := failureOf(t, err)
			if f.Message != tc.want {
				t.Errorf("Message %q, want %q", f.Message, tc.want)
			}
		})
	}

	t.Run("529 with nothing", func(t *testing.T) {
		_, err := send(t, replyServer(t, 529, nil, `{}`))
		if f := failureOf(t, err); f.Message != "upstream status 529" {
			t.Errorf("Message %q, want %q", f.Message, "upstream status 529")
		}
	})
}

func TestSendConnectionFails(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := testAdapter(t).Send(context.Background(), call(), attempt(okRequest, "jev-latest"), account(t, url+"/v1"))
	f := failureOf(t, err)
	if f.Category != contract.Transient || f.Pushback || f.Cooldown != nil {
		t.Errorf("got %+v, want a plain transient failure", f)
	}
	if f.Err == nil || strings.Contains(f.Err.Error(), testKey) {
		t.Errorf("underlying error %v missing or holds the key", f.Err)
	}
}

func TestSendCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	srv := replyServer(t, http.StatusOK, nil, okAnswer)
	_, err := testAdapter(t).Send(ctx, call(), attempt(okRequest, "jev-latest"), account(t, srv.URL+"/v1"))
	var f *contract.Failure
	if errors.As(err, &f) || !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want the context's", err)
	}
}

func TestSendInternal(t *testing.T) {
	srv := replyServer(t, http.StatusOK, nil, okAnswer)
	streamed := call()
	streamed.Stream = true
	for name, tc := range map[string]struct {
		call *contract.Call
		body string
	}{
		"streamed":      {streamed, okRequest},
		"body not JSON": {call(), `{"model":`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := testAdapter(t).Send(context.Background(), tc.call, attempt(tc.body, "jev-latest"), account(t, srv.URL+"/v1"))
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Errorf("error %v (%T), want an internal error", err, err)
			}
		})
	}
}

func TestCheckConfig(t *testing.T) {
	for _, ok := range []string{"", "null", "{}", " {} "} {
		if err := checkConfig(json.RawMessage(ok)); err != nil {
			t.Errorf("config %q: %v", ok, err)
		}
	}
	for _, bad := range []string{`{"x":1}`, `[]`, `{} {}`} {
		if err := checkConfig(json.RawMessage(bad)); err == nil {
			t.Errorf("config %q accepted", bad)
		}
	}
}

func TestParseAccountRejectsUserAgent(t *testing.T) {
	a := newAdapter()
	for name, raw := range map[string]string{
		"a string":   `{"base_url":"https://api.typesafe.ai/v1","user_agent":"local-agent/1"}`,
		"null":       `{"base_url":"https://api.typesafe.ai/v1","user_agent":null}`,
		"empty":      `{"base_url":"https://api.typesafe.ai/v1","user_agent":""}`,
		"a number":   `{"base_url":"https://api.typesafe.ai/v1","user_agent":7}`,
		"other case": `{"base_url":"https://api.typesafe.ai/v1","User_Agent":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := a.ParseAccount(json.RawMessage(raw))
			if err == nil {
				t.Fatalf("ParseAccount(%q) = %v, want an error", raw, got)
			}
			if got != nil {
				t.Errorf("ParseAccount gave %v with an error", got)
			}
			if !strings.HasPrefix(err.Error(), ID+": ") {
				t.Errorf("error %q does not say which plugin", err)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("error text holds the key")
			}
		})
	}
	got, err := a.ParseAccount(json.RawMessage(`{"base_url":"https://api.typesafe.ai/v1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := (httpsend.Settings{BaseURL: "https://api.typesafe.ai/v1"}); got != want {
		t.Errorf("ParseAccount = %#v, want %#v", got, want)
	}
}
