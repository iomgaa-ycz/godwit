package main

import (
	"errors"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func checkSource(t *testing.T, source string, files ...string) []finding {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte("synthetic"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "sample.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	return findings
}

func TestRejectEveryProseComment(t *testing.T) {
	tests := []struct {
		name    string
		comment string
	}{
		{"packageDoc", "// Package sample supplies behavior."},
		{"GoDoc", "// Run completes one attempt."},
		{"privateDesign", "// ADR-9999 defines this behavior."},
		{"referenceComparison", "// magpie fallback.go:123 uses another behavior."},
		{"TODO", "// TODO(#123): tracked work is still a prose comment."},
		{"copyright", "// Copyright 2026 Example."},
		{"SPDX", "// SPDX-License-Identifier: MIT"},
		{"source", "// Adapted from https://example.invalid/project; see NOTICE."},
		{"block", "/* a block comment */"},
		{"commentedCode", "// if ready { return }"},
		{"directiveLookalike", "//nolinter this is prose rather than a tool directive"},
		{"unknownGoDirective", "//go:TODO remove this later"},
		{"uppercaseGoDirective", "// GO:generate this sentence is prose"},
		{"emptyGenerate", "//go:generate"},
		{"extraNoInlineArguments", "//go:noinline this sentence is prose"},
		{"uppercaseNoLint", "//NoLint this sentence is prose"},
		{"nolintExplanation", "//nolint:unused // TODO finish this code later"},
		{"lintIgnoreExplanation", "//lint:ignore U1000 This explanation is prose"},
		{"spaceBeforeGoDirective", "// go:generate echo synthetic"},
		{"spaceBeforeNoInline", "// go:noinline"},
		{"lineProse", "//line this is ordinary prose"},
		{"linknameOutsideAllowlist", "//go:linkname local example.org/pkg.remote TODO remove later"},
		{"wasmImportOutsideAllowlist", "//go:wasmimport env remote TODO remove later"},
		{"wasmExportOutsideAllowlist", "//go:wasmexport Public // TODO remove later"},
		{"unterminatedEmbed", "//go:embed \"unterminated"},
		{"cgoOutsideAllowlist", "//cgo ordinary explanatory prose"},
		{"exportOutsideAllowlist", "//export Public // TODO remove later"},
		{"externOutsideAllowlist", "//extern Public // TODO remove later"},
		{"legacyBuildOutsideAllowlist", "// +build linux // TODO remove later"},
		{"invalidNolintList", "//nolint:,"},
		{"nolintEmbeddedProse", "//nolint:unused//TODO"},
		{"nolintUnicodeWhitespace", "//nolint:unused 说明"},
		{"nolintAll", "//nolint:all"},
		{"nolintListWithAll", "//nolint:unused,all"},
		{"embedEmptyAllPrefix", "//go:embed all:"},
		{"embedCurrentAllPrefix", "//go:embed all:."},
		{"embedParentAllPrefix", "//go:embed all:../secret"},
		{"embedAbsoluteAllPrefix", "//go:embed all:/etc/passwd"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := "package sample\n\n" + test.comment + "\nfunc hidden() {}\n"
			got := checkSource(t, source)
			if len(got) != 1 || got[0].rule != "prohibited-comment" {
				t.Fatalf("unexpected findings: %#v", got)
			}
		})
	}
}

func TestRetainFunctionalDirectives(t *testing.T) {
	source := `//go:build linux

package sample

import "embed"

//go:generate echo synthetic
//nolint:unused
var unused = 1

//go:embed assets/*
var embedded embed.FS

//go:embed "dir with space/file.txt"
var quoted string

//go:embed assets/\[draft\].txt
var escaped string

//go:embed "assets/a" "assets/b"
var unicodeSeparated embed.FS

//go:embed all:assets/*
var allPrefixed embed.FS

//go:embed assets/[a"].txt
var bareQuote string
`
	if got := checkSource(t, source, "assets/a", "assets/b", "assets/[draft].txt", "assets/a.txt", "dir with space/file.txt"); len(got) != 0 {
		t.Fatalf("unexpected findings: %#v", got)
	}
}

func TestBuildDirectivePosition(t *testing.T) {
	tests := []struct {
		name   string
		source string
		count  int
	}{
		{"adjacent", "//go:build linux\npackage sample\n", 0},
		{"indented", "  //go:build linux\npackage sample\n", 0},
		{"precedingDirective", "//go:generate echo x\n\n//go:build linux\npackage sample\n", 0},
		{"afterPackage", "package sample\n//go:build linux\n", 1},
		{"sameLine", "package sample //go:build linux\n", 1},
		{"second", "//go:build linux\n//go:build amd64\npackage sample\n", 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := checkSource(t, test.source)
			if len(got) != test.count || test.count > 0 && got[0].rule != "prohibited-comment" {
				t.Fatalf("want %d findings, got %#v", test.count, got)
			}
		})
	}
}

