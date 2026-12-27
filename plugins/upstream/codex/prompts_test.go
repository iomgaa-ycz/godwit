package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

type unreadablePromptFS struct{ fs.FS }

func (f unreadablePromptFS) Open(name string) (fs.File, error) {
	if name == "prompts/unreadable.json" {
		return nil, fs.ErrPermission
	}
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open prompt fixture %s: %w", name, err)
	}
	return file, nil
}

func TestLoadPromptPieces(t *testing.T) {
	piece := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	valid := fstest.MapFS{
		"prompts/a.json": piece(`{"model-a":"first\n{{template}}"}`),
		"prompts/b.json": piece(`{"model-b":"second"}`),
	}
	all, err := loadPrompts(valid)
	if err != nil || len(all) != 2 || all["model-a"] != "first\n{{template}}" || all["model-b"] != "second" {
		t.Fatalf("prompt text changed while merging: %v %v", all, err)
	}
	for _, tc := range []struct {
		name, want string
		files      fs.FS
	}{
		{"no files", "no bundled", fstest.MapFS{}},
		{"duplicate across files", "duplicate prompt model", fstest.MapFS{"prompts/a.json": piece(`{"same":"first"}`), "prompts/b.json": piece(`{"same":"second"}`)}},
		{"duplicate within file", "duplicate prompt model", fstest.MapFS{"prompts/a.json": piece(`{"same":"first","same":"second"}`)}},
		{"broken JSON", "decode bundled", fstest.MapFS{"prompts/a.json": piece(`{"broken":`)}},
		{"wrong value type", "decode bundled", fstest.MapFS{"prompts/a.json": piece(`{"model":123}`)}},
		{"null prompt", "empty prompt", fstest.MapFS{"prompts/a.json": piece(`{"model":null}`)}},
		{"null root", "must be an object", fstest.MapFS{"prompts/a.json": piece(`null`)}},
		{"trailing JSON", "trailing prompt data", fstest.MapFS{"prompts/a.json": piece(`{"model":"text"} {}`)}},
		{"unreadable file", "read bundled", unreadablePromptFS{fstest.MapFS{"prompts/unreadable.json": piece(`{"model":"text"}`)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := loadPrompts(tc.files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid prompt files accepted or wrong error: %v", err)
			}
		})
	}
}

func TestPromptLoadFailureStopsStartup(t *testing.T) {
	original := prompts
	t.Cleanup(func() { prompts = original })
	failure := errors.New("bundled prompt read failed")
	prompts = func() (map[string]string, error) { return nil, failure }
	if err := apply(nil); !errors.Is(err, failure) {
		t.Fatalf("prompt failure did not abort plugin startup: %v", err)
	}
}
