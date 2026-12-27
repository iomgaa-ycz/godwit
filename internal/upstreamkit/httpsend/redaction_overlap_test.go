package httpsend

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestRedactAllOverlappingMaterials(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		keys              []string
		user, password    string
	}{
		{"contained", "x abcdef y", "x " + masked + " y", []string{"ab", "abcdef"}, "", ""},
		{"crossing", "x abcdefgh y", "x " + masked + " y", []string{"abcde", "defgh"}, "", ""},
		{"self-overlap", "x ababab y", "x " + masked + " y", []string{"abab"}, "", ""},
		{"chain", "x abcdefghij y", "x " + masked + " y", []string{"abcd", "defg", "ghij"}, "", ""},
		{"proxy-token", "-9123456789", "-" + masked, []string{"123456789"}, "9123", ""},
		{"proxy-only", "-9123456789", "-" + masked, nil, "9123", "123456789"},
		{"encoded", "x a%2Bb%2Bc y", "x " + masked + " y", []string{"a+b", "b+c"}, "", ""},
		{"mask-text", "x key redacted] y", "x " + masked + " y", []string{"key redacted]", "key"}, "", ""},
		{"no-match", "unrelated", "unrelated", []string{"", "secret"}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				var keys []contract.Credential
				for i := range tc.keys {
					if reverse {
						i = len(tc.keys) - 1 - i
					}
					keys = append(keys, contract.NewCredential([]byte(tc.keys[i])))
				}
				proxy := &url.URL{Host: "proxy.test:8123", User: url.UserPassword(tc.user, tc.password)}
				if RedactAll(tc.input, keys, proxy) != tc.want || RedactErrAll(errors.New(tc.input), keys, proxy).Error() != tc.want {
					t.Fatal("complete overlapping credential match was not masked")
				}
				f := &contract.Failure{Message: tc.input, Type: tc.input, Code: tc.input, Param: tc.input, Err: errors.New(tc.input), Header: http.Header{"X-Debug": {tc.input}}}
				f.Raw, _ = json.Marshal(map[string]string{"error": tc.input})
				RedactFailureAll(f, keys, proxy)
				for _, got := range []string{f.Message, f.Type, f.Code, f.Param, f.Err.Error(), f.Header.Get("X-Debug"), ConnectionFailureAll(errors.New(tc.input), keys, proxy).Err.Error()} {
					if got != tc.want {
						t.Fatal("failure exit retained overlapping credential bytes")
					}
				}
				var raw map[string]string
				if json.Unmarshal(f.Raw, &raw) != nil || raw["error"] != tc.want {
					t.Fatal("error body lost safe JSON contents")
				}
			}
		})
	}
}

func TestRedactOverlapKeepsLogAddressBoundary(t *testing.T) {
	proxy := &url.URL{Host: "proxy.test:8123", User: url.UserPassword("9123", "123456789")}
	text := "proxy.test:8123 -9123456789"
	if Redact(text, contract.Credential{}, proxy) != masked+" -"+masked || string(RedactBytes([]byte(text), contract.Credential{}, proxy)) != masked+" -"+masked {
		t.Fatal("single-key helpers missed overlapping proxy materials")
	}
	err := RedactErr(errors.New(text), contract.Credential{}, proxy)
	if err.Error() != "proxy.test:8123 -"+masked {
		t.Fatal("log redaction changed address boundary")
	}
	original := errors.New("ordinary connection failure")
	if !errors.Is(RedactErrAll(original, nil), original) || RedactErrAll(nil, nil) != nil {
		t.Fatal("unchanged error lost")
	}
	key := contract.NewCredential([]byte(strings.Repeat("a", 1000)))
	if RedactAll(strings.Repeat("a", 10000), []contract.Credential{key}) != masked {
		t.Fatal("repeated complete matches left a partial echo")
	}
}
