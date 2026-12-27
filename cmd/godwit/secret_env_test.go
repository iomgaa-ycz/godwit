package main

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
)

const secretEnvWant = "load management key: admin.secret_env must name an environment variable holding at least 32 bytes without surrounding whitespace; write the variable's name there, not the key itself"

func TestStartupSecretEnvFailureNamesOnlyTheField(t *testing.T) {
	random := func() string {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(b)
	}
	lower := loadMarker + random()
	for !strings.ContainsAny(lower, "abcdef") {
		lower = loadMarker + random()
	}
	upper := loadMarker + strings.ToUpper(random())
	if name := regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`); name.MatchString(lower) || !name.MatchString(upper) {
		t.Fatal("sample shapes")
	}
	for _, tc := range []struct{ name, secretEnv, value string }{
		{"lower-case hex as the name", lower, ""},
		{"upper-case hex as the name", upper, ""},
		{"variable too short", "GODWIT_T01S_SHORT_ADMIN", loadMarker + "short"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile("http://127.0.0.1:1")})
			write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: "+tc.secretEnv+"\n")
			if tc.value != "" {
				t.Setenv(tc.secretEnv, tc.value)
			}
			requireStartupFailure(t, d.config, secretEnvWant, 1, false)
		})
	}
}
