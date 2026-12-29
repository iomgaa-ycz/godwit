package typesafesystemone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const liveRequest = `{"model":"jev-latest","state":{"message":"今天天气很好，我很开心"},"questions":{"positive":{"type":"noul","instructions":"Does ` + "`message`" + ` express a positive mood?"}}}`

const liveAnswer = `{"model":"jev-1.14.0","answers":{"positive":{"type":"noul","noul":0.98}},"usage":{"input_tokens":292,"output_tokens":20}}`

func newRequest(t *testing.T, target string, body io.Reader, h map[string]string) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, target, body)
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return r
}

func asReject(t *testing.T, err error) *contract.Reject {
	t.Helper()
	var rej *contract.Reject
	if !errors.As(err, &rej) {
		t.Fatalf("error %v is not a *contract.Reject", err)
	}
	return rej
}

func keysOf(env contract.Envelope) []string {
	var out []string
	for _, k := range env.Keys {
		out = append(out, string(k.Reveal()))
	}
	return out
}

func TestReceiveKeyPlaces(t *testing.T) {
	cases := []struct {
		name   string
		target string
		h      map[string]string
	}{
		{"authorization bearer", Path, map[string]string{"Authorization": "Bearer k-auth"}},
		{"x-api-key", Path, map[string]string{"x-api-key": "k-auth"}},
		{"x-goog-api-key", Path, map[string]string{"x-goog-api-key": "k-auth"}},
		{"url key", Path + "?key=k-auth", nil},
		{"x-godwit-key", Path, map[string]string{contract.HeaderKey: "k-auth"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, err := ingress{}.Receive(context.Background(), newRequest(t, c.target, strings.NewReader(liveRequest), c.h))
			if err != nil {
				t.Fatalf("Receive: %v", err)
			}
			if got := keysOf(env); !reflect.DeepEqual(got, []string{"k-auth"}) {
				t.Errorf("keys %q, want the one sent", got)
			}
			if env.Kind != Kind || string(env.Body) != liveRequest {
				t.Errorf("envelope kind %q, body %d bytes", env.Kind, len(env.Body))
			}
			if !env.UpstreamKey.IsZero() {
				t.Error("an upstream key is set without the BYOK flag")
			}
		})
	}
}

func TestReceiveKeyOrderAndNone(t *testing.T) {
	r := newRequest(t, Path+"?key=k4", strings.NewReader(`{}`), map[string]string{
		"Authorization": "Bearer k1", "x-api-key": "k2", "x-goog-api-key": "k3", contract.HeaderKey: "k0",
	})
	env, err := ingress{}.Receive(context.Background(), r)
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got := keysOf(env); !reflect.DeepEqual(got, []string{"k0", "k1", "k2", "k3", "k4"}) {
		t.Errorf("keys %q, want them all in order", got)
	}
	if env.PeerIP != netip.MustParseAddr("192.0.2.1") {
		t.Errorf("peer %v, want the address of the connection", env.PeerIP)
	}
	for name, h := range map[string]map[string]string{
		"bare bearer": {"Authorization": "Bearer"},
		"nothing":     nil,
	} {
		env, err := ingress{}.Receive(context.Background(), newRequest(t, Path, strings.NewReader(`{}`), h))
		if err != nil {
			t.Fatalf("%s: Receive: %v", name, err)
		}
		if len(env.Keys) != 0 {
			t.Errorf("%s: a key is set", name)
		}
	}
}

func TestReceiveHeader(t *testing.T) {
	h := map[string]string{
		"Authorization":    "Bearer k-auth",
		"X-Api-Key":        "k-api",
		contract.HeaderKey: "k-godwit",
		"X-Session-Id":     "s-1",
		"X-Godwit-Project": "p1",
		"Content-Type":     "application/json",
	}
	env, err := ingress{}.Receive(context.Background(), newRequest(t, Path, strings.NewReader(`{}`), h))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	for _, gone := range []string{"Authorization", "X-Api-Key", contract.HeaderKey} {
		if _, has := env.Header[http.CanonicalHeaderKey(gone)]; has {
			t.Errorf("the envelope's header has %s", gone)
		}
	}
	for name, want := range map[string]string{"X-Session-Id": "s-1", contract.HeaderProject: "p1", "Content-Type": "application/json"} {
		if got := env.Header.Get(name); got != want {
			t.Errorf("header %s is %q, want %q", name, got, want)
		}
	}
}

