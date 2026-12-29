package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type tsState int

const (
	tsBefore tsState = iota
	tsAfter
	tsClosed
	tsDone
)

type tsStatements struct {
	*tsLexer
	typed  bool
	closes map[int]int
	found  []int
}

var (
	tsPlainStatements = []string{";", "else", "do", "try", "finally", "debugger"}
	tsHeadStatements  = []string{"if", "while", "for", "with", "switch", "catch"}
	tsVariableWords   = []string{"var", "let", "const"}
	tsDefaultWords    = []string{"class", "function", "abstract", "interface", "@"}
	tsUnaryWords      = []string{"typeof", "void", "delete", "await", "new", "yield"}
	tsBinaryWords     = []string{"in", "instanceof", "as", "satisfies"}
	tsPrefixes        = []string{"+", "-", "~", "!", "++", "--", "*", "=", ">", "..."}
	tsPostfixOpeners  = []string{"(", "[", "."}
	tsStops           = []string{")", "]", "}", ",", ";", ":", "{", "@", "!", "~", "...", ""}
	tsOptionalEnds    = []string{":", ",", ")", "="}
	tsTypePrefixes    = []string{"keyof", "unique", "readonly", "infer", "typeof", "new", "-", "!"}
	tsPatternMarks    = []string{",", ":", "}", "]"}
	tsReservedTypes   = []string{"void", "null", "true", "false"}
	tsVariances       = []string{"const", "in", "out"}
	tsNotAfterTypes   = []string{"<", ">", "+", "-"}
	tsStartsOperand   = []string{"[", "{", "!", "~", "++", "--", "@"}
	tsEscape          = regexp.MustCompile(`\\(?:x([0-9A-Fa-f]{2})|u([0-9A-Fa-f]{4})|u\{([0-9A-Fa-f]+)\}|\r\n|([^0-9bfnrtvxu]))`)
)

func (l *tsLexer) standingTexts(typed bool) []int {
	s := &tsStatements{tsLexer: l, typed: typed, closes: map[int]int{}}
	var open []int
	for index, token := range l.tokens {
		switch {
		case slices.Contains([]string{"(", "[", "{", "${"}, token.text):
			open = append(open, index)
			s.closes[index] = len(l.tokens)
		case slices.Contains([]string{")", "]", "}"}, token.text) && len(open) > 0:
			s.closes[open[len(open)-1]] = index
			open = open[:len(open)-1]
		}
	}
	s.block(0, len(l.tokens))
	return s.found
}

func (s *tsStatements) token(index int) tsToken {
	if index >= 0 && index < len(s.tokens) {
		return s.tokens[index]
	}
	return tsToken{kind: tsPunctuation}
}

func (s *tsStatements) text(index int) string {
	return s.token(index).text
}

func (s *tsStatements) start(index int) int {
	if span, found := s.spans[index]; found {
		return span.start
	}
	return s.token(index).start
}

func (s *tsStatements) after(index int) int {
	if span, found := s.spans[index]; found {
		return span.last + 1
	}
	return index + 1
}

func (s *tsStatements) property(dot int) int {
	if s.token(dot+1).kind == tsWord {
		return dot + 2
	}
	return dot + 1
}

func (s *tsStatements) element(index int) bool {
	span, found := s.spans[index]
	return found && !span.text
}

func (s *tsStatements) newLine(index int) bool {
	if index <= 0 || index >= len(s.tokens) {
		return true
	}
	before, start := s.tokens[index-1].end, s.start(index)
	if start < before {
		s.fail(start, messageSlash)
		return true
	}
	return strings.ContainsFunc(s.source[before:start], tsLineBreak)
}

func (s *tsStatements) wordOnLine(index int) bool {
	return s.token(index).kind == tsWord && index < len(s.tokens) && !s.newLine(index)
}

func (s *tsStatements) template(index int) bool {
	span, found := s.spans[index]
	return found && s.source[span.start] == '`'
}

func (s *tsStatements) block(index, end int) {
	for index < end {
		index = max(s.statement(index), index+1)
	}
}

func (s *tsStatements) body(index int) int {
	s.block(index+1, s.closes[index])
	return s.closes[index] + 1
}

