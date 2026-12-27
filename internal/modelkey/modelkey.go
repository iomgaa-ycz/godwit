package modelkey

import (
	"strings"
	"unicode"
)

func Key(name string) string {
	return strings.Map(minFold, strings.TrimSpace(name))
}

func minFold(r rune) rune {
	lowest := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < lowest {
			lowest = f
		}
	}
	return lowest
}

func Equal(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
