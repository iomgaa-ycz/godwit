package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/glmcoding"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type captured struct {
	path, auth, ctype, accept string
	body                      []byte
}

func captureServer(t *testing.T, reply string) (*httptest.Server, chan captured) {
	t.Helper()
	got := make(chan captured, 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the request: %v", err)
		}
		select {
		case got <- captured{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Header.Get("Accept"), b}:
		default:
			t.Errorf("more requests than the capture channel holds")
		}
		io.WriteString(w, reply) //nolint:errcheck,gosec
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func TestSendRequest(t *testing.T) {
	const whole = `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`
	t.Run("non-stream keeps every other byte", func(t *testing.T) {
		srv, got := captureServer(t, whole)
		a, tr := testAdapter()

		body := `{"messages": [{"role":"user","content":"<b>&好"}], "model" : "caller-model","temperature":0.5}`
		want := `{"messages": [{"role":"user","content":"<b>&好"}], "model" : "glm-x","temperature":0.5}`
		if _, err := a.Send(context.Background(), call(false), attempt(body, "glm-x"), account(srv.URL+"/v1/")); err != nil {
			t.Fatalf("Send: %v", err)
		}
		c := <-got
		if c.path != "/v1/chat/completions" {
			t.Errorf("path %q, want /v1/chat/completions", c.path)
		}
		if c.auth != "Bearer "+testKey {
			t.Errorf("Authorization header is not the account's key")
		}
		if c.ctype != "application/json" {
			t.Errorf("Content-Type %q", c.ctype)
		}
		if c.accept == "text/event-stream" {
			t.Errorf("non-stream request asks for an event stream")
		}
		if string(c.body) != want {
			t.Errorf("body\n got %s\nwant %s", c.body, want)
		}
		if tr.opened.Load() != tr.closed.Load() {
			t.Errorf("opened %d bodies, closed %d", tr.opened.Load(), tr.closed.Load())
		}
	})
	for name, tc := range map[string]struct{ body, want string }{
		"no stream_options": {
			`{"model":"m0","stream":true,"messages":[]}`,
			`{"model":"glm-x","stream":true,"messages":[],"stream_options":{"include_usage":true}}`,
		},
		"include_usage false": {
			`{"model":"m0","stream":true,"stream_options":{"include_usage":false},"messages":[]}`,
			`{"model":"glm-x","stream":true,"stream_options":{"include_usage":true},"messages":[]}`,
		},
		"include_usage true": {
			`{"model":"m0","stream":true,"stream_options":{"include_usage":true},"messages":[]}`,
			`{"model":"glm-x","stream":true,"stream_options":{"include_usage":true},"messages":[]}`,
		},
	} {
		t.Run("stream "+name, func(t *testing.T) {
			srv, got := captureServer(t, sse(doneMarker))
			a, _ := testAdapter()
			rep, err := a.Send(context.Background(), call(true), attempt(tc.body, "glm-x"), account(srv.URL))
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			drain(t, rep.Stream)
			c := <-got
			if c.accept != "text/event-stream" {
				t.Errorf("Accept %q", c.accept)
			}
			if string(c.body) != tc.want {
				t.Errorf("body\n got %s\nwant %s", c.body, tc.want)
			}
			if gjson.GetBytes(c.body, "stream_options.include_usage").Type != gjson.True {
				t.Errorf("include_usage not true")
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
		"empty base_url": `{"base_url":""}`,
		"relative":       `{"base_url":"/v1"}`,
		"ftp":            `{"base_url":"ftp://example.com/v1"}`,
		"not a URL":      `{"base_url":"http://a b:%zz"}`,
		"unknown field":  `{"base_url":"http://127.0.0.1:1","proxy":"x"}`,
		"trailing data":  `{"base_url":"http://127.0.0.1:1"} {}`,
		"wrong type":     `{"base_url":5}`,
		"user info":      `{"base_url":"http://user:` + testKey + `@127.0.0.1:1"}`,
		"a query":        `{"base_url":"http://127.0.0.1:1/v1?k=` + testKey + `"}`,
		"a fragment":     `{"base_url":"http://127.0.0.1:1/v1#` + testKey + `"}`,

		"key in an unknown field": `{"base_url":"http://127.0.0.1:1","token":"` + testKey + `"}`,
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
	got, err := a.ParseAccount(json.RawMessage(` {"base_url": "https://example.com/v1/"} `))
	if err != nil {
		t.Fatal(err)
	}
	if want := (glmcoding.Settings{Settings: httpsend.Settings{BaseURL: "https://example.com/v1/"}}); got != want {
		t.Errorf("ParseAccount = %#v, want %#v", got, want)
	}
}

func TestSendBadAccount(t *testing.T) {
	srv, got := captureServer(t, "{}")
	good := account(srv.URL)
	for name, acc := range map[string]contract.UpstreamAccount{
		"no key":                 {ID: "a1", Credential: contract.NewCredential(nil), Settings: good.Settings},
		"no credential":          {ID: "a1", Settings: good.Settings},
		"no settings":            {ID: "a1", Credential: good.Credential},
		"raw JSON settings":      {ID: "a1", Credential: good.Credential, Settings: json.RawMessage(`{"base_url":"` + srv.URL + `"}`)},
		"settings by pointer":    {ID: "a1", Credential: good.Credential, Settings: &httpsend.Settings{BaseURL: srv.URL}},
		"settings of another":    {ID: "a1", Credential: good.Credential, Settings: map[string]string{"base_url": srv.URL}},
		"settings that are text": {ID: "a1", Credential: good.Credential, Settings: srv.URL},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := testAdapter()
			_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), acc)
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Fatalf("error %v (%T), want an internal error", err, err)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Fatalf("error holds the key")
			}
		})
	}
	select {
	case <-got:
		t.Fatal("a request reached the upstream")
	default:
	}
}

