package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRatchetCountsEachLanguage(t *testing.T) {
	paths := writeCorpus(t, []sample{
		{path: "a.go", source: "package a\n\n// EXTERNAL: the kernel rounds the timer.\n"},
		{path: "a.sh", source: "# EXTERNAL: one\na\n"},
		{path: "b.sh", source: "# EXTERNAL: two\n# EXTERNAL: three\nb\n"},
	})
	findings, err := checkSources(paths, baseline{languageShell: 2, languageGo: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].path != "b.sh" || findings[0].line != 2 || findings[0].rule != ruleRatchet ||
		!strings.HasPrefix(findings[0].message, "shell has 3 EXTERNAL comment(s), cap 2") {
		t.Fatalf("unexpected findings: %#v", findings)
	}
	if findings, err = checkSources(paths, baseline{languageShell: 3, languageGo: 1}, true); err != nil || len(findings) != 0 {
		t.Fatalf("counts at the cap were refused: %#v %v", findings, err)
	}
	if findings, err = checkFiles(paths[:1]); err != nil || len(findings) != 1 || findings[0].rule != ruleRatchet {
		t.Fatalf("a missing cap did not count as zero: %#v %v", findings, err)
	}
}

func TestRatchetIsExactForTheWholeRepository(t *testing.T) {
	paths := writeCorpus(t, []sample{{path: "a.sh", source: "# EXTERNAL: one\na\n"}})
	limits := baseline{languageShell: 9}
	findings, err := checkSources(paths, limits, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].path != defaultBaseline || findings[0].line != 1 || findings[0].rule != ruleSlack ||
		!strings.HasSuffix(findings[0].message, "lower the cap to 1") {
		t.Fatalf("unexpected findings: %#v", findings)
	}
	if findings, err = checkSources(paths, limits, false); err != nil || len(findings) != 0 {
		t.Fatalf("a partial check reported the unused cap: %#v %v", findings, err)
	}
}

var brokenBaselines = map[string]string{
	"unknownLanguage":  `{"max_by_language":{"rust":1}}`,
	"unknownField":     `{"max_by_language":{},"note":"x"}`,
	"negative":         `{"max_by_language":{"go":-1}}`,
	"missing":          `{}`,
	"trailing":         `{"max_by_language":{}} {}`,
	"trailingComma":    `{"max_by_language":{"go":0,}}`,
	"fraction":         `{"max_by_language":{"go":1.5}}`,
	"exponent":         `{"max_by_language":{"go":1e1}}`,
	"negativeZero":     `{"max_by_language":{"go":-0}}`,
	"text":             `{"max_by_language":{"go":"1"}}`,
	"null":             `{"max_by_language":null}`,
	"list":             `{"max_by_language":[]}`,
	"empty":            ``,
	"otherCase":        `{"Max_By_Language":{"ts":500}}`,
	"secondCase":       `{"max_by_language":{"ts":0},"Max_By_Language":{"ts":500}}`,
	"languageCase":     `{"max_by_language":{"TS":500}}`,
	"repeatedLanguage": `{"max_by_language":{"ts":0,"ts":500}}`,
	"repeatedField":    `{"max_by_language":{"ts":0},"max_by_language":{"ts":500}}`,
}

func TestBaselineIsStrict(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "baseline.json")
	for name, content := range brokenBaselines {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filename, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if limits, err := loadBaseline(filename); err == nil {
				t.Fatalf("accepted %s: %v", content, limits)
			}
		})
	}
	if _, err := loadBaseline(filename + ".missing"); err == nil {
		t.Fatal("accepted a missing baseline")
	}
}

func TestRepositoryBaselineNamesEveryLanguage(t *testing.T) {
	limits, err := loadBaseline("external_baseline.json")
	if err != nil {
		t.Fatal(err)
	}
	highest := baseline{languageShell: 4, languageTS: 11}
	for _, language := range languages {
		limit, found := limits[language]
		if !found {
			t.Errorf("no cap for %s", language)
		}
		if limit != highest[language] {
			t.Errorf("the cap for %s is %d, the approved count here is %d; change both together", language, limit, highest[language])
		}
	}
}

