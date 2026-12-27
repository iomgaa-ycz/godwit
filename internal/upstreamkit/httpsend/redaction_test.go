package httpsend

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestProxyRedactionFormsAndLogBoundary(t *testing.T) {
	const user = "proxy:u+/<&"
	const password = "proxy:p+/@<&" //nolint:gosec
	proxy := &url.URL{Scheme: "http", Host: "proxy.test:8123", User: url.UserPassword(user, password)}
	var forms []string
	for _, v := range []string{user, password} {
		j, _ := json.Marshal(v)
		forms = append(forms, v, url.QueryEscape(v), string(j[1:len(j)-1]), url.User(v).String(), url.UserPassword("", v).String()[1:])
	}
	text := strings.Join(append(forms, proxy.Host, proxy.Hostname(), testKey), " | ")
	logged := RedactErr(errors.New(text), key(), proxy).Error()
	for _, form := range forms {
		if strings.Contains(logged, form) {
			t.Errorf("log retains credential form %q", form)
		}
	}
	if strings.Contains(logged, testKey) || !strings.Contains(logged, proxy.Host) {
		t.Fatal("log boundary")
	}
	f := &contract.Failure{Message: text, Type: text, Code: text, Param: text, Raw: []byte(text), Err: errors.New(text), Header: http.Header{"X-Request-Id": {text}}}
	RedactFailure(f, key(), proxy)
	for _, out := range []string{f.Message, f.Type, f.Code, f.Param, string(f.Raw), f.Header.Get("X-Request-Id")} {
		for _, form := range append(forms, proxy.Host, proxy.Hostname(), testKey) {
			if strings.Contains(out, form) {
				t.Errorf("caller retains %q", form)
			}
		}
	}
	if !strings.Contains(f.Err.Error(), proxy.Host) {
		t.Fatal("Failure.Err lost diagnostic address")
	}
	if Redact("unrelated message", key(), proxy) != "unrelated message" {
		t.Fatal("unrelated text changed")
	}
}

func TestProxyRedactionPreservesErrorJSON(t *testing.T) {
	for _, tc := range []struct {
		name, credential, token string
		preserve                bool
	}{
		{"null", "u", "null", false},
		{"true", "t", "true", false},
		{"false", "f", "false", false},
		{"number", "1", "123", false},
		{"long", "long-proxy-credential", "null", true},
	} {
		for _, password := range []bool{false, true} {
			field := "user"
			userinfo := url.User(tc.credential)
			if password {
				field = "password"
				userinfo = url.UserPassword("fixed-proxy-user", tc.credential)
			}
			t.Run(tc.name+"/"+field, func(t *testing.T) {
				proxy := &url.URL{Scheme: "http", Host: "proxy.test:8123", User: userinfo}
				raw := []byte(`{ "error" : {"message":"` + tc.credential + `","param":` + tc.token + `} }`)
				f := &contract.Failure{Message: tc.credential, Raw: ErrorBody(raw)}
				RedactFailure(f, contract.Credential{}, proxy)
				if len(f.Raw) != 0 && !json.Valid(f.Raw) {
					t.Fatalf("redaction produced invalid JSON: %s", f.Raw)
				}
				if strings.Contains(string(f.Raw), tc.credential) || f.Message != masked {
					t.Fatal("proxy credential retained")
				}
				if tc.preserve && string(f.Raw) != `{ "error" : {"message":"`+masked+`","param":null} }` {
					t.Fatalf("valid Raw lost its byte format: %s", f.Raw)
				}
			})
		}
	}
}

func TestProxySelectionMaterials(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer proxy.Close()
	c := NewClient()
	defer c.CloseIdleConnections()
	p := c.Transport.(*proxyTransports)
	u := proxyURL(t, proxy.URL)
	u.User = url.UserPassword("chosen-user", "chosen-password")
	calls := 0
	p.environment = func(*http.Request) (*url.URL, error) { calls++; return u, nil }
	for _, value := range []string{"", u.String(), "direct"} {
		target := "http://remote-only.invalid"
		if value == "direct" {
			target = proxy.URL
		}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		req = WithProxy(req, value)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		used := Proxies(req)
		if value == "direct" {
			if len(used) != 0 {
				t.Fatal("direct has proxy materials")
			}
		} else if len(used) != 1 || used[0].String() != u.String() {
			t.Fatal("materials differ from selection")
		}
	}
	if calls != 1 {
		t.Fatalf("environment consulted %d times", calls)
	}
	p.environment = func(*http.Request) (*url.URL, error) { return nil, nil }
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL, nil)
	req = WithProxy(req, "")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if len(Proxies(req)) != 0 {
		t.Fatal("bypassed environment has materials")
	}
}
