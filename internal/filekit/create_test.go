package filekit

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCreateFile(t *testing.T) {
	for _, exists := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "a.json")
		if exists {
			put(t, path, []byte("external"))
		}
		published, err := CreateFile(path, []byte("new"), 0o600)
		if published == exists {
			t.Fatal("wrong publication status", published, err)
		}
		want := "new"
		if exists {
			if !errors.Is(err, os.ErrExist) {
				t.Fatal("missing existence error", err)
			}
			want = "external"
		} else if err != nil {
			t.Fatal(err)
		}
		if string(read(t, path)) != want {
			t.Fatal("wrong publication bytes")
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal("wrong mode")
		}
		if !slices.Equal(names(t, dir), []string{"a.json"}) {
			t.Fatal("temporary file leaked")
		}
	}
}

func TestConcurrentCreateFileDoesNotReplaceWinner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	type outcome struct {
		data      string
		published bool
		err       error
	}
	start := make(chan struct{})
	done := make(chan outcome, 2)
	for _, data := range []string{"first-writer", "second-writer"} {
		go func() {
			<-start
			published, err := CreateFile(path, []byte(data), 0o600)
			done <- outcome{data, published, err}
		}()
	}
	close(start)
	winner := ""
	conflicts := 0
	for range 2 {
		got := <-done
		if got.err == nil && got.published {
			winner = got.data
		} else if errors.Is(got.err, os.ErrExist) && !got.published {
			conflicts++
		} else {
			t.Fatal(got.err)
		}
	}
	if conflicts != 1 || winner == "" || string(read(t, path)) != winner {
		t.Fatal("exclusive publication replaced a concurrent writer")
	}
	if !slices.Equal(names(t, dir), []string{"a.json"}) {
		t.Fatal("temporary file leaked")
	}
}
