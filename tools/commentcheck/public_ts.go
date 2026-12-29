package main

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	sdkJSDirectory  = "sdk/js/src/"
	sdkJSIndex      = "sdk/js/src/index.ts"
	sdkJSGenerated  = "sdk/js/src/generated/"
	sdkJSContract   = "sdk/js/src/generated/openapi.ts"
	generatedJSLine = "// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit."
)

var jsDoc = regexp.MustCompile(`(?s)^/\*\*[^*/].*\pL.*\*/$`)

type exportedNames struct {
	everything bool
	names      map[string]bool
}

func (e exportedNames) has(name string) bool {
	return e.everything || e.names[name]
}

func documentedComments(filename string, lexed *tsLexer) (map[int]bool, error) {
	if !strings.HasPrefix(filename, sdkJSDirectory) {
		return nil, nil
	}
	allowed := map[int]bool{}
	if strings.HasPrefix(filename, sdkJSGenerated) {
		for index, comment := range lexed.comments {
			header := comment.start == 0 && comment.text == generatedJSLine
			allowed[index] = header || filename == sdkJSContract && startsLine(lexed.source, comment.start) && plainJSDoc(comment.text)
		}
		return allowed, nil
	}
	exported := exportedNames{everything: true}
	if filename != sdkJSIndex {
		index, err := readOptional(sdkJSIndex)
		if err != nil {
			return nil, err
		}
		exported = publicModules(lexTS(index, false).tokens)[filename]
	}
	walker := tsDeclarations{lexer: lexed, exported: exported}
	for index, comment := range walker.publicComments() {
		allowed[index] = plainJSDoc(comment.text)
	}
	return allowed, nil
}

func plainJSDoc(text string) bool {
	hidden := func(r rune) bool { return r != '\n' && r != '\t' && !visible(r) }
	return jsDoc.MatchString(text) && !strings.ContainsFunc(text, hidden) && !strings.Contains(text, externalMarker) &&
		!privateReference.MatchString(text) && !pendingWork.MatchString(text) && !tsDirectiveWords.MatchString(text)
}

func publicModules(tokens []tsToken) map[string]exportedNames {
	modules := map[string]exportedNames{}
	at := func(index int) string {
		if index < len(tokens) {
			return tokens[index].text
		}
		return ""
	}
	for index := range tokens {
		if at(index) != "export" {
			continue
		}
		next := index + 1
		if at(next) == "type" {
			next++
		}
		names := exportedNames{names: map[string]bool{}}
		switch at(next) {
		case "*":
			names.everything = true
			next++
			if at(next) == "as" {
				next += 2
			}
		case "{":
			fresh := true
			for next++; next < len(tokens) && at(next) != "}"; next++ {
				if fresh && at(next) == "type" && !slices.Contains([]string{",", "}", "as"}, at(next+1)) {
					next++
				}
				if fresh {
					names.names[at(next)] = true
				}
				fresh = at(next) == ","
			}
			next++
		default:
			continue
		}
		specifier := strings.Trim(at(next+1), `"'`)
		if at(next) != "from" || !strings.HasPrefix(specifier, "./") {
			continue
		}
		module := path.Join(path.Dir(sdkJSIndex), strings.TrimSuffix(specifier, ".js")+".ts")
		merged, found := modules[module]
		if !found {
			merged.names = map[string]bool{}
		}
		merged.everything = merged.everything || names.everything
		for name := range names.names {
			merged.names[name] = true
		}
		modules[module] = merged
	}
	return modules
}

type tsRole int

const (
	roleNone tsRole = iota
	roleClass
	roleType
)

type tsDeclaration struct {
	kind   string
	public bool
	start  int
}

type tsDeclarations struct {
	lexer    *tsLexer
	exported exportedNames
}

var (
	tsDeclarationModifiers = []string{"declare", "abstract", "async", "default", "const"}
	tsDocumentedKinds      = []string{"interface", "type", "class", "function", "const", "enum"}
	tsDeclarationWords     = slices.Concat(tsDeclarationModifiers, tsDocumentedKinds)
	tsContinuingWords      = []string{"extends", "implements", "as", "satisfies", "is", "in", "instanceof", "else", "catch", "finally", "from", "of"}
	tsUnfinishedWords      = []string{"extends", "implements", "as", "satisfies", "is", "in", "instanceof", "keyof", "typeof", "infer", "readonly", "unique", "new", "asserts", "return", "await", "from"}
	tsMemberModifiers      = []string{"public", "static", "readonly", "abstract", "override", "declare", "accessor", "async", "get", "set"}
	tsNameEndings          = []string{"(", ":", "?", "=", ";", "!", "<", ",", "}"}
)

func (d tsDeclarations) token(index int) tsToken {
	if index >= 0 && index < len(d.lexer.tokens) {
		return d.lexer.tokens[index]
	}
	return tsToken{kind: tsPunctuation}
}

