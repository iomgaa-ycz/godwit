package ledger

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func eventHotSources() (map[string]string, error) {
	matches, err := filepath.Glob("event_*.go")
	if err != nil {
		return nil, fmt.Errorf("glob event sources: %w", err)
	}
	out := map[string]string{}
	for _, m := range matches {
		if !strings.HasSuffix(m, "_test.go") {
			out[m] = m
		}
	}
	return out, nil
}

func callsCompareKey(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "compareKey" {
				found = true
			}
		}
		return true
	})
	return found
}

func importNames(f *ast.File) []string {
	var names []string
	for _, spec := range f.Imports {
		path := strings.Trim(spec.Path.Value, `"`)
		name := path[strings.LastIndex(path, "/")+1:]
		if spec.Name != nil {
			name = spec.Name.Name
		}
		names = append(names, name)
	}
	return names
}

func eventComparatorViolations(t *testing.T, files map[string]string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for name, path := range files {
		fset := gotoken.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		imported := importNames(f)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				where := fset.Position(call.Pos()).String()
				pkg, isPkg := sel.X.(*ast.Ident)
				isPkg = isPkg && slices.Contains(imported, pkg.Name)
				if !isPkg && slices.Contains([]string{"Compare", "Before", "After", "Equal"}, sel.Sel.Name) && fn.Name.Name != "compareKey" {
					out[name] = append(out[name], where+": time comparison outside compareKey")
				}
				if !isPkg || (pkg.Name != "slices" && pkg.Name != "sort") {
					return true
				}
				ordered := strings.HasPrefix(sel.Sel.Name, "Sort") || strings.HasPrefix(sel.Sel.Name, "BinarySearch") || strings.HasPrefix(sel.Sel.Name, "Max") || strings.HasPrefix(sel.Sel.Name, "Min") || strings.HasPrefix(sel.Sel.Name, "IsSorted") || pkg.Name == "sort"
				if pkg.Name == "sort" {
					ordered = !slices.Contains([]string{"Ints", "Strings", "Float64s", "IntsAreSorted", "StringsAreSorted", "Float64sAreSorted", "SearchInts", "SearchStrings", "SearchFloat64s"}, sel.Sel.Name)
				} else if !strings.HasSuffix(sel.Sel.Name, "Func") {
					ordered = false
				}
				if !ordered {
					return true
				}
				var lit *ast.FuncLit
				for _, arg := range call.Args {
					if l, ok := arg.(*ast.FuncLit); ok {
						lit = l
					}
				}
				if lit == nil || !callsCompareKey(lit) {
					out[name] = append(out[name], where+": "+pkg.Name+"."+sel.Sel.Name+" without a compareKey comparator")
				}
				return true
			})
		}
	}
	return out
}

func TestEventHotComparatorRuleReportsBypassesOnly(t *testing.T) {
	const head = "package x\nimport (\"bytes\"\n\"slices\"\n\"sort\")\ntype row struct{ k, at time.Time }\nfunc f(n int, a []int, b []byte, rows []row, less func(x, y row) int) {\n"
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(head+body+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	files := map[string]string{
		"fine": write("fine.go", "bytes.Equal(b, b)\nsort.Ints(a)\nslices.Max(a)\nslices.Equal(a, a)\nslices.SortFunc(rows, func(x, y row) int { return compareKey(nil, x.k, y.k) })\nsort.Slice(rows, func(i, j int) bool { return compareKey(nil, rows[i].k, rows[j].k) < 0 })\n"),
		"bad":  write("bad.go", "slices.SortFunc(rows, less)\nsort.Slice(rows, func(i, j int) bool { return rows[i].at.Before(rows[j].at) })\nrows[0].at.Compare(rows[1].at)\nsort.Search(n, func(i int) bool { return true })\n"),
	}
	got := eventComparatorViolations(t, files)
	if len(got["fine"]) != 0 || len(got["bad"]) != 5 {
		t.Fatalf("unrelated calls reported %v, bypasses reported %v", got["fine"], got["bad"])
	}
}

func TestEventHotMaintenanceComparesAreMetered(t *testing.T) {
	for _, name := range []string{"event_index.go", "event_block.go"} {
		f, err := parser.ParseFile(gotoken.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "compareKey" {
				return true
			}
			calls++
			if arg, ok := call.Args[0].(*ast.Ident); ok && arg.Name == "nil" {
				t.Errorf("%s: a compareKey call without a meter", name)
			}
			return true
		})
		if name == "event_index.go" && calls == 0 {
			t.Fatal("no compareKey calls were found")
		}
	}
}
