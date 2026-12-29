package main

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tsKind int

const (
	tsWord tsKind = iota
	tsValue
	tsPunctuation
)

type tsToken struct {
	kind    tsKind
	text    string
	start   int
	end     int
	operand bool
	unclear bool
}

type tsComment struct {
	start int
	end   int
	text  string
	next  int
}

type tsSpan struct {
	start int
	last  int
	text  bool
}

type tsLexer struct {
	source   string
	jsx      bool
	pos      int
	tokens   []tsToken
	comments []tsComment
	spans    map[int]tsSpan
	problem  *sourceError
}

type tsBracket struct {
	open    string
	control bool
}

const messageSlash = "cannot tell a division, a regular expression and JSX apart here; add parentheses or move the operator to the end of the previous line"

var (
	tsExpressionWords = []string{
		"break", "case", "continue", "debugger", "default", "delete", "do", "else", "extends",
		"in", "instanceof", "new", "return", "throw", "typeof",
	}
	tsUnclearWords    = []string{"await", "of", "void", "yield"}
	tsTypeWords       = []string{"as", "satisfies"}
	tsControlWords    = []string{"if", "while", "for", "with"}
	tsOperators       = []string{"...", "=>", "++", "--", "!=", "==", "&&", "||", "??", "<=", "<<"}
	tsGenericArrow    = regexp.MustCompile(`^<\s*(?:const\s+)?[\pL_$][\pL\pN_$]*\s*(?:,|=[^>=]|extends\s+[^=>/\s])`)
	tsTypeParameters  = regexp.MustCompile(`^<\s*(?:const\s+)?([\pL_$][\pL\pN_$]*)(?:\s*,\s*[\pL_$][\pL\pN_$]*)*\s*>\s*\(`)
	tsPostfix         = []string{"++", "--", "!"}
	tsSignatureOpener = []string{"{", "}", ";", ",", "new"}
	tsNumber          = regexp.MustCompile(`^(?:0[xXoObB][0-9A-Fa-f_]+n?|0[0-7]*[89][0-9]*(?:\.[0-9]*)?(?:[eE][+-]?[0-9]+)?|0[0-7_]+|(?:[0-9][0-9_]*(?:\.(?:[0-9][0-9_]*)?)?|\.[0-9][0-9_]*)(?:[eE][+-]?[0-9][0-9_]*)?n?)`)
)

func lexTS(source string, jsx bool) *tsLexer {
	l := &tsLexer{source: source, jsx: jsx, spans: map[int]tsSpan{}}
	if strings.HasPrefix(source, "#!") {
		l.lineComment()
	}
	l.code(false)
	return l
}

func (l *tsLexer) fail(offset int, message string) {
	if l.problem == nil {
		l.problem = &sourceError{offset, message}
	}
	l.pos = len(l.source)
}

func (l *tsLexer) has(prefix string) bool {
	return strings.HasPrefix(l.source[l.pos:], prefix)
}

func (l *tsLexer) emit(kind tsKind, start int, operand bool) {
	l.tokens = append(l.tokens, tsToken{kind: kind, text: l.source[start:l.pos], start: start, end: l.pos, operand: operand})
}

func (l *tsLexer) punctuation(text string, operand bool) {
	l.pos += len(text)
	l.emit(tsPunctuation, l.pos-len(text), operand)
}

func (l *tsLexer) previous(back int) tsToken {
	if index := len(l.tokens) - back; index >= 0 {
		return l.tokens[index]
	}
	return tsToken{kind: tsPunctuation}
}

func (l *tsLexer) previousWord(words []string) bool {
	last := l.previous(1)
	return last.kind == tsWord && !memberAccess(l.previous(2)) && slices.Contains(words, last.text)
}

func memberAccess(token tsToken) bool {
	return token.kind == tsPunctuation && token.text == "."
}

func lineTerminator(text string) bool {
	r, _ := utf8.DecodeRuneInString(text)
	return tsLineBreak(r)
}

func tsLineBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
}

func tsSpace(r rune) bool {
	return unicode.IsSpace(r) || r == 0xFEFF || r == 0x200B
}

func (l *tsLexer) breaksAfter(token tsToken) bool {
	return strings.ContainsFunc(l.source[token.end:l.pos], tsLineBreak)
}

func (l *tsLexer) startsExpression() (starts, known bool) {
	last := l.previous(1)
	if last.operand && !last.unclear {
		return false, !l.breaksAfter(last)
	}
	return true, !last.unclear
}

func (l *tsLexer) lineComment() {
	start := l.pos
	for l.pos < len(l.source) && !lineTerminator(l.source[l.pos:]) {
		l.pos++
	}
	end := l.pos
	if end < len(l.source) && l.source[end] != '\n' {
		_, size := utf8.DecodeRuneInString(l.source[end:])
		end += size
	}
	l.comments = append(l.comments, tsComment{start, end, l.source[start:end], len(l.tokens)})
	l.pos = end
}

func (l *tsLexer) trivia() bool {
	for l.pos < len(l.source) {
		r, size := utf8.DecodeRuneInString(l.source[l.pos:])
		switch {
		case tsSpace(r):
			l.pos += size
		case l.has("//"):
			l.lineComment()
		case l.has("/*"):
			length := strings.Index(l.source[l.pos+2:], "*/")
			if length < 0 {
				l.fail(l.pos, "unterminated block comment")
				return false
			}
			start := l.pos
			l.pos += length + 4
			l.comments = append(l.comments, tsComment{start, l.pos, l.source[start:l.pos], len(l.tokens)})
		default:
			return true
		}
	}
	return false
}

func (l *tsLexer) code(nested bool) {
	var brackets []tsBracket
	start := l.pos
	for l.trivia() {
		c := l.source[l.pos]
		switch {
		case c == '"' || c == '\'' || c == '`':
			l.text(c)
		case tsNumber.MatchString(l.source[l.pos:]):
			l.number()
		case wordByte(c) || c == '#':
			l.word()
		case l.has("<!--") || l.has("-->") && l.firstOnLine():
			l.fail(l.pos, "HTML-style comment in script code")
		case c == '/' || c == '<' && l.jsx:
			l.slash(c, brackets)
		case c == '(':
			control := l.previousWord(tsControlWords) || l.previousWord([]string{"await"}) && l.previous(2).text == "for"
			brackets = append(brackets, tsBracket{"(", control})
			l.punctuation("(", false)
		case c == '[':
			brackets = append(brackets, tsBracket{open: "["})
			l.punctuation("[", false)
		case c == '{':
			brackets = append(brackets, tsBracket{open: "{"})
			l.punctuation("{", false)
		case c == '}' && len(brackets) == 0 && nested:
			return
		case c == ')' || c == ']' || c == '}':
			var ok bool
			if brackets, ok = l.closeBracket(brackets, string(c)); !ok {
				return
			}
		default:
			l.operator()
		}
	}
	if nested || len(brackets) > 0 {
		l.fail(start, "unbalanced brackets")
	}
}

func (l *tsLexer) closeBracket(brackets []tsBracket, closer string) ([]tsBracket, bool) {
	pairs := map[string]string{")": "(", "]": "[", "}": "{"}
	if len(brackets) == 0 || brackets[len(brackets)-1].open != pairs[closer] {
		l.fail(l.pos, "unbalanced brackets")
		return nil, false
	}
	last := brackets[len(brackets)-1]
	l.punctuation(closer, closer == "]" || closer == ")" && !last.control)
	l.tokens[len(l.tokens)-1].unclear = closer == "}"
	return brackets[:len(brackets)-1], true
}

func (l *tsLexer) slash(c byte, brackets []tsBracket) {
	starts, known := l.startsExpression()
	if c == '<' {
		if parameters, sure := l.typeParameters(brackets); parameters {
			starts, known = false, sure
		}
	}
	switch {
	case !known:
		l.fail(l.pos, messageSlash)
	case !starts:
		l.operator()
	case c == '/':
		l.regex()
	default:
		l.element()
	}
}

