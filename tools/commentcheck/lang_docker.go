package main

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	dockerDirective = regexp.MustCompile(`^# (syntax|escape|check)=(\S+)$`)
	dockerShell     = regexp.MustCompile(`(?i)^(?:ONBUILD[\s\v]+)?(?:(?:RUN|CMD|ENTRYPOINT)[\s\v]+(?:--\S+[\s\v]+)*|HEALTHCHECK[\s\v]+(?:--\S+[\s\v]+)*CMD[\s\v]+)`)
	dockerHeredoc   = regexp.MustCompile(`(?i)^(?:ONBUILD[\s\v]+)?(?:RUN|COPY|ADD)[\s\v](?:.*[\s\v])?[0-9]*<<-?[^<\s\v]`)
)

type dockerInstruction struct {
	text  string
	lines []mappedLine
}

type mappedLine struct {
	offset int
	number int
}

func (d *dockerInstruction) add(number int, text string) {
	d.lines = append(d.lines, mappedLine{len(d.text), number})
	d.text += text
}

func (d *dockerInstruction) line(offset int) int {
	after := sort.Search(len(d.lines), func(index int) bool { return d.lines[index].offset > offset })
	return d.lines[after-1].number
}

func scanDockerfile(s *scan, source string) {
	lines := strings.Split(strings.TrimPrefix(source, byteOrderMark), "\n")
	seen, index, escape := map[string]bool{}, 0, `\`
	for ; index < len(lines); index++ {
		match := dockerDirective.FindStringSubmatch(lines[index])
		if match == nil || seen[match[1]] {
			break
		}
		seen[match[1]] = true
		if match[1] == "escape" {
			escape = match[2]
		}
	}
	if escape != `\` && escape != "`" {
		s.reject(1, ruleDirective, messageDirective)
		return
	}
	for index < len(lines) {
		instruction := &dockerInstruction{}
		for continued := true; continued && index < len(lines); index++ {
			line := lines[index]
			if trimmed := strings.TrimLeftFunc(line, unicode.IsSpace); strings.HasPrefix(trimmed, "#") {
				s.comment(index+1, trimmed, "#", "")
				continued = len(instruction.lines) > 0
				continue
			}
			if len(instruction.lines) == 0 {
				line = strings.TrimLeftFunc(line, unicode.IsSpace)
			}
			body := strings.TrimRight(line, " \t\r")
			continued = strings.HasSuffix(body, escape) || body == "" && len(instruction.lines) > 0
			if continued {
				line = strings.TrimSuffix(body, escape)
			}
			instruction.add(index+1, line)
		}
		s.instruction(instruction)
	}
}

func (s *scan) instruction(instruction *dockerInstruction) {
	if dockerHeredoc.MatchString(instruction.text) {
		s.reject(instruction.line(0), ruleUnparsable, "here-documents in a Dockerfile are not supported")
		return
	}
	prefix := dockerShell.FindString(instruction.text)
	command := instruction.text[len(prefix):]
	if prefix == "" || json.Unmarshal([]byte(command), &[]string{}) == nil {
		return
	}
	lexed := lexShell(command)
	for _, comment := range lexed.comments {
		start := len(prefix) + comment.offset
		if line := instruction.line(start); line == instruction.line(start+len(comment.text)-1) {
			s.comment(line, comment.text, "#", "")
		} else {
			s.prohibit(line, comment.text)
		}
	}
	if lexed.problem != nil {
		s.unparsable(instruction.line(len(prefix)+lexed.problem.offset), lexed.problem)
	}
}
