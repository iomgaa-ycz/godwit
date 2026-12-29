package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	messageDirective       = "use the exact form and position tools/commentcheck/README.md gives for this tool directive, naming a rule or reason, or remove it"
	messageDirectiveScope  = "the tool this directive speaks to does not check this file, so remove the directive; tools/commentcheck/README.md lists the files it checks"
	messageDirectiveReason = "write the reason of this directive as visible text with a letter, without ADR/TASK numbers or TODO/FIXME/HACK/XXX"
	messageDirectivePlace  = "put this directive on a line of its own directly above the code it covers, not before a blank line, a closing bracket or the end of the file"
)

const ruleDirective = "invalid-directive"

const tsAmbientTypes = "vite/client"

var (
	tsEnvironment    = regexp.MustCompile(`^// @vitest-environment (?:node|jsdom|happy-dom)$`)
	tsReference      = regexp.MustCompile(`^/// <reference types="([A-Za-z0-9@/._-]+)" />$`)
	tsExpectError    = regexp.MustCompile(`^// @ts-expect-error (.+)$`)
	tsDisableNext    = regexp.MustCompile(`^// oxlint-disable-next-line ([a-z0-9@][a-z0-9@/_-]*(?:, ?[a-z0-9@][a-z0-9@/_-]*)*) -- (.+)$`)
	tsNothingNext    = regexp.MustCompile(`^(?:$|[)\]}>]|/>)`)
	tsDirectiveWords = regexp.MustCompile(`(?i)@ts-[a-z]|(?:eslint|oxlint|biome|prettier|tslint|stylelint)-(?:disable|enable|ignore)|@vitest-environment|@jest-environment|<reference\b|sourceMappingURL|(?:istanbul|c8|v8) ignore|@jsx|[@#]__[a-z]`)
)

var tsOverlooked = regexp.MustCompile(`(?i)[._-]min\.[^/]+$|(?:^|/)(?:\.|(?:node_modules|bower_components|jspm_packages|dist|coverage)/)`)

var (
	tsTypedExtensions  = []string{".ts", ".tsx", ".mts", ".cts"}
	tsScriptExtensions = []string{".js", ".mjs", ".cjs"}
	tsTypeChecked      = []string{
		"web/src/", "web/vite.config.ts", "web/vitest.config.ts",
		"sdk/js/src/", "sdk/js/test/", "sdk/js/scripts/",
	}
	tsLinted   = []string{"web/", "sdk/js/"}
	tsUnlinted = []string{
		"web/node_modules/", "web/dist/", "web/src/api/generated/",
		"sdk/js/node_modules/", "sdk/js/dist/", "sdk/js/src/generated/",
	}
)

func scanTS(s *scan, source string) error {
	script := slices.Contains(tsScriptExtensions, path.Ext(s.path))
	lexed := lexTS(source, script || path.Ext(s.path) == ".tsx")
	documented, err := documentedComments(s.path, lexed)
	if err != nil {
		return err
	}
	lines := lineIndex{source}
	for index, comment := range lexed.comments {
		line := lines.at(comment.start)
		if documented[index] {
			continue
		}
		problem, err := directiveProblem(s.path, lexed, comment)
		if err != nil {
			return err
		}
		if problem == "" {
			continue
		}
		if s.external(line, comment.text, "//", "") || s.external(line, comment.text, "/*", "*/") {
			continue
		}
		if tsDirectiveWords.MatchString(comment.text) {
			s.reject(line, ruleDirective, problem)
			continue
		}
		s.prohibit(line, comment.text)
	}
	for _, offset := range lexed.standingTexts(!script) {
		s.reject(lines.at(offset), ruleDocstring, messageDocstring)
	}
	if lexed.problem != nil {
		s.unparsable(lines.at(lexed.problem.offset), lexed.problem)
	}
	return nil
}

func directiveProblem(filename string, lexed *tsLexer, comment tsComment) (string, error) {
	if comment.start == 0 && (tsEnvironment.MatchString(comment.text) || shebang.MatchString(comment.text)) {
		return "", nil
	}
	scoped, reason := false, ""
	if match := tsReference.FindStringSubmatch(comment.text); match != nil && comment.next == 0 {
		if match[1] == tsAmbientTypes {
			return "", nil
		}
		scoped = typeChecked(filename)
	} else if match := tsExpectError.FindStringSubmatch(comment.text); match != nil {
		scoped, reason = typeChecked(filename), match[1]
	} else if match := tsDisableNext.FindStringSubmatch(comment.text); match != nil && !slices.Contains(strings.Split(strings.ReplaceAll(match[1], " ", ""), ","), "all") {
		scoped, reason = linted(filename), match[2]
	} else {
		return messageDirective, nil
	}
	switch {
	case !scoped || tsOverlooked.MatchString(filename):
		return messageDirectiveScope, nil
	case reason != "" && !validReason(reason):
		return messageDirectiveReason, nil
	case reason != "" && (!startsLine(lexed.source, comment.start) || !lexed.annotates(comment)):
		return messageDirectivePlace, nil
	}
	ignored, err := ignoredByGit(filename)
	if err != nil || !ignored {
		return "", err
	}
	return messageDirectiveScope, nil
}

func ignoredByGit(filename string) (bool, error) {
	//nolint:gosec
	err := exec.CommandContext(context.Background(), "git", "check-ignore", "--no-index", "--quiet", "--", filename).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ask git whether %s is ignored: %w", filename, err)
	}
	return true, nil
}

func (l *tsLexer) annotates(comment tsComment) bool {
	end := comment.end
	for _, next := range l.comments {
		if next.start < end {
			continue
		}
		if gap := l.source[end:next.start]; strings.TrimSpace(gap) != "" || blankLine(gap) {
			break
		}
		end = next.end
	}
	code := strings.TrimLeftFunc(l.source[end:], tsSpace)
	return !blankLine(l.source[end:len(l.source)-len(code)]) && !tsNothingNext.MatchString(code)
}

func blankLine(gap string) bool {
	return strings.Count(gap, "\n") > 1
}

func startsLine(source string, offset int) bool {
	return strings.Trim(source[strings.LastIndexByte(source[:offset], '\n')+1:offset], " \t") == ""
}

func typeChecked(filename string) bool {
	if stem, found := strings.CutSuffix(filename, ".tsx"); found {
		if _, err := os.Lstat(stem + ".ts"); err == nil {
			return false
		}
	}
	return slices.Contains(tsTypedExtensions, path.Ext(filename)) && !strings.Contains(path.Base(filename), ".d.") && within(filename, tsTypeChecked)
}

func linted(filename string) bool {
	return languageByExtension[path.Ext(filename)] == languageTS && within(filename, tsLinted) && !within(filename, tsUnlinted)
}

func within(filename string, scopes []string) bool {
	return slices.ContainsFunc(scopes, func(scope string) bool {
		return filename == scope || strings.HasSuffix(scope, "/") && strings.HasPrefix(filename, scope)
	})
}
