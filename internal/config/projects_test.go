package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func loadProjects(t *testing.T, body string) (Config, string, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:0\ndata_dir: "+dir+"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	return cfg, path, err
}

func TestProjectsRefuseBadValues(t *testing.T) {
	longName := strings.Repeat("a", 513)
	const evalThen = "projects:\n  eval:\n"
	for _, tc := range []struct {
		name, yaml, want, reason string
	}{
		{"projects bare", "projects:\n", "projects (line 3) is empty; write projects: {} or delete the line", "projects is invalid (line 3)"},
		{"projects tilde", "projects: ~\n", "projects (line 3) is empty; write projects: {} or delete the line", "projects is invalid (line 3)"},
		{"projects null", "projects: null\n", "projects (line 3) is empty; write projects: {} or delete the line", "projects is invalid (line 3)"},
		{"projects list", "projects: [a]\n", "projects (line 3) must be a mapping", "projects is invalid (line 3)"},
		{"projects word", "projects: abc\n", "projects (line 3) must be a mapping", "projects is invalid (line 3)"},
		{"project bare", evalThen, "projects.eval (line 4) is empty; write eval: {} or delete the line", "projects is invalid (line 4)"},
		{"project tilde", "projects:\n  eval: ~\n", "projects.eval (line 4) is empty; write eval: {} or delete the line", "projects is invalid (line 4)"},
		{"project word", "projects:\n  eval: abc\n", "projects.eval (line 4) must be a mapping", "projects is invalid (line 4)"},
		{"project list", "projects:\n  eval: [a]\n", "projects.eval (line 4) must be a mapping", "projects is invalid (line 4)"},
		{"policy bare", evalThen + "    policy:\n", "projects.eval.policy (line 5) is empty; delete the line to leave it unset", "projects is invalid (line 5)"},
		{"deadline tilde", evalThen + "    deadline: ~\n", "projects.eval.deadline (line 5) is empty; delete the line to leave it unset", "projects is invalid (line 5)"},
		{"policy empty", evalThen + "    policy: \"\"\n", "projects.eval: policy is empty", "projects is invalid (line 5)"},
		{"policy after a deadline", evalThen + "    deadline: 5s\n    policy: \"\"\n", "projects.eval: policy is empty", "projects is invalid (line 6)"},
		{"deadline empty", evalThen + "    deadline: \"\"\n", "projects.eval: deadline: must be a nonnegative duration", "projects is invalid (line 5)"},
		{"deadline negative", evalThen + "    deadline: \"-1s\"\n", "projects.eval: deadline: must be a nonnegative duration", "projects is invalid (line 5)"},
		{"deadline word", evalThen + "    deadline: abc\n", "projects.eval: deadline: must be a nonnegative duration", "projects is invalid (line 5)"},
		{"deadline without unit", evalThen + "    deadline: 600\n", "projects.eval: deadline: must be a nonnegative duration", "projects is invalid (line 5)"},
		{"deadline without unit, long", evalThen + "    deadline: 3600\n", "projects.eval: deadline: must be a nonnegative duration", "projects is invalid (line 5)"},
		{"name is a number", "projects:\n  123:\n    policy: standard\n", "projects (line 4): a project name must be a string; quote it", "projects is invalid (line 4)"},
		{"name is a boolean", "projects:\n  true:\n    policy: standard\n", "projects (line 4): a project name must be a string; quote it", "projects is invalid (line 4)"},
		{"name is null", "projects:\n  ~:\n    policy: standard\n", "projects (line 4): a project name must be a string; quote it", "projects is invalid (line 4)"},
		{"project written twice", "projects:\n  eval: {}\n  eval:\n    policy: standard\n", `projects: project "eval" is written twice (line 5)`, "projects is invalid (line 5)"},
		{"field written twice", evalThen + "    policy: standard\n    policy: standard\n", "projects.eval: policy is written twice (line 6)", "projects is invalid (line 6)"},
		{"policy is a list", evalThen + "    policy: [a]\n", "projects.eval.policy (line 5) must be a string", "projects is invalid (line 5)"},
		{"policy is a mapping", evalThen + "    policy: {a: 1}\n", "projects.eval.policy (line 5) must be a string", "projects is invalid (line 5)"},
		{"deadline is a list", evalThen + "    deadline: [6h]\n", "projects.eval.deadline (line 5) must be a string", "projects is invalid (line 5)"},
		{"accounts empty", evalThen + "    accounts: []\n", "projects.eval: accounts is empty", "projects is invalid (line 5)"},
		{"accounts bare", evalThen + "    accounts:\n", "projects.eval.accounts (line 5) is empty; delete the line to leave it unset", "projects is invalid (line 5)"},
		{"accounts empty ID", evalThen + "    accounts:\n      - a\n      - \"\"\n", "projects.eval: accounts has an empty ID", "projects is invalid (line 7)"},
		{"accounts null ID", evalThen + "    accounts: [a, ~]\n", "projects.eval: accounts has an empty ID", "projects is invalid (line 5)"},
		{"accounts twice", evalThen + "    accounts:\n      - a\n      - a\n", `projects.eval: accounts lists "a" twice`, "projects is invalid (line 7)"},
		{"accounts is a string", evalThen + "    accounts: a\n", "projects.eval.accounts (line 5) must be a list of strings", "projects is invalid (line 5)"},
		{"accounts has a list", evalThen + "    accounts:\n      - a\n      - [b]\n", "projects.eval.accounts (line 7) must be a list of strings", "projects is invalid (line 7)"},
		{"models empty", evalThen + "    models: []\n", "projects.eval: models is empty", "projects is invalid (line 5)"},
		{"models bare", evalThen + "    models:\n", "projects.eval.models (line 5) is empty; delete the line to leave it unset", "projects is invalid (line 5)"},
		{"models empty name", evalThen + "    models: [m, \"\"]\n", "projects.eval: models has an empty name", "projects is invalid (line 5)"},
		{"models blank name", evalThen + "    models:\n      - m\n      - \"  \"\n", "projects.eval: models has an empty name", "projects is invalid (line 7)"},
		{"models null name", evalThen + "    models: [m, ~]\n", "projects.eval: models has an empty name", "projects is invalid (line 5)"},
		{"models same key", evalThen + "    models: [glm-5.3, GLM-5.3]\n", `projects.eval: models: "glm-5.3" and "GLM-5.3" are the same model`, "projects is invalid (line 5)"},
		{"models is a string", evalThen + "    models: m\n", "projects.eval.models (line 5) must be a list of strings", "projects is invalid (line 5)"},
		{"models has a list", evalThen + "    models:\n      - m\n      - [m]\n", "projects.eval.models (line 7) must be a list of strings", "projects is invalid (line 7)"},
		{"models written twice", evalThen + "    models: [m]\n    models: [n]\n", "projects.eval: models is written twice (line 6)", "projects is invalid (line 6)"},
		{"misspelled field", evalThen + "    polcy: standard\n", `projects.eval: unknown field "polcy" (line 5)`, "projects is invalid (line 5)"},
		{"alias for a project", "projects:\n  base: &e {policy: standard}\n  demo: *e\n", "projects.demo (line 5) must be a mapping", "projects is invalid (line 5)"},
		{"alias for a field", "projects:\n  base:\n    policy: &p standard\n  demo:\n    policy: *p\n", "projects.demo.policy (line 7) must be a string", "projects is invalid (line 7)"},
		{"merge key", "projects:\n  base: &e {policy: standard}\n  demo:\n    <<: *e\n", `projects.demo: unknown field "<<" (line 6)`, "projects is invalid (line 6)"},
		{"alias for a field name", evalThen + "    deadline: &policy 6h\n    ? *policy\n    : 5s\n", "projects.eval (line 6): a field name must be a string", "projects is invalid (line 6)"},
		{"list for a field name", evalThen + "    ? [policy]\n    : standard\n", "projects.eval (line 5): a field name must be a string", "projects is invalid (line 5)"},
		{"alias for a project name", "projects:\n  &n eval: {policy: standard}\n  ? *n\n  : {deadline: 6h}\n", "projects (line 5): a project name must be a string; quote it", "projects is invalid (line 5)"},
		{"empty name", "projects:\n  \"\": {}\n", `projects: project name "" is empty or has white space around it`, "projects is invalid (line 4)"},
		{"name with white space", "projects:\n  \" eval\": {}\n", `projects: project name " eval" is empty or has white space around it`, "projects is invalid (line 4)"},
		{"reserved name", "projects:\n  none: {}\n", `projects: project name "none": value of tag "project" is reserved`, "projects is invalid (line 4)"},
		{"name too long", "projects:\n  " + longName + ": {}\n", `projects: project name "` + longName + `": value of tag "project" is 513 characters, at most 512 allowed`, "projects is invalid (line 4)"},
		{"personal name, quoted", "projects:\n  \"~x\": {}\n", `projects: "~x": names starting with "~" are reserved for personal projects`, "projects is invalid (line 4)"},
		{"personal name, plain", "projects:\n  ~x: {}\n", `projects: "~x": names starting with "~" are reserved for personal projects`, "projects is invalid (line 4)"},
		{"top level written twice", "projects: {}\nprojects: {}\n", "decode: yaml: unmarshal errors:\n  line 4: mapping key \"projects\" already defined at line 3", "duplicate key (line 4)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path, err := loadProjects(t, tc.yaml)
			if err == nil {
				t.Fatal("the file loaded")
			}
			if want := "config file " + path + ": " + tc.want; err.Error() != want {
				t.Fatalf("error %q, want %q", err.Error(), want)
			}
			if got := Reason(err); got != tc.reason {
				t.Fatalf("reason %q, want %q", got, tc.reason)
			}
		})
	}
}

