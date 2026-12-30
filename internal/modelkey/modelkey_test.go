package modelkey

import (
	"strings"
	"testing"
)

var keyNames = []string{
	"", " ", "\t\n ", "m", "M", "model", "MODEL", "Model",
	" model ", "model ", " model", "\tmodel\n", "model x", "modelx",
	"minimax-m3.1-flash", "MiniMax-M3.1-Flash", " MINIMAX-M3.1-FLASH ",
	"k", "K", "\u212a", "kk", "k\u212a", "\u212aK",
	"s", "S", "\u017f", "ss", "s\u017f", "\u017fS",
	"\xff", "\xfe\xff", "\xffm", "m\xff", "\uFFFD",
	"\u0130", "i", "\u0131", "\u03c2", "\u03c3", "\u03a3",
	"a\u0000b", "\u00df", "ss",
}

func TestKeyEqualExactlyWhenEqualFoldAfterTrim(t *testing.T) {
	for _, a := range keyNames {
		for _, b := range keyNames {
			want := strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
			if got := Key(a) == Key(b); got != want {
				t.Errorf("Key(%q) == Key(%q) is %v, want %v (%q and %q)", a, b, got, want, Key(a), Key(b))
			}
			if got := Equal(a, b); got != want {
				t.Errorf("Equal(%q, %q) is %v, want %v", a, b, got, want)
			}
		}
	}
}

func TestKeyCases(t *testing.T) {
	for _, tc := range []struct {
		what string
		a, b string
		same bool
	}{
		{"ascii case", "MiniMax-M3.1-Flash", "minimax-m3.1-flash", true},
		{"ascii case both ways", "ABC", "abc", true},
		{"leading and trailing space", " model ", "model", true},
		{"tabs and newlines", "\tmodel\n", "model", true},
		{"kelvin sign", "\u212a", "k", true},
		{"kelvin sign with ascii", "\u212aELVIN", "kelvin", true},
		{"long s", "\u017f", "s", true},
		{"long s with ascii", "\u017ftreet", "street", true},
		{"invalid utf-8", "\xff", "\uFFFD", true},
		{"invalid utf-8 inside a name", "mo\xffdel", "mo\uFFFDdel", true},
		{"blank names share one key", " ", "\t\n", true},
		{"different names", "a", "b", false},
		{"inner space is kept", "a b", "ab", false},
		{"two invalid bytes are not one", "\xff\xff", "\xff", false},
		{"dotted capital i is not i", "\u0130", "i", false},
		{"sharp s is not ss", "\u00df", "ss", false},
	} {
		if got := Key(tc.a) == Key(tc.b); got != tc.same {
			t.Errorf("%s: Key(%q) == Key(%q) is %v, want %v (%q and %q)", tc.what, tc.a, tc.b, got, tc.same, Key(tc.a), Key(tc.b))
		}
		if got := Equal(tc.a, tc.b); got != tc.same {
			t.Errorf("%s: Equal(%q, %q) is %v, want %v", tc.what, tc.a, tc.b, got, tc.same)
		}
	}
}

func TestKeyOfBlankNameIsEmpty(t *testing.T) {
	for _, name := range []string{"", " ", "\t", "\n", " \t\r\n ", "\u00a0", "\u2003"} {
		if got := Key(name); got != "" {
			t.Errorf("Key(%q) is %q, want the empty string", name, got)
		}
	}
}

func TestKeyKeepsEveryOtherCharacter(t *testing.T) {
	for _, name := range []string{"model", "MiniMax-M3.1-Flash", "a.b-c_d", "模型", "m1", "  spaced  "} {
		trimmed := strings.TrimSpace(name)
		if got, want := []rune(Key(name)), []rune(trimmed); len(got) != len(want) {
			t.Fatalf("Key(%q) is %q, want one rune per rune of %q", name, got, trimmed)
		}
	}
}

func TestKeyIsStable(t *testing.T) {
	for _, name := range keyNames {
		if Key(Key(name)) != Key(name) {
			t.Errorf("Key(Key(%q)) is %q, want %q", name, Key(Key(name)), Key(name))
		}
	}
}

func TestNormalizeIsKeyWithASCIIUppercaseLowered(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{" MiniMax-M3.1-Flash\n", "minimax-m3.1-flash"},
		{"KELVIN", "kelvin"},
		{"İ", "İ"},
		{"σ", "Σ"},
		{"", ""},
	} {
		if got := Normalize(tc.name); got != tc.want {
			t.Errorf("Normalize(%q) is %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, a := range keyNames {
		for _, b := range keyNames {
			if got, want := Normalize(a) == Normalize(b), Key(a) == Key(b); got != want {
				t.Errorf("Normalize(%q) == Normalize(%q) is %v, but their keys being equal is %v", a, b, got, want)
			}
		}
	}
}

func TestPatternExpression(t *testing.T) {
	for _, tc := range []struct{ pattern, want string }{
		{"exact.name", `(?is)^exact\.name$`},
		{"vendor/*-m*", `(?is)^vendor/.*-m.*$`},
		{"re:model-(a|b)", `(?i)^(?:model-(a|b))$`},
		{"RE:x", `(?is)^RE:x$`},
	} {
		if got := PatternExpression(tc.pattern); got != tc.want {
			t.Errorf("PatternExpression(%q) is %q, want %q", tc.pattern, got, tc.want)
		}
	}
}