func (s *tsStatements) statement(index int) int {
	word, next := s.text(index), s.text(index+1)
	switch {
	case word == "{":
		return s.body(index)
	case slices.Contains(tsPlainStatements, word):
		return index + 1
	case s.token(index).kind == tsWord && next == ":":
		return index + 2
	case slices.Contains(tsHeadStatements, word):
		return s.head(index + 1)
	case word == "case":
		return s.expressions(index+1) + 1
	case word == "break" || word == "continue":
		if s.wordOnLine(index + 1) {
			return index + 2
		}
		return index + 1
	case word == "return" || word == "throw":
		if s.newLine(index + 1) {
			return index + 1
		}
		return s.expressions(index + 1)
	case slices.Contains(tsVariableWords, word) && next == "enum":
		return index + 1
	case slices.Contains(tsVariableWords, word) && (s.token(index+1).kind == tsWord || next == "{" || next == "["):
		return s.variables(index + 1)
	case word == "using" && s.wordOnLine(index+1):
		return s.variables(index + 1)
	case word == "await" && next == "using" && s.wordOnLine(index+2):
		return s.variables(index + 2)
	}
	return s.declaration(index, word, next)
}

func (s *tsStatements) declaration(index int, word, next string) int {
	switch {
	case word == "function":
		return s.function(index)
	case word == "async" && next == "function" && !s.newLine(index+1):
		return s.function(index + 1)
	case word == "class" || word == "interface" && s.wordOnLine(index+1):
		return s.members(s.heritage(index+1), true)
	case word == "enum":
		return s.members(s.heritage(index+1), false)
	case word == "type" && s.wordOnLine(index+1):
		return s.alias(index + 2)
	case word == "module" && s.spans[index+1].text && !s.newLine(index+1):
		return index + 2
	case word == "import" && next != "(" && next != ".":
		return s.moduleClause(index + 1)
	case word == "export":
		return s.export(index, next)
	case word == "@":
		return s.expression(index+1, true)
	}
	return s.standing(index)
}

func (s *tsStatements) head(index int) int {
	if s.text(index) == "await" {
		index++
	}
	if s.text(index) == "(" {
		return s.group(index)
	}
	return index
}

func (s *tsStatements) standing(index int) int {
	end := s.expressions(index)
	if content, next := s.bareText(index); next == end && cooked(content) != "use strict" {
		s.found = append(s.found, s.start(index))
	}
	return end
}

func (s *tsStatements) bareText(index int) (content string, next int) {
	switch span := s.spans[index]; {
	case span.text:
		content, next = s.source[span.start+1:s.tokens[span.last].end-1], span.last+1
	case s.text(index) == "void":
		return s.bareText(index + 1)
	case s.text(index) == "(":
		if content, next = s.bareText(index + 1); s.text(next) != ")" {
			return "", -1
		}
		next++
	case s.text(index) == "<" && s.typeArguments(index) > 0:
		return s.bareText(s.typeArguments(index))
	default:
		return "", -1
	}
	for wrapped := s.assertion(next); wrapped > next; wrapped = s.assertion(next) {
		next = wrapped
	}
	return content, next
}

func cooked(text string) string {
	return tsEscape.ReplaceAllStringFunc(text, func(escape string) string {
		match := tsEscape.FindStringSubmatch(escape)
		if code, err := strconv.ParseInt(match[1]+match[2]+match[3], 16, 32); err == nil {
			return string(rune(code))
		}
		return strings.TrimFunc(match[4], tsLineBreak)
	})
}

func (s *tsStatements) assertion(index int) int {
	next := index
	switch s.text(index) {
	case "!":
		next = index + 1
	case "as", "satisfies":
		next = s.types(index + 1)
	case "<":
		if next = s.typeArguments(index); s.typed && next > 0 && s.instantiates(next) {
			return next
		}
		return index
	}
	if s.newLine(index) {
		return index
	}
	return max(next, index)
}

