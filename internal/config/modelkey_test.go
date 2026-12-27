package config

import (
	"errors"
	"strings"
	"testing"
)

func chainText(err error) string {
	var parts []string
	for err != nil {
		parts = append(parts, err.Error())
		err = errors.Unwrap(err)
	}
	return strings.Join(parts, " | ")
}

func TestAccountFileRejectsCallerNamesEqualByModelKey(t *testing.T) {
	for _, c := range []struct {
		name, models, want string
	}{
		{"case only", `["MiniMax-M3.1-Flash","minimax-m3.1-flash"]`, `alias "minimax-m3.1-flash" is written in models[0] already`},
		{"surrounding space only", `["m"," m "]`, `alias " m " is written in models[0] already`},
		{"kelvin sign", `["k","K"]`, `alias "K" is written in models[0] already`},
		{"alias equal by key", `[{"name":"up1","alias":"m"},{"name":"up2","alias":"M"}]`, `alias "M" is written in models[0] already`},
		{"blank name", `["m","  "]`, "empty once its surrounding white space is removed"},
		{"blank alias", `[{"name":"up","alias":" "}]`, "empty once its surrounding white space is removed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw := `{"adapter":"some-adapter","models":` + c.models + `}`
			var invalid *AccountValidationError
			_, err := ParseAccountBytes("a", []byte(raw))
			if !errors.As(err, &invalid) || !strings.Contains(chainText(err), c.want) {
				t.Fatalf("ParseAccountBytes: %v, want an account validation error with %q", err, c.want)
			}
			d := acctDir(t)
			acctPut(t, d, "a.json", raw)
			if err := acctLoadErr(t, d); !strings.Contains(err.Error(), c.want) {
				t.Fatalf("LoadAccounts: %v, want an error with %q", err, c.want)
			}
			if _, _, err := ReadAccount(AccountPath(d, "a")); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("ReadAccount: %v, want an error with %q", err, c.want)
			}
		})
	}
}

func TestAccountFileKeepsUpstreamNamesDistinctByBytes(t *testing.T) {
	raw := `{"adapter":"some-adapter","models":[{"name":"Up","alias":"m"},{"name":"up","alias":"M"}]}`
	if _, err := ParseAccountBytes("a", []byte(raw)); err == nil {
		t.Fatal("two caller names equal by model key were accepted")
	}
	raw = `{"adapter":"some-adapter","models":[{"name":"Up","alias":"m"},{"name":"Up","alias":"n"}]}`
	if _, err := ParseAccountBytes("a", []byte(raw)); err == nil {
		t.Fatal("two caller names with one upstream name were accepted")
	}
	if _, err := ParseAccountBytes("a", []byte(`{"adapter":"some-adapter","models":[{"name":"Up","alias":"m"},{"name":"up","alias":"n"}]}`)); err != nil {
		t.Fatalf("upstream names differing only by case: %v", err)
	}
	if _, err := ParseAccountBytes("a", []byte(`{"adapter":"some-adapter","models":["M"]}`)); err != nil {
		t.Fatalf("one caller name: %v", err)
	}
}

func TestModelsSectionRejectsKeysEqualByModelKey(t *testing.T) {
	for _, c := range []struct {
		name, src, want string
	}{
		{"two keys equal by case", "models:\n  MiniMax-M3.1-Flash: {}\n  minimax-m3.1-flash: {}\n", `are the same model`},
		{"two keys equal by surrounding space", "models:\n  m: {}\n  \" m \": {}\n", `are the same model`},
		{"two keys equal by kelvin sign", "models:\n  k: {}\n  \"\\u212a\": {}\n", `are the same model`},
		{"a blank key", "models:\n  \"  \": {}\n", "a model name is empty"},
		{"a blank fallback item", "models:\n  m:\n    fallback: [\" \"]\n", "has an empty name"},
		{"self fallback by case", "models:\n  m:\n    fallback: [M]\n", "duplicate or self fallback"},
		{"duplicate fallback by case", "models:\n  m:\n    fallback: [b, B]\n", "duplicate or self fallback"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path, msg := cfgErr(t, cfgHead+c.src)
			cfgHas(t, msg, c.want)
			if _, err := LoadForReload(path, ""); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("LoadForReload: %v, want an error with %q", err, c.want)
			}
		})
	}
	cfgOK(t, cfgHead+"models:\n  MiniMax-M3.1-Flash: {}\n  other: {}\n")
}