func (d tsDeclarations) publicComments() map[int]tsComment {
	found := map[int]tsComment{}
	var roles []tsRole
	current := tsDeclaration{}
	comment := 0
	comments := d.lexer.comments
	for index, token := range d.lexer.tokens {
		if len(roles) == 0 && d.statementStart(index, current.kind) {
			current = d.declaration(index)
		}
		permitted := current.public
		if len(roles) == 0 {
			permitted = permitted && current.start == index
		} else {
			permitted = permitted && d.memberStart(index, roles[len(roles)-1])
		}
		for ; comment < len(comments) && comments[comment].next <= index; comment++ {
			if permitted && d.adjacent(comments[comment], token) {
				found[comment] = comments[comment]
			}
		}
		if token.kind != tsPunctuation {
			continue
		}
		switch token.text {
		case "{", "${", "(", "[":
			roles = append(roles, d.role(index, current, len(roles)))
		case "}", ")", "]":
			if len(roles) == 0 {
				return nil
			}
			body := len(roles) == 1 && token.text == "}" && roles[0] != roleNone && current.kind != "type"
			roles = roles[:len(roles)-1]
			if body && !slices.Contains([]string{",", ">", "&", "|", "["}, d.token(index+1).text) {
				current = tsDeclaration{}
			}
		}
	}
	return found
}

func (d tsDeclarations) role(index int, current tsDeclaration, depth int) tsRole {
	if d.token(index).text != "{" || !current.public {
		return roleNone
	}
	previous := d.token(index - 1)
	switch {
	case current.kind == "type" || current.kind == "interface":
		return roleType
	case current.kind == "class" && depth == 0 && (previous.operand || previous.text == ">"):
		return roleClass
	}
	return roleNone
}

func (d tsDeclarations) adjacent(comment tsComment, token tsToken) bool {
	if token.start < comment.end || !startsLine(d.lexer.source, comment.start) {
		return false
	}
	gap := d.lexer.source[comment.end:token.start]
	return strings.TrimSpace(gap) == "" && strings.Count(gap, "\n") <= 1
}

func (d tsDeclarations) newLine(index int) bool {
	if index <= 0 || index >= len(d.lexer.tokens) {
		return true
	}
	return strings.Contains(d.lexer.source[d.token(index-1).end:d.token(index).start], "\n")
}

func (d tsDeclarations) separated(index int) bool {
	previous, token := d.token(index-1), d.token(index)
	ended := previous.kind != tsPunctuation || previous.operand || previous.text == ">" || previous.text == "}"
	if previous.kind == tsWord && slices.Contains(tsUnfinishedWords, previous.text) {
		ended = false
	}
	return ended && d.newLine(index) && (token.kind != tsWord || !slices.Contains(tsContinuingWords, token.text))
}

func (d tsDeclarations) statementStart(index int, kind string) bool {
	if index == 0 || kind == "" || d.token(index-1).text == ";" {
		return true
	}
	if token := d.token(index); token.kind == tsPunctuation {
		return kind == "type" && slices.Contains([]string{"(", "[", "{", "@"}, token.text) && d.separated(index)
	}
	return d.separated(index)
}

func (d tsDeclarations) declaration(index int) tsDeclaration {
	result := tsDeclaration{kind: "other", start: index}
	if d.token(index).text != "export" {
		return result
	}
	next := index + 1
	for slices.Contains(tsDeclarationModifiers, d.token(next).text) && slices.Contains(tsDeclarationWords, d.token(next+1).text) {
		next++
	}
	name := d.token(next + 1)
	if !slices.Contains(tsDocumentedKinds, d.token(next).text) {
		return result
	}
	result.kind = d.token(next).text
	if result.kind == "function" && name.text == "*" {
		name = d.token(next + 2)
	}
	result.public = name.kind == tsWord && d.exported.has(name.text)
	return result
}

func (d tsDeclarations) memberStart(index int, role tsRole) bool {
	if role == roleNone {
		return false
	}
	previous := d.token(index - 1)
	begins := previous.text == "{" || previous.text == ";" || previous.text == "," && role == roleType
	if !begins && !d.separated(index) {
		return false
	}
	name := index
	for slices.Contains(tsMemberModifiers, d.token(name).text) && !d.endsName(name) {
		name++
	}
	if role == roleClass && d.token(name).text == "*" {
		name++
	}
	token := d.token(name)
	switch {
	case token.text == "[":
		return d.token(name+2).text != "in"
	case token.kind == tsPunctuation:
		return role == roleType && (token.text == "(" || token.text == "<")
	case strings.HasPrefix(token.text, "#"):
		return false
	case (token.text == "private" || token.text == "protected") && !slices.Contains(tsNameEndings, d.token(name+1).text):
		return false
	}
	return d.endsName(name)
}

func (d tsDeclarations) endsName(index int) bool {
	return slices.Contains(tsNameEndings, d.token(index+1).text) || d.newLine(index+1)
}
