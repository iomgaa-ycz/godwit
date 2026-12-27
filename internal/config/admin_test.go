package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const secretEnvError = "admin.secret_env must name an environment variable holding at least 32 bytes without surrounding whitespace; write the variable's name there, not the key itself"

type secretEnvSample struct{ name, value string }

func misfiledKeys(t *testing.T) []secretEnvSample {
	t.Helper()
	random := func() string {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(b)
	}
	lower := random()
	for !strings.ContainsAny(lower, "abcdef") {
		lower = random()
	}
	pure := strings.ToUpper(random())
	if !strings.ContainsRune("ABCDEF", rune(pure[0])) {
		pure = "A" + pure[1:]
	}
	samples := []secretEnvSample{{"lower-case hex with marker", "ZQX7" + lower}, {"upper-case hex with marker", "ZQX7" + strings.ToUpper(random())}, {"plain upper-case hex", pure}}
	name := regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	if name.MatchString(samples[0].value) || !name.MatchString(samples[1].value) || !name.MatchString(pure) || !regexp.MustCompile(`^[0-9A-F]{64}$`).MatchString(pure) {
		t.Fatal("sample shapes")
	}
	return samples
}

func TestAdminSecretEnvNeverEchoesWhatWasFilledIn(t *testing.T) {
	for _, tc := range append([]secretEnvSample{{"empty name", ""}}, misfiledKeys(t)...) {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := os.LookupEnv(tc.value); ok {
				t.Fatal("the sample names a set variable")
			}
			_, err := Admin{SecretEnv: tc.value}.Secret()
			if err == nil || err.Error() != secretEnvError || tc.value != "" && strings.Contains(err.Error(), tc.value) || strings.Contains(err.Error(), "ZQX7") {
				t.Fatalf("got %v, want %q without the sample", err, secretEnvError)
			}
		})
	}
}

func TestAdminOptionalAndEnvironmentValidation(t *testing.T) {
	if cfgOK(t, cfgHead).Admin != nil {
		t.Fatal("management enabled by default")
	}
	cfgErr(t, cfgHead+"admin: {}\n")
	cfgErr(t, cfgHead+"admin:\n  secret_env: TEST_ADMIN_KEY\n  typo: true\n")
	cfg := cfgOK(t, cfgHead+"admin:\n  secret_env: TEST_ADMIN_KEY\n")
	if cfg.Admin == nil || cfg.Admin.AllowRemote {
		t.Fatal("admin defaults")
	}

	if err := os.Unsetenv("TEST_ADMIN_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Admin.Secret(); err == nil || err.Error() != secretEnvError || strings.Contains(err.Error(), "TEST_ADMIN_KEY") {
		t.Fatal("missing environment accepted or its name exposed")
	}
	key := rand.Text() + rand.Text()
	for _, tc := range []secretEnvSample{{"empty", ""}, {"short", key[:31]}, {"leading space", " " + key}, {"trailing newline", key + "\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TEST_ADMIN_KEY", tc.value)
			if _, err := cfg.Admin.Secret(); err == nil || err.Error() != secretEnvError || tc.value != "" && strings.Contains(err.Error(), tc.value) {
				t.Fatal("invalid key accepted or exposed")
			}
		})
	}
	t.Setenv("TEST_ADMIN_KEY", key)
	if value, err := cfg.Admin.Secret(); err != nil || value != key {
		t.Fatal("valid key rejected")
	}
	if SameAdmin(cfg.Admin, &Admin{SecretEnv: "NEW"}) || SameAdmin(cfg.Admin, nil) || !SameAdmin(cfg.Admin, &Admin{SecretEnv: "TEST_ADMIN_KEY"}) {
		t.Fatal("restart field comparison")
	}
}

const adminHead = cfgHead + "admin:\n  secret_env: TEST_ADMIN_KEY\n"

func proxyPrefixes(t *testing.T, src string) ([]string, *[]string) {
	t.Helper()
	cfg := cfgOK(t, src)
	prefixes, err := cfg.Admin.TrustedPrefixes()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p.String()
	}
	return out, cfg.Admin.TrustedProxies
}