func TestOnlyTheReferenceDirectoryIsSkipped(t *testing.T) {
	for _, filename := range []string{"reference", "reference/a.go", "reference/b/a.ts"} {
		if !skippedPath(filename) {
			t.Errorf("%s was not skipped", filename)
		}
	}
	for _, filename := range []string{"references/a.go", "a/reference/a.go", "plans/a.go", "web/dist/a.js", "web/src/api/generated/a.ts", "sdk/js/dist/a.js", "bin/a"} {
		if skippedPath(filename) {
			t.Errorf("%s was skipped", filename)
		}
	}
}

func git(t *testing.T, arguments ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "git", arguments...).CombinedOutput(); err != nil { //nolint:gosec
		t.Fatalf("git %v: %v\n%s", arguments, err, out)
	}
}

func TestTrackedBuildOutputIsChecked(t *testing.T) {
	samples := []sample{
		{path: ".gitignore", source: "/bin/\n/reference/\nweb/dist/\nweb/src/api/generated/\nsdk/js/dist/\n"},
		{path: "bin/a.sh", source: "# prose\n"},
		{path: "plans/a.go", source: "package plans\n\n// prose\n"},
		{path: "sdk/js/dist/a.ts", source: "// prose\n"},
		{path: "web/dist/a.ts", source: "// prose\n"},
		{path: "web/src/api/generated/a.ts", source: "// prose\n"},
		{path: "reference/a.go", source: "package reference\n\n// prose\n"},
	}
	writeCorpus(t, samples)
	if paths, err := sourceFiles(nil); err != nil || !slices.Equal(paths, []string{".gitignore", "plans/a.go"}) {
		t.Fatalf("ignored output was listed: %v %v", paths, err)
	}
	git(t, "add", "--force", ".")
	paths, err := sourceFiles(nil)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := checkSources(paths, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, item := range findings {
		found = append(found, item.path+":"+item.rule)
	}
	var want []string
	for _, item := range samples[1 : len(samples)-1] {
		want = append(want, item.path+":"+ruleProhibited)
	}
	if !slices.Equal(found, want) {
		t.Fatalf("got %v, want %v", found, want)
	}
	for _, argument := range []string{"reference", "./reference/", "reference/a.go", "web/../reference/a.go"} {
		if paths, err := sourceFiles([]string{argument}); err == nil {
			t.Errorf("sourceFiles(%s) = %v without an error", argument, paths)
		}
	}
	if paths, err := sourceFiles([]string{"plans/a.go"}); err != nil || len(paths) != 1 {
		t.Errorf("an explicit file was not checked: %v %v", paths, err)
	}
}

func TestExecutableDataIsUnclassified(t *testing.T) {
	paths := writeCorpus(t, []sample{{path: "a.txt", source: "echo a\n"}, {path: "a.md", source: "text\n"}})
	if findings, err := checkFiles(paths); err != nil || len(findings) != 0 {
		t.Fatalf("plain data was refused: %#v %v", findings, err)
	}
	for _, mode := range []os.FileMode{0o700, 0o610, 0o601} {
		if err := os.Chmod("a.txt", mode); err != nil {
			t.Fatal(err)
		}
		findings, err := checkFiles(paths)
		if err != nil || len(findings) != 1 || findings[0].path != "a.txt" || findings[0].rule != ruleUnclassified {
			t.Fatalf("mode %v: unexpected findings: %#v %v", mode, findings, err)
		}
	}
}

func readConfiguration(t *testing.T, filename string, target any) {
	t.Helper()
	content, err := os.ReadFile(filename) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, target); err != nil {
		t.Fatalf("%s: %v", filename, err)
	}
}

