package filekit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mkdir(t *testing.T, elem ...string) string {
	t.Helper()
	p := filepath.Join(elem...)
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResolveDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()
	t.Chdir(work)
	mkdir(t, work, "rel", "sub")
	mkdir(t, home, "godwit", "data")

	tests := []struct {
		name string
		dir  string
		want string
	}{
		{"relative, to the current directory", "rel", filepath.Join(work, "rel")},
		{"relative, with dots", "./rel/../rel/sub", filepath.Join(work, "rel", "sub")},
		{"absolute, cleaned", work + "/rel//sub/", filepath.Join(work, "rel", "sub")},
		{"tilde is the home directory", "~", home},
		{"tilde and slash", "~/", home},
		{"tilde and a path", "~/godwit/data", filepath.Join(home, "godwit", "data")},
		{"tilde and extra slashes", "~///godwit/data", filepath.Join(home, "godwit", "data")},

		{"tilde and a backslash", `~\godwit\data`, filepath.Join(home, "godwit", "data")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveDir(tc.dir)
			if err != nil {
				t.Fatalf("ResolveDir(%q): %v", tc.dir, err)
			}
			if got != tc.want {
				t.Errorf("ResolveDir(%q) = %q, want %q", tc.dir, got, tc.want)
			}
		})
	}
}

func TestResolveDirRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	mkdir(t, home, "foo")
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")

	tests := []struct {
		name    string
		dir     string
		wantErr string
	}{
		{"empty", "", "the path is empty"},

		{"tilde and a name", "~foo", "~user"},
		{"tilde and a name, with a path", "~foo/data", "~user"},
		{"does not exist", missing, "does not create it"},
		{"a file", file, "is not a directory"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ResolveDir(tc.dir)
			if err == nil {
				t.Fatal("ResolveDir: no error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q lacks %q", err, tc.wantErr)
			}
		})
	}
	if _, err := os.Stat(missing); err == nil {
		t.Errorf("%s was created", missing)
	}
}

func TestResolveDirNoHome(t *testing.T) {
	t.Setenv("HOME", "")
	_, err := ResolveDir("~/data")
	if err == nil {
		t.Fatal("ResolveDir: no error")
	}
	if !strings.Contains(err.Error(), "HOME") {
		t.Errorf("error %q does not name HOME", err)
	}
}

func TestCanonicalDir(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := mkdir(t, root, "a")
	if err := os.Symlink(target, filepath.Join(root, "link")); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	t.Chdir(root)
	for name, dir := range map[string]string{
		"the path":        target,
		"a link":          filepath.Join(root, "link"),
		"a relative link": "link",
		"a relative path": "a",
		"a slash":         target + "/",
		"a dot":           target + "/.",
	} {
		got, err := CanonicalDir(dir)
		if err != nil || got != target {
			t.Errorf("%s: CanonicalDir(%q) = %q, %v; want %q", name, dir, got, err, target)
		}
	}
	missing := filepath.Join(root, "missing")
	if _, err := CanonicalDir(missing); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("CanonicalDir(%q) error %v, want one that names it", missing, err)
	}
}