func TestReceiveDirectKey(t *testing.T) {
	env, err := ingress{}.Receive(context.Background(), newRequest(t, Path, strings.NewReader(`{}`), map[string]string{
		contract.HeaderDirectKey: "true", contract.HeaderKey: "k-godwit", "x-api-key": "up-1",
	}))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got := keysOf(env); !reflect.DeepEqual(got, []string{"k-godwit"}) || string(env.UpstreamKey.Reveal()) != "up-1" {
		t.Errorf("keys %q, upstream key set %v", got, !env.UpstreamKey.IsZero())
	}
	_, err = ingress{}.Receive(context.Background(), newRequest(t, Path, strings.NewReader(`{}`), map[string]string{
		contract.HeaderDirectKey: "yes", "x-api-key": "up-1",
	}))
	if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rej.Status)
	}
}

func TestReceiveControls(t *testing.T) {
	_, err := ingress{}.Receive(context.Background(), newRequest(t, Path, strings.NewReader(`{}`), map[string]string{contract.HeaderDeadline: "soon"}))
	if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rej.Status)
	}
	env, err := ingress{}.Receive(context.Background(), newRequest(t, Path, strings.NewReader(`{}`), map[string]string{contract.HeaderDeadline: "0.2"}))
	if err != nil || env.Controls.Deadline != 200*time.Millisecond {
		t.Errorf("controls %+v, err %v", env.Controls, err)
	}
}

type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Helper()
	b.t.Fatal("Receive read the body of a request that its headers refuse")
	return 0, io.EOF
}

func (unreadBody) Close() error { return nil }

func TestReceiveRefusesBeforeReadingTheBody(t *testing.T) {
	for name, h := range map[string]map[string]string{
		"BYOK flag yes":    {contract.HeaderDirectKey: "yes", "x-api-key": "up-1"},
		"BYOK, no key":     {contract.HeaderDirectKey: "true"},
		"bad control":      {contract.HeaderDeadline: "soon"},
		"bad cache bypass": {contract.HeaderCacheBypass: "maybe"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRequest(t, Path, strings.NewReader(``), h)
			r.Body, r.ContentLength = unreadBody{t}, -1
			_, err := ingress{}.Receive(context.Background(), r)
			if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
				t.Errorf("status %d, want 400", rej.Status)
			}
		})
	}
}

func TestReceiveBodyLimit(t *testing.T) {
	const mib16 = 16 * 1024 * 1024
	at := bytes.Repeat([]byte("a"), mib16)
	over := bytes.Repeat([]byte("a"), mib16+1)
	for _, declared := range []bool{true, false} {
		req := func(b []byte) *http.Request {
			r := newRequest(t, Path, bytes.NewReader(b), nil)
			if !declared {
				r.ContentLength = -1
			}
			return r
		}
		env, err := ingress{}.Receive(context.Background(), req(at))
		if err != nil {
			t.Fatalf("declared %v: a body of exactly 16 MiB: %v", declared, err)
		}
		if len(env.Body) != mib16 {
			t.Errorf("declared %v: read %d bytes", declared, len(env.Body))
		}
		r := req(over)
		if declared && r.ContentLength != mib16+1 {
			t.Fatalf("Content-Length %d, want it declared", r.ContentLength)
		}
		_, err = ingress{}.Receive(context.Background(), r)
		if rej := asReject(t, err); rej.Status != http.StatusRequestEntityTooLarge {
			t.Errorf("declared %v: status %d, want 413", declared, rej.Status)
		}
	}
}

func TestDecode(t *testing.T) {
	for _, body := range []string{
		liveRequest,
		`{ "unknown" : [1, {"x": null}],"model":"jev-latest" ,"questions":{} }`,
	} {
		d, err := ingress{}.Decode(context.Background(), nil, []byte(body))
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		ir, ok := d.IR.([]byte)
		if d.Model != "jev-latest" || d.Stream || d.Session != "" || !ok || string(ir) != body {
			t.Errorf("decoded %+v", d)
		}
	}
}

func TestDecodeRefuses(t *testing.T) {
	for _, body := range []string{
		`not json`,
		`[{"model":"jev-latest"}]`,
		`{"model":7}`,
		`{"state":{}}`,
		`{"model":""}`,
	} {
		_, err := ingress{}.Decode(context.Background(), nil, []byte(body))
		rej := asReject(t, err)
		if rej.Status != http.StatusBadRequest || !strings.HasPrefix(rej.Message, "not a System One request") {
			t.Errorf("%s: refused %d %q", body, rej.Status, rej.Message)
		}
		if rej.Validate() != nil {
			t.Errorf("%s: %v", body, rej.Validate())
		}
	}
}