func (s *tsStatements) instantiates(index int) bool {
	rest, next := s.source[s.tokens[index-1].end:], s.token(index)
	switch {
	case strings.HasPrefix(rest, ">") || strings.HasPrefix(rest, "=") || slices.Contains(tsNotAfterTypes, next.text):
		return false
	case next.text == "(" || s.template(index) || s.newLine(index):
		return true
	case next.kind == tsWord:
		return slices.Contains(tsBinaryWords, next.text)
	}
	return next.kind == tsPunctuation && !slices.Contains(tsStartsOperand, next.text)
}

func (s *tsStatements) expressions(index int) int {
	index = s.expression(index, false)
	for s.text(index) == "," {
		index = s.expression(index+1, false)
	}
	return index
}

func (s *tsStatements) expression(index int, member bool) int {
	for state := tsBefore; state != tsDone; {
		var next int
		if state == tsBefore {
			next, state = s.operand(index)
		} else {
			next, state = s.operation(index, member, state == tsClosed)
		}
		if next == index {
			break
		}
		index = next
	}
	return index
}

func (s *tsStatements) operand(index int) (int, tsState) {
	token, next := s.token(index), s.text(index+1)
	if span, found := s.spans[index]; found {
		if span.text || s.template(index) {
			return s.containers(index, span.last), tsAfter
		}
		return s.containers(index, span.last), tsClosed
	}
	switch text := token.text; {
	case text == "(":
		return s.parenthesis(index), tsAfter
	case text == "[":
		return s.group(index), tsAfter
	case text == "{":
		return s.members(index, false), tsAfter
	case text == "<":
		return max(s.typeArguments(index), index+1), tsBefore
	case text == "@":
		return s.expression(index+1, true), tsBefore
	case text == ".":
		return s.property(index), tsAfter
	case text == "function":
		return s.function(index), tsAfter
	case text == "class":
		return s.members(s.heritage(index+1), true), tsAfter
	case text == "async" && (next == "(" || s.typeArguments(index+1) > 0 || s.wordOnLine(index+1) && !slices.Contains(tsBinaryWords, next)):
		return index + 1, tsBefore
	case text == "new" && next == ".":
		return index + 1, tsAfter
	case text == "yield" && s.newLine(index+1):
		return index + 1, tsDone
	case slices.Contains(tsUnaryWords, text) || slices.Contains(tsPrefixes, text):
		return index + 1, tsBefore
	case token.kind != tsPunctuation:
		return index + 1, tsAfter
	}
	return index, tsDone
}

func (s *tsStatements) operation(index int, member, closed bool) (int, tsState) {
	token, next := s.token(index), s.text(index+1)
	if s.template(index) && !closed {
		return s.containers(index, s.spans[index].last), tsAfter
	}
	if s.element(index) {
		return index, tsDone
	}
	switch wrapped := s.assertion(index); {
	case wrapped > index && token.kind == tsWord && !member:
		return wrapped, tsClosed
	case wrapped > index && token.kind == tsPunctuation && !closed:
		return wrapped, tsAfter
	}
	switch text := token.text; {
	case closed && (s.template(index) || slices.Contains(tsPostfixOpeners, text)):
		return index, tsDone
	case text == "(" || text == "[":
		return s.group(index), tsAfter
	case text == ".":
		return s.property(index), tsAfter
	case text == "?" && s.optionalChain(index):
		return s.property(index + 1), tsAfter
	case member || slices.Contains(tsStops, text) || text == "?" && slices.Contains(tsOptionalEnds, next):
		return index, tsDone
	case text == "?":
		branch := s.expression(index+1, false)
		if s.text(branch) == ":" {
			return branch + 1, tsBefore
		}
		return branch, tsDone
	case text == "=>" && next == "{":
		return s.body(index + 1), tsDone
	case text == "++" || text == "--":
		if s.newLine(index) {
			return index, tsDone
		}
		return index + 1, tsClosed
	case token.kind == tsPunctuation || text == "in" || text == "instanceof":
		return index + 1, tsBefore
	}
	return index, tsDone
}

func (s *tsStatements) parenthesis(index int) int {
	next := s.group(index)
	if s.typed && s.text(next) == ":" && s.parameters(index) {
		if result := s.types(next + 1); s.text(result) == "=>" {
			return result
		}
	}
	return next
}

func (s *tsStatements) optionalChain(index int) bool {
	dot := s.token(index + 1)
	return dot.text == "." && dot.start == s.token(index).end
}

