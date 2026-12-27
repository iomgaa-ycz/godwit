package config

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestConvAccepted(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   string
	}{
		{"not written", "", ""},
		{"nothing after the colon", "    config:\n", "null"},
		{"null", "    config: null\n", "null"},
		{"empty map", "    config: {}\n", "{}"},
		{"every kind of value", `    config:
      name: "say \"hi\""
      neg: -12
      big: 18446744073709551615
      small: -9223372036854775808
      half: 1.5
      sci: 2e3
      enabled: true
      off: False
      none: ~
      text: yes
      nested: {x: [1, "two", {y: z}]}
      first: &anchor {k: v}
      again: *anchor
`, `{"name":"say \"hi\"","neg":-12,"big":18446744073709551615,"small":-9223372036854775808,` +
			`"half":1.5,"sci":2e3,"enabled":true,"off":false,"none":null,"text":"yes",` +
			`"nested":{"x":[1,"two",{"y":"z"}]},"first":{"k":"v"},"again":{"k":"v"}}`},
		{"keys in the order of the file", "    config: {zeta: 1, alpha: 2, mid: 3}\n", `{"zeta":1,"alpha":2,"mid":3}`},
		{"string tag keeps the text", "    config: {a: !!str 017}\n", `{"a":"017"}`},
		{"null tag on text that is null", "    config:\n      a: !!null\n      b: !!null null\n      c: !!null ~\n", `{"a":null,"b":null,"c":null}`},
		{"quoted values stay strings", `    config: ["2026-10-27", "017", "0x1F", ".inf"]` + "\n", `["2026-10-27","017","0x1F",".inf"]`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := cfgOK(t, cfgHead+"plugins:\n  - id: p\n"+tc.config).Plugins[0].Config
			if tc.want == "" {
				if got != nil {
					t.Errorf("Config = %q, want nil", got)
				}
				return
			}
			if string(got) != tc.want {
				t.Errorf("Config =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestConvSameBytesEveryTime(t *testing.T) {
	path, _ := cfgFile(t, cfgHead+"plugins:\n  - id: p\n    config: {b: [1.5, {c: d}], a: 2e3}\n")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Plugins[0].Config, second.Plugins[0].Config) {
		t.Errorf("two loads gave %s and %s", first.Plugins[0].Config, second.Plugins[0].Config)
	}
}

func TestConvRejected(t *testing.T) {
	const head = cfgHead + `plugins:
  - id: static-keys
    config:
      keys: [{id: lab, key: "sk-test-not-a-real-key"}]
`

	tests := []struct {
		name string
		body string
		path string
		line int
		text string
	}{
		{"unquoted date", "bad: 2026-10-27", "config.bad", 7, "put it in quotes"},
		{"binary", "bad: !!binary aGk=", "config.bad", 7, "!!binary"},
		{"octal", "bad: 017", "config.bad", 7, "must be decimal"},
		{"octal with 0o", "bad: 0o17", "config.bad", 7, "must be decimal"},
		{"hexadecimal", "bad: 0x1F", "config.bad", 7, "must be decimal"},
		{"underscore", "bad: 1_000", "config.bad", 7, "must be decimal"},
		{"beyond uint64", "bad: 18446744073709551616", "config.bad", 7, "outside int64 and uint64"},
		{"below int64", "bad: -9223372036854775809", "config.bad", 7, "outside int64 and uint64"},
		{"infinity", "bad: .inf", "config.bad", 7, "cannot write"},
		{"not a number", "bad: .nan", "config.bad", 7, "cannot write"},
		{"no digit before the point", "bad: .5", "config.bad", 7, "cannot write"},
		{"merge key", "<<: {a: 1}", "config", 7, "merge key"},
		{"key that is a number", "bad: {1: a}", "config.bad", 7, "must be a string"},
		{"key repeated", "bad: 1\nbad: 2", "config.bad", 8, "first given on line 7"},
		{"custom tag on a scalar", "bad: !foo x", "config.bad", 7, "!foo"},
		{"custom tag on a map", "bad: !foo {a: 1}", "config.bad", 7, "!foo"},
		{"deep in a list", "bad: [1, {k: 0x1F}]", "config.bad[1].k", 7, "must be decimal"},
		{"anchor in its own list", "bad: &a [*a]", "config.bad[0]", 7, "contains itself"},
		{"null tag on a number", "bad: !!null 123", "config.bad", 7, "not null"},

		{"custom tag on the key", "bad: !foo sk-test-not-a-real-key", "config.bad", 7, "!foo"},
		{"int tag on the key", "bad: !!int sk-test-not-a-real-key", "config.bad", 7, "must be decimal"},
		{"float tag on the key", "bad: !!float sk-test-not-a-real-key", "config.bad", 7, "cannot write"},
		{"bool tag on the key", "bad: !!bool sk-test-not-a-real-key", "config.bad", 7, "neither true nor false"},
		{"timestamp tag on the key", "bad: !!timestamp sk-test-not-a-real-key", "config.bad", 7, "put it in quotes"},
		{"null tag on the key", "bad: !!null sk-test-not-a-real-key", "config.bad", 7, "not null"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := "      " + strings.ReplaceAll(tc.body, "\n", "\n      ") + "\n"
			path, msg := cfgErr(t, head+body)
			cfgHas(t, msg, path, "static-keys", fmt.Sprintf("%s (line %d)", tc.path, tc.line), tc.text)
			if strings.Contains(msg, "sk-test-not-a-real-key") {
				t.Errorf("error holds the caller key: %s", msg)
			}
		})
	}
}

func TestConvAnchorLoops(t *testing.T) {
	tests := []struct {
		name, config, path string
		line               int
	}{
		{"whole subtree", "&loop {key: sk-test-not-a-real-key, keys: *loop}", "config.keys.keys", 5},
		{"whole subtree, a list", "&c [*c]", "config[0][0]", 5},
		{"two that point at each other", "{a: &x {b: &y [*x]}}", "config.a.b[0]", 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, msg := cfgErr(t, cfgHead+"plugins:\n  - id: p\n    config: "+tc.config+"\n")
			cfgHas(t, msg, path, fmt.Sprintf("%s (line %d)", tc.path, tc.line), "contains itself")
			if strings.Contains(msg, "sk-test-not-a-real-key") {
				t.Errorf("error holds the caller key: %s", msg)
			}
		})
	}
}
