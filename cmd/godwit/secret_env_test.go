package main

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
)

const secretEnvWant = ": admin.secret_env has been removed; set admin.state_dir and create the first administrator with 'godwit admin init' or the bootstrap token file"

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
		{"a variable that is set", "GODWIT_T01S_SET_ADMIN", loadMarker + random()},
	} {
		for layout, tail := range map[string]string{"alone": "", "beside state_dir": "  state_dir: /nonexistent/" + loadMarker + "\n"} {
			t.Run(tc.name+" "+layout, func(t *testing.T) {
				d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile("http://127.0.0.1:1")})
				write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: "+tc.secretEnv+"\n"+tail)
				if tc.value != "" {
					t.Setenv(tc.secretEnv, tc.value)
				}
				want := "load configuration " + d.config + secretEnvWant
				requireStartupFailure(t, d.config, want, 1, false)
				for _, args := range [][]string{{"admin", "init", "-config", d.config}, {"admin", "reset-password", "-config", d.config, "-username", "admin"}} {
					var stdout, stderr strings.Builder
					if code := cli(t.Context(), args, &stdout, &stderr); code != exitFailure || stdout.Len() != 0 || stderr.String() != "godwit: "+want+"\n" {
						t.Fatalf("%v: exit %d, stderr %q", args, code, &stderr)
					}
				}
			})
		}
	}
}

func TestStartupNeedsAStateDirectory(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile("http://127.0.0.1:1")})
	write(t, d.config, readFile(t, d.config)+"admin:\n  allow_remote: true\n")
	requireStartupFailure(t, d.config, "load configuration "+d.config+": admin.state_dir is required", 1, false)
}
