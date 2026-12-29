package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type fragment struct {
	offset int
	text   string
}

type sourceError struct {
	offset  int
	message string
}

type lineIndex struct {
	source string
}

func (l lineIndex) at(offset int) int {
	return 1 + strings.Count(l.source[:min(offset, len(l.source))], "\n")
}

func checkSources(paths []string, limits baseline, exact bool) ([]finding, error) {
	var findings []finding
	var goPaths []string
	externals := map[string][]mark{}
	embedDirectories := map[string]bool{}
	for _, path := range paths {
		result, embeds, err := scanFile(path)
		if err != nil {
			return nil, fmt.Errorf("check source %s: %w", path, err)
		}
		if result.language == languageGo {
			goPaths = append(goPaths, path)
		}
		if embeds {
			embedDirectories[filepath.Dir(path)] = true
		}
		findings = append(findings, result.findings...)
		externals[result.language] = append(externals[result.language], result.externals...)
	}
	packageFindings, err := packageEmbedFindings(goPaths, embedDirectories)
	if err != nil {
		return nil, err
	}
	findings = append(findings, packageFindings...)
	findings = append(findings, ratchetFindings(externals, limits, exact)...)
	sortFindings(findings)
	return findings, nil
}

func scanFile(path string) (result *scan, embeds bool, err error) {
	source, language, err := readSource(path)
	if err != nil {
		return nil, false, err
	}
	result = &scan{path: path, language: language}
	switch language {
	case languageNone:
	case languageUnknown:
		message := messageUnclassified
		if strayLinterConfig(path) {
			message = messageLinterConfig
		}
		result.reject(1, ruleUnclassified, message)
	case languageGo:
		embeds, err = scanGo(result, []byte(source))
	default:
		err = scanText(result, source)
	}
	return result, embeds, err
}

func readSource(path string) (source, language string, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", "", fmt.Errorf("stat source: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", languageUnknown, nil
	}
	language = languageByPath(path)
	if language == languageUnknown && !needsShebang(path) {
		return "", languageUnknown, nil
	}
	//nolint:gosec
	content, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("read source: %w", err)
	}
	source = string(content)
	if language == languageNone && (info.Mode()&0o111 != 0 || strings.HasPrefix(source, "#!")) {
		return "", languageUnknown, nil
	}
	firstLine, _, _ := strings.Cut(source, "\n")
	return source, classify(path, firstLine), nil
}

func scanText(s *scan, source string) error {
	if !utf8.ValidString(source) || strings.Contains(source, "\x00") {
		s.reject(1, ruleUnparsable, "the source is not UTF-8 text")
		return nil
	}
	switch s.language {
	case languageTS:
		return scanTS(s, source)
	case languagePython:
		scanPython(s, source)
	case languageCSS:
		scanCSS(s, source)
	case languageHTML:
		scanHTML(s, source)
	case languageShell:
		scanShell(s, source)
	case languageMakefile:
		scanMakefile(s, source)
	case languageDockerfile:
		scanDockerfile(s, source)
	default:
		return fmt.Errorf("no checker for language %q", s.language)
	}
	return nil
}

func (s *scan) unparsable(line int, problem *sourceError) {
	if problem != nil {
		s.reject(line, ruleUnparsable, problem.message)
	}
}

func readOptional(path string) (string, error) {
	//nolint:gosec
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return string(content), nil
}