func (l *tsLexer) operator() {
	if l.source[l.pos] == '\\' {
		l.fail(l.pos, "escaped identifier")
		return
	}
	text := l.source[l.pos : l.pos+1]
	for _, operator := range tsOperators {
		if l.has(operator) {
			text = operator
			break
		}
	}
	if text == "<<" {
		l.punctuation("<", false)
		text = "<"
	}
	last, postfix := l.previous(1), slices.Contains(tsPostfix, text) && !l.breaksAfter(l.previous(1))
	l.punctuation(text, postfix && last.operand)
	l.tokens[len(l.tokens)-1].unclear = text == ">" || last.unclear && (postfix || text == "?")
}

func wordByte(c byte) bool {
	return c == '_' || c == '$' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c >= utf8.RuneSelf
}

func tsWordRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func (l *tsLexer) number() {
	start := l.pos
	l.pos += len(tsNumber.FindString(l.source[start:]))
	l.emit(tsValue, start, true)
}

func (l *tsLexer) word() {
	start := l.pos
	l.pos++
	for l.pos < len(l.source) {
		r, size := utf8.DecodeRuneInString(l.source[l.pos:])
		if tsSpace(r) || r < utf8.RuneSelf && !tsWordRune(r) {
			break
		}
		l.pos += size
	}
	text := l.source[start:l.pos]
	named := !memberAccess(l.previous(1))
	reserved := named && slices.Contains(tsExpressionWords, text)
	unclear := reserved && l.previousWord(tsTypeWords) || named && slices.Contains(tsUnclearWords, text)
	l.emit(tsWord, start, !reserved)
	l.tokens[len(l.tokens)-1].unclear = unclear
}

func (l *tsLexer) quoted(quote byte) {
	start := l.pos
	for l.pos++; l.pos < len(l.source); l.pos++ {
		switch l.source[l.pos] {
		case quote:
			l.pos++
			l.emit(tsValue, start, true)
			return
		case '\\':
			l.pos++
			if l.has("\r\n") {
				l.pos++
			}
		case '\n', '\r':
			l.fail(start, "unterminated string")
			return
		}
	}
	l.fail(start, "unterminated string")
}

func (l *tsLexer) text(quote byte) {
	start, first := l.pos, len(l.tokens)
	if quote == '`' {
		l.template()
	} else {
		l.quoted(quote)
	}
	if l.problem == nil {
		l.spans[first] = tsSpan{start, len(l.tokens) - 1, true}
	}
}

func (l *tsLexer) template() {
	start := l.pos
	l.pos++
	for l.pos < len(l.source) {
		switch {
		case l.source[l.pos] == '\\':
			l.pos += 2
		case l.source[l.pos] == '`':
			l.pos++
			l.emit(tsValue, l.pos-1, true)
			return
		case l.has("${"):
			l.punctuation("${", false)
			if !l.container() {
				return
			}
		default:
			l.pos++
		}
	}
	l.fail(start, "unterminated template literal")
}

func (l *tsLexer) container() bool {
	l.code(true)
	if l.pos >= len(l.source) {
		return false
	}
	l.punctuation("}", false)
	return true
}

func (l *tsLexer) jsxContainer() bool {
	l.punctuation("{", false)
	l.tokens[len(l.tokens)-1].text = "${"
	return l.container()
}

func (l *tsLexer) regex() {
	start, class := l.pos, false
	for l.pos++; l.pos < len(l.source) && !lineTerminator(l.source[l.pos:]); l.pos++ {
		switch l.source[l.pos] {
		case '\\':
			if !lineTerminator(l.source[l.pos+1:]) {
				l.pos++
			}
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if class {
				continue
			}
			l.pos++
			for l.pos < len(l.source) && wordByte(l.source[l.pos]) {
				l.pos++
			}
			l.emit(tsValue, start, true)
			return
		}
	}
	l.fail(start, "unterminated regular expression")
}

