//go:build !console

package web

import (
	"io/fs"
	"strings"
	"testing"
)

func TestPlaceholder(t *testing.T) {
	assets, index, err := Assets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), "本构建未包含前端") {
		t.Fatalf("placeholder does not say the build has no frontend: %q", index)
	}
	got, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(index) {
		t.Fatal("embedded index differs from the placeholder file")
	}
	entries, err := fs.ReadDir(assets, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "index.html" {
		t.Fatalf("placeholder root holds %d entries", len(entries))
	}
}
