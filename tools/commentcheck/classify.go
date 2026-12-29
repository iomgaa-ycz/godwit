package main

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	messageUnclassified = "register this file type in tools/commentcheck/classify.go before adding it; a data file must not be executable or start with #!"
	messageLinterConfig = "keep the linter configuration in web/.oxlintrc.json and sdk/js/.oxlintrc.json only"
)

const (
	languageCSS        = "css"
	languageDockerfile = "dockerfile"
	languageGo         = "go"
	languageHTML       = "html"
	languageMakefile   = "makefile"
	languagePython     = "py"
	languageShell      = "shell"
	languageTS         = "ts"
	languageNone       = "none"
	languageUnknown    = ""
)

var languages = []string{
	languageCSS, languageDockerfile, languageGo, languageHTML,
	languageMakefile, languagePython, languageShell, languageTS,
}

const skippedDirectory = "reference"

var languageByExtension = map[string]string{
	".go": languageGo,
	".ts": languageTS, ".tsx": languageTS, ".mts": languageTS, ".cts": languageTS,
	".js": languageTS, ".mjs": languageTS, ".cjs": languageTS,
	".py":   languagePython,
	".css":  languageCSS,
	".html": languageHTML, ".htm": languageHTML,
	".sh": languageShell, ".bash": languageShell,
	".mk":         languageMakefile,
	".Dockerfile": languageDockerfile,
}

var languageByName = map[string]string{
	"Makefile":    languageMakefile,
	"GNUmakefile": languageMakefile,
	"Dockerfile":  languageDockerfile,
}

var plainExtensions = []string{
	".md", ".json", ".yaml", ".yml", ".toml", ".svg", ".png", ".jpg", ".jpeg",
	".webp", ".ico", ".woff", ".woff2", ".sse", ".mod", ".sum", ".in", ".typed",
	".example", ".txt", ".csv",
}

var plainNames = []string{
	"LICENSE", "NOTICE", ".gitignore", ".dockerignore", ".nvmrc", ".gitkeep",
	".gitattributes", ".gitleaksignore",
}

var (
	linterConfigs    = []string{"web/.oxlintrc.json", "sdk/js/.oxlintrc.json"}
	linterConfigName = regexp.MustCompile(`(?i)^(?:\.oxlintrc|oxlint\.config)(?:\.|$)`)
)

var shebang = regexp.MustCompile(`^#! ?(/[A-Za-z0-9_./-]+)((?: [A-Za-z0-9_.=/-]+){0,3})$`)

func skippedPath(filename string) bool {
	return filename == skippedDirectory || strings.HasPrefix(filename, skippedDirectory+"/")
}

func strayLinterConfig(filename string) bool {
	return linterConfigName.MatchString(path.Base(filename)) && !slices.Contains(linterConfigs, filename)
}

func needsShebang(filename string) bool {
	return languageByPath(filename) == languageUnknown && !strings.Contains(path.Base(filename), ".")
}

func classify(filename, firstLine string) string {
	if language := languageByPath(filename); language != languageUnknown || !needsShebang(filename) {
		return language
	}
	return languageByShebang(firstLine)
}

func languageByPath(filename string) string {
	name := path.Base(filename)
	if strayLinterConfig(filename) {
		return languageUnknown
	}
	if language := languageByName[name]; language != "" {
		return language
	}
	extension := path.Ext(name)
	if language := languageByExtension[extension]; language != "" {
		return language
	}
	if strings.HasPrefix(filename, ".githooks/") {
		return languageShell
	}
	if slices.Contains(plainNames, name) || name != extension && slices.Contains(plainExtensions, extension) {
		return languageNone
	}
	return languageUnknown
}

func languageByShebang(line string) string {
	match := shebang.FindStringSubmatch(line)
	if match == nil {
		return languageUnknown
	}
	interpreter := path.Base(match[1])
	if interpreter == "env" {
		interpreter = ""
		for argument := range strings.FieldsSeq(match[2]) {
			if !strings.HasPrefix(argument, "-") && !strings.Contains(argument, "=") {
				interpreter = path.Base(argument)
				break
			}
		}
	}
	switch {
	case slices.Contains([]string{"sh", "bash", "zsh", "dash"}, interpreter):
		return languageShell
	case strings.HasPrefix(interpreter, "python"):
		return languagePython
	case interpreter == "node":
		return languageTS
	}
	return languageUnknown
}
