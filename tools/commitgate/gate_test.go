package commitgate_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const repoRoot = "../.."

var fakeAWSKey = "AKIA" + "QWERTYUIOPASDFGH"

var gateFiles = []string{
	".githooks/pre-commit",
	".githooks/pre-merge-commit",
	".gitignore",
	"go.mod",
	"go.sum",
}

const (
	formattedGo   = "package a\n\nvar x = 1\n"
	unformattedGo = "package a\nvar x=1\n"
)

type repo struct {
	t    *testing.T
	root string
	env  []string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	t.Parallel()
	root := filepath.Join(t.TempDir(), "repo")
	for _, name := range gateFiles {
		copyFile(t, filepath.Join(repoRoot, name), filepath.Join(root, name))
	}

	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	r := &repo{t: t, root: root, env: env}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "gate test"},
		{"config", "user.email", "gate-test@example.invalid"},
		{"config", "core.hooksPath", ".githooks"},
	} {
		r.mustGit(args...)
	}
	return r
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(src) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		t.Fatal(err)
	}
	//nolint:gosec
	if err := os.WriteFile(dst, data, info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
}

func (r *repo) git(args ...string) (string, error) {
	//nolint:gosec
	cmd := exec.CommandContext(r.t.Context(), "git", args...)
	cmd.Dir = r.root
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *repo) mustGit(args ...string) {
	r.t.Helper()
	if out, err := r.git(args...); err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func (r *repo) write(path, text string) {
	r.t.Helper()
	target := filepath.Join(r.root, path)
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) stage(force bool, paths ...string) {
	r.t.Helper()
	args := []string{"add"}
	if force {
		args = append(args, "-f")
	}
	r.mustGit(append(args, paths...)...)
}

func (r *repo) commit(extra ...string) (string, error) {
	return r.git(append([]string{"commit", "-m", "test"}, extra...)...)
}

func (r *repo) commitUnchecked() {
	r.t.Helper()
	r.mustGit("commit", "-q", "--no-verify", "-m", "unchecked")
}

func passed(t *testing.T, out string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("commit refused: %v\n%s", err, out)
	}
}

func refused(t *testing.T, out string, err error, needle string) {
	t.Helper()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("commit went through (err %v):\n%s", err, out)
	}
	if !strings.Contains(out, needle) {
		t.Fatalf("refused, but the output lacks %q:\n%s", needle, out)
	}
}

func TestACleanCommitPasses(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", formattedGo)
	r.stage(false, ".")
	out, err := r.commit()
	passed(t, out, err)
}

func TestAStagedSecretIsRefused(t *testing.T) {
	r := newRepo(t)
	r.write("settings.go", "package a\n\nconst awsKey = \""+fakeAWSKey+"\"\n")
	r.stage(false, ".")
	out, err := r.commit()
	refused(t, out, err, "aws-access-token")
}

var secretHiders = []struct{ path, text string }{
	{".gitleaks.toml", "[extend]\nuseDefault = true\n\n[allowlist]\nregexes = ['" + fakeAWSKey + "']\n"},
	{".gitleaksignore", "settings.go:aws-access-token:3\n"},
	{".gitattributes", "settings.go -diff\n"},
}

func TestUnstagedGitleaksSettingsDoNotHideAStagedSecret(t *testing.T) {
	t.Parallel()
	for _, c := range secretHiders {
		t.Run(c.path, func(t *testing.T) {
			r := newRepo(t)
			r.write("settings.go", "package a\n\nconst awsKey = \""+fakeAWSKey+"\"\n")
			r.stage(false, ".")
			r.write(c.path, c.text)
			out, err := r.commit()
			refused(t, out, err, "aws-access-token")
		})
	}
}

func TestStagedGitleaksSettingsAreHonored(t *testing.T) {
	t.Parallel()
	for _, c := range secretHiders {
		t.Run(c.path, func(t *testing.T) {
			r := newRepo(t)
			r.write("settings.go", "package a\n\nconst awsKey = \""+fakeAWSKey+"\"\n")
			r.write(c.path, c.text)
			r.stage(false, ".")
			out, err := r.commit()
			passed(t, out, err)
		})
	}
}

func TestAPartialCommitOfASecretIsRefused(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", formattedGo)
	r.stage(false, ".")
	out, err := r.commit()
	passed(t, out, err)
	r.write("a.go", "package a\n\nconst awsKey = \""+fakeAWSKey+"\"\n")
	out, err = r.commit("a.go")
	refused(t, out, err, "aws-access-token")
}

func TestTheCommittersGitConfigDoesNotHideAStagedSecret(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		setup func(r *repo)
		pre   []string
	}{
		{"color.ui", func(r *repo) { r.mustGit("config", "color.ui", "always") }, nil},
		{"core.attributesFile", func(r *repo) {
			attrs := filepath.Join(r.t.TempDir(), "attributes")
			if err := os.WriteFile(attrs, []byte("*.go -diff\n"), 0o600); err != nil {
				r.t.Fatal(err)
			}
			r.mustGit("config", "core.attributesFile", attrs)
		}, nil},
		{"git -c", func(*repo) {}, []string{"-c", "color.diff=always"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			c.setup(r)
			r.write("settings.go", "package a\n\nconst awsKey = \""+fakeAWSKey+"\"\n")
			r.stage(false, ".")
			out, err := r.git(append(c.pre, "commit", "-m", "test")...)
			refused(t, out, err, "aws-access-token")
		})
	}
}