func TestEncode(t *testing.T) {
	ir := []byte(liveRequest)
	b, err := ingress{}.Encode(context.Background(), nil, ir)
	if err != nil || string(b) != liveRequest {
		t.Fatalf("Encode: %q, %v", b, err)
	}
	b[0] = 'X'
	if ir[0] != '{' {
		t.Error("Encode returned the IR's own bytes, not a copy")
	}
	for _, other := range []any{liveRequest, nil, json.RawMessage(liveRequest)} {
		if _, err := (ingress{}).Encode(context.Background(), nil, other); err == nil {
			t.Errorf("an IR of %T was taken", other)
		}
	}
}

func TestWriteResult(t *testing.T) {
	w := httptest.NewRecorder()
	raw := []byte(liveAnswer)
	if err := (ingress{}).WriteResult(context.Background(), w, nil, &contract.Result{Raw: raw, Protocol: Protocol, Payload: raw}); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || w.Body.String() != liveAnswer || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("wrote %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	for _, res := range []*contract.Result{
		{Raw: raw, Protocol: "openai-chat", Payload: raw},
		{Raw: raw, Payload: raw},
		{Protocol: Protocol, Payload: raw},
		nil,
	} {
		if err := (ingress{}).WriteResult(context.Background(), httptest.NewRecorder(), nil, res); err == nil {
			t.Errorf("result %+v was written", res)
		}
	}
}

func TestWriteResultKeepsTheUpstreamsModel(t *testing.T) {
	const asked = `{"model":"jev-latest","answers":{"positive":{"type":"noul","noul":0.98}},"usage":{"input_tokens":292,"output_tokens":20}}`
	cases := []struct {
		name, upstream, want string
		call                 *contract.Call
	}{
		{"the version that answered is preserved", liveAnswer, liveAnswer, &contract.Call{Model: "jev-latest"}},
		{"the same name is left", asked, asked, &contract.Call{Model: "jev-latest"}},
		{"an answer with no model is left", `{"answers":{}}`, `{"answers":{}}`, &contract.Call{Model: "jev-latest"}},
		{"with no call the answer is the upstream's", liveAnswer, liveAnswer, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := (ingress{}).WriteResult(context.Background(), w, c.call, &contract.Result{Raw: []byte(c.upstream), Protocol: Protocol}); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusOK || w.Body.String() != c.want {
				t.Errorf("wrote %d %q, want 200 and %q", w.Code, w.Body.String(), c.want)
			}
		})
	}
}

type strictNative struct {
	Detail struct {
		ErrorType string `json:"error_type"`
		Code      string `json:"code,omitempty"`
		Message   string `json:"message"`
	} `json:"detail"`
}

func decodeStrict(t *testing.T, b []byte) strictNative {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var e strictNative
	if err := dec.Decode(&e); err != nil {
		t.Fatalf("body %q does not decode strictly: %v", b, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Fatalf("body %q has data after its JSON value", b)
	}
	return e
}

func TestWriteOutcome(t *testing.T) {
	cases := []struct {
		name       string
		o          contract.Outcome
		status     int
		typ, msg   string
		retryAfter string
	}{
		{"refused 400", contract.Outcome{Kind: contract.OutcomeRefused, Status: 400, Message: "not a System One request"}, 400, "invalid_request_error", "not a System One request", ""},
		{"refused 413", contract.Outcome{Kind: contract.OutcomeRefused, Status: 413, Message: "too large"}, 413, "invalid_request_error", "too large", ""},
		{"deadline", contract.Outcome{Kind: contract.OutcomeDeadline}, 504, "request_timed_out", "call deadline exceeded", ""},
		{"request_rejected 400", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: "Noul question must have criteria or instructions: positive"}, 400, "invalid_request_error", "Noul question must have criteria or instructions: positive", ""},
		{"request_rejected 413", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 413, Message: "big"}, 413, "invalid_request_error", "big", ""},
		{"request_rejected 422", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 422, Message: "shape"}, 422, "invalid_request_error", "shape", ""},
		{"request_rejected no status", contract.Outcome{Kind: contract.OutcomeRequestRejected}, 400, "invalid_request_error", "Bad Request", ""},
		{"request_rejected 502", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 502, Message: "response protection is unavailable"}, 502, "api_error", "response protection is unavailable", ""},
		{"request_rejected 403", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 403, Message: "unapproved"}, 403, "api_error", "unapproved", ""},
		{"refused 401", contract.Outcome{Kind: contract.OutcomeRefused, Status: 401, Message: "unknown key"}, 401, "api_error", "unknown key", ""},
		{"refused no status", contract.Outcome{Kind: contract.OutcomeRefused}, 403, "api_error", "Forbidden", ""},
		{"result_invalid", contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: `typesafe returned no answer for question "positive"`}, 422, "api_error", `typesafe returned no answer for question "positive"`, ""},
		{"exhausted", contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 1200 * time.Millisecond}, 503, "api_error", "no account can serve this model now", "2"},
		{"exhausted 1800s", contract.Outcome{Kind: contract.OutcomeExhausted, RetryAfter: 1800 * time.Second}, 503, "api_error", "Service Unavailable", "1800"},
		{"stalled", contract.Outcome{Kind: contract.OutcomeStalled, Message: "no progress"}, 503, "api_error", "no progress", ""},
		{"internal", contract.Outcome{Kind: contract.OutcomeInternal}, 500, "api_error", "internal error", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := (ingress{}).WriteOutcome(context.Background(), w, c.o); err != nil {
				t.Fatal(err)
			}
			e := decodeStrict(t, w.Body.Bytes())
			if w.Code != c.status || e.Detail.ErrorType != c.typ || e.Detail.Message != c.msg {
				t.Errorf("wrote %d %+v, want %d %s %q", w.Code, e.Detail, c.status, c.typ, c.msg)
			}
			if got := w.Header().Get("Retry-After"); got != c.retryAfter {
				t.Errorf("Retry-After %q, want %q", got, c.retryAfter)
			}
			if w.Header().Get("Content-Type") != "application/json" {
				t.Errorf("content type %q", w.Header().Get("Content-Type"))
			}
		})
	}
}

