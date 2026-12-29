package redact

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestErrorTextBoundsAndPatterns(t *testing.T) {
	cases := []struct{ input, want string }{
		{" a\n\t b  ", "a b"},
		{"a\xffb", "a�b"},
		{"api_key: value", "api_key: [redacted]"},
		{"api_key: visible'private", "api_key: [redacted]"},
		{`{"api_key":"private-value"}`, `{"api_key":"[redacted]"}`},
		{"https://person:password@example.invalid/path?q=private", "[redacted URL]"},
		{"192.0.2.3 [2001:db8::1]", "[redacted IP] [redacted IP]"},
		{strings.Repeat("界", 501), strings.Repeat("界", 500) + "…"},
		{strings.Repeat(" ", 8191) + "界tail", ""},
		{strings.Repeat(" ", 8192) + "beyond-prefix", ""},
	}
	for _, tc := range cases {
		if got := ErrorText(tc.input, nil, 500); got != tc.want || !utf8.ValidString(got) {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestErrorTextCredentialForms(t *testing.T) {
	sample := "fake +<&value>"
	encoded, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	forms := Forms([]contract.Credential{contract.NewCredential([]byte(sample))}, nil, true)
	for _, value := range []string{sample, url.QueryEscape(sample), string(encoded[1 : len(encoded)-1])} {
		if got := ErrorText("before "+value+" after", forms, 500); got != "before "+Masked+" after" {
			t.Fatalf("got %q", got)
		}
	}
}

func TestErrorTextMasksURLsContainingRedactionMarkers(t *testing.T) {
	material := contract.NewCredential([]byte("fake-ledger-key"))
	forms := Forms([]contract.Credential{material}, nil, true)
	for _, input := range []string{
		"https://fake-ledger-key@upstream.invalid/private?token=private-value",
		"https://upstream.invalid/fake-ledger-key/private?token=private-value",
		"https://upstream.invalid/private?credential=fake-ledger-key&token=private-value",
		`https:\/\/fake-ledger-key@upstream.invalid\/private?token=private-value`,
	} {
		for index, text := range []string{input, Replace(input, forms)} {
			want := "before [redacted URL] after"
			if index == 0 {
				want = "before " + Masked + " after"
			}
			if got := ErrorText("before "+text+" after", forms, 500); got != want {
				t.Fatalf("masked URL %q, want %q", got, want)
			}
		}
	}
	scheme := contract.NewCredential([]byte("https"))
	if got := ErrorText(Replace("https://host.invalid/path?q=private", Forms([]contract.Credential{scheme}, nil, true)), Forms([]contract.Credential{scheme}, nil, true), 500); got != "[redacted URL]" {
		t.Fatalf("masked scheme %q", got)
	}
}

func TestErrorTextKeepsWholeMaterialsMaskedAcrossPatterns(t *testing.T) {
	for _, sample := range []string{
		"fake-prefix-192.0.2.3-private-suffix",
		"fake-prefix-[2001:db8::1]-private-suffix",
		"fake-prefix-https://host.invalid/private?x=y-suffix",
		"fake-prefix-api_key: value-private-suffix",
	} {
		forms := KeyForms(contract.NewCredential([]byte(sample)))
		for _, form := range forms {
			if got := ErrorText("bad "+form+" tail", forms, 500); got != "bad "+Masked+" tail" {
				t.Fatalf("material was only partly masked: %q", got)
			}
		}
	}
	proxy, err := url.Parse("http://fake-prefix-192.0.2.3-private-suffix:fake-password@proxy.invalid:8123")
	if err != nil {
		t.Fatal(err)
	}
	forms := Forms(nil, []*url.URL{proxy}, true)
	if got := ErrorText("bad "+proxy.User.Username()+" tail", forms, 500); got != "bad "+Masked+" tail" {
		t.Fatalf("proxy material %q", got)
	}
}

func TestErrorTextMasksEveryPreRedactedURLComponent(t *testing.T) {
	for _, source := range []string{"https://upstream.invalid/private?token=private-value", `https:\/\/upstream.invalid\/private?token=private-value`, "https://upstream.invalid/private?token=private'value"} {
		for start := range len(source) {
			for end := start + 1; end <= len(source); end++ {
				proxy := &url.URL{Scheme: "http", Host: "proxy.invalid:8123", User: url.UserPassword(source[start:end], "fake-password")}
				forms := Forms(nil, []*url.URL{proxy}, true)
				text := Replace(source, forms)
				got := ErrorText(text, forms, 500)
				if got != Masked && got != "[redacted]" && got != "[redacted URL]" {
					t.Fatalf("component %d:%d retained URL material: %q", start, end, got)
				}
			}
		}
	}
}

func TestManagementSecretsKeepsEverythingElse(t *testing.T) {
	for input, want := range map[string]string{
		"gwk_00000000": Masked, "x-gwa_00000000.json": "x-" + Masked + ".json", "std-1": "std-1", "10.0.0.1  a": "10.0.0.1  a", "": "",
	} {
		if got := ManagementSecrets(input); got != want {
			t.Fatalf("%q: got %q, want %q", input, got, want)
		}
	}
}

func TestErrorTextMasksManagementTokens(t *testing.T) {
	token := "gwa_" + strings.Repeat("aZ0_-", 8)
	for input, want := range map[string]string{ //nolint:gosec
		"refused " + token + ", retry":                   "refused " + Masked + ", retry",
		`{"header":"Bearer ` + token + `"}`:              `{"header":"Bearer ` + Masked + `"}`,
		token + " " + token:                              Masked + " " + Masked,
		"x" + token:                                      "x" + Masked,
		"api_key: " + token:                              "api_key: " + Masked,
		"see https://admin.invalid/x?token=" + token:     "see " + Masked,
		"the prefix gwa_ and gwa_0000000 are not tokens": "the prefix gwa_ and gwa_0000000 are not tokens",
		"gwa_00000000":                                   Masked,
		"gwk_00000000":                                   Masked,
		`{"key":"gwk_00000000"} and gwk_0000000`:         `{"key":"` + Masked + `"} and gwk_0000000`,
		"gwx_00000000":                                   "gwx_00000000",
	} {
		if got := ErrorText(input, nil, 500); got != want {
			t.Fatalf("%q: got %q, want %q", input, got, want)
		}
	}
	if got := ErrorText(strings.Repeat("x", 8150)+" "+token, nil, 9000); strings.Contains(got, token[:13]) {
		t.Fatal("a token cut at the length limit was shown")
	}
}
