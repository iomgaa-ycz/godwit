package verify

import (
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const harnessPath = "github.com/iomgaa-ycz/godwit/tools/verify"

func allowed(path string) bool {
	info, err := os.Stat(filepath.Join(build.Default.GOROOT, "src", path))
	return path == harnessPath || strings.HasPrefix(path, harnessPath+"/") || path != "" && err == nil && info.IsDir() && !strings.Contains(path, ".")
}

func TestImportsStayInsideTheHarness(t *testing.T) {
	seen := map[string][2]int{}
	err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		f, perr := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if perr != nil {
			t.Fatalf("parse %s: %v", p, perr)
		}
		dir, kind := filepath.ToSlash(filepath.Dir(p)), 0
		if strings.HasSuffix(p, "_test.go") {
			kind = 1
		}
		n := seen[dir]
		n[kind]++
		seen[dir] = n
		for _, imp := range f.Imports {
			if path, uerr := strconv.Unquote(imp.Path.Value); uerr != nil || !allowed(path) {
				t.Errorf("%s imports %s: only the standard library and %s/... are allowed", p, imp.Path.Value, harnessPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"internal/record", "internal/fakeup", "internal/load", "internal/gateway", "internal/check", "internal/report", "internal/scenario"} {
		if seen[pkg][0] == 0 || seen[pkg][1] == 0 {
			t.Errorf("known package %s has %d production and %d test files; the walk would miss it", pkg, seen[pkg][0], seen[pkg][1])
		}
	}
}

func TestAllowedRejectsOtherModulesAndThirdParties(t *testing.T) {
	for path, want := range map[string]bool{"net/http": true, harnessPath + "/internal/record": true, "golang.org/x/sys/unix": false, "corp/private": false, "": false, "C": false, "godwitverify/internal/record": false, "github.com/iomgaa-ycz/godwit/internal/kernel/contract": false} {
		if allowed(path) != want {
			t.Errorf("allowed(%q) = %v, want %v", path, !want, want)
		}
	}
}
