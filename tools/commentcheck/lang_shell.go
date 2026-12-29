package main

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

type shellHeredoc struct {
	delimiter string
	tabs      bool
	literal   bool
}

type shellLexer struct {
	source   string
	pos      int
	end      int
	comments []fragment
	pending  []shellHeredoc
	worked   bool
	problem  *sourceError
}

const makeValue = "${\x00}"

var (
	shellAssignment = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*|\$\{\x00\})(?:\[[^]]*\])?\+?=`)
	shellDescriptor = regexp.MustCompile(`^(?:[0-9]+|\{[A-Za-z_][A-Za-z0-9_]*\})$`)
	shellRedirect   = regexp.MustCompile(`^(?:[<>]&(?:[ \t]|\\\n)*-|&>>?|<>|<&|>&|>>|>\||<|>)`)
	shellVariable   = regexp.MustCompile(`\$(?:[A-Za-z_][A-Za-z0-9_]*|\{[^}]*\})`)
	shellPlain      = regexp.MustCompile(`^(?:["\s]+|\$\{\x00\}|\$(?:[A-Za-z_][A-Za-z0-9_]*|[0-9@*#?$!-]))`)
	shellExpansion  = regexp.MustCompile("^(?:`|\\$(?:\\(|\\{[#!]?(?:[A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*#?$!-])(?:\\[(?:[@*]|[0-9]+|\\$?[A-Za-z_][A-Za-z0-9_]*)\\])?(?:\\}|:?[=?])))")
	shellQuotes     = strings.NewReplacer("\\\n", "", "$'", "", `$"`, "", "'", "", `"`, "", `\`, "")
	shellLeading    = []string{"then", "do", "else", "elif", "if", "while", "until", "!", "{", "coproc"}
	shellWrappers   = []string{"command", "builtin", "exec", "env", "nohup", "eval", "time"}
	shellOpeners    = []string{"{", "(", "if", "while", "until", "for", "select", "case"}
	shellClosers    = []string{"}", ")", "fi", "done", "esac"}
	shellNoop       = []string{"", ":", "true", "false", "command", "builtin", "eval"}
)

const (
	shellGroup        = '('
	shellArray        = 'a'
	shellCase         = 'c'
	shellSubstitution = 's'
)

type shellCommand struct {
	name       string
	named      bool
	wrapped    bool
	definition bool
	target     bool
	working    bool
	words      *fragment
	input      *fragment
}

type shellFrame struct {
	kind  rune
	outer shellCommand
}

func scanShell(s *scan, source string) {
	lines := lineIndex{source}
	lexed := lexShell(source)
	for _, comment := range lexed.comments {
		if comment.offset == 0 && shebang.MatchString(comment.text) {
			continue
		}
		s.comment(lines.at(comment.offset), comment.text, "#", "")
	}
	if lexed.problem != nil {
		s.unparsable(lines.at(lexed.problem.offset), lexed.problem)
	}
}

func lexShell(source string) *shellLexer {
	l := &shellLexer{source: source, end: len(source)}
	l.worked = l.script(false)
	return l
}

func (l *shellLexer) fail(offset int, message string) {
	if l.problem == nil {
		l.problem = &sourceError{offset, message}
	}
	l.pos = l.end
}

func (l *shellLexer) has(prefix string) bool {
	return strings.HasPrefix(l.source[l.pos:l.end], prefix)
}

func (l *shellLexer) at(offset int) byte {
	if l.pos+offset < l.end {
		return l.source[l.pos+offset]
	}
	return 0
}

func (l *shellLexer) script(nested bool) bool {
	start, outer := l.pos, l.pending
	l.pending = nil
	var frames []shellFrame
	var compounds []int
	command, working := shellCommand{}, 0
	top := func(kind rune) bool { return len(frames) > 0 && frames[len(frames)-1].kind == kind }
	finish := func() {
		idle := slices.Contains(shellNoop, command.name)
		switch {
		case idle && command.words != nil:
			l.comments = append(l.comments, *command.words)
		case idle && command.input != nil && (command.name != "" || !command.working):
			l.comments = append(l.comments, *command.input)
		}
		if command.working || !idle && !slices.Contains(shellOpeners, command.name) && !slices.Contains(shellClosers, command.name) {
			working++
		}
		command = shellCommand{}
	}
	nest := func(word string) {
		if slices.Contains(shellOpeners, word) {
			compounds = append(compounds, working)
		}
		if last := len(compounds) - 1; last >= 0 && slices.Contains(shellClosers, word) {
			if working == compounds[last] {
				command.name = ""
			}
			compounds = compounds[:last]
		}
	}
	for l.pos < l.end {
		c := l.source[l.pos]
		switch {
		case c == '\n':
			l.pos++
			l.bodies()
			if !top(shellArray) {
				finish()
			}
		case c == ' ' || c == '\t':
			l.pos++
		case l.has("\\\n"):
			l.pos += 2
		case c == '#':
			l.comment()
		case l.has("((") && (!command.named || command.name == "for") && l.arithmetic(2):
			command = shellCommand{name: "(("}
		case l.has("<(") || l.has(">("):
			l.pos += 2
			command.target = false
			frames = append(frames, shellFrame{shellSubstitution, command})
			command = shellCommand{}
		case c == '(':
			l.pos++
			if l.pos > 1 && l.source[l.pos-2] == '=' {
				frames = append(frames, shellFrame{shellArray, command})
				command = shellCommand{name: "(", named: true}
			} else {
				finish()
				nest("(")
				frames = append(frames, shellFrame{kind: shellGroup})
			}
		case c == ')' && len(frames) == 0:
			finish()
			if !nested {
				l.fail(l.pos, "unbalanced parenthesis")
				return false
			}
			if len(l.pending) > 0 {
				l.fail(l.pos, "here-document without a body")
				return false
			}
			l.pending = outer
			return working > 0
		case c == ')':
			l.pos++
			finish()
			switch closed := frames[len(frames)-1]; closed.kind {
			case shellCase:
				continue
			case shellGroup:
				command.name = ")"
				nest(")")
			default:
				command = closed.outer
			}
			frames = frames[:len(frames)-1]
		case l.has("<<<"):
			command.input = &fragment{l.pos, "<<<"}
			command.target = true
			l.pos += 3
		case l.has("<<"):
			command.input = &fragment{l.pos, "<<"}
			l.heredoc()
		case c == '<' || c == '>' || l.has("&>"):
			redirect := shellRedirect.FindString(l.source[l.pos:l.end])
			l.pos += len(redirect)
			command.target = !strings.HasSuffix(redirect, "-")
		case c == ';' || c == '&' || c == '|':
			l.pos++
			finish()
		default:
			begin := l.pos
			l.worked = false
			l.word()
			worked, word := l.worked, l.source[begin:l.pos]
			switch {
			case shellDescriptor.MatchString(word) && (l.at(0) == '<' || l.at(0) == '>'):
			case command.target || command.named:
				command.argument(begin, word)
			case word == "case":
				frames = append(frames, shellFrame{kind: shellCase})
				command = shellCommand{name: word, named: true}
				nest(word)
			case word == "esac" && top(shellCase):
				frames = frames[:len(frames)-1]
				command = shellCommand{name: word, named: true}
				nest(word)
			default:
				command.word(word)
				nest(word)
			}
			command.working = command.working || worked
		}
	}
	finish()
	if nested || len(frames) > 0 || len(l.pending) > 0 {
		l.fail(start, "unterminated command, parenthesis or here-document")
	}
	l.pending = outer
	return working > 0
}

func (c *shellCommand) argument(offset int, word string) {
	switch {
	case c.target:
		c.target = false
	case word == "do" && (c.name == "for" || c.name == "select"):
		*c = shellCommand{}
	case c.words == nil && !expansionsOnly(word):
		c.words = &fragment{offset, word}
	}
}

func (c *shellCommand) word(word string) {
	switch {
	case word == "function":
		c.definition = true
	case c.definition:
		c.definition = false
	case slices.Contains(shellLeading, word) || shellAssignment.MatchString(word) || c.wrapped && strings.HasPrefix(word, "-"):
	default:
		c.name = shellName(word)
		c.wrapped = slices.Contains(shellWrappers, c.name)
		c.named = !c.wrapped
	}
}

func shellName(word string) string {
	name := shellQuotes.Replace(word)
	if fixed := shellVariable.ReplaceAllString(name, ""); fixed != "" {
		name = fixed
	}
	return path.Base(name)
}

func expansionsOnly(word string) bool {
	l := &shellLexer{source: word, end: len(word)}
	for l.pos < l.end {
		plain := shellPlain.FindString(word[l.pos:])
		l.pos += len(plain)
		if plain != "" {
			continue
		}
		if !shellExpansion.MatchString(word[l.pos:]) {
			return false
		}
		l.expandable(true)
	}
	return true
}

func (l *shellLexer) comment() {
	start := l.pos
	for l.pos < l.end && l.source[l.pos] != '\n' {
		l.pos++
	}
	l.comments = append(l.comments, fragment{start, l.source[start:l.pos]})
}

func (l *shellLexer) word() {
	for l.pos < l.end {
		switch c := l.source[l.pos]; c {
		case ' ', '\t', '\n', ';', '&', '|', '(', ')', '<', '>':
			return
		case '\'':
			l.single()
		case '#':
			if l.afterMakeValue() {
				return
			}
			l.pos++
		default:
			l.expandable(false)
		}
	}
}

func (l *shellLexer) afterMakeValue() bool {
	before := l.source[:l.pos]
	for strings.HasSuffix(before, "\\\n") {
		before = strings.TrimSuffix(before, "\\\n")
	}
	return strings.HasSuffix(before, makeValue)
}

func (l *shellLexer) expandable(quoted bool) {
	switch l.source[l.pos] {
	case '\\':
		l.pos = min(l.pos+2, l.end)
	case '"':
		l.double()
	case '`':
		l.backtick(quoted)
	case '$':
		l.dollar(quoted)
	default:
		l.pos++
	}
}

func (l *shellLexer) single() {
	start := l.pos
	length := strings.IndexByte(l.source[l.pos+1:l.end], '\'')
	if length < 0 {
		l.fail(start, "unterminated quote")
		return
	}
	l.pos += length + 2
}

func (l *shellLexer) double() {
	start := l.pos
	for l.pos++; l.pos < l.end; {
		if l.source[l.pos] == '"' {
			l.pos++
			return
		}
		l.expandable(true)
	}
	l.fail(start, "unterminated quote")
}

func (l *shellLexer) backtick(quoted bool) {
	start := l.pos
	var inner strings.Builder
	var offsets []int
	for l.pos++; l.pos < l.end && l.source[l.pos] != '`'; l.pos++ {
		if next := l.at(1); l.source[l.pos] == '\\' && (next == '`' || next == '\\' || next == '$' || next == '"' && quoted) {
			l.pos++
		}
		offsets = append(offsets, l.pos)
		inner.WriteByte(l.source[l.pos])
	}
	if l.pos >= l.end {
		l.fail(start, "unterminated command substitution")
		return
	}
	offsets = append(offsets, l.pos)
	l.pos++
	nested := lexShell(inner.String())
	l.worked = l.worked || nested.worked
	for _, comment := range nested.comments {
		l.comments = append(l.comments, fragment{offsets[comment.offset], comment.text})
	}
	if nested.problem != nil {
		l.fail(offsets[nested.problem.offset], nested.problem.message)
	}
}

func (l *shellLexer) within(start, end int, lex func()) {
	outer := l.end
	l.pos, l.end = start, end
	lex()
	l.end = outer
	if l.problem != nil {
		l.pos = l.end
	}
}

func (l *shellLexer) dollar(quoted bool) {
	start := l.pos
	switch next := l.at(1); {
	case next == '(':
		if l.at(2) == '(' && l.arithmetic(3) {
			return
		}
		l.pos += 2
		worked := l.worked
		l.worked = l.script(true) || worked
		if l.problem == nil {
			l.pos++
		}
	case next == '{':
		l.parameter(quoted)
	case next == '\'' && !quoted:
		for l.pos += 2; l.pos < l.end && l.source[l.pos] != '\''; l.pos++ {
			if l.source[l.pos] == '\\' {
				l.pos++
			}
		}
		if l.pos >= l.end {
			l.fail(start, "unterminated quote")
			return
		}
		l.pos++
	case next != 0 && strings.IndexByte("#?$!@*-", next) >= 0:
		l.pos += 2
	default:
		l.pos++
	}
}

func (l *shellLexer) arithmetic(opening int) bool {
	start, comments, depth := l.pos, len(l.comments), 0
	for l.pos += opening; l.pos < l.end; {
		switch l.source[l.pos] {
		case '(':
			depth++
			l.pos++
		case ')':
			l.pos++
			if depth > 0 {
				depth--
				continue
			}
			if l.pos < l.end && l.source[l.pos] == ')' {
				l.pos++
				return true
			}
			l.pos, l.comments = start, l.comments[:comments]
			return false
		case '\'':
			l.single()
		default:
			l.expandable(false)
		}
	}
	l.pos, l.comments, l.problem = start, l.comments[:comments], nil
	return false
}

func (l *shellLexer) parameter(quoted bool) {
	start := l.pos
	l.pos += 2
	if next := l.at(0); next == ' ' || next == '\t' || next == '\n' || next == '|' {
		l.fail(start, "command substitution in braces is not supported")
		return
	}
	for l.pos < l.end && strings.IndexByte("#!", l.source[l.pos]) >= 0 && l.at(1) != '}' {
		l.pos++
	}
	for l.pos < l.end && (wordByte(l.source[l.pos]) && l.source[l.pos] != '$' || '0' <= l.source[l.pos] && l.source[l.pos] <= '9') {
		l.pos++
	}
	if l.at(0) == '[' {
		for l.pos < l.end && l.source[l.pos] != ']' {
			if l.source[l.pos] == '\'' && !quoted {
				l.single()
			} else {
				l.expandable(quoted)
			}
		}
		l.pos++
	}
	pattern := l.pos < l.end && strings.IndexByte("#%/^,", l.source[l.pos]) >= 0
	for l.pos < l.end {
		switch c := l.source[l.pos]; {
		case c == '}':
			l.pos++
			return
		case c == '\'' && (pattern || !quoted):
			l.single()
		default:
			l.expandable(quoted)
		}
	}
	l.fail(start, "unterminated parameter expansion")
}

func (l *shellLexer) heredoc() {
	start := l.pos
	l.pos += 2
	document := shellHeredoc{tabs: l.at(0) == '-'}
	if document.tabs {
		l.pos++
	}
	for l.at(0) == ' ' || l.at(0) == '\t' {
		l.pos++
	}
	begin := l.pos
	l.word()
	if l.problem != nil {
		return
	}
	raw := l.source[begin:l.pos]
	document.delimiter = strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(raw)
	document.literal = document.delimiter != raw
	if document.delimiter == "" || strings.ContainsAny(raw, "$`\n") {
		l.fail(start, "unsupported here-document delimiter")
		return
	}
	l.pending = append(l.pending, document)
}

func (l *shellLexer) bodies() {
	documents := l.pending
	l.pending = nil
	for _, document := range documents {
		start := l.pos
		for {
			if l.pos >= l.end {
				l.fail(start, "unterminated here-document")
				return
			}
			begin := l.pos
			line, _, _ := strings.Cut(l.source[begin:l.end], "\n")
			l.pos = min(begin+len(line)+1, l.end)
			if document.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line != document.delimiter {
				continue
			}
			after := l.pos
			if !document.literal {
				l.within(start, begin, l.expansions)
			}
			if l.problem != nil {
				return
			}
			l.pos = after
			break
		}
	}
}

func (l *shellLexer) expansions() {
	for l.pos < l.end {
		if l.source[l.pos] == '"' {
			l.pos++
			continue
		}
		l.expandable(true)
	}
}
