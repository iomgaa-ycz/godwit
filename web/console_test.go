//go:build console

package web

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

func TestDist(t *testing.T) {
	assets, index, err := Assets()
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(index) {
		t.Fatal("embedded index differs from dist/index.html")
	}
	if !strings.Contains(string(index), "/admin/assets/") {
		t.Fatalf("index does not reference /admin/assets/: %q", index)
	}
	underAssets := 0
	fakeMarkers := []string{
		"acct-01", "acct-06", "acct-13", "swe-eval", "synth-data",
		"coding-agents", "eval-runner", "synth-batch", "dev-agents", "ci-runner",
	}
	err = fs.WalkDir(assets, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".map") {
			t.Fatalf("source map in the embedded root: %s", path)
		}
		lower := strings.ToLower(path)
		if strings.HasPrefix(path, "assets/") {
			underAssets++
			if strings.Contains(lower, "mock") || strings.Contains(lower, "fake") {
				t.Fatalf("fake backend chunk in the embedded root: %s", path)
			}
		}
		if !strings.HasSuffix(lower, ".woff2") && !strings.HasSuffix(lower, ".woff") {
			raw, readErr := fs.ReadFile(assets, path)
			if readErr != nil {
				return fmt.Errorf("read embedded asset %s: %w", path, readErr)
			}
			body := string(raw)
			for _, marker := range fakeMarkers {
				if strings.Contains(body, marker) {
					t.Fatalf("fake marker %q in embedded asset %s", marker, path)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if underAssets == 0 {
		t.Fatal("no file under assets/")
	}
}
