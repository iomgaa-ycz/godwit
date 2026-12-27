package filekit

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func put(t *testing.T, p string, b []byte) {
	t.Helper()
	if b == nil {
		return
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func chmod(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root is not stopped by a read-only directory")
	}
	chmod(t, dir, 0o500)
	t.Cleanup(func() { chmod(t, dir, 0o700) })
	if err := os.WriteFile(filepath.Join(dir, "probe"), nil, 0o600); err == nil {
		t.Skip("the filesystem does not enforce the read-only directory")
	}
}

func TestWriteFile(t *testing.T) {
	t.Run("a new file has the content and the mode", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "state.json")
		if err := WriteFile(p, []byte("hello"), 0o640); err != nil {
			t.Fatal(err)
		}
		if got := read(t, p); string(got) != "hello" {
			t.Errorf("content = %q, want hello", got)
		}

		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
			t.Errorf("mode = %v, want 0640", fi.Mode().Perm())
		}
		if got := names(t, dir); !slices.Equal(got, []string{"state.json"}) {
			t.Errorf("directory holds %v, want only state.json", got)
		}
	})

	t.Run("an existing file is replaced", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "state.json")
		put(t, p, []byte("old, and longer than the new"))
		if err := WriteFile(p, []byte("new"), 0o640); err != nil {
			t.Fatal(err)
		}
		if got := read(t, p); string(got) != "new" {
			t.Errorf("content = %q, want new", got)
		}
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
			t.Errorf("mode = %v, want 0640", fi.Mode().Perm())
		}
		if got := names(t, dir); !slices.Equal(got, []string{"state.json"}) {
			t.Errorf("directory holds %v, want only state.json", got)
		}
	})

	t.Run("a failed rename leaves the target and no temp file", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "state.json")
		mkdir(t, p)
		put(t, filepath.Join(p, "child"), []byte("c"))
		if err := WriteFile(p, []byte("new"), 0o600); err == nil {
			t.Fatal("no error")
		}
		if got := names(t, p); !slices.Equal(got, []string{"child"}) {
			t.Errorf("the target holds %v, want only child", got)
		}
		if got := names(t, dir); !slices.Equal(got, []string{"state.json"}) {
			t.Errorf("directory holds %v, want only state.json", got)
		}
	})

	t.Run("a directory that refuses files leaves the target unchanged", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "state.json")
		put(t, p, []byte("old"))
		readOnlyDir(t, dir)
		if err := WriteFile(p, []byte("new"), 0o600); err == nil {
			t.Fatal("no error")
		}
		if got := read(t, p); !bytes.Equal(got, []byte("old")) {
			t.Errorf("content = %q, want old", got)
		}
		if got := names(t, dir); !slices.Equal(got, []string{"state.json"}) {
			t.Errorf("directory holds %v, want only state.json", got)
		}
	})
}