func (s *tsStatements) containers(index, last int) int {
	for ; index <= last; index++ {
		if s.text(index) == "${" {
			index = s.group(index) - 1
		}
	}
	return last + 1
}

func (s *tsStatements) group(index int) int {
	end := s.closes[index]
	for index++; index < end; {
		next := s.expression(index, false)
		if s.text(index) == ":" {
			next = s.annotation(index)
		}
		if next > index && s.text(next) == "of" {
			next++
		}
		index = max(next, index+1)
	}
	return end + 1
}

func (s *tsStatements) members(index int, class bool) int {
	end, found := s.closes[index]
	if !found {
		return index
	}
	for index++; index < end; {
		next := s.after(index)
		switch text := s.text(index); {
		case text == "{":
			next = s.body(index)
		case text == "(" || text == "[":
			next = s.group(index)
		case text == "<":
			next = s.typeArguments(index)
		case text == ":" && (class || s.text(index-1) == ")"):
			next = s.annotation(index)
		case text == ":" || text == "=" || text == "...":
			next = s.expression(index+1, false)
		}
		index = max(next, index+1)
	}
	return end + 1
}

func (s *tsStatements) heritage(index int) int {
	for !slices.Contains([]string{"{", "}", ")", ";", ""}, s.text(index)) {
		next := s.after(index)
		switch s.text(index) {
		case "extends":
			next = s.expression(index+1, true)
		case "<":
			next = s.typeArguments(index)
		}
		index = max(next, index+1)
	}
	return index
}

func (s *tsStatements) function(index int) int {
	for index++; s.text(index) != "("; {
		if s.text(index) != "*" && s.token(index).kind != tsWord && s.text(index) != "<" {
			return index
		}
		index = max(s.typeArguments(index), index+1)
	}
	index = s.group(index)
	if s.text(index) == ":" {
		index = s.annotation(index)
	}
	if s.text(index) == "{" {
		return s.body(index)
	}
	return index
}

func (s *tsStatements) variables(index int) int {
	for {
		switch {
		case s.text(index) == "{":
			index = s.members(index, false)
		case s.text(index) == "[":
			index = s.group(index)
		case s.token(index).kind == tsWord:
			index++
		default:
			return index
		}
		if s.text(index) == "!" && !s.newLine(index) {
			index++
		}
		if s.text(index) == ":" {
			index = s.annotation(index)
		}
		if s.text(index) == "=" {
			index = s.expression(index+1, false)
		}
		if s.text(index) != "," {
			return index
		}
		index++
	}
}

func (s *tsStatements) alias(index int) int {
	index = max(s.typeArguments(index), index)
	if s.text(index) == "=" {
		return s.annotation(index)
	}
	return index
}

func (s *tsStatements) annotation(index int) int {
	if s.element(index + 1) {
		s.fail(s.start(index+1), messageSlash)
	}
	return max(s.types(index+1), index+1)
}

func (s *tsStatements) export(index int, next string) int {
	following := s.text(index + 2)
	switch {
	case next == "as" && following == "namespace":
		return index + 4
	case next == "default" && !slices.Contains(tsDefaultWords, following) && (following != "async" || s.text(index+3) != "function"):
		return s.expressions(index + 2)
	case next == "default" || next == "type" && (following == "{" || following == "*"):
		index++
	}
	if slices.Contains([]string{"{", "*"}, s.text(index+1)) {
		return s.moduleClause(index + 1)
	}
	return index + 1
}

func (s *tsStatements) moduleClause(index int) int {
	for ; ; index = s.after(index) {
		switch token := s.token(index); {
		case token.text == "{":
			if index = s.closes[index]; s.text(index+1) != "from" {
				return index + 1
			}
		case s.spans[index].text && slices.Contains([]string{"from", "import"}, s.text(index-1)):
			attributes := s.text(index+1) == "with" || s.text(index+1) == "assert" && !s.newLine(index+1)
			if attributes && s.text(index+2) == "{" {
				return s.closes[index+2] + 1
			}
			return index + 1
		case token.text == "=":
			if s.text(index+1) == "require" && s.text(index+2) == "(" {
				return s.group(index + 2)
			}
			return s.typeName(index + 1)
		case token.kind == tsPunctuation && token.text != "*" && token.text != ",":
			return index
		}
	}
}

