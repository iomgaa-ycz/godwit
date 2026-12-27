package typesafe

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

var upstreamHeaders = http.Header{
	"X-Request-Id":          {"req-1"},
	"X-Typesafe-Request-Id": {"ts-1"},
	"Retry-After":           {"5"},
	"Set-Cookie":            {"s=1"},
	"Server":                {"upstream/1.0"},
}

var wantHeaders = http.Header{
	"X-Request-Id":          {"req-1"},
	"X-Typesafe-Request-Id": {"ts-1"},
	"Retry-After":           {"5"},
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

func TestReplyHeader(t *testing.T) {
	rep, err := send(t, replyServer(t, http.StatusOK, upstreamHeaders, okAnswer))
	if err != nil {
		t.Fatal(err)
	}
	sameHeader(t, "reply", rep.Header, wantHeaders)
}

func TestFailureHeader(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"400":                    {400, bad400},
		"422":                    {422, bad422},
		"429":                    {429, `{"detail":"Too Many Requests"}`},
		"500":                    {500, `{"detail":"Internal Server Error"}`},
		"a body that is no JSON": {502, `<html>Bad Gateway</html>`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, tc.status, upstreamHeaders, tc.body))
			f := failureOf(t, err)
			sameHeader(t, "failure", f.Header, wantHeaders)
		})
	}
	t.Run("an answer that is no JSON", func(t *testing.T) {
		srv := replyServer(t, http.StatusOK, upstreamHeaders, `{"model":"jev-1.14.0","answers":`)
		_, err := send(t, srv)
		sameHeader(t, "failure", failureOf(t, err).Header, wantHeaders)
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
		"success": {200, okAnswer, func(t *testing.T, r contract.Reply, err error) http.Header {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			return r.Header
		}},
		"failure": {429, `{"detail":"slow"}`, func(t *testing.T, _ contract.Reply, err error) http.Header {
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
			a := testAdapter(t)
			a.client.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: up, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			})
			rep, err := a.Send(context.Background(), call(), attempt(okRequest, "jev-latest"), account(t, "http://127.0.0.1:1/v1"))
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

func TestFailureRaw(t *testing.T) {
	const quota = `{"detail":{"error_type":"quota_exceeded","message":"Daily evaluation limit reached"},"billing":{"charged":false}}`
	for name, tc := range map[string]struct {
		status  int
		body    string
		typ     string
		raw     bool
		message string
	}{
		"recorded 400, a string detail":  {400, bad400, "", true, "Noul question must have criteria or instructions: positive"},
		"recorded 422, an array detail":  {422, bad422, "", true, "questions.positive.noul.criteria: Input should be a valid dictionary or object to extract fields from"},
		"Bifrost's 429, an object":       {429, quota, "quota_exceeded", true, "Daily evaluation limit reached"},
		"529, an object":                 {529, `{"detail":{"error_type":"overloaded_error","message":"Overloaded"}}`, "overloaded_error", true, "Overloaded"},
		"an object without error_type":   {422, `{"detail":{"message":"no type"}}`, "", true, "no type"},
		"error_type that is no string":   {422, `{"detail":{"error_type":5,"message":"m"}}`, "", true, "m"},
		"a pretty-printed body":          {422, "{\n  \"detail\": {\n    \"error_type\": \"images_unsupported\",\n    \"message\": \"jev cannot see images\"\n  }\n}\n", "images_unsupported", true, "jev cannot see images"},
		"an error_type beside a message": {400, `{"message":"top","detail":{"error_type":"t","message":"inner"}}`, "t", true, "top"},

		"a Cloudflare envelope":       {400, `{"success":false,"errors":[{"code":5006,"message":"first"},{"message":"second"}]}`, "", false, "first; second"},
		"an HTML page":                {502, "<html><body>Bad Gateway</body></html>", "", false, "Bad Gateway"},
		"a line of text":              {422, "unprocessable", "", false, "Unprocessable Entity"},
		"no body":                     {400, "", "", false, "Bad Request"},
		"a JSON body with no message": {500, `{}`, "", true, "Internal Server Error"},
		"a detail that is null":       {401, `{"detail":null}`, "", true, "Unauthorized"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, tc.status, nil, tc.body))
			f := failureOf(t, err)
			if f.Type != tc.typ || f.Code != "" || f.Param != "" {
				t.Errorf("type %q code %q param %q, want type %q alone", f.Type, f.Code, f.Param, tc.typ)
			}
			if f.Message != tc.message {
				t.Errorf("message %q, want %q", f.Message, tc.message)
			}
			if tc.raw {
				if string(f.Raw) != tc.body || f.Protocol != "typesafe-systemone" {
					t.Errorf("Raw %q protocol %q, want the body and typesafe-systemone", f.Raw, f.Protocol)
				}
			} else if f.Raw != nil || f.Protocol != "" {
				t.Errorf("Raw %q protocol %q, want neither", f.Raw, f.Protocol)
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
	body := `{"detail":{"error_type":"t-` + key + `","message":"Invalid key ` + key + ` at /v1?key=` + keyURL + ` json ` + keyJSON + `"}}`
	wantRaw := `{"detail":{"error_type":"t-[key redacted]","message":"Invalid key [key redacted] at /v1?key=[key redacted] json [key redacted]"}}`
	wantMsg := "Invalid key [key redacted] at /v1?key=[key redacted] json [key redacted]"
	acc := contract.UpstreamAccount{ID: "a1", Adapter: Name, Credential: contract.NewCredential([]byte(key))}
	for name, status := range map[string]int{"a 422": 422, "a 429": 429, "a 500": 500} {
		t.Run(name, func(t *testing.T) {
			srv := replyServer(t, status, nil, body)
			acc.Settings = settings(t, srv.URL+"/v1")
			_, err := testAdapter(t).Send(context.Background(), call(), attempt(okRequest, "jev-latest"), acc)
			var f *contract.Failure
			if !errors.As(err, &f) {
				t.Fatalf("error %v (%T) is not a *contract.Failure", err, err)
			}
			if verr := f.Validate(); verr != nil {
				t.Fatalf("failure does not validate: %v", verr)
			}
			if string(f.Raw) != wantRaw {
				t.Errorf("Raw\n got %s\nwant %s", f.Raw, wantRaw)
			}
			if f.Message != wantMsg || f.Type != "t-[key redacted]" {
				t.Errorf("message %q type %q", f.Message, f.Type)
			}
			for _, form := range []string{key, keyURL, keyJSON} {
				for what, text := range map[string]string{"Raw": string(f.Raw), "Message": f.Message, "Type": f.Type, "Error()": f.Error()} {
					if strings.Contains(text, form) {
						t.Errorf("%s holds the key as %q", what, form)
					}
				}
			}
		})
	}
}

func TestOversizedErrorBody(t *testing.T) {
	jsonBody := `{"detail":{"error_type":"t","message":"` + strings.Repeat("a", httpsend.ErrorBodyMost) + `"}}`
	for name, body := range map[string]string{
		"JSON, cut":    jsonBody,
		"an HTML page": "<html><body>" + strings.Repeat("a", httpsend.ErrorBodyMost) + "</body></html>",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := send(t, replyServer(t, 422, nil, body))
			f := failureOf(t, err)
			if f.Status != 422 || f.Category != contract.RequestRejected {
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
