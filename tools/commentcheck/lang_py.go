package main

import (
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const mypyErrorCodes = `
abstract annotation-unchecked arg-type assert-type assignment attr-defined await-not-async call-arg
call-overload comparison-overlap deprecated dict-item empty-body exhaustive-match exit-return explicit-any
explicit-override func-returns-value has-type ignore-without-code import import-not-found import-untyped index
list-item literal-required maybe-unrecognized-str-typeform metaclass method-assign misc mutable-override
name-defined name-match narrowed-type-not-subtype no-any-return no-any-unimported no-overload-impl no-redef
no-untyped-call no-untyped-def operator overload-cannot-match overload-overlap override possibly-undefined
prop-decorator redundant-cast redundant-expr redundant-self return return-value safe-super str-bytes-safe
str-format syntax top-level-await truthy-bool truthy-function truthy-iterable type-abstract type-arg type-var
typeddict-item typeddict-readonly-mutated typeddict-unknown-key unimported-reveal union-attr unreachable
untyped-decorator unused-awaitable unused-coroutine used-before-def valid-newtype valid-type
var-annotated
`

var (
	pyTypeIgnore  = regexp.MustCompile(`^# type: ignore\[([^\]]+)\]$`)
	pyErrorCodes  = strings.Fields(mypyErrorCodes)
	pyPrefix      = regexp.MustCompile(`(?i)^(?:[rbuft]|br|rb|fr|rf|tr|rt)$`)
	pyLineEnd     = regexp.MustCompile(`^\r?\n`)
	pyTypeChecked = []string{"sdk/python/src/", "sdk/python/tests/"}
	pyOverlooked  = regexp.MustCompile(`(?:^|/)(?:\.|(?:node_modules|site-packages|__pycache__)/)`)
	pyCompound    = []string{
		"def", "class", "async", "if", "elif", "else", "for", "while", "with",
		"try", "except", "finally", "match", "case",
	}
)

var byteOrderMark = string(rune(0xFEFF))

type pyStatement struct {
	first   string
	text    int
	strings int
	other   bool
}

type pyLexer struct {
	scan      *scan
	source    string
	lines     lineIndex
	pos       int
	failed    bool
	statement pyStatement
}

func scanPython(s *scan, source string) {
	l := &pyLexer{scan: s, source: source, lines: lineIndex{source}}
	if strings.HasPrefix(source, byteOrderMark) {
		l.pos = len(byteOrderMark)
	}
	l.code(false)
	l.finish()
}

func (l *pyLexer) fail(offset int, message string) {
	if !l.failed {
		l.scan.unparsable(l.lines.at(offset), &sourceError{offset, message})
	}
	l.failed = true
	l.pos = len(l.source)
}

func (l *pyLexer) finish() {
	if l.statement.strings > 0 && !l.statement.other {
		l.scan.reject(l.lines.at(l.statement.text), ruleDocstring, messageDocstring)
	}
	l.statement = pyStatement{}
}

func (l *pyLexer) other(word string) {
	if l.statement.first == "" {
		l.statement.first = word
	}
	l.statement.other = true
}

func (l *pyLexer) comment() {
	start := l.pos
	for l.pos < len(l.source) && l.source[l.pos] != '\n' {
		l.pos++
	}
	text := l.source[start:l.pos]
	line := l.lines.at(start)
	if start == 0 && shebang.MatchString(text) {
		return
	}
	before := l.source[strings.LastIndexByte(l.source[:start], '\n')+1 : start]
	if typeIgnore(text) && strings.TrimSpace(before) != "" && pythonTypeChecked(l.scan.path) {
		return
	}
	l.scan.comment(line, text, "#", "")
}

func typeIgnore(text string) bool {
	match := pyTypeIgnore.FindStringSubmatch(text)
	return match != nil && !slices.ContainsFunc(strings.Split(match[1], ","), func(code string) bool {
		return !slices.Contains(pyErrorCodes, code)
	})
}

func pythonTypeChecked(filename string) bool {
	if info, err := os.Stat(strings.TrimSuffix(filename, ".py")); err == nil && info.IsDir() {
		return false
	}
	return path.Ext(filename) == ".py" && within(filename, pyTypeChecked) && !pyOverlooked.MatchString(filename)
}

func (l *pyLexer) code(nested bool) {
	start, depth := l.pos, 0
	for l.pos < len(l.source) {
		c := l.source[l.pos]
		switch {
		case c == '#':
			l.comment()
		case c == '\n' || c == ';':
			if depth == 0 && !nested {
				l.finish()
			}
			l.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			l.pos++
		case c == '\\':
			l.pos++
			l.pos += len(pyLineEnd.FindString(l.source[l.pos:]))
		case c == '"' || c == '\'':
			l.text("")
		case wordByte(c) && c != '$' || '0' <= c && c <= '9':
			l.word()
		case nested && depth == 0 && (c == '}' || c == ':'):
			return
		case c == '(' || c == '[' || c == '{':
			depth++
			l.pos++
			if c != '(' {
				l.other(string(c))
			}
		case c == ')' || c == ']' || c == '}':
			if depth--; depth < 0 {
				l.fail(l.pos, "unbalanced brackets")
				return
			}
			l.pos++
		case c == ':' && depth == 0 && slices.Contains(pyCompound, l.statement.first):
			l.pos++
			l.statement = pyStatement{}
		default:
			l.pos++
			l.other(string(c))
		}
	}
	if nested || depth > 0 {
		l.fail(start, "unbalanced brackets")
	}
}

func (l *pyLexer) word() {
	start := l.pos
	for l.pos < len(l.source) && (wordByte(l.source[l.pos]) && l.source[l.pos] != '$' || '0' <= l.source[l.pos] && l.source[l.pos] <= '9') {
		l.pos++
	}
	word := l.source[start:l.pos]
	if l.pos < len(l.source) && (l.source[l.pos] == '"' || l.source[l.pos] == '\'') && pyPrefix.MatchString(word) {
		l.text(strings.ToLower(word))
		return
	}
	l.other(word)
}

func (l *pyLexer) text(prefix string) {
	if l.statement.strings == 0 {
		l.statement.text = l.pos
	}
	l.statement.strings++
	saved := l.statement
	start := l.pos
	quote := l.source[l.pos : l.pos+1]
	if triple := strings.Repeat(quote, 3); strings.HasPrefix(l.source[l.pos:], triple) {
		quote = triple
	}
	l.pos += len(quote)
	formatted := strings.ContainsAny(prefix, "ft")
	named := formatted && !strings.Contains(prefix, "r")
	for l.pos < len(l.source) {
		rest := l.source[l.pos:]
		switch {
		case strings.HasPrefix(rest, quote):
			l.pos += len(quote)
			l.statement = saved
			return
		case named && strings.HasPrefix(rest, `\N{`):
			length := strings.IndexByte(rest, '}')
			if length < 0 {
				l.fail(start, "unterminated string")
				return
			}
			l.pos += length + 1
		case strings.HasPrefix(rest, "\\\r\n"):
			l.pos += 3
		case rest[0] == '\\' && formatted && len(rest) > 1 && (rest[1] == '{' || rest[1] == '}'):
			l.pos++
		case rest[0] == '\\' && len(rest) > 1:
			_, size := utf8.DecodeRuneInString(rest[1:])
			l.pos += 1 + size
		case rest[0] == '\n' && len(quote) == 1:
			l.fail(start, "unterminated string")
			return
		case formatted && strings.HasPrefix(rest, "{{"):
			l.pos += 2
		case formatted && rest[0] == '{':
			if !l.replacement(quote) {
				return
			}
		default:
			l.pos++
		}
	}
	l.fail(start, "unterminated string")
}

func (l *pyLexer) replacement(quote string) bool {
	start := l.pos
	l.pos++
	l.code(true)
	if l.pos >= len(l.source) {
		return false
	}
	if l.source[l.pos] == '}' {
		l.pos++
		return true
	}
	for l.pos++; l.pos < len(l.source); {
		switch c := l.source[l.pos]; {
		case c == '}':
			l.pos++
			return true
		case c == '{':
			if !l.replacement(quote) {
				return false
			}
		case strings.HasPrefix(l.source[l.pos:], quote):
			l.fail(start, "unterminated replacement field")
			return false
		default:
			l.pos++
		}
	}
	l.fail(start, "unterminated replacement field")
	return false
}