func TestEmbedDirectivePosition(t *testing.T) {
	tests := []struct {
		name   string
		source string
		valid  bool
	}{
		{"single", "//go:embed assets/a.txt\nvar x embed.FS", true},
		{"blankLine", "//go:embed assets/a.txt\n\nvar x embed.FS", true},
		{"repeated", "//go:embed assets/a.txt\n//go:embed assets/b.txt\nvar x embed.FS", true},
		{"nolintBetween", "//go:embed assets/a.txt\n//nolint:unused\nvar x embed.FS", true},
		{"grouped", "var (\n\t//go:embed assets/a.txt\n\tx embed.FS\n)", true},
		{"indented", "  //go:embed assets/a.txt\nvar x embed.FS", true},
		{"beforeGroup", "//go:embed assets/a.txt\nvar (\nx embed.FS\n)", false},
		{"trailing", "var x embed.FS //go:embed assets/a.txt", false},
		{"beforeFunc", "//go:embed assets/a.txt\nfunc f() {}", false},
		{"beforeConst", "//go:embed assets/a.txt\nconst x = 1", false},
		{"beforeType", "//go:embed assets/a.txt\ntype x string", false},
		{"multiple", "//go:embed assets/a.txt\nvar x, y embed.FS", false},
		{"local", "func f() {\n//go:embed assets/a.txt\nvar x string\n_ = x\n}", false},
		{"initialized", "//go:embed assets/a.txt\nvar x string = \"\"", false},
		{"inferredType", "//go:embed assets/a.txt\nvar x = \"\"", false},
		{"missingPattern", "//go:embed assets/missing.txt\nvar x embed.FS", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := checkSource(t, "package sample\nimport \"embed\"\n"+test.source+"\n", "assets/a.txt", "assets/b.txt")
			if test.valid && len(got) != 0 || !test.valid && (len(got) != 1 || got[0].rule != "prohibited-comment") {
				t.Fatalf("valid=%v findings=%#v", test.valid, got)
			}
		})
	}
	for _, test := range []struct {
		imported string
		typ      string
		valid    bool
	}{
		{"import _ \"embed\"", "string", true},
		{"import e \"embed\"", "e.FS", true},
		{"import . \"embed\"", "FS", true},
		{"", "string", false},
	} {
		source := "package sample\n" + test.imported + "\n//go:embed assets/a.txt\nvar x " + test.typ + "\n"
		got := checkSource(t, source, "assets/a.txt")
		if test.valid && len(got) != 0 || !test.valid && (len(got) != 1 || got[0].rule != "prohibited-comment") {
			t.Fatalf("import=%q findings=%#v", test.imported, got)
		}
	}
}

