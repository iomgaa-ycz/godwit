package contract_test

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestSensitiveHeader(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie",
		"X-Godwit-Key",

		"X-Api-Key", "x-goog-api-key", "api-key", "x-custom-api-key",

		"x-auth-token", "x-amz-security-token", "X_AUTH_TOKEN", "X-Client-Secret",
		"X-Webhook-Assertion", "X-Jwt", "cf-access-jwt-assertion", "Cf-Access-Client-Id",
		"X-Amzn-Oidc-Data", "x-amzn-oidc-identity",

		"AUTHORIZATION", "authorization", "  authorization  ", "x-godwit-key", "X-GODWIT-KEY",
		"  cookie  ",

		"X-Forwarded-Authorization",
	} {
		if !contract.SensitiveHeader(name) {
			t.Errorf("SensitiveHeader(%q) = false, want true", name)
		}
	}
	for _, name := range []string{
		"X-Session-Id", "X-Godwit-Project", "X-Godwit-Direct-Key",
		"X-Godwit-Deadline", "X-Godwit-Cache-Namespace", "X-Godwit-Cache-Bypass",
		"Content-Type", "Content-Length", "Accept", "User-Agent", "X-Request-Id", "Retry-After",
		"X-Forwarded-For", "Traceparent", "x-ratelimit-remaining-requests",

		"x-ratelimit-remaining-tokens",
		"",
	} {
		if contract.SensitiveHeader(name) {
			t.Errorf("SensitiveHeader(%q) = true, want false", name)
		}
	}
}

func TestHeaderNamesOfTheContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ got, want string }{
		{contract.HeaderKey, "X-Godwit-Key"},
		{contract.HeaderDirectKey, "X-Godwit-Direct-Key"},
		{contract.HeaderProject, "X-Godwit-Project"},
	} {
		if tc.got != tc.want {
			t.Errorf("header name = %q, want %q", tc.got, tc.want)
		}
	}
	if !contract.SensitiveHeader(contract.HeaderKey) {
		t.Error("the caller's key header is not sensitive")
	}
	if contract.SensitiveHeader(contract.HeaderDirectKey) || contract.SensitiveHeader(contract.HeaderProject) {
		t.Error("the flag header or the project header is sensitive")
	}
}

func TestEnvelopeHeader(t *testing.T) {
	t.Parallel()
	in := header(
		"Authorization", "Bearer abc",
		"X-Api-Key", "k1",
		"X-Godwit-Key", "gk",
		"Cookie", "a=b",
		"X-Auth-Token", "t",
		"X-Session-Id", "s-1",
		"X-Godwit-Project", "p1",
		"X-Godwit-Direct-Key", "true",
		"Content-Type", "application/json",
		"Accept", "a/1",
		"Accept", "a/2",
	)
	got := contract.EnvelopeHeader(in)

	want := header(
		"X-Session-Id", "s-1",
		"X-Godwit-Project", "p1",
		"X-Godwit-Direct-Key", "true",
		"Content-Type", "application/json",
		"Accept", "a/1",
		"Accept", "a/2",
	)
	checkHeader(t, "EnvelopeHeader", got, want)

	got.Set("X-Session-Id", "changed")
	got["Accept"][0] = "changed"
	if in.Get("X-Session-Id") != "s-1" || in.Values("Accept")[0] != "a/1" {
		t.Errorf("changing the result changed the request header: %v", in)
	}
	if in.Get("Authorization") != "Bearer abc" || in.Get("X-Godwit-Key") != "gk" {
		t.Errorf("EnvelopeHeader took headers out of its input: %v", in)
	}
	in.Set("X-Session-Id", "changed-again")
	if got.Get("X-Session-Id") != "changed" {
		t.Errorf("changing the input changed the result: %v", got)
	}

	if g := contract.EnvelopeHeader(nil); g == nil || len(g) != 0 {
		t.Errorf("EnvelopeHeader(nil) = %#v, want an empty header that can be written to", g)
	}
}

func TestEnvelopeHeaderCanonicalizesNames(t *testing.T) {
	t.Parallel()

	makeIn := func() http.Header {
		return http.Header{
			"x-session-id":     {"s-1"},
			"x-godwit-project": {"p1"},
			"authorization":    {"Bearer abc"},
			"x-api-key":        {"k1"},
			"X-GODWIT-KEY":     {"gk"},
			"accept":           {"a/1", "a/2"},
		}
	}
	in := makeIn()
	got := contract.EnvelopeHeader(in)

	if v := got.Values(contract.HeaderProject); !slices.Equal(v, []string{"p1"}) {
		t.Errorf("Values(%s) = %v, want [p1]", contract.HeaderProject, v)
	}
	if v := got.Get("X-Session-Id"); v != "s-1" {
		t.Errorf("Get(X-Session-Id) = %q, want s-1", v)
	}
	if v := got.Values("Accept"); !slices.Equal(v, []string{"a/1", "a/2"}) {
		t.Errorf("Values(Accept) = %v, want [a/1 a/2]", v)
	}

	for k := range got {
		if contract.SensitiveHeader(k) {
			t.Errorf("EnvelopeHeader kept the credential header %q", k)
		}
		if k != http.CanonicalHeaderKey(k) {
			t.Errorf("EnvelopeHeader has the name %q, want the canonical %q", k, http.CanonicalHeaderKey(k))
		}
	}
	if len(got) != 3 {
		t.Errorf("EnvelopeHeader = %v, want the three headers that are not credentials", got)
	}
	if !maps.EqualFunc(in, makeIn(), slices.Equal[[]string]) {
		t.Errorf("EnvelopeHeader changed its input: %v", in)
	}
}

