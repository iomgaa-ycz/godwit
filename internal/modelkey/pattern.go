package modelkey

import (
	"regexp"
	"strings"
)

const ExpressionPrefix = "re:"

func Normalize(name string) string {
	return strings.Map(lowerASCII, Key(name))
}

func lowerASCII(r rune) rune {
	if 'A' <= r && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

func PatternExpression(pattern string) string {
	if rest, ok := strings.CutPrefix(pattern, ExpressionPrefix); ok {
		return "(?i)^(?:" + rest + ")$"
	}
	parts := strings.Split(pattern, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return "(?is)^" + strings.Join(parts, ".*") + "$"
}