func TestWriteOutcome422ByKind(t *testing.T) {
	typeOf := func(k contract.OutcomeKind) (int, string) {
		w := httptest.NewRecorder()
		if err := (ingress{}).WriteOutcome(context.Background(), w, contract.Outcome{Kind: k, Status: 422, Message: "m"}); err != nil {
			t.Fatal(err)
		}
		return w.Code, decodeStrict(t, w.Body.Bytes()).Detail.ErrorType
	}
	if code, typ := typeOf(contract.OutcomeRequestRejected); code != 422 || typ != "invalid_request_error" {
		t.Errorf("request_rejected: %d %s", code, typ)
	}
	if code, typ := typeOf(contract.OutcomeResultInvalid); code != 422 || typ != "api_error" {
		t.Errorf("result_invalid: %d %s", code, typ)
	}
}

func TestNotAStreamIngress(t *testing.T) {
	if _, ok := any(ingress{}).(contract.StreamIngress); ok {
		t.Error("the ingress implements contract.StreamIngress")
	}
	if _, ok := any(&ingress{}).(contract.StreamIngress); ok {
		t.Error("a pointer to the ingress implements contract.StreamIngress")
	}
	if _, ok := any(ingress{}).(contract.Ingress); !ok {
		t.Error("the ingress does not implement contract.Ingress")
	}
}

const upstreamError = `{ "detail" : { "message" : "shape is wrong", "error_type" : "invalid_request_error" } }
`

func TestWriteOutcomeUpstreamErrorVerbatim(t *testing.T) {
	cases := []struct {
		name   string
		o      contract.Outcome
		status int
	}{
		{"request rejected 422", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 422, Message: "shape is wrong"}, 422},
		{"request rejected 429", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "m"}, 429},
		{"result invalid", contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "m"}, 422},
		{"words beside the body are not used", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Type: "t", Code: "c", Param: "p", Message: "other"}, 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := c.o
			o.Raw, o.Protocol = []byte(upstreamError), Protocol
			w := httptest.NewRecorder()
			if err := (ingress{}).WriteOutcome(context.Background(), w, o); err != nil {
				t.Fatal(err)
			}
			if w.Code != c.status || w.Body.String() != upstreamError {
				t.Errorf("wrote %d %q, want %d and the upstream's body", w.Code, w.Body.String(), c.status)
			}
			if w.Header().Get("Content-Type") != "application/json" {
				t.Errorf("content type %q", w.Header().Get("Content-Type"))
			}
		})
	}
}