func TestDirectiveScopesFollowTheTools(t *testing.T) {
	var checked, unlinted []string
	for _, directory := range []string{"web", "sdk/js"} {
		var compiler struct{ Include []string }
		readConfiguration(t, filepath.Join("../..", directory, "tsconfig.json"), &compiler)
		for _, name := range compiler.Include {
			if path.Ext(name) == "" {
				name += "/"
			}
			checked = append(checked, directory+"/"+name)
		}
		var linter struct {
			IgnorePatterns []string
			Rules          map[string]string
		}
		readConfiguration(t, filepath.Join("../..", directory, ".oxlintrc.json"), &linter)
		for _, pattern := range linter.IgnorePatterns {
			unlinted = append(unlinted, directory+"/"+strings.TrimSuffix(pattern, "**"))
		}
		var manifest struct{ Scripts map[string]string }
		readConfiguration(t, filepath.Join("../..", directory, "package.json"), &manifest)
		if !strings.Contains(manifest.Scripts["lint"], "--report-unused-disable-directives-severity=error") {
			t.Errorf("%s: the lint script accepts a disable directive that disables nothing: %s", directory, manifest.Scripts["lint"])
		}
		if directory == "web" && linter.Rules["no-unused-expressions"] != "error" {
			t.Errorf("web: the linter accepts a string standing alone as a statement")
		}
	}
	if !slices.Equal(checked, tsTypeChecked) {
		t.Errorf("the compiler checks %v, the directives allow %v", checked, tsTypeChecked)
	}
	if !slices.Equal(unlinted, tsUnlinted) {
		t.Errorf("the linter ignores %v, the directives refuse %v", unlinted, tsUnlinted)
	}
}

func TestDirectiveMessageNamesTheProblem(t *testing.T) {
	want := map[string]string{
		"web/src/form.ts":   messageDirective,
		"web/scope.ts":      messageDirectiveScope,
		"web/src/reason.ts": messageDirectiveReason,
		"web/src/place.ts":  messageDirectivePlace,
	}
	writeCorpus(t, []sample{
		{path: "web/src/form.ts", source: "// @ts-expect-error\nconst a = 1\n"},
		{path: "web/scope.ts", source: corpusExpect},
		{path: "web/src/reason.ts", source: "// @ts-expect-error see ADR-1\nconst a = 1\n"},
		{path: "web/src/place.ts", source: "// @ts-expect-error the budget is three\n\nconst a = 1\n"},
	})
	for filename, message := range want {
		findings, err := checkFiles([]string{filename})
		if err != nil || len(findings) != 1 || findings[0].rule != ruleDirective || findings[0].message != message {
			t.Errorf("%s: unexpected findings: %#v %v", filename, findings, err)
		}
	}
}

func TestSymbolicLinkIsUnclassified(t *testing.T) {
	writeCorpus(t, []sample{{path: "a.md", source: "text\n"}})
	if err := os.Symlink("a.md", "b.md"); err != nil {
		t.Fatal(err)
	}
	findings, err := checkFiles([]string{"b.md"})
	if err != nil || len(findings) != 1 || findings[0].rule != ruleUnclassified {
		t.Fatalf("unexpected findings: %#v %v", findings, err)
	}
}

func TestDirectoryArgumentListsKnownFiles(t *testing.T) {
	writeCorpus(t, []sample{
		{path: ".gitignore", source: "*.log\n"},
		{path: "a/b.sh", source: "a\n"},
		{path: "a/c/d.rs", source: "a\n"},
		{path: "a/e.log", source: "a\n"},
		{path: "f.go", source: "package a\n"},
	})
	for _, test := range []struct{ arguments, want []string }{
		{nil, []string{".gitignore", "a/b.sh", "a/c/d.rs", "f.go"}},
		{[]string{"a"}, []string{"a/b.sh", "a/c/d.rs"}},
		{[]string{"a/c/", "f.go", "a/c/d.rs"}, []string{"a/c/d.rs", "f.go"}},
	} {
		if got, err := sourceFiles(test.arguments); err != nil || !slices.Equal(got, test.want) {
			t.Errorf("sourceFiles(%v) = %v, %v; want %v", test.arguments, got, err, test.want)
		}
	}
}
