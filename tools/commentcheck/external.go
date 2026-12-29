package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const defaultBaseline = "tools/commentcheck/external_baseline.json"

const externalMarker = "EXTERNAL:"

const brailleBlank = 0x2800

const (
	ruleProhibited   = "prohibited-comment"
	ruleDocstring    = "prohibited-docstring"
	ruleExternal     = "invalid-external"
	ruleRatchet      = "external-ratchet-exceeded"
	ruleSlack        = "external-ratchet-slack"
	ruleUnclassified = "unclassified-file"
	ruleUnparsable   = "unparsable-source"
)

const (
	messageProhibited = "remove all prose comments from code files"
	messageDocstring  = "remove docstrings and bare string statements"
	messageExternal   = "write one visible line `EXTERNAL: <fact or link>` without ADR/TASK numbers or TODO/FIXME/HACK/XXX"
)

var (
	privateReference = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:adr|task)s?[^a-z0-9]*\p{Nd}`)
	pendingWork      = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:todo|fixme|(?:to[^a-z0-9\s]do|hack|xxx)s?(?:$|[^a-z]))`)
)

type mark struct {
	path string
	line int
}

type baseline map[string]int

func loadBaseline(filename string) (baseline, error) {
	//nolint:gosec
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read baseline: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	limits, err := decodeBaseline(decoder)
	if err != nil {
		return nil, fmt.Errorf("baseline %s: %w", filename, err)
	}
	return limits, nil
}

func decodeBaseline(decoder *json.Decoder) (baseline, error) {
	limits := baseline{}
	if err := expectTokens(decoder, json.Delim('{'), "max_by_language", json.Delim('{')); err != nil {
		return nil, err
	}
	for decoder.More() {
		language, limit, err := baselineEntry(decoder)
		if err != nil {
			return nil, err
		}
		if _, repeated := limits[language]; repeated {
			return nil, fmt.Errorf("language %q appears twice", language)
		}
		limits[language] = limit
	}
	if err := expectTokens(decoder, json.Delim('}'), json.Delim('}')); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("content after the document")
	}
	return limits, nil
}

func expectTokens(decoder *json.Decoder, tokens ...json.Token) error {
	for _, want := range tokens {
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("read %v: %w", want, err)
		}
		if token != want {
			return fmt.Errorf("found %v, want %v", token, want)
		}
	}
	return nil
}

func baselineEntry(decoder *json.Decoder) (string, int, error) {
	key, err := decoder.Token()
	if err != nil {
		return "", 0, fmt.Errorf("read language: %w", err)
	}
	language, _ := key.(string)
	if !slices.Contains(languages, language) {
		return "", 0, fmt.Errorf("unknown language %q", language)
	}
	value, err := decoder.Token()
	if err != nil {
		return "", 0, fmt.Errorf("read limit of %s: %w", language, err)
	}
	number, _ := value.(json.Number)
	limit, err := strconv.Atoi(number.String())
	if err != nil || limit < 0 || strconv.Itoa(limit) != number.String() {
		return "", 0, fmt.Errorf("invalid limit %v for %s", value, language)
	}
	return language, limit, nil
}

func ratchetFindings(externals map[string][]mark, limits baseline, exact bool) []finding {
	var findings []finding
	for _, language := range languages {
		marks, limit := externals[language], limits[language]
		switch {
		case len(marks) > limit:
			message := fmt.Sprintf("%s has %d EXTERNAL comment(s), cap %d; prove the fact with code or a test instead of raising the cap", language, len(marks), limit)
			findings = append(findings, finding{marks[limit].path, marks[limit].line, ruleRatchet, message})
		case exact && len(marks) < limit:
			message := fmt.Sprintf("%s has %d EXTERNAL comment(s), cap %d; lower the cap to %d", language, len(marks), limit, len(marks))
			findings = append(findings, finding{defaultBaseline, 1, ruleSlack, message})
		}
	}
	return findings
}

func visible(r rune) bool {
	return unicode.IsPrint(r) && r != brailleBlank &&
		!unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

func validReason(reason string) bool {
	if reason == "" || strings.TrimSpace(reason) != reason || !utf8.ValidString(reason) {
		return false
	}
	meaningful := false
	for _, r := range reason {
		if !visible(r) {
			return false
		}
		meaningful = meaningful || unicode.IsLetter(r)
	}
	return meaningful && !privateReference.MatchString(reason) && !pendingWork.MatchString(reason)
}

type scan struct {
	path      string
	language  string
	findings  []finding
	externals []mark
}

func (s *scan) reject(line int, rule, message string) {
	s.findings = append(s.findings, finding{s.path, line, rule, message})
}

func (s *scan) external(line int, text, prefix, suffix string) bool {
	reason, found := strings.CutPrefix(text, prefix+" "+externalMarker+" ")
	if found && suffix != "" {
		reason, found = strings.CutSuffix(reason, " "+suffix)
	}
	if !found || !validReason(reason) {
		return false
	}
	s.externals = append(s.externals, mark{s.path, line})
	return true
}

func (s *scan) comment(line int, text, prefix, suffix string) {
	if s.external(line, text, prefix, suffix) {
		return
	}
	s.prohibit(line, text)
}

func (s *scan) prohibit(line int, text string) {
	if strings.Contains(text, externalMarker) {
		s.reject(line, ruleExternal, messageExternal)
		return
	}
	s.reject(line, ruleProhibited, messageProhibited)
}