func TestEnvelopeHeaderMergesSpellingsOfOneName(t *testing.T) {
	t.Parallel()
	in := http.Header{
		"X-Session-Id": {"a1", "a2"},
		"x-session-id": {"b1"},
		"X-SESSION-ID": {"c1"},
	}
	want := []string{"c1", "a1", "a2", "b1"}
	for range 30 {
		got := contract.EnvelopeHeader(in)
		if len(got) != 1 || !slices.Equal(got.Values("X-Session-Id"), want) {
			t.Fatalf("EnvelopeHeader = %v, want one X-Session-Id with %v", got, want)
		}
	}

	got := contract.EnvelopeHeader(in)
	got["X-Session-Id"][1] = "changed"
	if in["X-Session-Id"][0] != "a1" {
		t.Errorf("changing the result changed the input: %v", in)
	}
}

func TestResponseHeadersDropsWhatMustNotReachTheCaller(t *testing.T) {
	t.Parallel()

	dropped := []string{
		"Content-Length", "Content-Encoding", "Content-Type", "Transfer-Encoding",
		"Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate",
		"Proxy-Authorization", "Authorization", "X-Goog-Api-Key", "X-Api-Key",
		"Api-Key", "Cookie", "Set-Cookie", "Set-Cookie2", "Www-Authenticate",
		"Te", "Trailer", "Upgrade", "Host", "Date", "Server", "Alt-Svc",
		"Strict-Transport-Security", "Access-Control-Allow-Origin",
		"Access-Control-Allow-Methods", "Access-Control-Allow-Headers",
		"Access-Control-Expose-Headers", "Access-Control-Allow-Credentials",
		"Access-Control-Max-Age",

		"X-Godwit-Key", "X-Auth-Token", "X-Custom-Api-Key", "X-Client-Secret",
	}
	in := http.Header{}
	for _, n := range dropped {
		in.Set(n, "v")
	}
	if got := contract.ResponseHeaders(in); len(got) != 0 {
		t.Errorf("ResponseHeaders kept %v", got)
	}

	for _, n := range dropped {
		if got := contract.ResponseHeaders(header(n, "v")); len(got) != 0 {
			t.Errorf("ResponseHeaders kept %s: %v", n, got)
		}
	}
}

func TestResponseHeadersKeepsTheRest(t *testing.T) {
	t.Parallel()
	in := header(
		"Set-Cookie", "sid=1",
		"Content-Length", "10",
		"Connection", "keep-alive",
		"Server", "s",
		"X-Api-Key", "echoed",
		"X-Request-Id", "req-1",
		"Request-Id", "req-2",
		"X-Acme-Request-Id", "req-3",
		"Retry-After", "7",

		"x-ratelimit-remaining-requests", "99",
		"Cache-Control", "max-age=60",
		"Vary", "a",
		"Vary", "b",
	)
	got := contract.ResponseHeaders(in)
	want := header(
		"X-Request-Id", "req-1",
		"Request-Id", "req-2",
		"X-Acme-Request-Id", "req-3",
		"Retry-After", "7",
		"x-ratelimit-remaining-requests", "99",
		"Cache-Control", "max-age=60",
		"Vary", "a",
		"Vary", "b",
	)
	checkHeader(t, "ResponseHeaders", got, want)
}

func TestResponseHeadersReturnsAClone(t *testing.T) {
	t.Parallel()
	in := header("X-Request-Id", "req-1", "Vary", "a", "Vary", "b", "Set-Cookie", "sid=1")
	got := contract.ResponseHeaders(in)

	got.Set("X-Request-Id", "changed")
	got["Vary"][1] = "changed"
	got.Set("New", "n")
	if in.Get("X-Request-Id") != "req-1" || in.Values("Vary")[1] != "b" || in.Get("New") != "" {
		t.Errorf("changing the result changed the upstream's header: %v", in)
	}
	if in.Get("Set-Cookie") != "sid=1" {
		t.Errorf("ResponseHeaders took a header out of its input: %v", in)
	}

	in.Set("X-Request-Id", "changed-by-input")
	in["Vary"][0] = "changed-by-input"
	if got.Get("X-Request-Id") != "changed" || got.Values("Vary")[0] != "a" {
		t.Errorf("changing the input changed the result: %v", got)
	}

	if g := contract.ResponseHeaders(nil); g == nil || len(g) != 0 {
		t.Errorf("ResponseHeaders(nil) = %#v, want an empty header that can be written to", g)
	}
}

func checkHeader(t *testing.T, what string, got, want http.Header) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
		return
	}
	for k, wv := range want {
		if gv, ok := got[k]; !ok || !slices.Equal(gv, wv) {
			t.Errorf("%s = %v, want %v", what, got, want)
			return
		}
	}
}

func TestPeerIP(t *testing.T) {
	for remote, want := range map[string]string{
		"192.0.2.7:4312":            "192.0.2.7",
		"[2001:db8::1]:4312":        "2001:db8::1",
		"[::ffff:192.0.2.7]:4312":   "192.0.2.7",
		"[fe80::1%eth0]:4312":       "fe80::1%eth0",
		"192.0.2.7":                 "invalid IP",
		"@":                         "invalid IP",
		"":                          "invalid IP",
		"gateway.example.com:44312": "invalid IP",
	} {
		if got := contract.PeerIP(remote).String(); got != want {
			t.Errorf("PeerIP(%q) = %s, want %s", remote, got, want)
		}
	}
}
