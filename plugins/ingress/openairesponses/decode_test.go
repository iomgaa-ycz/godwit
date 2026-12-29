package openairesponses

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func esc(s string) string { return strings.ReplaceAll(s, "~", "\\") }

func decode(t *testing.T, body string, h http.Header) (contract.Decoded, error) {
	t.Helper()
	return ingress{}.Decode(t.Context(), &contract.Envelope{Header: h}, []byte(esc(body)))
}

func TestDecodeTakesModelAndStreamFromTheTopLevel(t *testing.T) {
	for _, tc := range []struct {
		body   string
		model  string
		stream bool
	}{
		{`{"model":"m","input":"hi"}`, "m", false},
		{`{"stream":true,"model":" m "}`, "m", true},
		{`{"model":"m","stream":false}`, "m", false},
		{`{"mod~u0065l":"m","stream":true}`, "m", true},
		{`{"model":"m","metadata":{"a":1,"a":2},"input":[{"role":"user","role":"user","content":"x"}]}`, "m", false},
		{`{"model":"m","previous_response_id":"","conversation":null,"background":false}`, "m", false},
		{`{"model":"m","previous_response_id":null,"background":null}`, "m", false},
	} {
		got, err := decode(t, tc.body, http.Header{"Session-Id": {"codex-1"}})
		if err != nil {
			t.Fatalf("%s: %v", tc.body, err)
		}
		r, ok := got.IR.(*chat.Request)
		if !ok || got.Model != tc.model || got.Stream != tc.stream || r.Model != tc.model || r.Stream != tc.stream || r.Header != nil || got.Session != "codex-1" {
			t.Errorf("%s: decoded %+v, IR %+v", tc.body, got, got.IR)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	nest := func(n int) string {
		return `{"model":"m","note":"~"[{~~","input":` + strings.Repeat("[", n) + strings.Repeat("]", n) + `}`
	}
	for _, tc := range []struct{ body, says string }{
		{``, "not a JSON object"},
		{`{`, "not a JSON object"},
		{`[{"model":"m"}]`, "not a JSON object"},
		{`{"input":"hi"}`, `"model" is missing`},
		{`{"Model":"m"}`, `"model" is missing`},
		{`{"model":1}`, `"model" is missing`},
		{`{"model":"  "}`, `"model" is missing`},
		{`{"model":"m","stream":null}`, `"stream" must be true or false`},
		{`{"model":"m","stream":"true"}`, `"stream" must be true or false`},
		{`{"model":"a","model":"b"}`, `the top-level key "model" appears more than once`},
		{`{"model":"m","temperature":1,"input":"x","temperature":0.5}`, `the top-level key "temperature" appears more than once`},
		{`{"model":"m","mod~u0065l":"n"}`, `the top-level key "model" appears more than once`},
		{`{"model":"m","previous_response_id":"","previous_response_id":"resp_1"}`, `the top-level key "previous_response_id" appears more than once`},
		{`{"model":"m","stream":true,"input":"x","stream":false}`, `the top-level key "stream" appears more than once`},
		{`{"model":"m","stream":true,"str~u0065am":false}`, `the top-level key "stream" appears more than once`},
		{`{"model":"m","store":false,"input":"x","store":true}`, `the top-level key "store" appears more than once`},
		{`{"model":"m","store":false,"st~u006fre":true}`, `the top-level key "store" appears more than once`},
		{`{"model":"m","instructions":"a","input":"x","instructions":"b"}`, `the top-level key "instructions" appears more than once`},
		{`{"model":"m","instructions":"a","instructi~u006fns":"b"}`, `the top-level key "instructions" appears more than once`},
		{`{"model":"m","prompt_cache_key":"a","input":"x","prompt_cache_key":"b"}`, `the top-level key "prompt_cache_key" appears more than once`},
		{`{"model":"m","prompt_cache_key":"a","pr~u006fmpt_cache_key":"b"}`, `the top-level key "prompt_cache_key" appears more than once`},
		{nest(10000), "the body nests deeper than 10000 levels"},
		{`{"model":"m","input":` + strings.Repeat("[", 10001), "the body nests deeper than 10000 levels"},
	} {
		_, err := decode(t, tc.body, nil)
		var rej *contract.Reject
		if !errors.As(err, &rej) || rej.Status != http.StatusBadRequest || rej.Code != "" || !strings.HasPrefix(rej.Message, "not a Responses request: ") || !strings.Contains(rej.Message, tc.says) {
			t.Errorf("%.80s: %v, want a 400 saying %q", tc.body, err, tc.says)
		}
	}
	if _, err := decode(t, nest(9999), nil); err != nil {
		t.Errorf("a body 10000 levels deep: %v", err)
	}
	if _, err := decode(t, `{"model":"m","input":[`+strings.Repeat(`[],`, 10000)+`[]]}`, nil); err != nil {
		t.Errorf("10003 brackets 3 levels deep: %v", err)
	}
}

func TestDecodeCutsALongDuplicateKey(t *testing.T) {
	long := strings.Repeat("k", 100)
	_, err := decode(t, `{"model":"m","`+long+`":1,"`+long+`":2}`, nil)
	var rej *contract.Reject
	if !errors.As(err, &rej) || rej.Status != http.StatusBadRequest || strings.Contains(rej.Message, long) || !strings.Contains(rej.Message, strings.Repeat("k", 64)+"…") {
		t.Fatalf("a long duplicate key: %v", err)
	}
}

func TestDecodeSessionFromTheFirstUserTurn(t *testing.T) {
	session := func(body string) string {
		t.Helper()
		got, err := decode(t, body, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got.Session
	}
	turn := func(text string) string {
		return `{"type":"message","role":"user","content":[{"type":"input_text","text":"` + text + `"}]}`
	}
	a := session(`{"model":"m","input":[` + turn("fix the build") + `]}`)
	b := session(`{"model":"m","input":[` + turn("fix the build") + `,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]},` + turn("thanks") + `]}`)
	c := session(`{"model":"m","input":[` + turn("write a test") + `]}`)
	if a == "" || a != b || a == c {
		t.Fatalf("sessions %q %q %q: the same first user turn must give the same session, another first turn another", a, b, c)
	}
}

func TestDecodeRefusesServerState(t *testing.T) {
	for _, tc := range []struct{ extra, field string }{
		{`"previous_response_id":"resp_0"`, "previous_response_id"},
		{`"previous_response_id":" "`, "previous_response_id"},
		{`"previous_response_id":1`, "previous_response_id"},
		{`"conversation":"conv_1"`, "conversation"},
		{`"conversation":{"id":"conv_1"}`, "conversation"},
		{`"conversation":""`, "conversation"},
		{`"background":true`, "background"},
		{`"background":"false"`, "background"},
		{`"background":true,"conversation":"conv_1","previous_response_id":"resp_0"`, "previous_response_id"},
		{`"background":true,"conversation":"conv_1"`, "conversation"},
	} {
		_, err := decode(t, `{"model":"m",`+tc.extra+`}`, nil)
		var rej *contract.Reject
		if !errors.As(err, &rej) || rej.Status != http.StatusBadRequest || rej.Type != "invalid_request_error" || rej.Code != "unsupported_parameter" ||
			rej.Message != tc.field+" is not supported: Godwit keeps no response state, so send the whole conversation in input" {
			t.Errorf("%s: %v, want a 400 unsupported_parameter for %s", tc.extra, err, tc.field)
		}
	}
}

func TestReceive(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"m"}`))
	r.Header.Set("Authorization", "Bearer fake-test-value")
	r.Header.Set("Session-Id", "codex-1")
	env, err := ingress{}.Receive(t.Context(), r)
	if err != nil || env.Kind != Kind || len(env.Keys) != 1 || string(env.Body) != `{"model":"m"}` || env.Header.Get("Session-Id") != "codex-1" || env.Header.Get("Authorization") != "" {
		t.Fatalf("envelope %+v, %v", env, err)
	}
	if env.PeerIP != netip.MustParseAddr("192.0.2.1") {
		t.Errorf("peer %v, want the address of the connection", env.PeerIP)
	}
	r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{}`))
	r.ContentLength = bodyLimit + 1
	var rej *contract.Reject
	if _, err := (ingress{}).Receive(t.Context(), r); !errors.As(err, &rej) || rej.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("an oversized body: %v", err)
	}
	r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"m"}`))
	r.ContentLength = -1
	if _, err := readBody(r, 12); !errors.As(err, &rej) || rej.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("a chunked body over the limit: %v", err)
	}
	for name, h := range map[string]http.Header{
		"policy twice":    {"Authorization": {"Bearer fake-test-value"}, contract.HeaderPolicy: {"a", "b"}},
		"direct key: yes": {"Authorization": {"Bearer fake-test-value"}, contract.HeaderDirectKey: {"yes"}},
	} {
		r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, strings.NewReader(`{"model":"m"}`))
		r.Header = h
		rej = nil
		if _, err := (ingress{}).Receive(t.Context(), r); !errors.As(err, &rej) || rej.Status != http.StatusBadRequest {
			t.Errorf("%s: %v, want a 400 Reject", name, err)
		}
	}
}

func TestConfigTakesNothing(t *testing.T) {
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

func TestEncodeIsAnInternalError(t *testing.T) {
	_, err := ingress{}.Encode(t.Context(), nil, nil)
	var ie *contract.InternalError
	if !errors.As(err, &ie) {
		t.Fatalf("Encode: %v", err)
	}
}
