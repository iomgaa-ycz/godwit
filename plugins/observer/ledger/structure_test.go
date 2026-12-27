package ledger

import (
	"errors"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"go/types"
	"os"
	"slices"
	"strings"
	"testing"
)

func productionFiles(t *testing.T) []*ast.File {
	t.Helper()
	_, files := productionSet(t)
	return files
}

func productionSet(t *testing.T) (*gotoken.FileSet, []*ast.File) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	return fset, files
}

func plainStoreCall(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if recv, ok := sel.X.(*ast.Ident); ok && recv.Name == "s" {
		return sel.Sel.Name
	}
	return ""
}

func productionCalls(t *testing.T) map[string][]string {
	t.Helper()
	calls := map[string][]string{}
	for _, file := range productionFiles(t) {
		ast.Inspect(file, func(node ast.Node) bool {
			fn, ok := node.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				return true
			}
			ast.Inspect(fn.Body, func(inner ast.Node) bool {
				if call, ok := inner.(*ast.CallExpr); ok {
					if name := plainStoreCall(call); name != "" {
						calls[name] = append(calls[name], fn.Name.Name)
					}
				}
				return true
			})
			return true
		})
	}
	return calls
}

func findFunc(t *testing.T, name string) *ast.FuncDecl {
	t.Helper()
	for _, file := range productionFiles(t) {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
				return fn
			}
		}
	}
	t.Fatalf("function %s was not found", name)
	return nil
}

func TestMaintenanceIsOnlyReachedThroughTheCycleEntry(t *testing.T) {
	calls := productionCalls(t)
	if got := calls["maintain"]; len(got) != 1 || got[0] != "cycle" {
		t.Fatalf("maintain call sites %v", got)
	}
	if got := calls["scanWithRetry"]; len(got) != 2 || !slices.Contains(got, "start") || !slices.Contains(got, "recoverIndex") {
		t.Fatalf("scanWithRetry call sites %v", got)
	}
	if got := calls["recoverIndex"]; len(got) != 1 || got[0] != "cycle" {
		t.Fatalf("recoverIndex call sites %v", got)
	}
	var order []string
	ast.Inspect(findFunc(t, "cycle").Body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if name := plainStoreCall(call); name == "recoverIndex" || name == "maintain" {
				order = append(order, name)
			}
		}
		return true
	})
	if !slices.Equal(order, []string{"recoverIndex", "maintain"}) {
		t.Fatalf("cycle call order %v", order)
	}
}

type noImports struct{}

func (noImports) Import(string) (*types.Package, error) {
	return nil, errors.New("imports are not resolved")
}

func TestIndexStateIsOnlyReachedByItsOwner(t *testing.T) {
	fset, files := productionSet(t)
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
	pkg, _ := (&types.Config{Importer: noImports{}, Error: func(error) {}}).Check("ledger", fset, files, info)
	storeType, ok := pkg.Scope().Lookup("store").Type().Underlying().(*types.Struct)
	if !ok {
		t.Fatal("store is not a struct")
	}
	for i := range storeType.NumFields() {
		field := storeType.Field(i)
		if strings.Contains(field.Type().String(), "indexState") || strings.Contains(field.Type().String(), "snapshot") || slices.Contains([]string{"blocks", "tail", "events", "calls", "callFloor", "callsTrimmed", "callsTrimmedCount", "skippedLines", "dates", "ready", "poisoned", "indexMaxCalls", "indexMaxMiB"}, field.Name()) {
			t.Fatalf("store holds the index field %s", field.Name())
		}
	}
	checked := 0
	for sel, selection := range info.Selections {
		recv, ok := types.Unalias(selection.Recv()).(*types.Pointer)
		var named *types.Named
		if ok {
			named, _ = recv.Elem().(*types.Named)
		} else {
			named, _ = selection.Recv().(*types.Named)
		}
		method := selection.Kind() == types.MethodVal
		if named == nil || selection.Kind() == types.MethodExpr || (method && (named.Obj().Name() != "indexState" || sel.Sel.Name == "scanLine" || sel.Sel.Name == "warning")) {
			continue
		}
		owned := named.Obj().Name() == "indexState" || (named.Obj().Name() == "pipeline" && sel.Sel.Name == "idx")
		if file := fset.Position(sel.Pos()).Filename; owned && file != "index.go" && file != "pipeline.go" {
			t.Errorf("%s reaches %s.%s", file, named.Obj().Name(), sel.Sel.Name)
		}
		checked++
	}
	if checked < 100 {
		t.Fatalf("only %d field selections were resolved", checked)
	}
}

func TestPublishChargesFailuresAndClearsTheCacheBeforeStoring(t *testing.T) {
	positions := map[string]gotoken.Pos{}
	deferred := map[*ast.CallExpr]bool{}
	body := findFunc(t, "publish").Body
	ast.Inspect(body, func(node ast.Node) bool {
		if stmt, ok := node.(*ast.DeferStmt); ok {
			deferred[stmt.Call] = true
		}
		return true
	})
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || deferred[call] {
			return true
		}
		name := plainStoreCall(call)
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Store" {
			name = "Store"
		}
		if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "clear" {
			name = "clear"
		}
		if _, seen := positions[name]; !seen && name != "" {
			positions[name] = call.Pos()
		}
		return true
	})
	ast.Inspect(body, func(node ast.Node) bool {
		if sel, ok := node.(*ast.SelectorExpr); ok && sel.Sel.Name == "appended" {
			t.Errorf("publish reads the appended sequence")
		}
		return true
	})
	for _, name := range []string{"chargeFailures", "clear", "Store"} {
		if _, ok := positions[name]; !ok {
			t.Fatalf("publish does not reach %s", name)
		}
	}
	if positions["chargeFailures"] >= positions["Store"] || positions["clear"] >= positions["Store"] {
		t.Fatalf("publish order charge=%v clear=%v store=%v", positions["chargeFailures"], positions["clear"], positions["Store"])
	}
}