func TestTrustedProxiesThreeStates(t *testing.T) {
	defaults, field := proxyPrefixes(t, adminHead)
	if field != nil {
		t.Fatal("omitted field decoded as present")
	}
	if want := []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}; !slices.Equal(defaults, want) {
		t.Fatalf("default set %v", defaults)
	}
	none, field := proxyPrefixes(t, adminHead+"  trusted_proxies: []\n")
	if field == nil || *field == nil || len(*field) != 0 || len(none) != 0 {
		t.Fatalf("explicit empty list: %v %v", field, none)
	}
	listed, field := proxyPrefixes(t, adminHead+"  trusted_proxies: [\"192.0.2.0/24\", \"198.51.100.7\", \"2001:db8::1\", \"2001:db8:1::/48\"]\n")
	if field == nil || len(*field) != 4 || !slices.Equal(listed, []string{"192.0.2.0/24", "198.51.100.7/32", "2001:db8::1/128", "2001:db8:1::/48"}) {
		t.Fatalf("explicit list: %v", listed)
	}
	for _, remote := range []string{"true", "false"} {
		got, _ := proxyPrefixes(t, adminHead+"  allow_remote: "+remote+"\n  trusted_proxies: [\"10.0.0.0/8\"]\n")
		if !slices.Equal(got, []string{"10.0.0.0/8"}) {
			t.Fatal(remote, got)
		}
	}
}

func TestTrustedProxiesPrefixNormalization(t *testing.T) {
	for entry, want := range map[string]string{
		"10.1.2.3/8":             "10.0.0.0/8",
		"192.0.2.9":              "192.0.2.9/32",
		"::ffff:192.0.2.9":       "192.0.2.9/32",
		"::ffff:192.0.2.0/120":   "192.0.2.0/24",
		"::ffff:0:0/96":          "0.0.0.0/0",
		"::ffff:10.1.2.3/104":    "10.0.0.0/8",
		"2001:db8::dead:beef/32": "2001:db8::/32",
		"fc00::/7":               "fc00::/7",
		"::1":                    "::1/128",
	} {
		got, _ := proxyPrefixes(t, adminHead+"  trusted_proxies: [\""+entry+"\"]\n")
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v want %s", entry, got, want)
		}
	}
}

func TestTrustedProxiesRejectedShapes(t *testing.T) {
	for name, field := range map[string]string{
		"null":             "trusted_proxies: null\n",
		"empty value":      "trusted_proxies:\n",
		"tilde":            "trusted_proxies: ~\n",
		"scalar":           "trusted_proxies: 10.0.0.0/8\n",
		"mapping":          "trusted_proxies: {a: b}\n",
		"null item":        "trusted_proxies: [null]\n",
		"empty item":       "trusted_proxies:\n    -\n",
		"empty string":     "trusted_proxies: [\"\"]\n",
		"blank":            "trusted_proxies: [\" \"]\n",
		"padded":           "trusted_proxies: [\" 10.0.0.1\"]\n",
		"none":             "trusted_proxies: [none]\n",
		"word":             "trusted_proxies: [localhost]\n",
		"zone":             "trusted_proxies: [\"fe80::1%eth0\"]\n",
		"zone cidr":        "trusted_proxies: [\"fe80::%eth0/64\"]\n",
		"bad ip":           "trusted_proxies: [\"10.0.0.256\"]\n",
		"bad bits":         "trusted_proxies: [\"10.0.0.0/33\"]\n",
		"mapped cidr 95":   "trusted_proxies: [\"::ffff:10.0.0.0/95\"]\n",
		"mapped cidr 64":   "trusted_proxies: [\"::ffff:0:0/64\"]\n",
		"nested list":      "trusted_proxies: [[10.0.0.0/8]]\n",
		"mapping item":     "trusted_proxies: [{a: b}]\n",
		"one bad among ok": "trusted_proxies: [\"10.0.0.0/8\", \"nope\"]\n",
		"misspelled field": "trusted_proxy: [\"10.0.0.0/8\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, remote := range []string{"true", "false"} {
				_, msg := cfgErr(t, adminHead+"  allow_remote: "+remote+"\n  "+field)
				if !strings.Contains(msg, "line ") {
					t.Fatal("rejected for another reason", msg)
				}
			}
		})
	}
	_, msg := cfgErr(t, adminHead+"  trusted_proxies: [\"10.0.0.0/8\", null]\n")
	if !strings.Contains(msg, "trusted_proxies[1]") || !strings.Contains(msg, "line 5") {
		t.Fatal("error lacks the field and line", msg)
	}
}