func TestProjectsReadGoodValues(t *testing.T) {
	zero, six, ninety := time.Duration(0), 6*time.Hour, 90*time.Minute
	const evalThen = "projects:\n  eval:\n"
	for _, tc := range []struct {
		name, yaml string
		want       map[string]engine.Project
	}{
		{"not written", "", nil},
		{"empty mapping", "projects: {}\n", nil},
		{"project with nothing set", "projects:\n  eval: {}\n", nil},
		{"deadline in hours", evalThen + "    deadline: 6h\n", map[string]engine.Project{"eval": {Deadline: &six}}},
		{"deadline none", evalThen + "    deadline: none\n", map[string]engine.Project{"eval": {Deadline: &zero}}},
		{"deadline 0s", evalThen + "    deadline: 0s\n", map[string]engine.Project{"eval": {Deadline: &zero}}},
		{"deadline 0", evalThen + "    deadline: 0\n", map[string]engine.Project{"eval": {Deadline: &zero}}},
		{"deadline in minutes", evalThen + "    deadline: 90m\n", map[string]engine.Project{"eval": {Deadline: &ninety}}},
		{"policy is read as text", evalThen + "    policy: 123\n", map[string]engine.Project{"eval": {Policy: "123"}}},
		{"both fields and a second project", evalThen + "    policy: standard\n    deadline: 6h\n  night: {deadline: none}\n", map[string]engine.Project{"eval": {Policy: "standard", Deadline: &six}, "night": {Deadline: &zero}}},
		{"models as written", evalThen + "    models: [GLM-5.3, \" kimi \", 123]\n", map[string]engine.Project{"eval": {Models: []string{"GLM-5.3", " kimi ", "123"}}}},
		{"accounts as written", evalThen + "    accounts: [b-2, A-1, B-2, \" a1 \", 12]\n", map[string]engine.Project{"eval": {Accounts: []string{"b-2", "A-1", "B-2", " a1 ", "12"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, err := loadProjects(t, tc.yaml)
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.Options.Projects
			if len(got) != len(tc.want) || (tc.want == nil) != (got == nil) {
				t.Fatalf("projects %+v, want %+v", got, tc.want)
			}
			for name, want := range tc.want {
				have := got[name]
				if have.Policy != want.Policy || (have.Deadline == nil) != (want.Deadline == nil) || (want.Deadline != nil && *have.Deadline != *want.Deadline) || !slices.Equal(have.Models, want.Models) || (have.Models == nil) != (want.Models == nil) || !slices.Equal(have.Accounts, want.Accounts) || (have.Accounts == nil) != (want.Accounts == nil) {
					t.Fatalf("project %q is %+v, want %+v", name, have, want)
				}
			}
		})
	}
}

func TestProjectNamesAreCountedInCharacters(t *testing.T) {
	for name, repeated := range map[string]string{"512 han characters": strings.Repeat("汉", 512), "512 four-byte characters": strings.Repeat("\U00020000", 512)} {
		t.Run(name, func(t *testing.T) {
			cfg, _, err := loadProjects(t, "projects:\n  \""+repeated+"\":\n    policy: standard\n")
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := cfg.Options.Projects[repeated]; !ok {
				t.Fatal("the project is missing")
			}
		})
	}
}

func TestPolicyTableDeadlineErrorIsUnchanged(t *testing.T) {
	_, path, err := loadProjects(t, "policies:\n  p:\n    base: standard\n    deadline: 600\n")
	if want := "config file " + path + `: policies: "p": deadline: must be a nonnegative duration`; err == nil || err.Error() != want {
		t.Fatalf("error %v, want %q", err, want)
	}
	if got := Reason(err); got != reasonPolicyTable {
		t.Fatalf("reason %q", got)
	}
}

func TestExampleProjectsBlockLoads(t *testing.T) {
	text := string(evExample(t))
	at := strings.Index(text, "# projects:\n")
	if at < 0 {
		t.Fatal("the example has no projects block")
	}
	var block []string
	for line := range strings.SplitSeq(strings.TrimRight(text[at:], "\n"), "\n") {
		block = append(block, strings.TrimPrefix(line, "# "))
	}
	cfg, _, err := loadProjects(t, strings.ReplaceAll(strings.Join(block, "\n")+"\n", "experiment", "standard"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Options.Projects["eval"]; got.Policy != "standard" || got.Deadline == nil || *got.Deadline != 6*time.Hour {
		t.Fatalf("the example project is %+v", got)
	}
}

func TestProjectNamesHoldEveryWrittenName(t *testing.T) {
	for yaml, want := range map[string][]string{
		"":               nil,
		"projects: {}\n": nil,
		"projects:\n  empty: {}\n  eval:\n    policy: standard\n": {"empty", "eval"},
		"projects:\n  empty: {}\n":                                {"empty"},
	} {
		cfg, _, err := loadProjects(t, yaml)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Options.ProjectNames; !slices.Equal(got, want) {
			t.Errorf("%q: names %q, want %q", yaml, got, want)
		}
		if _, ok := cfg.Options.Projects["empty"]; ok {
			t.Errorf("%q: a project with nothing set is in force", yaml)
		}
	}
}
