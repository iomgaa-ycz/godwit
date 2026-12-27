package callerkeys_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/callerkeys"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func request(t *testing.T, url string, pairs ...string) *http.Request {
	t.Helper()
	if len(pairs)%2 != 0 {
		t.Fatalf("request: %d header strings, want pairs", len(pairs))
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, url, nil)
	for ; len(pairs) >= 2; pairs = pairs[2:] {
		r.Header.Set(pairs[0], pairs[1])
	}
	return r
}

func reveal(keys []contract.Credential) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, string(k.Reveal()))
	}
	return out
}

func parse(t *testing.T, r *http.Request) callerkeys.Result {
	t.Helper()
	res, err := callerkeys.Parse(r)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return res
}

func refused(t *testing.T, r *http.Request, secrets ...string) {
	t.Helper()
	res, err := callerkeys.Parse(r)
	if err == nil {
		t.Fatal("Parse accepted the request, want a refusal")
	}
	var rej *contract.Reject
	if !errors.As(err, &rej) {
		t.Fatalf("Parse returned %T (%v), want *contract.Reject", err, err)
	}
	if rej.Status != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rej.Status)
	}
	if len(res.Keys) != 0 || !res.UpstreamKey.IsZero() {
		t.Errorf("a refused request still gave a Result: %d keys, upstream key zero = %v", len(res.Keys), res.UpstreamKey.IsZero())
	}
	for _, secret := range secrets {
		if strings.Contains(err.Error(), secret) || strings.Contains(rej.Message, secret) {
			t.Errorf("the refusal holds a key: %v", err)
		}
	}
}

func TestParseOrderAndRepeats(t *testing.T) {
	t.Parallel()
	r := request(t, "/v1/chat/completions?key=k4",
		"X-Godwit-Key", "k0",
		"Authorization", "Bearer k1",
		"x-api-key", "k2",
		"x-goog-api-key", "k2",
	)
	res := parse(t, r)
	if got, want := reveal(res.Keys), []string{"k0", "k1", "k2", "k4"}; !slices.Equal(got, want) {
		t.Errorf("Keys = %q, want %q", got, want)
	}
	if !res.UpstreamKey.IsZero() {
		t.Error("UpstreamKey is set without the flag")
	}
}

func TestParseEachPlace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		r    *http.Request
		want string
	}{
		{"godwit header", request(t, "/", "X-Godwit-Key", "gk"), "gk"},
		{"bearer", request(t, "/", "Authorization", "Bearer bk"), "bk"},
		{"bearer in lower case", request(t, "/", "Authorization", "bearer bk"), "bk"},
		{"authorization without Bearer is taken whole", request(t, "/", "Authorization", "rawkey"), "rawkey"},
		{"x-api-key", request(t, "/", "x-api-key", "xk"), "xk"},
		{"x-goog-api-key", request(t, "/", "x-goog-api-key", "gg"), "gg"},
		{"url parameter", request(t, "/v1beta/models?key=uk"), "uk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := reveal(parse(t, tc.r).Keys); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("Keys = %q, want [%q]", got, tc.want)
			}
		})
	}
}

func TestParseTrimsAndPassesOverEmpty(t *testing.T) {
	t.Parallel()
	r := request(t, "/?key=",
		"Authorization", "Bearer ",
		"x-api-key", "  k1  ",
		"x-goog-api-key", "   ",
	)
	if got, want := reveal(parse(t, r).Keys), []string{"k1"}; !slices.Equal(got, want) {
		t.Errorf("Keys = %q, want %q", got, want)
	}
	r = request(t, "/", "Authorization", "Bearer")
	if got := parse(t, r).Keys; len(got) != 0 {
		t.Errorf("a bare \"Bearer\" gave %d keys, want none", len(got))
	}
	r = request(t, "/", "Authorization", "bEaReR   spaced  ")
	if got, want := reveal(parse(t, r).Keys), []string{"spaced"}; !slices.Equal(got, want) {
		t.Errorf("Keys = %q, want %q", got, want)
	}
}

func TestParseStaleTokenAndRealKeyAreBothCandidates(t *testing.T) {
	t.Parallel()
	r := request(t, "/", "Authorization", "Bearer stale-token", "x-api-key", "real-key")
	if got, want := reveal(parse(t, r).Keys), []string{"stale-token", "real-key"}; !slices.Equal(got, want) {
		t.Errorf("Keys = %q, want %q", got, want)
	}
}