func TestWholeGLMSample(t *testing.T) {
	sample, err := os.ReadFile("testdata/glm_nonstream.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := replyServer(t, 200, nil, string(sample))
	a, tr := testAdapter()
	rep, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	r := rep.Result
	if r == nil || rep.Stream != nil {
		t.Fatalf("reply %+v, want a result", rep)
	}
	if string(r.Raw) != string(sample) || r.Protocol != Protocol || r.FinishReason != "stop" {
		t.Errorf("raw, protocol or finish wrong: protocol %q finish %q", r.Protocol, r.FinishReason)
	}

	if got := usageOf(r.Usage); got != [4]int{17, 61, 0, 0} {
		t.Errorf("usage %v, want [17 61 0 0]", got)
	}
	if err := contract.ValidateUsage(chatMeasures, r.Usage); err != nil {
		t.Error(err)
	}
	res, ok := r.Payload.(ir.Result)
	if !ok {
		t.Fatalf("payload %T, want chat.Result", r.Payload)
	}
	if res.Stop != "stop" || res.FinishRaw != "stop" || len(res.Parts) != 2 || res.Parts[0].Kind != ir.Thinking || res.Parts[1].Kind != ir.Text || res.Parts[1].Text != "好" {
		t.Errorf("result %+v", res)
	}
	if res.Usage != (ir.Usage{Input: 17, Output: 61}) {
		t.Errorf("payload usage %+v", res.Usage)
	}
	if tr.opened.Load() != 1 || tr.closed.Load() != 1 {
		t.Errorf("opened %d bodies, closed %d", tr.opened.Load(), tr.closed.Load())
	}
}

func TestWholeParts(t *testing.T) {
	body := `{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":null,"refusal":"no","audio_note":"x",` +
		`"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}},{"id":"c2","function":{"name":"g","arguments":null}}]}}]}`
	res, use, finish, err := parseWhole([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if use != nil {
		t.Errorf("usage %v, want none: the upstream gave none", use)
	}
	want := ir.Result{
		Parts: []ir.Part{
			{Kind: ir.Refusal, Text: "no"},
			{Kind: ir.ToolCall, ID: "c1", ToolType: "function", Name: "f", Args: []byte(`{"a":1}`), ArgsForm: ir.ArgsString},
			{Kind: ir.ToolCall, ID: "c2", Name: "g", Args: []byte(`{}`), ArgsForm: ir.ArgsNull},
		},
		Stop: "tool", FinishRaw: "stop", OtherText: true,
	}
	if !reflect.DeepEqual(res, want) || finish != "stop" {
		t.Errorf("got  %+v\nwant %+v", res, want)
	}
}

func TestWholeNoUsage(t *testing.T) {
	srv := replyServer(t, 200, nil, `{"choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0}}`)
	a, _ := testAdapter()
	rep, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Result.Usage != nil {
		t.Errorf("usage %v, want none", rep.Result.Usage)
	}
}

func TestConnectFails(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.URL
	srv.Close()
	a, _ := testAdapter()
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(addr))
	f := failureOf(t, err)
	if f.Category != contract.Transient || f.Pushback {
		t.Errorf("failure %v, want a plain transient", f)
	}
}

func TestSendCanceled(t *testing.T) {
	srv := replyServer(t, 200, nil, `{}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, _ := testAdapter()
	_, err := a.Send(ctx, call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	var f *contract.Failure
	if !errors.Is(err, context.Canceled) || errors.As(err, &f) {
		t.Fatalf("error %v, want context.Canceled and no failure", err)
	}
}

func TestKeyRedacted(t *testing.T) {
	srv := replyServer(t, 401, nil, `{"error":{"message":"Incorrect API key provided: `+testKey+`","type":"invalid_request_error"}}`)
	a, _ := testAdapter()
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	f := failureOf(t, err)
	if !strings.Contains(f.Message, "Incorrect API key provided") {
		t.Errorf("message %q lost the upstream's words", f.Message)
	}
}

func TestWholeErrorIn200(t *testing.T) {
	for name, tc := range map[string]struct {
		body     string
		status   int
		category contract.Category
		pushback bool
	}{
		"rate type":        {`{"error":{"message":"Rate limit reached","type":"rate_limit_error"}}`, 429, contract.Transient, true},
		"invalid request":  {`{"error":{"message":"bad field","type":"invalid_request_error"}}`, 400, contract.RequestRejected, false},
		"status field":     {`{"error":{"message":"forbidden","status":403}}`, 403, contract.SourceDead, false},
		"unknown":          {`{"error":{"message":"boom","type":"server_error"}}`, 502, contract.Transient, false},
		"string error":     {`{"error":"something broke"}`, 502, contract.Transient, false},
		"code and message": {`{"code":500,"message":"internal"}`, 502, contract.Transient, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := replyServer(t, 200, nil, tc.body)
			a, tr := testAdapter()
			_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
			f := failureOf(t, err)
			if f.Status != tc.status || f.Category != tc.category || f.Pushback != tc.pushback {
				t.Errorf("failure %+v, want status %d %s pushback %v", f, tc.status, tc.category, tc.pushback)
			}
			if tr.opened.Load() != tr.closed.Load() {
				t.Errorf("opened %d bodies, closed %d", tr.opened.Load(), tr.closed.Load())
			}
		})
	}
}

func TestWholeBroken(t *testing.T) {
	srv := replyServer(t, 200, nil, `{"choices":[`)
	a, tr := testAdapter()
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if f := failureOf(t, err); f.Category != contract.Transient || f.Status != 502 {
		t.Errorf("failure %v", f)
	}
	if tr.opened.Load() != tr.closed.Load() {
		t.Errorf("opened %d bodies, closed %d", tr.opened.Load(), tr.closed.Load())
	}
}

func TestErrorBodyClosed(t *testing.T) {
	srv := replyServer(t, 500, nil, `{"error":{"message":"down"}}`)
	a, tr := testAdapter()
	_, err := a.Send(context.Background(), call(true), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if f := failureOf(t, err); f.Category != contract.Transient {
		t.Errorf("failure %v, want transient", f)
	}
	if tr.opened.Load() != 1 || tr.closed.Load() != 1 {
		t.Errorf("opened %d bodies, closed %d", tr.opened.Load(), tr.closed.Load())
	}
}

func TestCheckConfig(t *testing.T) {
	for _, ok := range []string{"", " ", "null", "{}"} {
		if err := checkConfig([]byte(ok)); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{`{"x":1}`, `[]`, `{} {}`, `{`} {
		if err := checkConfig([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestWholeErrorIn200IgnoresHeaders(t *testing.T) {
	srv := replyServer(t, 200, windowHeader, quotaIn200)
	a, _ := testAdapter()
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	f := failureOf(t, err)
	if f.Category != contract.SourceDead || f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownAccount {
		t.Fatalf("failure %+v, want an account cooldown", f)
	}
	if got := time.Until(f.Cooldown.Until); !near(got, 15*time.Minute) {
		t.Errorf("cooldown %v, want 15m", got)
	}
	if f.RetryAfter != 0 {
		t.Errorf("RetryAfter %v, want none", f.RetryAfter)
	}
}

func TestWholeTypedPartsOtherText(t *testing.T) {
	res, _, _, err := parseWhole([]byte(`{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.OtherText {
		t.Errorf("result %+v, want OtherText", res)
	}
}
