package main

import (
	"regexp"
	"strings"
)

var (
	makeRule       = regexp.MustCompile(`^[^\t#=][^#=]*?:(?:[^:=]|$)`)
	makeInline     = regexp.MustCompile(`^[^\t#=;][^#=;]*?:[^#=;]*;`)
	makeAssignment = regexp.MustCompile(`^ *(?:(?:export|override|define) +)*[^ :#=]+ *(?:[:?+!]|::|:::)?=`)
	makePrefix     = regexp.MustCompile(`^(?:[ \t@+-]|\$\{\x00\}[@+-])*`)
	makeUnsafe     = regexp.MustCompile(`^\s*(?:\.RECIPEPREFIX|\.ONESHELL)\b`)
)

func scanMakefile(s *scan, source string) {
	lines := strings.Split(source, "\n")
	recipes := false
	for index := 0; index < len(lines); index++ {
		number, logical := index+1, lines[index]
		for makeContinues(lines[index]) && index+1 < len(lines) {
			index++
			logical += "\n" + lines[index]
		}
		switch {
		case makeUnsafe.MatchString(logical):
			s.reject(number, ruleUnparsable, "recipe settings that change how lines are read are not supported")
		case strings.HasPrefix(logical, "\t") && recipes:
			s.recipe(number, logical)
		case makeInline.MatchString(logical):
			header := makeInline.FindString(logical)
			s.recipe(number+strings.Count(header, "\n"), logical[len(header):])
			recipes = true
		default:
			if offset := makeComment(logical); offset >= 0 {
				line := number + strings.Count(logical[:offset], "\n")
				s.comment(line, logical[offset:], "#", "")
			}
			if makeRule.MatchString(logical) && !makeAssignment.MatchString(logical) {
				recipes = true
			}
		}
	}
}

func makeContinues(line string) bool {
	return (len(line)-len(strings.TrimRight(line, `\`)))%2 == 1
}

func makeComment(line string) int {
	for index := 0; index < len(line); index++ {
		if line[index] == '#' && !makeContinues(line[:index]) {
			return index
		}
	}
	return -1
}

func (s *scan) recipe(number int, logical string) {
	command, comments := expandRecipe(logical)
	skipped := len(makePrefix.FindString(command))
	lexed := lexShell(command[skipped:])
	for _, comment := range lexed.comments {
		comments = append(comments, fragment{strings.Count(command[:skipped+comment.offset], "\n"), comment.text})
	}
	for _, comment := range comments {
		s.comment(number+comment.offset, comment.text, "#", "")
	}
	if lexed.problem != nil {
		s.unparsable(number+strings.Count(command[:skipped+lexed.problem.offset], "\n"), lexed.problem)
	}
}

func expandRecipe(logical string) (string, []fragment) {
	var command strings.Builder
	var comments []fragment
	for pos := 0; pos < len(logical); {
		if logical[pos] != '$' || pos+1 == len(logical) {
			command.WriteByte(logical[pos])
			pos++
			continue
		}
		next := logical[pos+1]
		if next == '$' {
			command.WriteByte('$')
			pos += 2
			continue
		}
		length := makeReference(logical[pos:])
		reference := logical[pos : pos+length]
		if offset := referenceComment(reference); offset >= 0 {
			comments = append(comments, fragment{strings.Count(logical[:pos+offset], "\n"), reference[offset:]})
		}
		command.WriteString(makeValue + strings.Repeat("\\\n", strings.Count(reference, "\n")))
		pos += length
	}
	return command.String(), comments
}

func makeReference(text string) int {
	opener, closer, depth := text[1], byte(')'), 0
	switch opener {
	case '(':
	case '{':
		closer = '}'
	default:
		return 2
	}
	for index := 1; index < len(text); index++ {
		switch text[index] {
		case opener:
			depth++
		case closer:
			if depth--; depth == 0 {
				return index + 1
			}
		}
	}
	return len(text)
}

func referenceComment(reference string) int {
	quote, valued := byte(0), false
	for index := 1; index < len(reference); index++ {
		c, after := reference[index], valued
		valued = false
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (after || strings.IndexByte(" \t\n,(@;&|", reference[index-1]) >= 0):
			return index
		case c == '$' && strings.HasPrefix(reference[index:], "$$"):
			index++
		case c == '$' && index+1 < len(reference):
			length := makeReference(reference[index:])
			if inner := referenceComment(reference[index : index+length]); inner >= 0 {
				return index + inner
			}
			index += length - 1
			valued = true
		}
	}
	return -1
}
