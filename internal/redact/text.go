package redact

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	maskedTokenPattern = regexp.MustCompile(`[^\s<>"]*` + regexp.QuoteMeta(Masked) + `(?:` + regexp.QuoteMeta(Masked) + `|[^\s<>"])*`)
	keyPattern         = regexp.MustCompile(`(?i)api_key["']?\s*:\s*`)
	urlPattern         = regexp.MustCompile(`(?i)(?:[a-z]|` + regexp.QuoteMeta(Masked) + `)(?:[a-z0-9+.-]|` + regexp.QuoteMeta(Masked) + `)*:(?:\\?/){2}(?:` + regexp.QuoteMeta(Masked) + `|[^\s<>"])+`)
	ipv4Pattern        = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	adminTokenPattern  = regexp.MustCompile(`gw[ak]_[A-Za-z0-9_-]{8,}`)
	ipv6Pattern        = regexp.MustCompile(`\[[0-9a-fA-F:.%a-zA-Z0-9_-]*:[0-9a-fA-F:.%a-zA-Z0-9_-]*\]`)
)

func Text(s string, limit int) string {
	s = strings.ToValidUTF8(s, "�")
	n := 0
	for i := range s {
		if n == limit {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

func ManagementSecrets(s string) string { return adminTokenPattern.ReplaceAllString(s, Masked) }

func errorPrefix(s string, forms []string) string {
	if len(s) <= 8192 {
		return s
	}
	end := 8192
	for {
		previous := end
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		for _, form := range forms {
			if len(form) < 2 {
				continue
			}
			start := max(0, end-len(form)+1)
			stop := end + min(len(s)-end, len(form)-1)
			if i := strings.Index(s[start:stop], form); i >= 0 {
				end = start + i
			}
		}
		if end == previous {
			return s[:end]
		}
	}
}

func ErrorText(s string, forms []string, limit int) string {
	s = errorPrefix(s, forms)
	covered := coverForms(s, forms)
	mark := func(start, end int, kind byte) {
		if covered == nil {
			covered = make([]byte, len(s))
		}
		for i := start; i < end; i++ {
			covered[i] = max(covered[i], kind)
		}
	}
	for _, match := range keyPattern.FindAllStringIndex(s, -1) {
		start, end := keyValue(s, match[1])
		mark(start, end, maskValue)
	}
	for _, match := range maskedTokenPattern.FindAllStringIndex(s, -1) {
		mark(match[0], match[1], maskValue)
	}
	for _, match := range adminTokenPattern.FindAllStringIndex(s, -1) {
		mark(match[0], match[1], maskCredential)
	}
	for _, match := range urlPattern.FindAllStringIndex(s, -1) {
		mark(match[0], match[1], maskURL)
	}
	for _, pattern := range []*regexp.Regexp{ipv4Pattern, ipv6Pattern} {
		for _, match := range pattern.FindAllStringIndex(s, -1) {
			mark(match[0], match[1], maskAddress)
		}
	}
	s = replaceCovered(s, covered)
	return Text(strings.Join(strings.Fields(s), " "), limit)
}

func keyValue(s string, start int) (int, int) {
	if start == len(s) {
		return start, start
	}
	if quote := s[start]; quote == '"' || quote == '\'' {
		start++
		for end := start; end < len(s); end++ {
			switch s[end] {
			case '\\':
				end++
			case quote:
				return start, end
			}
		}
		return start, len(s)
	}
	for i, r := range s[start:] {
		if unicode.IsSpace(r) || strings.ContainsRune(",;)]}", r) {
			return start, start + i
		}
	}
	return start, len(s)
}