func (s *tsStatements) types(index int) int {
	if s.text(index) == "|" || s.text(index) == "&" {
		index++
	}
	index = s.typeOperand(index)
	for s.text(index) == "|" || s.text(index) == "&" {
		index = s.typeOperand(index + 1)
	}
	if s.text(index) != "extends" || s.newLine(index) && s.text(index-2) != "infer" {
		return index
	}
	index = s.types(index + 1)
	if s.text(index) != "?" {
		return index
	}
	if index = s.types(index + 1); s.text(index) != ":" {
		return -1
	}
	return s.types(index + 1)
}

func (s *tsStatements) typeOperand(index int) int {
	asserted := false
	for slices.Contains(tsTypePrefixes, s.text(index)) || s.text(index) == "abstract" && s.text(index+1) == "new" ||
		s.text(index) == "asserts" && s.wordOnLine(index+1) {
		asserted = s.text(index) == "asserts"
		index++
	}
	next := s.after(index)
	switch token := s.token(index); {
	case s.element(index):
		return -1
	case s.spans[index].text:
	case token.text == "(":
		next = s.closes[index] + 1
		if s.text(next) == "=>" && s.parameters(index) {
			return s.types(next + 1)
		}
	case token.text == "<":
		if next = s.typeArguments(index); s.text(next) != "(" {
			return -1
		}
		return s.typeOperand(next)
	case token.text == "{" || token.text == "[":
		next = s.closes[index] + 1
	case token.kind == tsWord:
		if next = s.typeName(index); s.text(next) == "is" && (asserted || !s.newLine(next)) {
			return s.types(next + 1)
		}
	case token.kind == tsPunctuation:
		return -1
	}
	for !s.newLine(next) && (s.text(next) == "[" || s.text(next) == "!") {
		next = max(s.closes[next], next) + 1
	}
	return next
}

func (s *tsStatements) parameters(index int) bool {
	next := index + 2
	switch first := s.token(index + 1); {
	case first.text == ")" || first.text == "...":
		return true
	case (first.text == "{" || first.text == "[") && s.pattern(index+1):
		next = s.closes[index+1] + 1
	case first.kind != tsWord || slices.Contains(tsReservedTypes, first.text):
		return false
	}
	return s.text(next) == ")" || slices.Contains(tsOptionalEnds, s.text(next)) || s.text(next) == "?"
}

func (s *tsStatements) pattern(index int) bool {
	named := false
	for inner := index + 1; inner < s.closes[index]; inner++ {
		token := s.token(inner)
		mark := slices.Contains(tsPatternMarks, token.text) || token.text == "in"
		switch {
		case token.text == "=":
			return true
		case token.kind == tsValue || named && !mark:
			return false
		case token.kind == tsPunctuation && !mark && !slices.Contains([]string{"{", "[", "..."}, token.text):
			return false
		}
		named = token.kind == tsWord && !mark
	}
	return true
}

func (s *tsStatements) typeName(index int) int {
	next := s.after(index)
	if s.text(index) == "import" && s.text(next) == "(" {
		next = s.closes[next] + 1
	}
	for s.text(next) == "." {
		next = s.property(next)
	}
	if s.newLine(next) {
		return next
	}
	return max(s.typeArguments(next), next)
}

func (s *tsStatements) typeArguments(index int) int {
	if s.text(index) != "<" {
		return -1
	}
	for index++; index < len(s.tokens); index++ {
		for slices.Contains(tsVariances, s.text(index)) && s.token(index+1).kind == tsWord && s.text(index+1) != "extends" {
			index++
		}
		if s.text(index) == ">" {
			return index + 1
		}
		if index = s.types(index); s.text(index) == "extends" {
			index = s.types(index + 1)
		}
		if s.text(index) == "=" {
			index = s.types(index + 1)
		}
		if s.text(index) != "," && s.text(index) != ">" {
			return -1
		}
		if s.text(index) == ">" {
			return index + 1
		}
	}
	return -1
}
