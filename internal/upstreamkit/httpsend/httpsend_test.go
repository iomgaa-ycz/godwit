package httpsend

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const testKey = "tok-1+a/b=c&d<e"

const (
	keyURL  = "tok-1%2Ba%2Fb%3Dc%26d%3Ce"
	keyJSON = `tok-1+a/b=c\u0026d\u003ce`
)

const userInfoURL = "http://user" + ":" + "hunter2" + "@h.example/v1"

func key() contract.Credential { return contract.NewCredential([]byte(testKey)) }

func TestKeyFormsAreWhatTheyShouldBe(t *testing.T) {
	bs := string(rune(92))
	if keyJSON != "tok-1+a/b=c"+bs+"u0026d"+bs+"u003ce" {
		t.Errorf("keyJSON = %q", keyJSON)
	}
	got := keyForms(key())
	if len(got) != 3 || !slices.Contains(got, testKey) || !slices.Contains(got, keyURL) || !slices.Contains(got, keyJSON) {
		t.Errorf("keyForms = %q, want the key, its URL form and its JSON form", got)
	}
}

func TestParseSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		raw  string
		want Settings
	}{
		"https":               {`{"base_url":"https://api.example.com/v1"}`, Settings{BaseURL: "https://api.example.com/v1"}},
		"http with a port":    {`{"base_url":"http://127.0.0.1:8080"}`, Settings{BaseURL: "http://127.0.0.1:8080"}},
		"trailing slash kept": {`{"base_url":"https://api.example.com/v1/"}`, Settings{BaseURL: "https://api.example.com/v1/"}},
		"white space around":  {"  \n{\"base_url\": \"https://a.example\"}\n ", Settings{BaseURL: "https://a.example"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ParseSettings(json.RawMessage(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
	for name, raw := range map[string]string{
		"nothing":        ``,
		"white space":    ` `,
		"null":           `null`,
		"empty object":   `{}`,
		"empty base_url": `{"base_url":""}`,
		"relative":       `{"base_url":"/v1"}`,
		"no scheme":      `{"base_url":"api.example.com/v1"}`,
		"ftp":            `{"base_url":"ftp://example.com"}`,
		"no host":        `{"base_url":"https://"}`,
		"not a URL":      `{"base_url":"http://a b:%zz"}`,
		"unknown field":  `{"base_url":"https://a.example","region":"eu"}`,
		"trailing data":  `{"base_url":"https://a.example"} {}`,
		"wrong type":     `{"base_url":5}`,
		"an array":       `["https://a.example"]`,

		"a user name":            `{"base_url":"http://user@h.example/v1"}`,
		"user info with a colon": `{"base_url":"` + userInfoURL + `"}`,
		"a query":                `{"base_url":"http://h.example/v1?k=tok-1"}`,
		"an empty query":         `{"base_url":"http://h.example/v1?"}`,
		"a fragment":             `{"base_url":"http://h.example/v1#frag"}`,
		"an empty fragment":      `{"base_url":"http://h.example/v1#"}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			if got, err := ParseSettings(json.RawMessage(raw)); err == nil {
				t.Errorf("ParseSettings(%q) = %#v, want an error", raw, got)
			}
		})
	}

	for _, bad := range []string{
		userInfoURL, "http://h.example/v1?k=tok-1", "http://h.example/v1#tok-1",
		"tok-1/v1", "ftp://tok-1.example", "http://a b:%zz",
	} {
		_, err := ParseSettings(json.RawMessage(`{"base_url":"` + bad + `"}`))
		if err == nil {
			t.Errorf("ParseSettings accepted %q", bad)
			continue
		}
		for _, leak := range []string{"hunter2", "tok-1", "%zz", "a b"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("the error for %q says %q: %v", bad, leak, err)
			}
		}
	}

	_, err := ParseSettings(json.RawMessage(`{"base_url":"http://a b:%zz"}`))
	if err == nil || strings.Contains(err.Error(), "%zz") {
		t.Errorf("error %v, want one without the address", err)
	}
}

func TestSettingsOf(t *testing.T) {
	want := Settings{BaseURL: "https://a.example"}
	got, err := SettingsOf(want)
	if err != nil || got != want {
		t.Fatalf("SettingsOf = %#v, %v", got, err)
	}
	for name, v := range map[string]any{
		"nil":          nil,
		"raw JSON":     json.RawMessage(`{"base_url":"https://a.example"}`),
		"a pointer":    &want,
		"a map":        map[string]string{"base_url": "https://a.example"},
		"a string":     "https://a.example",
		"empty struct": struct{}{},
	} {
		if got, err := SettingsOf(v); err == nil {
			t.Errorf("%s: SettingsOf = %#v, want an error", name, got)
		}
	}
}

func TestRedact(t *testing.T) {
	const m = "[key redacted]"
	for name, tc := range map[string]struct{ in, want string }{
		"as it is":                 {"bad key " + testKey + " given", "bad key " + m + " given"},
		"url-escaped":              {"GET /v1?key=" + keyURL + " failed", "GET /v1?key=" + m + " failed"},
		"json-escaped":             {`{"m":"` + keyJSON + `"}`, `{"m":"` + m + `"}`},
		"after Bearer":             {"Authorization: Bearer " + testKey, "Authorization: Bearer " + m},
		"url-escaped after Bearer": {"Bearer " + keyURL, "Bearer " + m},
		"all three, twice":         {testKey + " " + keyURL + " " + keyJSON + " " + testKey, m + " " + m + " " + m + " " + m},
		"no key":                   {"nothing to hide", "nothing to hide"},
		"a part of the key":        {"tok-1+a/b", "tok-1+a/b"},
		"empty":                    {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Redact(tc.in, key()); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	for name, k := range map[string]contract.Credential{"zero": {}, "empty bytes": contract.NewCredential(nil)} {
		if got := Redact("abc", k); got != "abc" {
			t.Errorf("%s key: Redact = %q", name, got)
		}
	}

	pct := contract.NewCredential([]byte("%25"))
	if got := Redact("a %2525 b %25 c", pct); got != "a "+m+" b "+m+" c" {
		t.Errorf("Redact = %q", got)
	}

	inMask := contract.NewCredential([]byte("key redacted]"))
	if got := Redact("x key+redacted%5D y", inMask); got != "x "+m+" y" {
		t.Errorf("Redact = %q, want the mask once", got)
	}
	if got := Redact("x key redacted] y key+redacted%5D z", inMask); got != "x "+m+" y "+m+" z" {
		t.Errorf("Redact = %q", got)
	}
}

func TestRedactErr(t *testing.T) {
	err := errors.New(`Post "https://h.example/v1?key=` + keyURL + `": dial tcp 192.0.2.1:443: connect: refused`)
	got := RedactErr(err, key())
	if want := `Post "https://h.example/v1?key=[key redacted]": dial tcp 192.0.2.1:443: connect: refused`; got.Error() != want {
		t.Errorf("RedactErr = %q, want %q", got, want)
	}
	clean := errors.New("connection refused")
	if got := RedactErr(clean, key()); !errors.Is(got, clean) {
		t.Errorf("RedactErr changed an error that has no key in it")
	}
}

func TestRedactBytes(t *testing.T) {
	const m = "[key redacted]"
	b := []byte(`{"e":"` + keyJSON + `","u":"` + keyURL + `","p":"` + testKey + `"}`)
	want := `{"e":"` + m + `","u":"` + m + `","p":"` + m + `"}`
	if got := RedactBytes(b, key()); string(got) != want {
		t.Errorf("RedactBytes = %s, want %s", got, want)
	}
	clean := []byte(`{"e":"fine"}`)
	if got := RedactBytes(clean, key()); &got[0] != &clean[0] {
		t.Errorf("RedactBytes copied a body that has no key in it")
	}
	if got := RedactBytes(nil, key()); got != nil {
		t.Errorf("RedactBytes(nil) = %q", got)
	}
}

func TestRedactFailure(t *testing.T) {
	f := &contract.Failure{
		Message: "m " + testKey,
		Type:    "t " + keyURL,
		Code:    "c " + keyJSON,
		Param:   "p " + testKey,
		Raw:     []byte(`{"error":{"message":"` + testKey + `"}}`),
	}
	RedactFailure(f, key())
	if f.Message != "m [key redacted]" || f.Type != "t [key redacted]" || f.Code != "c [key redacted]" || f.Param != "p [key redacted]" {
		t.Errorf("failure %+v", f)
	}
	if string(f.Raw) != `{"error":{"message":"[key redacted]"}}` {
		t.Errorf("Raw %s", f.Raw)
	}
}

func TestResponseHeader(t *testing.T) {
	in := http.Header{
		"X-Request-Id":   {"req-1"},
		"Retry-After":    {"7"},
		"X-Debug":        {"seen " + testKey},
		"Set-Cookie":     {"s=1"},
		"Server":         {"nginx"},
		"Content-Length": {"12"},
		"Connection":     {"close"},
		"Content-Type":   {"application/json"},
		"X-Api-Key":      {"x"},
	}
	got := ResponseHeader(in, key())
	want := http.Header{"X-Request-Id": {"req-1"}, "Retry-After": {"7"}, "X-Debug": {"seen [key redacted]"}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if len(got[k]) != 1 || got[k][0] != v[0] {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}

	if in.Get("X-Debug") != "seen "+testKey {
		t.Errorf("the input header was changed: %q", in.Get("X-Debug"))
	}

	got.Set("X-Request-Id", "changed")
	if in.Get("X-Request-Id") != "req-1" {
		t.Errorf("changing the result changed the input")
	}
	in.Set("Retry-After", "99")
	if got.Get("Retry-After") != "7" {
		t.Errorf("changing the input changed the result")
	}
	if got := ResponseHeader(nil, key()); got == nil {
		t.Errorf("ResponseHeader(nil) = nil, want an empty header")
	}
}

func TestErrorBody(t *testing.T) {
	json1 := []byte(`{"error":{"message":"bad"}}` + "\n")
	for name, tc := range map[string]struct {
		in   []byte
		want []byte
	}{
		"JSON is kept as it is, newline and all": {json1, json1},
		"JSON with spaces":                       {[]byte(` { "a" : 1 } `), []byte(` { "a" : 1 } `)},
		"empty":                                  {nil, nil},
		"white space":                            {[]byte(" \n"), nil},
		"an HTML page":                           {[]byte("<html><body>Bad Gateway</body></html>"), nil},
		"a line of text":                         {[]byte("upstream timed out"), nil},
		"JSON cut short, under the limit":        {[]byte(`{"error":{"message":"ba`), nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := ErrorBody(tc.in)
			if !bytes.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Errorf("ErrorBody(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	long := []byte(`{"error":{"message":"` + strings.Repeat("a", ErrorBodyMost) + `"}}`)
	whole := []byte(`{"error":{"message":"` + strings.Repeat("a", ErrorBodyMost-1-len(`{"error":{"message":""}}`)) + `"}}`)
	if len(whole) != ErrorBodyMost-1 || !json.Valid(whole) {
		t.Fatalf("the test's whole body is %d bytes, valid %v", len(whole), json.Valid(whole))
	}
	if got := ErrorBody(whole); !bytes.Equal(got, whole) || &got[0] != &whole[0] {
		t.Errorf("a valid JSON body one byte under the limit: %d bytes kept, want it as it is", len(got))
	}
	if got := ErrorBody(long[:ErrorBodyMost-1]); got != nil {
		t.Errorf("a cut JSON body one byte under the limit was kept: %d bytes", len(got))
	}
	for name, in := range map[string][]byte{
		"a JSON object cut by the limit":                 long[:ErrorBodyMost],
		"a JSON object over the limit":                   long,
		"a JSON array cut by the limit":                  []byte("[" + strings.Repeat(`"a",`, ErrorBodyMost/4+1) + `"a"]`),
		"a JSON object after white space, cut":           []byte(" \r\n\t" + string(long)),
		"an HTML page of the limit":                      []byte("<html><body>" + strings.Repeat("a", ErrorBodyMost) + "</body></html>"),
		"an HTML page after white space, over the limit": []byte("\n\n<!doctype html>" + strings.Repeat("a", ErrorBodyMost+10)),
		"plain text over the limit":                      []byte(strings.Repeat("a", ErrorBodyMost+10)),
		"a JSON string over the limit":                   []byte(`"` + strings.Repeat("a", ErrorBodyMost) + `"`),
		"white space over the limit":                     []byte(strings.Repeat(" ", ErrorBodyMost+10)),
	} {
		t.Run("at the limit: "+name, func(t *testing.T) {
			if got := ErrorBody(in); got != nil {
				t.Errorf("%d bytes kept, want none", len(got))
			}
		})
	}
}

func TestRewriteModel(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		model string
		want  string
	}{
		{"same model", `{"questions":{"q":{"type":"noul"}} ,  "model" :  "jev-latest","x":1}`, "jev-latest", `{"questions":{"q":{"type":"noul"}} ,  "model" :  "jev-latest","x":1}`},

		{"other model", `{"questions":{"q":{"type":"noul"}} ,  "model" :  "jev-latest","x":1}`, "jev-1.13.0", `{"questions":{"q":{"type":"noul"}} ,  "model" :  "jev-1.13.0","x":1}`},
		{"other model needing escapes", `{"model":"a","x":1}`, `b"c`, `{"model":"b\"c","x":1}`},

		{"caller spelling differs by case and space", `{"questions":{},"model":" MINIMAX-M3.1-FLASH ","x":1}`, "MiniMax-M3.1-Flash", `{"questions":{},"model":"MiniMax-M3.1-Flash","x":1}`},

		{"no model", `{"x":1}`, "jev-latest", `{"x":1,"model":"jev-latest"}`},

		{"model not a string", `{"model":5,"x":1}`, "jev-latest", `{"model":"jev-latest","x":1}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RewriteModel([]byte(tc.body), tc.model)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, []byte(tc.want)) {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestNewClientResponseHeaderTimeout(t *testing.T) {
	c := NewClient()
	p, ok := c.Transport.(*proxyTransports)
	if !ok {
		t.Fatalf("transport = %T, want proxyTransports", c.Transport)
	}
	tr := p.transport("direct")
	if tr.ResponseHeaderTimeout != 10*time.Minute || c.Timeout != 0 {
		t.Fatalf("response header timeout = %v, client timeout = %v", tr.ResponseHeaderTimeout, c.Timeout)
	}
	if original, ok := http.DefaultTransport.(*http.Transport); ok && original == tr {
		t.Fatal("mutated shared default transport")
	}
}

func TestUserAgentSetting(t *testing.T) {
	original := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = original })
	buildinfo.Version = "0.0.0-test"
	if got := UserAgent(); got != "godwit/0.0.0-test" {
		t.Errorf("UserAgent = %q, want godwit/0.0.0-test", got)
	}
	for name, tc := range map[string]struct{ raw, want string }{
		"absent":   {`{"base_url":"https://a.example"}`, "godwit/0.0.0-test"},
		"override": {`{"base_url":"https://a.example","user_agent":"local-agent/1"}`, "local-agent/1"},
		"empty":    {`{"base_url":"https://a.example","user_agent":""}`, "godwit/0.0.0-test"},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := ParseSettings(json.RawMessage(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Agent(); got != tc.want {
				t.Errorf("Agent = %q, want %q", got, tc.want)
			}
		})
	}
	for name, raw := range map[string]string{
		"null":    `{"base_url":"https://a.example","user_agent":null}`,
		"number":  `{"base_url":"https://a.example","user_agent":7}`,
		"boolean": `{"base_url":"https://a.example","user_agent":true}`,
		"object":  `{"base_url":"https://a.example","user_agent":{}}`,
		"array":   `{"base_url":"https://a.example","user_agent":[]}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			if got, err := ParseSettings(json.RawMessage(raw)); err == nil {
				t.Errorf("ParseSettings(%q) = %#v, want an error", raw, got)
			}
		})
	}
}

func TestUserAgentRefusesControlCharacters(t *testing.T) {
	for name, raw := range map[string]string{
		"crlf":   `{"base_url":"https://a.example","user_agent":"secret-agent\r\nX-Injected: 1"}`,
		"lf":     `{"base_url":"https://a.example","user_agent":"secret-agent\nX-Injected: 1"}`,
		"cr":     `{"base_url":"https://a.example","user_agent":"secret-agent\rX-Injected: 1"}`,
		"nul":    `{"base_url":"https://a.example","user_agent":"secret-agent\u0000"}`,
		"delete": `{"base_url":"https://a.example","user_agent":"secret-agent\u007f"}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ParseSettings(json.RawMessage(raw))
			if err == nil {
				t.Fatalf("ParseSettings(%q) = %#v, want an error", raw, got)
			}
			for _, leak := range []string{"secret-agent", "X-Injected"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("the error leaks %q: %v", leak, err)
				}
			}
		})
	}
	if s, err := ParseSettings(json.RawMessage(`{"base_url":"https://a.example","user_agent":"secret-agent\t1"}`)); err != nil || s.Agent() != "secret-agent\t1" {
		t.Errorf("a tab stays a legal header value: %q, %v", s.Agent(), err)
	}
}
