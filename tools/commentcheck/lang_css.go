package main

import (
	"regexp"
	"strconv"
	"strings"
)

const cssEscape = `\\(?:[0-9A-Fa-f]{1,6}(?:\r\n|[ \t\r\n\f])?|[^0-9A-Fa-f\r\n\f])`

var (
	cssComment = regexp.MustCompile(`^/\*(?s:.*?)\*/`)
	cssEscaped = regexp.MustCompile(cssEscape)
	cssName    = regexp.MustCompile(`^[#@]?(?:[A-Za-z0-9_-]|[^\x00-\x7F]|` + cssEscape + `)+`)
	cssQuoted  = regexp.MustCompile(`^\([ \t\r\n\f]*["']`)
	cssTarget  = regexp.MustCompile(`^\([ \t\r\n\f]*(?:[^"'()\\ \x00-\x1F\x7F]|` + cssEscape + `)*[ \t\r\n\f]*\)`)
	cssText    = regexp.MustCompile(`^(?:"(?:[^"\\\r\n\f]|\\\r\n|\\(?s:.))*"|'(?:[^'\\\r\n\f]|\\\r\n|\\(?s:.))*')`)
)

func scanCSS(s *scan, source string) {
	lines := lineIndex{source}
	for pos := 0; pos < len(source); {
		rest, length, problem := source[pos:], 0, ""
		switch {
		case strings.HasPrefix(rest, "/*"):
			length, problem = len(cssComment.FindString(rest)), "unterminated block comment"
			if length > 0 {
				s.comment(lines.at(pos), rest[:length], "/*", "*/")
			}
		case strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "<!--") || strings.HasPrefix(rest, "-->"):
			s.prohibit(lines.at(pos), "")
			length = 2
		case rest[0] == '"' || rest[0] == '\'':
			length, problem = len(cssText.FindString(rest)), "unterminated string"
		default:
			length, problem = cssToken(rest), "malformed url()"
		}
		if length == 0 {
			s.unparsable(lines.at(pos), &sourceError{pos, problem})
			return
		}
		pos += length
	}
}

func cssToken(rest string) int {
	name := cssName.FindString(rest)
	following := rest[len(name):]
	if !strings.EqualFold(cssDecode(name), "url") || !strings.HasPrefix(following, "(") || cssQuoted.MatchString(following) {
		return max(len(name), 1)
	}
	target := cssTarget.FindString(following)
	if target == "" {
		return 0
	}
	return len(name) + len(target)
}

func cssDecode(name string) string {
	return cssEscaped.ReplaceAllStringFunc(name, func(escape string) string {
		code, err := strconv.ParseInt(strings.TrimSpace(escape[1:]), 16, 32)
		if err != nil {
			return escape[1:]
		}
		return string(rune(code))
	})
}