func TestEmbedTargets(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		layout  []string
		valid   bool
	}{
		{"directory", "assets", []string{"assets/a.txt"}, true},
		{"allHidden", "all:assets", []string{"assets/.hidden"}, true},
		{"directHidden", "assets/.hidden", []string{"assets/.hidden"}, true},
		{"globHidden", "assets/*", []string{"assets/.hidden"}, true},
		{"globUnderscore", "assets/*", []string{"assets/_hidden"}, true},
		{"emptySubdirectory", "assets", []string{"assets/a.txt", "assets/empty/"}, true},
		{"moduleSubdirectory", "assets", []string{"assets/a.txt", "assets/sub/go.mod", "assets/sub/b.txt"}, true},
		{"symlinkInDirectory", "assets", []string{"assets/a.txt", "assets/link->a.txt"}, true},
		{"vcsSubdirectory", "all:assets", []string{"assets/a.txt", "assets/.git/b.txt"}, true},
		{"gitFileWithResource", "all:assets", []string{"assets/.git", "assets/a.txt"}, true},
		{"gitFileOnly", "all:assets", []string{"assets/.git"}, false},
		{"hgFileWithResource", "all:assets", []string{"assets/.hg", "assets/a.txt"}, true},
		{"hgFileOnly", "all:assets", []string{"assets/.hg"}, false},
		{"svnFileWithResource", "all:assets", []string{"assets/.svn", "assets/a.txt"}, true},
		{"svnFileOnly", "all:assets", []string{"assets/.svn"}, false},
		{"bzrFileWithResource", "all:assets", []string{"assets/.bzr", "assets/a.txt"}, true},
		{"bzrFileOnly", "all:assets", []string{"assets/.bzr"}, false},
		{"invalidSubdirectory", "assets", []string{"assets/a.txt", "assets/bad:name/b.txt"}, true},
		{"hiddenInvalidFile", "assets", []string{"assets/a.txt", "assets/.bad:name"}, true},
		{"underscoreInvalidFile", "assets", []string{"assets/a.txt", "assets/_bad:name"}, true},
		{"vendor", "vendor", []string{"vendor/a.txt"}, true},
		{"space", "\"assets/a b.txt\"", []string{"assets/a b.txt"}, true},
		{"star", "*", []string{"assets/a.txt"}, true},
		{"hiddenOnly", "assets", []string{"assets/.hidden"}, false},
		{"underscoreOnly", "assets", []string{"assets/_hidden"}, false},
		{"emptyDirectory", "assets", []string{"assets/"}, false},
		{"globEmptyDirectory", "assets/*", []string{"assets/a.txt", "assets/empty/"}, false},
		{"vcsOnly", "assets", []string{"assets/.git/a.txt"}, false},
		{"allVcsOnly", "all:assets", []string{"assets/.git/a.txt"}, false},
		{"symlinkOnly", "assets", []string{"outside/a.txt", "assets/link->../outside/a.txt"}, false},
		{"fileSymlink", "assets/link", []string{"assets/a.txt", "assets/link->a.txt"}, false},
		{"directorySymlink", "link", []string{"assets/a.txt", "link->assets"}, false},
		{"throughSymlink", "link/a.txt", []string{"assets/a.txt", "link->assets"}, false},
		{"moduleDirectory", "assets", []string{"assets/go.mod", "assets/a.txt"}, false},
		{"moduleFile", "assets/a.txt", []string{"assets/go.mod", "assets/a.txt"}, false},
		{"nestedModuleFile", "assets/sub/a.txt", []string{"assets/go.mod", "assets/sub/a.txt"}, false},
		{"gitDirectory", ".git", []string{".git/a.txt"}, false},
		{"gitFile", ".git/a.txt", []string{".git/a.txt"}, false},
		{"hgDirectory", ".hg", []string{".hg/a.txt"}, false},
		{"hgFile", ".hg/a.txt", []string{".hg/a.txt"}, false},
		{"svnDirectory", ".svn", []string{".svn/a.txt"}, false},
		{"svnFile", ".svn/a.txt", []string{".svn/a.txt"}, false},
		{"bzrDirectory", ".bzr", []string{".bzr/a.txt"}, false},
		{"bzrFile", ".bzr/a.txt", []string{".bzr/a.txt"}, false},
		{"globInvalidFile", "assets/*", []string{"assets/bad:name"}, false},
		{"walkInvalidFile", "assets", []string{"assets/a.txt", "assets/bad:name"}, false},
		{"allHiddenInvalidFile", "all:assets", []string{"assets/a.txt", "assets/.bad:name"}, true},
		{"allUnderscoreInvalidFile", "all:assets", []string{"assets/a.txt", "assets/_bad:name"}, true},
		{"allHiddenTrailingDot", "all:assets", []string{"assets/a.txt", "assets/.name."}, true},
		{"allHiddenNestedInvalidFile", "all:assets", []string{"assets/a.txt", "assets/sub/.bad:name"}, true},
		{"multiplePatterns", "assets/a.txt assets/missing", []string{"assets/a.txt"}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, entry := range test.layout {
				name, target, symlink := strings.Cut(entry, "->")
				filename := filepath.Join(dir, name)
				parent := filepath.Dir(filename)
				if strings.HasSuffix(name, "/") {
					parent = filename
				}
				if err := os.MkdirAll(parent, 0o700); err != nil {
					t.Fatal(err)
				}
				if symlink {
					if err := os.Symlink(target, filename); err != nil {
						t.Fatal(err)
					}
				} else if !strings.HasSuffix(name, "/") {
					if err := os.WriteFile(filename, []byte("synthetic"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			filename := filepath.Join(dir, "sample.go")
			source := "package sample\nimport \"embed\"\n//go:embed " + test.pattern + "\nvar x embed.FS\n"
			if err := os.WriteFile(filename, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			got, _, err := checkFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if test.valid && len(got) != 0 || !test.valid && (len(got) != 1 || got[0].rule != "prohibited-comment") {
				t.Fatalf("valid=%v findings=%#v", test.valid, got)
			}
		})
	}
}

func TestGenerateDirectiveSyntaxAndPosition(t *testing.T) {
	tests := []struct {
		name   string
		source string
		valid  bool
	}{
		{"quoted", "//go:generate echo \"a b\" c", true},
		{"alias", "//go:generate -command foo echo hi", true},
		{"tabs", "//go:generate\techo\tx", true},
		{"embeddedQuote", "//go:generate echo a\"b", true},
		{"backticks", "//go:generate echo `a b`", true},
		{"escapedQuote", `//go:generate echo "a\"b"`, true},
		{"unterminated", "//go:generate echo \"unterminated", false},
		{"invalidEscape", `//go:generate echo "bad\q"`, false},
		{"joinedQuote", "//go:generate echo \"a\"b", false},
		{"trailing", "var X = 1 //go:generate echo x", false},
		{"indented", "func f() {\n\t//go:generate echo x\n}", false},
		{"spacesOnly", "//go:generate \t ", false},
		{"unicodeSeparator", "//go:generate\u00a0echo x", false},
		{"crlf", "//go:generate echo x\r", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := checkSource(t, "package sample\n"+test.source+"\n")
			if test.valid && len(got) != 0 || !test.valid && (len(got) != 1 || got[0].rule != "prohibited-comment") {
				t.Fatalf("valid=%v findings=%#v", test.valid, got)
			}
		})
	}
	if functionalDirectiveAt(token.Pos(1), "//go:generate echo "+string([]byte{0xff})) {
		t.Fatal("invalid UTF-8 generate arguments were accepted")
	}
}

func TestDefaultDiscoverySkipsDeletedSource(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if out, err := exec.CommandContext(t.Context(), "git", "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	for _, name := range []string{"deleted.go", "remaining.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package sample\n// prose\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.CommandContext(t.Context(), "git", "add", "deleted.go", "remaining.go").CombinedOutput(); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), "git", "-c", "core.hooksPath=/dev/null", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "fixture").CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(root, "deleted.go")); err != nil {
		t.Fatal(err)
	}
	paths, err := sourceFiles(nil)
	if err != nil || len(paths) != 1 || paths[0] != "remaining.go" {
		t.Fatalf("unexpected default sources: paths=%v err=%v", paths, err)
	}
	findings, err := checkFiles(paths)
	if err != nil || len(findings) != 1 || findings[0].path != "remaining.go" || findings[0].rule != "prohibited-comment" {
		t.Fatalf("unexpected default findings: findings=%#v err=%v", findings, err)
	}
	if _, err := sourceFiles([]string{"deleted.go"}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("explicit missing source did not fail: %v", err)
	}
	if err := os.Mkdir("directory.go", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceFiles([]string{"directory.go"}); err == nil {
		t.Fatal("explicit directory did not fail")
	}
}

func TestDirectivePrefixDoesNotAllowBlockComment(t *testing.T) {
	if got := checkSource(t, "package sample\n/*go:generate not a line directive */\n"); len(got) != 1 {
		t.Fatalf("unexpected findings: %#v", got)
	}
}

func TestCarriageReturnCannotForgeDirective(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.go")
	source := []byte("package sample\n//go:gen\rerate echo synthetic\nfunc hidden() {}\n")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{path})
	if err != nil || len(findings) != 1 {
		t.Fatalf("forged directive was not rejected: findings=%#v err=%v", findings, err)
	}
}

func TestCRLFDoesNotRejectGenuineDirective(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.go")
	source := []byte("//go:build linux\r\n\r\npackage sample\r\n")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{path})
	if err != nil || len(findings) != 0 {
		t.Fatalf("genuine CRLF directive was rejected: findings=%#v err=%v", findings, err)
	}
}

func TestTrailingCarriageReturnsCannotHideInvalidContent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.go")
	source := []byte("//go:embed assets/*" + strings.Repeat("\r", 14) + " \"unterminated\npackage sample\n")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{path})
	if err != nil || len(findings) != 1 {
		t.Fatalf("invalid content was hidden by carriage returns: findings=%#v err=%v", findings, err)
	}
}

