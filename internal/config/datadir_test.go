package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func dirLoad(t *testing.T, dataDir string) (Config, string, error) {
	t.Helper()
	path, _ := cfgFile(t, fmt.Sprintf("listen: \":8317\"\ndata_dir: '%s'\n", dataDir))
	c, err := Load(path)
	return c, path, err
}

func dirMkdir(t *testing.T, elem ...string) string {
	t.Helper()
	p := filepath.Join(elem...)
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDirRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dirMkdir(t, home, "foo")
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")

	tests := []struct {
		name    string
		dataDir string
		wantErr string
	}{
		{"tilde and a name", "~foo", "~user"},
		{"tilde and a name, with a path", "~foo/data", "~user"},
		{"does not exist", missing, "does not create it"},
		{"a file", file, "is not a directory"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, path, err := dirLoad(t, tc.dataDir)
			if err == nil {
				t.Fatal("Load: no error")
			}
			cfgHas(t, err.Error(), path, "data_dir", tc.wantErr)
		})
	}
	if _, err := os.Stat(missing); err == nil {
		t.Errorf("%s was created", missing)
	}
}

func TestDirNoHome(t *testing.T) {
	t.Setenv("HOME", "")
	_, path, err := dirLoad(t, "~/data")
	if err == nil {
		t.Fatal("Load: no error")
	}
	cfgHas(t, err.Error(), path, "data_dir", "HOME")
}

func TestDirLoadedResolved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	want := dirMkdir(t, home, "godwit", "data")
	c, _, err := dirLoad(t, "~/godwit/data")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.DataDir != want {
		t.Errorf("DataDir = %q, want %q", c.DataDir, want)
	}
}