func (l *tsLexer) firstOnLine() bool {
	return l.previous(1).end <= strings.LastIndexByte(l.source[:l.pos], '\n')+1
}

func (l *tsLexer) typeParameters(brackets []tsBracket) (parameters, sure bool) {
	rest, last := l.source[l.pos:], l.previous(1).text
	if last == "new" || last == "." || tsGenericArrow.MatchString(rest) {
		return true, true
	}
	opening := tsTypeParameters.FindStringSubmatchIndex(rest)
	if opening == nil {
		return false, true
	}
	closing := regexp.MustCompile(`<\s*/\s*` + regexp.QuoteMeta(rest[opening[2]:opening[3]]))
	depth := 1
	for index := opening[1]; index < len(rest); index++ {
		switch rest[index] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			after := strings.TrimSpace(rest[index+1:])
			signature := len(brackets) > 0 && brackets[len(brackets)-1].open == "{" && slices.Contains(tsSignatureOpener, last)
			return strings.HasPrefix(after, "=>") || strings.HasPrefix(after, ":") && signature, !closing.MatchString(after)
		}
	}
	return false, true
}

func (l *tsLexer) element() {
	start, first := l.pos, len(l.tokens)
	l.children(start)
	end := start
	if len(l.tokens) > first {
		end = l.previous(1).end
	}
	l.tokens = append(l.tokens, tsToken{kind: tsValue, text: "<>", start: end, end: l.pos, operand: true})
	l.spans[first] = tsSpan{start, len(l.tokens) - 1, false}
}

func (l *tsLexer) children(start int) {
	l.pos++
	selfClosed, ok := l.tag()
	if !ok {
		l.fail(start, "unterminated JSX tag")
	}
	for !selfClosed && l.pos < len(l.source) {
		switch l.source[l.pos] {
		case '{':
			l.jsxContainer()
		case '<':
			opening, comments := l.pos, len(l.comments)
			l.pos++
			if l.trivia() && l.source[l.pos] == '/' {
				l.pos++
				if _, ok := l.tag(); !ok {
					l.fail(start, "unterminated JSX tag")
				}
				return
			}
			if l.pos < len(l.source) {
				l.pos, l.comments = opening, l.comments[:comments]
				l.element()
			}
		default:
			l.pos++
		}
	}
	if !selfClosed {
		l.fail(start, "unterminated JSX element")
	}
}

func (l *tsLexer) tag() (selfClosed, ok bool) {
	for l.trivia() {
		c := l.source[l.pos]
		switch {
		case c == '>':
			l.pos++
			return false, true
		case l.has("/>"):
			l.pos += 2
			return true, true
		case c == '{':
			if !l.jsxContainer() {
				return false, false
			}
		case c == '"' || c == '\'':
			length := strings.IndexByte(l.source[l.pos+1:], c)
			if length < 0 {
				return false, false
			}
			l.pos += length + 2
		case c == '<':
			if l.previousByte() == '=' {
				l.element()
			} else if !l.typeArguments() {
				return false, false
			}
		case wordByte(c) || '0' <= c && c <= '9' || strings.IndexByte("-:.=", c) >= 0:
			l.pos++
		default:
			return false, false
		}
	}
	return false, false
}

func (l *tsLexer) previousByte() byte {
	before := strings.TrimSpace(l.source[:l.pos])
	return before[len(before)-1]
}

func (l *tsLexer) typeArguments() bool {
	depth := 0
	for l.trivia() {
		switch c := l.source[l.pos]; {
		case l.has("=>"):
			l.pos++
		case c == '<':
			depth++
		case c == '>':
			depth--
		case c == '"' || c == '\'':
			l.quoted(c)
			continue
		}
		l.pos++
		if depth == 0 {
			return true
		}
	}
	return false
}