func TestParseGodwitHeaderFirst(t *testing.T) {
	t.Parallel()
	r := request(t, "/?key=url", "Authorization", "Bearer auth", "X-Godwit-Key", "gk")
	if got, want := reveal(parse(t, r).Keys), []string{"gk", "auth", "url"}; !slices.Equal(got, want) {
		t.Errorf("Keys = %q, want %q", got, want)
	}
}

func TestParseNoKeys(t *testing.T) {
	t.Parallel()
	res := parse(t, request(t, "/"))
	if len(res.Keys) != 0 || !res.UpstreamKey.IsZero() {
		t.Errorf("a request with no key gave %d keys", len(res.Keys))
	}
}

func TestParseDirect(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		pairs    []string
		upstream string
	}{
		{"authorization wins", []string{"Authorization", "Bearer up1", "x-api-key", "up2", "x-goog-api-key", "up3"}, "up1"},
		{"empty authorization falls to x-api-key", []string{"Authorization", "Bearer ", "x-api-key", " up2 ", "x-goog-api-key", "up3"}, "up2"},
		{"x-goog-api-key last", []string{"Authorization", "Bearer", "x-api-key", " ", "x-goog-api-key", "up3"}, "up3"},
		{"x-api-key alone", []string{"x-api-key", "up2"}, "up2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pairs := append([]string{"X-Godwit-Direct-Key", "true", "X-Godwit-Key", "gk"}, tc.pairs...)
			res := parse(t, request(t, "/", pairs...))
			if got := string(res.UpstreamKey.Reveal()); got != tc.upstream {
				t.Errorf("UpstreamKey = %q, want %q", got, tc.upstream)
			}
			if got, want := reveal(res.Keys), []string{"gk"}; !slices.Equal(got, want) {
				t.Errorf("Keys = %q, want %q", got, want)
			}
		})
	}
}

func TestParseDirectWithoutGodwitKey(t *testing.T) {
	t.Parallel()
	r := request(t, "/?key=urlkey",
		"X-Godwit-Direct-Key", "true",
		"Authorization", "Bearer up1",
		"x-api-key", "up2",
	)
	res := parse(t, r)
	if len(res.Keys) != 0 {
		t.Errorf("Keys = %q, want none", reveal(res.Keys))
	}
	if got := string(res.UpstreamKey.Reveal()); got != "up1" {
		t.Errorf("UpstreamKey = %q, want up1", got)
	}
}

func TestParseDirectFlagValues(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"yes", "True", "TRUE", "tRuE", "false", "1", "truee", "true,true", "on", "", "   "} {
		t.Run(fmt.Sprintf("refused %q", v), func(t *testing.T) {
			t.Parallel()
			r := request(t, "/", "X-Godwit-Direct-Key", v, "Authorization", "Bearer up-tok-1", "X-Godwit-Key", "gw-tok-1")
			secrets := []string{"up-tok-1", "gw-tok-1"}
			if strings.TrimSpace(v) != "" {
				secrets = append(secrets, v)
			}
			refused(t, r, secrets...)
		})
	}

	t.Run("absent", func(t *testing.T) {
		t.Parallel()
		res := parse(t, request(t, "/", "Authorization", "Bearer gwkey"))
		if got, want := reveal(res.Keys), []string{"gwkey"}; !slices.Equal(got, want) {
			t.Errorf("Keys = %q, want %q", got, want)
		}
		if !res.UpstreamKey.IsZero() {
			t.Error("a request without the flag header has an upstream key")
		}
	})

	t.Run("surrounding space", func(t *testing.T) {
		t.Parallel()
		res := parse(t, request(t, "/", "X-Godwit-Direct-Key", "  true ", "Authorization", "Bearer up1"))
		if got := string(res.UpstreamKey.Reveal()); got != "up1" {
			t.Errorf("UpstreamKey = %q, want up1", got)
		}
	})
}

func TestParseDirectFlagGivenTwice(t *testing.T) {
	t.Parallel()
	r := request(t, "/", "Authorization", "Bearer up1")
	r.Header.Add("X-Godwit-Direct-Key", "true")
	r.Header.Add("X-Godwit-Direct-Key", "true")
	refused(t, r)
}

func TestParseDirectWithoutUpstreamKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		url   string
		pairs []string
	}{
		{"nothing else", "/", nil},
		{"godwit key only", "/", []string{"X-Godwit-Key", "gk"}},
		{"empty values", "/", []string{"Authorization", "Bearer ", "x-api-key", "  ", "x-goog-api-key", ""}},
		{"url parameter is not an upstream key", "/?key=urlkey", []string{"X-Godwit-Key", "gk"}},
		{"authorization without Bearer is no upstream key", "/", []string{"Authorization", "Basic dXNlcjpwYXNz"}},
		{"authorization without a space is no upstream key", "/", []string{"Authorization", "rawkey"}},
		{"every candidate is the godwit key", "/", []string{
			"X-Godwit-Key", "gk", "Authorization", "Bearer gk", "x-api-key", " gk ", "x-goog-api-key", "gk",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := request(t, tc.url, append([]string{"X-Godwit-Direct-Key", "true"}, tc.pairs...)...)
			refused(t, r, "gk", "urlkey")
		})
	}
}

func TestParseDirectUpstreamKeyIsNotTheGodwitKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		pairs    []string
		upstream string
	}{
		{"authorization is the godwit key", []string{"Authorization", "Bearer gk", "x-api-key", "real"}, "real"},
		{"compared after trimming", []string{"X-Godwit-Key", "  gk  ", "Authorization", "Bearer  gk", "x-goog-api-key", "real"}, "real"},
		{"two of three are the godwit key", []string{"Authorization", "Bearer gk", "x-api-key", "gk", "x-goog-api-key", "real"}, "real"},
		{"a different value in authorization stays", []string{"Authorization", "Bearer other", "x-api-key", "real"}, "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pairs := append([]string{"X-Godwit-Direct-Key", "true", "X-Godwit-Key", "gk"}, tc.pairs...)
			res := parse(t, request(t, "/", pairs...))
			if got := string(res.UpstreamKey.Reveal()); got != tc.upstream {
				t.Errorf("UpstreamKey = %q, want %q", got, tc.upstream)
			}
			if got, want := reveal(res.Keys), []string{"gk"}; !slices.Equal(got, want) {
				t.Errorf("Keys = %q, want %q", got, want)
			}
		})
	}
}

func TestParseAuthorizationNeedsBearerOnlyForBYOK(t *testing.T) {
	t.Parallel()
	direct := parse(t, request(t, "/", "X-Godwit-Direct-Key", "true", "X-Godwit-Key", "gk",
		"Authorization", "Basic dXNlcjpwYXNz", "x-api-key", "real"))
	if got := string(direct.UpstreamKey.Reveal()); got != "real" {
		t.Errorf("with the flag, UpstreamKey = %q, want real", got)
	}
	plain := parse(t, request(t, "/", "Authorization", "Basic dXNlcjpwYXNz", "x-api-key", "real"))
	if got, want := reveal(plain.Keys), []string{"Basic dXNlcjpwYXNz", "real"}; !slices.Equal(got, want) {
		t.Errorf("without the flag, Keys = %q, want %q", got, want)
	}

	lower := parse(t, request(t, "/", "X-Godwit-Direct-Key", "true", "Authorization", "bearer up1"))
	if got := string(lower.UpstreamKey.Reveal()); got != "up1" {
		t.Errorf("with a lower-case bearer, UpstreamKey = %q, want up1", got)
	}
}

func TestParseDedupesAfterTrim(t *testing.T) {
	t.Parallel()
	r := request(t, "/?key=%20k", "Authorization", "Bearer  k", "x-api-key", "k", "x-goog-api-key", "k ")
	if got, want := reveal(parse(t, r).Keys), []string{"k"}; !slices.Equal(got, want) {
		t.Errorf("Keys = %q, want %q", got, want)
	}
}

func TestResultPrintsNoKey(t *testing.T) {
	t.Parallel()
	r := request(t, "/", "X-Godwit-Direct-Key", "true", "X-Godwit-Key", "gw-tok-9", "Authorization", "Bearer up-tok-9")
	res := parse(t, r)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(verb, res); strings.Contains(out, "tok-9") {
			t.Errorf("Sprintf(%q, Result) printed a key: %s", verb, out)
		}
	}
}

func TestParseSuccessIsPlainNilError(t *testing.T) {
	t.Parallel()
	for _, r := range []*http.Request{
		request(t, "/"),
		request(t, "/", "Authorization", "Bearer a"),
		request(t, "/", "X-Godwit-Direct-Key", "true", "Authorization", "Bearer a"),
	} {
		if _, err := callerkeys.Parse(r); err != nil {
			t.Errorf("Parse returned a non-nil error on a good request: %v", err)
		}
	}
}
