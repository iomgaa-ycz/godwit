package anthropicmessages

import (
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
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
		{`{"model":"m","messages":[]}`, "m", false},
		{`{"stream":true,"model":" m "}`, "m", true},
		{`{"model":"m","stream":false}`, "m", false},
		{`{"mod~u0065l":"m","stream":true}`, "m", true},
		{`{"model":"m","metadata":{"a":1,"a":2},"messages":[{"role":"user","role":"user","content":"x"}]}`, "m", false},
	} {
		got, err := decode(t, tc.body, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.body, err)
		}
		r, ok := got.IR.(*chat.Request)
		if !ok || got.Model != tc.model || got.Stream != tc.stream || r.Model != tc.model || r.Stream != tc.stream {
			t.Errorf("%s: decoded %+v, IR %+v", tc.body, got, got.IR)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	long := strings.Repeat("k", 100)
	for _, tc := range []struct{ body, says string }{
		{``, "not a JSON object"},
		{`{`, "not a JSON object"},
		{`[{"model":"m"}]`, "not a JSON object"},
		{`"m"`, "not a JSON object"},
		{`{"messages":[]}`, `"model" is missing`},
		{`{"Model":"m"}`, `"model" is missing`},
		{`{"model":1}`, `"model" is missing`},
		{`{"model":"  "}`, `"model" is missing`},
		{`{"model":"m","stream":null}`, `"stream" must be true or false`},
		{`{"model":"m","stream":"true"}`, `"stream" must be true or false`},
		{`{"model":"m","stream":1}`, `"stream" must be true or false`},
		{`{"model":"a","model":"b"}`, `the top-level key "model" appears more than once`},
		{`{"model":"m","temperature":1,"max_tokens":8,"temperature":0.5}`, `the top-level key "temperature" appears more than once`},
		{`{"model":"m","mod~u0065l":"n"}`, `the top-level key "model" appears more than once`},
		{`{"stream":true,"stream":false,"model":"m"}`, `the top-level key "stream" appears more than once`},
		{`{"model":"m","a~nb":1,"a~nb":2}`, `the top-level key "a\nb" appears more than once`},
		{`{"model":"m","stream":true,"str~u0065am":false}`, `the top-level key "stream" appears more than once`},
		{`{"model":"m","` + long + `":1,"` + long + `":2}`, `the top-level key "` + strings.Repeat("k", 64) + `…" appears more than once`},
	} {
		_, err := decode(t, tc.body, nil)
		var rej *contract.Reject
		if !errors.As(err, &rej) || rej.Status != http.StatusBadRequest || !strings.HasPrefix(rej.Message, "not a Messages request: ") || !strings.Contains(rej.Message, tc.says) {
			t.Errorf("%s: %v, want a 400 saying %q", tc.body, err, tc.says)
		}
	}
}

func TestDecodeBoundsNesting(t *testing.T) {
	nest := func(n int) string {
		return `{"model":"m","x":` + strings.Repeat("[", n-1) + strings.Repeat("]", n-1) + `}`
	}
	half := strings.Repeat("[", 6000) + strings.Repeat("]", 6000)
	for _, body := range []string{
		nest(maxDepth + 1),
		`{"model":"m","a":"~~","x":` + strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth) + `}`,
		`{"model":"m","x":` + strings.Repeat(`{"a":`, maxDepth) + `1` + strings.Repeat("}", maxDepth) + `}`,
	} {
		_, err := decode(t, body, nil)
		var rej *contract.Reject
		if !errors.As(err, &rej) || rej.Status != http.StatusBadRequest || !strings.Contains(rej.Message, "nests deeper than 10000 levels") {
			t.Errorf("%.60s…: %v, want a 400 about the depth", body, err)
		}
	}
	for _, body := range []string{
		nest(maxDepth),
		`{"model":"m","x":` + half + `,"y":` + half + `}`,
		`{"model":"m","x":"` + strings.Repeat("[", maxDepth+1) + `"}`,
		`{"model":"m","x":"~"` + strings.Repeat("{", maxDepth+1) + `"}`,
	} {
		if _, err := decode(t, body, nil); err != nil {
			t.Errorf("%.60s…: %v", body, err)
		}
	}
}

func TestDecodeForwardsOnlyNonCredentialAnthropicHeaders(t *testing.T) {
	h := http.Header{
		"anthropic-version":        {"2023-06-01"},
		"Anthropic-Beta":           {"a-1", "b-2"},
		"anthropic-beta":           {"c-3"},
		"Anthropic-Future":         {},
		"Anthropic-Api-Key":        {"fake-test-value"},
		"X-Api-Key":                {"fake-test-value"},
		"X-Claude-Code-Session-Id": {"cc-1"},
	}
	got, err := decode(t, `{"model":"m"}`, h)
	if err != nil {
		t.Fatal(err)
	}
	r := got.IR.(*chat.Request)
	if keys := slices.Sorted(maps.Keys(r.Header)); !slices.Equal(keys, []string{"Anthropic-Beta", "Anthropic-Version"}) ||
		!slices.Equal(r.Header["Anthropic-Beta"], []string{"a-1", "b-2", "c-3"}) || got.Session != "cc-1" {
		t.Fatalf("IR header %v, session %q", r.Header, got.Session)
	}
	if bare, err := decode(t, `{"model":"m"}`, nil); err != nil || bare.IR.(*chat.Request).Header != nil {
		t.Fatalf("no headers: %v %v", bare.IR, err)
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
	a := session(`{"model":"m","messages":[{"role":"user","content":"fix the build"}]}`)
	b := session(`{"model":"m","messages":[{"role":"user","content":"fix the build"},{"role":"assistant","content":"done"},{"role":"user","content":"thanks"}]}`)
	c := session(`{"model":"m","messages":[{"role":"user","content":"write a test"}]}`)
	if a == "" || a != b || a == c {
		t.Fatalf("sessions %q %q %q: the same first user turn must give the same session, another first turn another", a, b, c)
	}
}

func TestReceive(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path+"?beta=true", strings.NewReader(`{"model":"m"}`))
	r.Header.Set("x-api-key", "fake-test-value")
	r.Header.Set("Anthropic-Beta", "a-1")
	env, err := ingress{}.Receive(t.Context(), r)
	if err != nil || env.Kind != Kind || len(env.Keys) != 1 || string(env.Body) != `{"model":"m"}` || env.Header.Get("Anthropic-Beta") != "a-1" || env.Header.Get("X-Api-Key") != "" {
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
	for name, h := range map[string]http.Header{
		"policy twice":    {"X-Api-Key": {"fake-test-value"}, contract.HeaderPolicy: {"a", "b"}},
		"direct key: yes": {"X-Api-Key": {"fake-test-value"}, contract.HeaderDirectKey: {"yes"}},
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