func TestLineEndConversionDoesNotChangeTheFormattingCheck(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text string
		ok         bool
	}{
		{"formatted", formattedGo, true},
		{"unformatted", unformattedGo, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustGit("config", "core.autocrlf", "true")
			r.write("a.go", c.text)
			r.stage(false, ".")
			out, err := r.commit()
			if c.ok {
				passed(t, out, err)
			} else {
				refused(t, out, err, "gofumpt would reformat")
			}
		})
	}
}

func TestAGitleaksConfigFromTheEnvironmentIsIgnored(t *testing.T) {
	r := newRepo(t)
	allow := filepath.Join(t.TempDir(), "allow.toml")
	if err := os.WriteFile(allow, []byte(secretHiders[0].text), 0o600); err != nil {
		t.Fatal(err)
	}
	r.env = append(r.env, "GITLEAKS_CONFIG="+allow, "GITLEAKS_CONFIG_TOML="+secretHiders[0].text)
	r.write("settings.go", "package a\n\nconst awsKey = \""+fakeAWSKey+"\"\n")
	r.stage(false, ".")
	out, err := r.commit()
	refused(t, out, err, "aws-access-token")
}

func TestALocalOnlyPathIsRefused(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"data/r1/ledger.json", "reference/notes.txt", ".env", "x/.env.local"} {
		t.Run(path, func(t *testing.T) {
			r := newRepo(t)
			r.write(path, "local = 1\n")
			r.stage(true, path)
			out, err := r.commit()
			refused(t, out, err, "never committed")
		})
	}
}

func TestADataSymlinkIsRefused(t *testing.T) {
	r := newRepo(t)
	if err := os.Symlink("/srv/elsewhere/data", filepath.Join(r.root, "data")); err != nil {
		t.Fatal(err)
	}
	r.stage(true, "data")
	out, err := r.commit()
	refused(t, out, err, "never committed")
}

func TestEnvExampleIsAllowed(t *testing.T) {
	r := newRepo(t)
	r.write(".env.example", "SERVICE_API_KEY=\n")
	r.stage(false, ".")
	out, err := r.commit()
	passed(t, out, err)
}

func TestUnformattedStagedGoIsRefusedEvenIfTheWorktreeIsFormatted(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", unformattedGo)
	r.stage(false, ".")
	r.write("a.go", formattedGo)
	out, err := r.commit()
	refused(t, out, err, "gofumpt would reformat")
}

func TestAGofumptRuleThatNeedsTheGoVersionIsApplied(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", "package a\n\nimport \"os\"\n\nfunc f() error { return os.WriteFile(\"x\", nil, 0644) }\n")
	r.stage(false, ".")
	out, err := r.commit()
	refused(t, out, err, "gofumpt would reformat")
}

func TestGofumptReadsTheNearestStagedGoMod(t *testing.T) {
	r := newRepo(t)
	r.write("sub/go.mod", "module example.com/sub\n\ngo 1.12\n")
	r.write("sub/a.go", "package a\n\nimport \"os\"\n\nfunc f() error { return os.WriteFile(\"x\", nil, 0644) }\n")
	r.stage(false, ".")
	out, err := r.commit()
	passed(t, out, err)
}

func TestAStagedGoFileWithoutAStagedGoModIsRefused(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", formattedGo)
	r.stage(false, ".")
	r.mustGit("rm", "-q", "--cached", "go.mod")
	out, err := r.commit()
	refused(t, out, err, "no staged go.mod")
}

func branchWith(r *repo, path, text string) {
	r.t.Helper()
	r.write("base.go", formattedGo)
	r.stage(false, ".")
	out, err := r.commit()
	passed(r.t, out, err)
	r.mustGit("checkout", "-q", "-b", "feature")
	r.write(path, text)
	r.stage(true, path)
	r.commitUnchecked()
	r.mustGit("checkout", "-q", "main")
}

func TestACleanMergeIsRefusedAlsoWhenCompletedWithGitCommit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ path, text, needle string }{
		{"leak.go", "package a\n\nconst awsKey = \"" + fakeAWSKey + "\"\n", "aws-access-token"},
		{".env", "SERVICE_API_KEY=1\n", "never committed"},
		{"bad.go", unformattedGo, "gofumpt would reformat"},
	} {
		t.Run(c.path, func(t *testing.T) {
			r := newRepo(t)
			branchWith(r, c.path, c.text)
			out, err := r.git("merge", "--no-ff", "-m", "merge", "feature")
			refused(t, out, err, c.needle)

			if _, err := os.Stat(filepath.Join(r.root, ".git", "MERGE_HEAD")); err != nil {
				t.Fatalf("no merge in progress: %v", err)
			}
			out, err = r.commit()
			refused(t, out, err, c.needle)
		})
	}
}

func TestACleanMergeOfCleanContentPasses(t *testing.T) {
	r := newRepo(t)
	branchWith(r, "b.go", formattedGo)
	out, err := r.git("merge", "--no-ff", "-m", "merge", "feature")
	passed(t, out, err)
}

func TestAMergeCommitWithUnstagedChangesIsRefused(t *testing.T) {
	r := newRepo(t)
	branchWith(r, "b.go", formattedGo)
	r.mustGit("merge", "--no-ff", "--no-commit", "feature")
	r.write("b.go", unformattedGo)
	out, err := r.commit()
	refused(t, out, err, "unstaged changes")
}