func TestWriteOutcomeRewritten(t *testing.T) {
	cases := []struct {
		name string
		o    contract.Outcome
		want string
	}{
		{
			"another protocol's body is not forwarded, its type is used",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: "bad temperature", Raw: []byte(`{"error":{}}`), Protocol: "openai-chat", Type: "invalid_request_error", Code: "invalid_value", Param: "temperature"},
			`{"detail":{"error_type":"invalid_request_error","message":"bad temperature"}}`,
		},
		{
			"this protocol but no body",
			contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "empty answer", Protocol: Protocol, Type: "length_error"},
			`{"detail":{"error_type":"length_error","code":"result_invalid","message":"empty answer"}}`,
		},
		{
			"a body with no protocol is not trusted",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "slow", Raw: []byte(upstreamError)},
			`{"detail":{"error_type":"api_error","message":"slow"}}`,
		},
		{
			"a refusal's type",
			(&contract.Reject{Status: 402, Message: "balance is used up", Type: "budget_exceeded", Code: "balance_low"}).Outcome(),
			`{"detail":{"error_type":"budget_exceeded","message":"balance is used up"}}`,
		},
		{
			"no type",
			contract.Outcome{Kind: contract.OutcomeRefused, Status: 400, Message: "bad"},
			`{"detail":{"error_type":"invalid_request_error","message":"bad"}}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := (ingress{}).WriteOutcome(context.Background(), w, c.o); err != nil {
				t.Fatal(err)
			}
			decodeStrict(t, w.Body.Bytes())
			if w.Body.String() != c.want || w.Code != c.o.StatusCode() {
				t.Errorf("wrote %d %q, want %d %q", w.Code, w.Body.String(), c.o.StatusCode(), c.want)
			}
		})
	}
}

func TestOwnHeadersReplaceTheUpstreams(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Retry-After", "99")
	w.Header().Set("X-Request-Id", "up-1")
	if err := (ingress{}).WriteOutcome(context.Background(), w, contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429}); err != nil {
		t.Fatal(err)
	}
	h := w.Result().Header
	for name, want := range map[string]string{"Content-Type": "application/json", "Retry-After": "99", "X-Request-Id": "up-1"} {
		if vs := h.Values(name); len(vs) != 1 || vs[0] != want {
			t.Errorf("%s is %q, want only %q", name, vs, want)
		}
	}

	w = httptest.NewRecorder()
	w.Header().Set("Retry-After", "99")
	w.Header().Set("X-Request-Id", "up-1")
	if err := (ingress{}).WriteOutcome(context.Background(), w, contract.Outcome{Kind: contract.OutcomeExhausted, RetryAfter: 1500 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	h = w.Result().Header
	for name, want := range map[string]string{"Retry-After": "2", "X-Request-Id": "up-1", "Content-Type": "application/json"} {
		if vs := h.Values(name); len(vs) != 1 || vs[0] != want {
			t.Errorf("with the outcome's own Retry-After: %s is %q, want only %q", name, vs, want)
		}
	}

	w = httptest.NewRecorder()
	w.Header().Set("Content-Type", "text/plain")
	if err := (ingress{}).WriteResult(context.Background(), w, nil, &contract.Result{Raw: []byte(liveAnswer), Protocol: Protocol}); err != nil {
		t.Fatal(err)
	}
	if vs := w.Result().Header.Values("Content-Type"); len(vs) != 1 || vs[0] != "application/json" {
		t.Errorf("result content type %q", vs)
	}
}

func TestRegisteredAndConfig(t *testing.T) {
	found := false
	for _, m := range contract.Registered() {
		found = found || m.ID == ID
	}
	if !found {
		t.Errorf("%s is not registered", ID)
	}
	if (ingress{}).Protocol() != "typesafe-systemone" {
		t.Errorf("protocol %q", ingress{}.Protocol())
	}
	for _, ok := range []string{``, `null`, `{}`, ` {} `} {
		if err := checkConfig([]byte(ok)); err != nil {
			t.Errorf("config %q: %v", ok, err)
		}
	}
	for _, bad := range []string{`{"x":1}`, `[]`, `{} {}`, `1`} {
		if err := checkConfig([]byte(bad)); err == nil {
			t.Errorf("config %q taken", bad)
		}
	}
}

func TestReceivePolicyControl(t *testing.T) {
	for _, values := range [][]string{{"experiment"}, {""}, {"  "}, {"experiment", "online"}} {
		r := newRequest(t, Path, strings.NewReader(`{}`), nil)
		for _, value := range values {
			r.Header.Add(contract.HeaderPolicy, value)
		}
		env, err := (ingress{}).Receive(t.Context(), r)
		if len(values) == 1 && values[0] == "experiment" {
			if err != nil || env.Controls.Policy != "experiment" {
				t.Errorf("policy = %q, err %v", env.Controls.Policy, err)
			}
		} else if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
			t.Errorf("policy %q: status %d, want 400", values, rej.Status)
		}
	}
}