func TestTrustedProxiesRejectedThroughAliases(t *testing.T) {
	anchored := func(node, admin string) string {
		return cfgHead + "plugins:\n  - id: p\n    config: &x " + node + "\n" + admin
	}
	const head = "admin:\n  secret_env: TEST_ADMIN_KEY\n"
	for name, src := range map[string]string{
		"null alias":      anchored("null", head+"  trusted_proxies: *x\n"),
		"list alias item": anchored("null", head+"  trusted_proxies: [*x]\n"),
		"scalar alias":    anchored("10.0.0.0/8", head+"  trusted_proxies: *x\n"),
		"admin alias":     anchored("{secret_env: TEST_ADMIN_KEY, trusted_proxies: [none]}", "admin: *x\n"),
		"merged mapping":  anchored("{trusted_proxies: [null]}", head+"  <<: *x\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, msg := cfgErr(t, src); !strings.Contains(msg, "line ") || name != "scalar alias" && !strings.Contains(msg, "trusted_proxies") {
				t.Fatal("rejected for another reason", msg)
			}
		})
	}
	cfg := cfgOK(t, anchored("[\"10.0.0.0/8\"]", head+"  trusted_proxies: *x\n"))
	if got, err := cfg.Admin.TrustedPrefixes(); err != nil || len(got) != 1 || got[0].String() != "10.0.0.0/8" {
		t.Fatal(got, err)
	}
}

func TestTrustedProxiesKeepStrictDecoding(t *testing.T) {
	cfgErr(t, adminHead+"  trusted_proxies: [\"10.0.0.0/8\"]\n  typo: true\n")
	cfgErr(t, adminHead+"  trusted_proxies: [\"10.0.0.0/8\"]\n---\n"+adminHead)
	cfgErr(t, adminHead+"  trusted_proxies: [\"10.0.0.0/8\"]\n  trusted_proxies: []\n")
}

func TestSameAdminComparesProxyValuesNotPointers(t *testing.T) {
	decode := func(extra string) *Admin {
		t.Helper()
		return cfgOK(t, adminHead+extra).Admin
	}
	omitted, empty, empty2, list, list2, other := decode(""), decode("  trusted_proxies: []\n"), decode("  trusted_proxies: []\n"), decode("  trusted_proxies: [\"10.0.0.0/8\"]\n"), decode("  trusted_proxies: [\"10.0.0.0/8\"]\n"), decode("  trusted_proxies: [\"10.0.0.0/16\"]\n")
	if empty.TrustedProxies == empty2.TrustedProxies || list.TrustedProxies == list2.TrustedProxies {
		t.Fatal("decodes share pointers; the test cannot tell identity from value")
	}
	for name, tc := range map[string]struct {
		a, b *Admin
		same bool
	}{
		"omitted twice":         {omitted, decode(""), true},
		"empty twice":           {empty, empty2, true},
		"list twice":            {list, list2, true},
		"omitted against empty": {omitted, empty, false},
		"empty against omitted": {empty, omitted, false},
		"omitted against list":  {omitted, list, false},
		"empty against list":    {empty, list, false},
		"list content changed":  {list, other, false},
		"list order changed":    {decode("  trusted_proxies: [\"10.0.0.0/8\", \"192.0.2.1\"]\n"), decode("  trusted_proxies: [\"192.0.2.1\", \"10.0.0.0/8\"]\n"), false},
		"remote flag changed":   {omitted, decode("  allow_remote: true\n"), false},
		"secret env changed":    {omitted, &Admin{SecretEnv: "OTHER"}, false},
		"both absent":           {nil, nil, true},
		"one absent":            {omitted, nil, false},
	} {
		if got := SameAdmin(tc.a, tc.b); got != tc.same {
			t.Errorf("%s: SameAdmin = %t", name, got)
		}
	}
}