func TestInvalidUTF8EmbedIsRejected(t *testing.T) {
	text := "//go:embed \"" + string([]byte{0xff}) + "\""
	if functionalDirectiveAt(token.Pos(1), text) {
		t.Fatal("invalid UTF-8 embed pattern was accepted")
	}
}

func TestInvocationFromPackageDirectoryFails(t *testing.T) {
	if _, err := sourceFiles(nil); err == nil {
		t.Fatal("subdirectory invocation did not fail")
	}
}

func TestNullSeparatedPathsPreserveWhitespaceAndUnicode(t *testing.T) {
	got := nullPaths([]byte("with space.go\x00中文.go\x00"))
	if len(got) != 2 || got[0] != "with space.go" || got[1] != "中文.go" {
		t.Fatalf("unexpected paths: %#v", got)
	}
}

func TestParseFailureReturnsError(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.go")
	invalid := filepath.Join(dir, "invalid.go")
	if err := os.WriteFile(valid, []byte("// prose\npackage sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invalid, []byte("package invalid\nfunc {"), 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{valid, invalid})
	if err == nil || findings != nil {
		t.Fatalf("parse failure was not returned: findings=%#v err=%v", findings, err)
	}
}

func TestNestedReferenceDirectoryIsNotExcluded(t *testing.T) {
	root := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	if err := os.MkdirAll("internal/reference", 0o700); err != nil {
		t.Fatal(err)
	}
	path := "internal/reference/prose.go"
	if err := os.WriteFile(path, []byte("// prose\npackage sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := cleanPaths([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("nested source was excluded: %v", paths)
	}
	findings, err := checkFiles(paths)
	if err != nil || len(findings) != 1 {
		t.Fatalf("nested source was not checked: findings=%#v err=%v", findings, err)
	}
}

func TestReferenceDirectoryIsExcluded(t *testing.T) {
	root := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	if err := os.Mkdir("reference", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("reference/ignored.go", []byte("// retained reference comment\npackage ignored\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths, err := cleanPaths([]string{"reference/ignored.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 0 {
		t.Fatalf("reference paths retained: %v", paths)
	}
}

func TestEmbedTargetExistenceFollowsBuildContext(t *testing.T) {
	tagged := "//go:build console\n\npackage sample\n\nimport \"embed\"\n\n//go:embed all:dist\nvar dist embed.FS\n"
	if findings := checkSource(t, tagged); len(findings) != 0 {
		t.Fatalf("file outside the default build reported findings: %#v", findings)
	}
	plain := "package sample\n\nimport \"embed\"\n\n//go:embed all:dist\nvar dist embed.FS\n"
	if findings := checkSource(t, plain); len(findings) == 0 {
		t.Fatal("file in the default build accepted a missing embed target")
	}
}

func TestEmbedPatternNamesOutsideDefaultBuild(t *testing.T) {
	for _, pattern := range []string{"all:", "all:.", "all:../secret", "all:/etc/passwd", "dist/.git", "dist/bad:name*", "all:dist/bad:name*", "dist/bad:name?", "dist/bad:name[12]", `dist/bad"name*`, "all:dist/bad[*]name", "all:dist/bad[?]name", "all:dist/[.]git", "all:dist/.g[i]t", "dist/[.]gi[t]", `dist/it's*`, `dist/a|b*`, "dist/[unclosed", `dist/[>-\?]x`, `dist/[\>-\?]x`, `dist/[<;-:]x`} {
		source := "//go:build console\n\npackage sample\n\nimport \"embed\"\n\n//go:embed " + pattern + "\nvar x embed.FS\n"
		if findings := checkSource(t, source); len(findings) == 0 {
			t.Fatalf("pattern %q was accepted outside the default build", pattern)
		}
	}
	for _, pattern := range []string{"dist/index.html", "dist/*.html", "all:dist", "dist/[ab].txt", "dist/[a-z]*.js", `dist/\[draft\].txt`, "dist/[^a].txt", `dist/[;-\\]x`} {
		source := "//go:build console\n\npackage sample\n\nimport \"embed\"\n\n//go:embed " + pattern + "\nvar x []byte\n"
		if findings := checkSource(t, source); len(findings) != 0 {
			t.Fatalf("pattern %q outside the default build reported findings: %#v", pattern, findings)
		}
	}
}

func TestEmbedLooseTargetsValidateExistingHits(t *testing.T) {
	source := "//go:build console\n\npackage sample\n\nimport \"embed\"\n\n//go:embed all:dist\nvar x embed.FS\n"
	if findings := checkSource(t, source, "dist/bad:name"); len(findings) == 0 {
		t.Fatal("an existing hit with an invalid name was accepted outside the default build")
	}
	if findings := checkSource(t, source, "dist/CON"); len(findings) == 0 {
		t.Fatal("an existing hit with a Windows reserved name was accepted outside the default build")
	}
	if findings := checkSource(t, source, "dist/a.txt"); len(findings) != 0 {
		t.Fatalf("a valid existing target reported findings: %#v", findings)
	}
	if findings := checkSource(t, source); len(findings) != 0 {
		t.Fatalf("a missing target reported findings: %#v", findings)
	}
}

func TestListPackageDeadlineIsBounded(t *testing.T) {
	bin := t.TempDir()
	//nolint:gosec
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	previous := listPackageTimeout
	listPackageTimeout = 100 * time.Millisecond
	defer func() { listPackageTimeout = previous }()
	started := time.Now()
	if _, err := listPackage(t.TempDir(), nil); err == nil {
		t.Fatal("a listing past its deadline reported no error")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("the deadline did not bound the call: %s", elapsed)
	}
}

func TestListPackageFailureCarriesStderr(t *testing.T) {
	bin := t.TempDir()
	//nolint:gosec
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\necho REVIEW_DIAGNOSTIC >&2\nexit 42\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := listPackage(t.TempDir(), nil); err == nil {
		t.Fatal("a failing listing reported no error")
	} else if !strings.Contains(err.Error(), "REVIEW_DIAGNOSTIC") {
		t.Fatalf("the reported error dropped the tool's own diagnostics: %v", err)
	}
}

func TestPackageListingFailureIsReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.go")
	source := "package sample\n\nimport _ \"embed\"\n\n//go:embed assets/a.txt\nvar A string\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{path})
	if err == nil {
		t.Fatalf("a failed package listing was swallowed: findings=%#v", findings)
	}
	if !strings.Contains(err.Error(), "go list") {
		t.Fatalf("the reported error does not name the failing tool: %v", err)
	}
}

func TestEmbedTextOutsideCommentsDoesNotListThePackage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.go")
	source := "package sample\n\nconst quoted = \"//go:embed assets/a.txt\"\n\nconst raw = `\n//go:embed assets/b.txt\n`\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{path})
	if err != nil || len(findings) != 0 {
		t.Fatalf("embed text in string literals listed the package: findings=%#v err=%v", findings, err)
	}
}

func TestEmbedNameFollowsCompilerRules(t *testing.T) {
	for _, name := range []string{"", ".git", ".hg", ".svn", ".bzr", "name.", "...", ".", "CON", "con.txt", "nul", "COM1", "LPT9", "bad:name", "bad*name", "bad?name", "a\"b", "a<b", "a>b", "a`b", "a'b", "a|b", "a\\b", "\U0001F600", "\xff"} {
		if validEmbedName(name) {
			t.Fatalf("name %q was accepted", name)
		}
	}
	for _, name := range []string{"a.txt", "a b.txt", "[draft].txt", "a-b_c.txt", "文件.txt", "a+b.txt", "a,b.txt", "a=b.txt", "a@b.txt", "a#b.txt", "a$b.txt", "a%b.txt", "a&b.txt", "a(b).txt", "a{b}.txt", "a^b.txt", "a~b.txt", "a!b.txt"} {
		if !validEmbedName(name) {
			t.Fatalf("name %q was rejected", name)
		}
	}
}

func writeModulePackage(t *testing.T, sources, assets map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for name, content := range sources {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	for name, content := range assets {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(paths)
	return paths
}

func TestPackageEmbedCollisionsFollowGoList(t *testing.T) {
	embed := func(pattern string) string {
		return "package p\n\nimport _ \"embed\"\n\n//go:embed " + pattern + "\nvar V string\n"
	}
	colliding := writeModulePackage(t,
		map[string]string{"a.go": embed("dist/CrossA.txt"), "b.go": embed("dist/crossa.txt")},
		map[string]string{"dist/CrossA.txt": "x", "dist/crossa.txt": "y"})
	findings, err := checkFiles(colliding)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) == 0 {
		t.Fatal("a cross-directive case-insensitive collision reported no findings")
	}

	clean := writeModulePackage(t,
		map[string]string{"a.go": embed("dist/data.txt")},
		map[string]string{"dist/data.txt": "x", "README.md": "1", "readme.md": "2", "Notes.txt": "1", "notes.txt": "2"})
	findings, err = checkFiles(clean)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("a clean package reported findings: %#v", findings)
	}

	console := writeModulePackage(t,
		map[string]string{
			"a.go": embed("dist/CrossA.txt"),
			"b.go": "//go:build console\n\n" + embed("dist/crossa.txt"),
		},
		map[string]string{"dist/CrossA.txt": "x", "dist/crossa.txt": "y"})
	findings, err = checkFiles(console)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) == 0 {
		t.Fatal("a console-context collision reported no findings")
	}

	reserved := writeModulePackage(t,
		map[string]string{"a.go": embed("_cgo_asset.txt")},
		map[string]string{"_cgo_asset.txt": "x", "dist/_cgo_asset.txt": "y", "dist/data.txt": "z", "_cgo_.go": "package p\n"})
	findings, err = checkFiles(reserved)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) == 0 {
		t.Fatal("a root _cgo_ prefixed embed target reported no findings")
	}

	nested := writeModulePackage(t,
		map[string]string{"a.go": embed("dist/_cgo_asset.txt")},
		map[string]string{"dist/_cgo_asset.txt": "y", "_cgo_.go": "package p\n"})
	findings, err = checkFiles(nested)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("a nested _cgo_ prefixed embed target reported findings: %#v", findings)
	}

	ownHeader := writeModulePackage(t,
		map[string]string{"a.go": embed("x.h")},
		map[string]string{"x.h": "1"})
	findings, err = checkFiles(ownHeader)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("embedding a root-level package input reported findings: %#v", findings)
	}

	if validEmbedFileSet([]string{"a.txt", "a.txt"}) {
		t.Fatal("two identical package inputs were accepted")
	}
	if validEmbedFileSet([]string{"dist/a.txt", "dist/a.txt"}) {
		t.Fatal("two identical nested package inputs were accepted")
	}

	ignored := writeModulePackage(t,
		map[string]string{
			"a.go":   embed("dist/CrossA.txt"),
			"ign.go": "//go:build ignore\n\n" + embed("dist/crossa.txt"),
			"_x.go":  "package p\n",
			".y.go":  "package p\n",
		},
		map[string]string{"dist/CrossA.txt": "x", "dist/crossa.txt": "y"})
	findings, err = checkFiles(ignored)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("a package whose collision lives outside the selected files reported findings: %#v", findings)
	}
}
