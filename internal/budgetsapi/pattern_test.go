package budgetsapi

import (
	"runtime"
	"strings"
	"testing"
)

func mustPattern(t *testing.T, text string) Pattern {
	t.Helper()
	p, err := ParsePattern(text)
	if err != nil {
		t.Fatalf("ParsePattern(%q): %v", text, err)
	}
	return p
}

func TestPatternMatchesWholeNamesInAnyCase(t *testing.T) {
	for _, tc := range []struct {
		pattern   string
		match     []string
		different []string
	}{
		{" Claude-Opus-5-5 ", []string{"claude-opus-5-5", "CLAUDE-OPUS-5-5", " claude-opus-5-5 "}, []string{"claude-opus-5", "claude-opus-5-5-x", "x-claude-opus-5-5"}},
		{"claude-OPUS-*", []string{"claude-opus-", "Claude-Opus-5/5", "claude-opus-a\nb"}, []string{"claude-opus", "my-claude-opus-5"}},
		{"*/gpt-5*", []string{"/GPT-5", "team/a/gpt-5.5"}, []string{"gpt-5", "team/xgpt-5"}},
		{"a.b*", []string{"a.b", "A.Bc"}, []string{"axb"}},
		{"re:claude-(opus|sonnet)-.*", []string{"claude-opus-5", "CLAUDE-SONNET-5"}, []string{"claude-haiku-5", "x-claude-opus-5", "claude-opus-a\nb"}},
		{"re:(?-i)opus", []string{"opus", "OPUS", "Opus"}, []string{"opus-5"}},
		{"re:(?-i)OPUS", nil, []string{"opus", "OPUS", "Opus"}},
		{"\u0130", []string{"\u0130", " \u0130"}, []string{"i", "I"}},
		{"RE:x*", []string{"re:x", "RE:xy"}, []string{"x"}},
	} {
		p := mustPattern(t, tc.pattern)
		if p.String() != strings.TrimSpace(tc.pattern) || p.IsExpression() != strings.HasPrefix(tc.pattern, "re:") {
			t.Errorf("%q is kept as %q, expression %v", tc.pattern, p, p.IsExpression())
		}
		for _, name := range tc.match {
			if !p.Match(name) {
				t.Errorf("%q does not match %q", tc.pattern, name)
			}
		}
		for _, name := range tc.different {
			if p.Match(name) {
				t.Errorf("%q matches %q", tc.pattern, name)
			}
		}
	}
	if !(Pattern{}).Match("anything") {
		t.Error("no pattern does not match every model")
	}
}

func TestPatternLimits(t *testing.T) {
	for _, ok := range []string{
		strings.Repeat("m", 256),
		strings.Repeat("模", 256),
		strings.Repeat("*", 256),
		"re:(.*.*.*.*){99}",
		"re:a{996}",
		`re:\b{996}`,
		"re:(?:opus{1000}){0}",
		"re:(?:(?:a{0})*){600}",
		"re:(?:(?:a{0})+){600}",
		"re:(?:(?:a{0})?){600}",
		"re:(?:(?:)*){600}",
		"re:(?:(?:a*)*){400}",
		"re:(?:(?:a+)+){400}",
		"re:(?:(?:a?)?){400}",
		"re:(?:(?:a*?)*?){400}",
		`re:claude-\pL+`,
		`re:\pL{47}`,
	} {
		mustPattern(t, ok)
	}
	for text, want := range map[string]string{
		"":                             "blank",
		" \t ":                         "blank",
		strings.Repeat("m", 257):       "256 characters",
		" " + strings.Repeat("m", 256): "256 characters",
		strings.Repeat("m", 256) + " ": "256 characters",
		"re:":                          "nothing after",
		"re:(":                         "does not compile",
		"re:a)|(?:b":                   "does not compile",
		"re:\\Qa":                      "as a whole name",
		"re:(.*.*.*.*){100}":           "1000 instructions",
		"re:a{997}":                    "1000 instructions",
		`re:\b{997}`:                   "1000 instructions",
		"re:(?:a{0}b{0}){1000}":        "1000 instructions",
		"re:((a{10}){10}){10}":         "instructions",
		"re:(?:a{1000}){1000}":         "does not compile",
		"re:" + strings.Repeat("(?:", 15) + "a" + strings.Repeat("){1000}", 15): "does not compile",
		" re: ":                          "nothing after",
		"re:" + strings.Repeat("(", 253): "does not compile",
	} {
		if _, err := ParsePattern(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParsePattern(%q) = %v, want an error with %q", text, err, want)
		}
	}
}

func TestOversizedPatternIsRejectedBeforeExpansion(t *testing.T) {
	nestedZeroMore := "x"
	for i := range 22 {
		if i%2 == 0 {
			nestedZeroMore = "(?:" + nestedZeroMore + "){0,}"
		} else {
			nestedZeroMore = "(?:" + nestedZeroMore + "){0,}?"
		}
	}
	nestedStarPlus := "a"
	for i := range 46 {
		if i%2 == 0 {
			nestedStarPlus = "(?:" + nestedStarPlus + ")*"
		} else {
			nestedStarPlus = "(?:" + nestedStarPlus + ")+"
		}
	}
	for _, text := range []string{
		"re:(?:" + strings.Repeat("()", 120) + "){1000}",
		"re:(?:" + strings.Repeat("^*", 120) + "){1000}",
		"re:(?:" + strings.Repeat("x?", 120) + "){1000}",
		"re:(?:" + strings.Repeat("a{0}", 60) + "){1000}",
		"re:" + strings.Repeat("^{0,999}", 31),
		"re:(?:" + strings.Repeat("^{0,99}", 35) + "){10}",
		"re:" + strings.Repeat("(?:){0,999}", 23),
		"re:(?:" + nestedZeroMore + "){998}",
		"re:(?:" + nestedStarPlus + "){996}",
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := ParsePattern(text)
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "instructions") {
			t.Fatalf("ParsePattern(%q) = %v, want an instruction limit error", text, err)
		}
		if strings.Contains(err.Error(), "(1001)") {
			t.Errorf("ParsePattern(%q) reported saturated count: %v", text, err)
		}
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 8<<20 {
			t.Errorf("ParsePattern(%q) allocated %d bytes, want at most %d", text, allocated, 8<<20)
		}
	}
}

func TestCompiledPatternMemoryIsBounded(t *testing.T) {
	cases := []string{
		`re:\b{990}(?-i:[\p{C}\p{Ll}\p{Mn}\p{Ps}\p{Po}\p{Sm}\p{Sk}\p{Nl}\p{Pf}])`,
		`re:[\p{Lo}\p{Ll}\p{Mn}\p{So}\p{Nd}\p{Sm}]{980}`,
		`re:[\pL\pM\pN]{985}`,
		`re:\pL{1,475}?`,
	}
	runtime.GC()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	kept := make([]Pattern, 0, len(cases))
	for _, text := range cases {
		p := mustPattern(t, text)
		if p.Match("") {
			t.Errorf("%q unexpectedly matched empty string", text)
		}
		kept = append(kept, p)
	}
	if !kept[0].Match("a") {
		t.Errorf("%q did not match a single lowercase letter", cases[0])
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(kept)
	if after.HeapAlloc > before.HeapAlloc && after.HeapAlloc-before.HeapAlloc > 2<<20 {
		t.Errorf("compiled patterns retained %d heap bytes, want at most %d", after.HeapAlloc-before.HeapAlloc, 2<<20)
	}
}
