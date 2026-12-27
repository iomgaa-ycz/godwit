package ledger

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

type declSet struct {
	funcs  []*ast.FuncDecl
	byName map[string][]*ast.FuncDecl
	byPos  map[gotoken.Pos]*ast.FuncDecl
	uses   map[*ast.Ident]types.Object
	types  map[ast.Expr]types.TypeAndValue
	files  []*ast.File
}

func declKey(name string, method bool) string {
	if method {
		return "." + name
	}
	return name
}

func declsOf(fset *gotoken.FileSet, files []*ast.File, typed bool) *declSet {
	d := &declSet{byName: map[string][]*ast.FuncDecl{}, byPos: map[gotoken.Pos]*ast.FuncDecl{}, files: files}
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				d.funcs = append(d.funcs, fn)
				key := declKey(fn.Name.Name, fn.Recv != nil)
				d.byName[key] = append(d.byName[key], fn)
				d.byPos[fn.Name.Pos()] = fn
			}
		}
	}
	if typed {
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
		_, _ = (&types.Config{Importer: noImports{}, Error: func(error) {}}).Check("ledger", fset, files, info)
		d.uses, d.types = info.Uses, info.Types
	}
	return d
}

func productionDecls(t *testing.T) (*gotoken.FileSet, *declSet) {
	t.Helper()
	fset, files := productionSet(t)
	return fset, declsOf(fset, files, true)
}

func (d *declSet) object(call *ast.CallExpr) types.Object {
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return d.uses[f]
	case *ast.SelectorExpr:
		return d.uses[f.Sel]
	}
	return nil
}

func (d *declSet) funcValue(id *ast.Ident) bool {
	switch obj := d.uses[id].(type) {
	case *types.Func:
		return d.byPos[obj.Pos()] == nil
	case *types.Var:
		if _, generic := obj.Type().(*types.TypeParam); generic {
			return true
		}
		_, isFunc := obj.Type().Underlying().(*types.Signature)
		return isFunc
	}
	return false
}

func (d *declSet) opaqueValue(n ast.Node) bool {
	expr, ok := n.(ast.Expr)
	if !ok {
		return false
	}
	tv, known := d.types[expr]
	if !known || tv.Type == nil {
		return false
	}
	if _, isFunc := tv.Type.Underlying().(*types.Signature); !isFunc {
		return false
	}
	switch x := expr.(type) {
	case *ast.TypeAssertExpr, *ast.StarExpr:
		return true
	case *ast.IndexExpr:
		base, known := d.types[x.X]
		if !known || base.Type == nil {
			return true
		}
		_, generic := base.Type.Underlying().(*types.Signature)
		return !generic
	}
	return false
}

func (d *declSet) opaque(call *ast.CallExpr) bool {
	fun := ast.Unparen(call.Fun)
	if tv, ok := d.types[fun]; ok && tv.IsType() {
		return false
	}
	switch f := fun.(type) {
	case *ast.FuncLit:
		return false
	case *ast.IndexExpr:
		return d.opaque(&ast.CallExpr{Fun: f.X})
	case *ast.IndexListExpr:
		return d.opaque(&ast.CallExpr{Fun: f.X})
	case *ast.Ident, *ast.SelectorExpr:
		switch obj := d.object(call).(type) {
		case *types.Var, *types.Func:
			return d.byPos[obj.Pos()] == nil
		}
		return false
	}
	return true
}

func (d *declSet) declOf(id *ast.Ident) *ast.FuncDecl {
	if obj := d.uses[id]; obj != nil {
		return d.byPos[obj.Pos()]
	}
	return nil
}

func (d *declSet) lookup(call *ast.CallExpr) (gotoken.Pos, []*ast.FuncDecl) {
	name := render(call.Fun)
	if obj := d.object(call); obj != nil {
		if decl := d.byPos[obj.Pos()]; decl != nil {
			return decl.Name.Pos(), []*ast.FuncDecl{decl}
		}
		return gotoken.NoPos, nil
	}
	decls := d.byName[declKey(last(name), strings.Contains(name, "."))]
	if len(decls) == 0 {
		return gotoken.NoPos, nil
	}
	return decls[0].Name.Pos(), decls
}

func (d *declSet) method(name string) *ast.FuncDecl { return d.byName["."+name][0] }

func render(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return render(e.X) + "." + e.Sel.Name
	case *ast.CallExpr:
		return render(e.Fun) + "()"
	case *ast.ParenExpr:
		return render(e.X)
	}
	return "?"
}

func last(name string) string { return name[strings.LastIndex(name, ".")+1:] }

var lockRank = map[string]int{"diskMu": 0, "ioMu": 1, "mu": 2, "qmu": 3}

func lockBit(mutex string) uint8 { return 1 << lockRank[mutex] }

func lockNames(mask uint8) string {
	var names []string
	for mutex := range lockRank {
		if mask&lockBit(mutex) != 0 {
			names = append(names, mutex)
		}
	}
	slices.Sort(names)
	return strings.Join(names, ",")
}

var lockPaths = []string{"s.diskMu", "s.ioMu", "s.mu", "p.qmu"}

func lockCall(call *ast.CallExpr) (*ast.SelectorExpr, string, string, bool) {
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, "", "", false
	}
	field, ok := method.X.(*ast.SelectorExpr)
	if !ok {
		return nil, "", "", false
	}
	return field, field.Sel.Name, method.Sel.Name, slices.Contains(lockPaths, render(field)) && slices.Contains([]string{"Lock", "RLock", "Unlock", "RUnlock"}, method.Sel.Name)
}

type lockRoot struct {
	node      ast.Node
	may, must uint8
	looped    bool
}

type lockAcq struct {
	mutex string
	pos   gotoken.Pos
	held  uint8
}

type lockBlock struct {
	pos gotoken.Pos
	may uint8
}

type lockFlow struct {
	ranges map[ast.Node]bool
	roots  []*lockRoot
	acqs   []lockAcq
	blocks []lockBlock
	bad    []string
}

func (f *lockFlow) held(pos gotoken.Pos, mutex string, must bool) bool {
	return slices.ContainsFunc(f.roots, func(r *lockRoot) bool {
		mask := r.may
		if must {
			mask = r.must
		}
		return mask&lockBit(mutex) != 0 && pos >= r.node.Pos() && pos < r.node.End()
	})
}

func (f *lockFlow) locks(mutex string) int {
	return len(slices.DeleteFunc(slices.Clone(f.acqs), func(a lockAcq) bool { return a.mutex != mutex }))
}

type lockState struct{ may, must, def uint8 }

func joinStates(a, b *lockState) *lockState {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return &lockState{a.may | b.may, a.must & b.must, a.def & b.def}
}

type flowTarget struct {
	label     string
	loop      bool
	brk, cont *lockState
}

type flowWalk struct {
	roots   map[ast.Node]*lockRoot
	ranges  map[ast.Node]bool
	acqs    map[gotoken.Pos]*lockAcq
	blocks  map[gotoken.Pos]*lockBlock
	bad     map[string]bool
	top     map[ast.Stmt]bool
	targets []*flowTarget
	label   string
	loops   int
}

func (w *flowWalk) mark(node ast.Node, in *lockState) {
	if in == nil || node == nil {
		return
	}
	root := w.roots[node]
	if root == nil {
		root = &lockRoot{node: node, must: in.must, looped: w.loops > 0}
		w.roots[node] = root
	}
	root.may |= in.may
	root.must &= in.must
}

func (w *flowWalk) enter(loop bool) *flowTarget {
	t := &flowTarget{label: w.label, loop: loop}
	w.label = ""
	w.targets = append(w.targets, t)
	if loop {
		w.loops++
	}
	return t
}

func (w *flowWalk) leave(t *flowTarget) {
	w.targets = w.targets[:len(w.targets)-1]
	if t.loop {
		w.loops--
	}
}

func (w *flowWalk) exit(in *lockState) {
	if leak := in.may &^ in.def; leak != 0 {
		w.bad["returns holding "+lockNames(leak)] = true
	}
}

func (w *flowWalk) list(stmts []ast.Stmt, in *lockState) *lockState {
	for _, stmt := range stmts {
		in = w.stmt(stmt, in)
	}
	return in
}

func (w *flowWalk) lockOp(mutex, op string, call *ast.CallExpr, in *lockState) *lockState {
	out := *in
	bit := lockBit(mutex)
	if strings.HasSuffix(op, "Unlock") {
		if in.may&bit == 0 {
			w.bad["unlocks "+mutex+" which is not held"] = true
		}
		out.may &^= bit
		out.must &^= bit
		return &out
	}
	acq := w.acqs[call.Pos()]
	if acq == nil {
		acq = &lockAcq{mutex: mutex, pos: call.Pos()}
		w.acqs[call.Pos()] = acq
	}
	acq.held |= in.may
	out.may |= bit
	out.must |= bit
	return &out
}

func (w *flowWalk) loop(head *lockState, bounded bool, step func(*lockState, *flowTarget) *lockState) *lockState {
	label := w.label
	for {
		w.label = label
		t := w.enter(true)
		back := step(head, t)
		w.leave(t)
		next := joinStates(head, back)
		if *next == *head {
			if bounded {
				return joinStates(head, t.brk)
			}
			return t.brk
		}
		head = next
	}
}

func (w *flowWalk) clauses(init ast.Stmt, tag ast.Node, body *ast.BlockStmt, in *lockState) *lockState {
	label := w.label
	in = w.stmt(init, in)
	w.mark(tag, in)
	w.label = label
	t := w.enter(false)
	var exit, prev *lockState
	hasDefault := false
	for _, c := range body.List {
		clause := c.(*ast.CaseClause)
		hasDefault = hasDefault || clause.List == nil
		entry := joinStates(in, prev)
		for _, expr := range clause.List {
			w.mark(expr, entry)
		}
		prev = w.list(clause.Body, entry)
		exit = joinStates(exit, prev)
	}
	w.leave(t)
	exit = joinStates(exit, t.brk)
	if !hasDefault {
		exit = joinStates(exit, in)
	}
	return exit
}

func (w *flowWalk) stmt(stmt ast.Stmt, in *lockState) *lockState {
	if in == nil || stmt == nil {
		return in
	}
	switch n := stmt.(type) {
	case *ast.BlockStmt:
		return w.list(n.List, in)
	case *ast.LabeledStmt:
		w.label = n.Label.Name
		out := w.stmt(n.Stmt, in)
		w.label = ""
		return out
	case *ast.ExprStmt:
		if call, ok := n.X.(*ast.CallExpr); ok {
			if _, mutex, op, ok := lockCall(call); ok {
				return w.lockOp(mutex, op, call, in)
			}
		}
	case *ast.DeferStmt:
		if _, mutex, op, ok := lockCall(n.Call); ok && strings.HasSuffix(op, "Unlock") {
			if !w.top[n] {
				w.bad["defers an unlock below the top level"] = true
			}
			out := *in
			out.def |= lockBit(mutex)
			return &out
		}
		w.mark(n, &lockState{in.may | in.def, in.must, in.def})
		return in
	case *ast.ReturnStmt:
		w.mark(n, in)
		w.exit(in)
		return nil
	case *ast.BranchStmt:
		w.branch(n, in)
		if n.Tok == gotoken.FALLTHROUGH {
			return in
		}
		return nil
	case *ast.IfStmt:
		in = w.stmt(n.Init, in)
		w.mark(n.Cond, in)
		then := w.list(n.Body.List, in)
		if n.Else == nil {
			return joinStates(then, in)
		}
		return joinStates(then, w.stmt(n.Else, in))
	case *ast.ForStmt:
		in = w.stmt(n.Init, in)
		return w.loop(in, n.Cond != nil, func(head *lockState, t *flowTarget) *lockState {
			w.mark(n.Cond, head)
			out := w.list(n.Body.List, head)
			return w.stmt(n.Post, joinStates(out, t.cont))
		})
	case *ast.RangeStmt:
		w.mark(n.X, in)
		w.ranges[n.X] = true
		return w.loop(in, true, func(head *lockState, t *flowTarget) *lockState {
			out := w.list(n.Body.List, head)
			return joinStates(out, t.cont)
		})
	case *ast.SwitchStmt:
		return w.clauses(n.Init, n.Tag, n.Body, in)
	case *ast.TypeSwitchStmt:
		return w.clauses(n.Init, n.Assign, n.Body, in)
	case *ast.SelectStmt:
		t := w.enter(false)
		blocking := true
		var exit *lockState
		for _, c := range n.Body.List {
			clause := c.(*ast.CommClause)
			blocking = blocking && clause.Comm != nil
			for _, operand := range commOperands(clause.Comm) {
				w.mark(operand, in)
			}
			exit = joinStates(exit, w.list(clause.Body, in))
		}
		w.leave(t)
		if blocking {
			block := w.blocks[n.Pos()]
			if block == nil {
				block = &lockBlock{pos: n.Pos()}
				w.blocks[n.Pos()] = block
			}
			block.may |= in.may
		}
		return joinStates(exit, t.brk)
	}
	w.mark(stmt, in)
	return in
}

func (w *flowWalk) branch(n *ast.BranchStmt, in *lockState) {
	if n.Tok == gotoken.GOTO {
		w.bad["uses goto"] = true
		return
	}
	for i := len(w.targets) - 1; i >= 0; i-- {
		t := w.targets[i]
		if (n.Label != nil && n.Label.Name != t.label) || (n.Tok == gotoken.CONTINUE && !t.loop) {
			continue
		}
		switch n.Tok {
		case gotoken.BREAK:
			t.brk = joinStates(t.brk, in)
		case gotoken.CONTINUE:
			t.cont = joinStates(t.cont, in)
		}
		return
	}
}

func analyzeBody(body *ast.BlockStmt) *lockFlow {
	w := &flowWalk{
		roots:  map[ast.Node]*lockRoot{},
		ranges: map[ast.Node]bool{},
		acqs:   map[gotoken.Pos]*lockAcq{},
		blocks: map[gotoken.Pos]*lockBlock{},
		bad:    map[string]bool{},
		top:    map[ast.Stmt]bool{},
	}
	for _, stmt := range body.List {
		w.top[stmt] = true
	}
	if end := w.list(body.List, &lockState{}); end != nil {
		w.exit(end)
	}
	flow := &lockFlow{ranges: w.ranges}
	for _, root := range w.roots {
		flow.roots = append(flow.roots, root)
	}
	for _, acq := range w.acqs {
		flow.acqs = append(flow.acqs, *acq)
	}
	for _, block := range w.blocks {
		flow.blocks = append(flow.blocks, *block)
	}
	for msg := range w.bad {
		flow.bad = append(flow.bad, msg)
	}
	return flow
}

func lockFlowOf(body *ast.BlockStmt) *lockFlow {
	flow := analyzeBody(body)
	ast.Inspect(body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			inner := analyzeBody(lit.Body)
			maps.Copy(flow.ranges, inner.ranges)
			flow.roots = append(flow.roots, inner.roots...)
			flow.acqs = append(flow.acqs, inner.acqs...)
			flow.blocks = append(flow.blocks, inner.blocks...)
			flow.bad = append(flow.bad, inner.bad...)
		}
		return true
	})
	return flow
}

func lockShapes(body *ast.BlockStmt) []string {
	plain := map[*ast.SelectorExpr]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		var call *ast.CallExpr
		deferred := false
		switch s := n.(type) {
		case *ast.ExprStmt:
			call, _ = s.X.(*ast.CallExpr)
		case *ast.DeferStmt:
			call, deferred = s.Call, true
		}
		if call != nil {
			if field, _, op, ok := lockCall(call); ok && (!deferred || strings.HasSuffix(op, "Unlock")) {
				plain[field] = true
			}
		}
		return true
	})
	var bad []string
	ast.Inspect(body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if _, ranked := lockRank[sel.Sel.Name]; ranked && !plain[sel] {
				bad = append(bad, "uses "+sel.Sel.Name+" outside a plain lock statement")
			}
		}
		return true
	})
	return bad
}

var pureCalls = []string{
	"len", "make", "append", "delete", "close", "cap", "copy", "clear", "max", "min", "new", "int", "int64", "uint64", "string",
	"errors.Is", "errors.As", "errors.New", "errors.Join", "fmt.Errorf", "filepath.Join", "maps.Clone", "slices.Clone", "slices.SortFunc", "strings.Compare",
	"time.Now", "context.WithCancel", "context.WithoutCancel", "ctx.Err", "info.Size", "info.Mode", "info.Mode().IsRegular",
	"s.ioMu.Lock", "s.ioMu.Unlock", "s.mu.Lock", "s.mu.Unlock", "p.qmu.Lock", "p.qmu.Unlock",
}

var syscallCalls = map[string][]string{
	"appendRecord": {"os.OpenFile", "f.ReadAt", "f.Write", "f.Close"},
	"stageDay":     {"os.Stat", "os.Lstat", "os.Rename"},
	"removeRaw":    {"os.Remove"},
	"scanBoundary": {"os.Stat"},
}

type redlineWalk struct {
	decls *declSet
	seen  map[gotoken.Pos]bool
	bad   []string
}

func inspectSync(root ast.Node, visit func(ast.Node) bool) {
	ast.Inspect(root, func(n ast.Node) bool {
		stmt, ok := n.(*ast.GoStmt)
		if !ok {
			return visit(n)
		}
		for _, arg := range stmt.Call.Args {
			inspectSync(arg, visit)
		}
		goTarget(stmt.Call.Fun, visit)
		return false
	})
}

func goTarget(fun ast.Expr, visit func(ast.Node) bool) {
	switch f := ast.Unparen(fun).(type) {
	case *ast.FuncLit, *ast.Ident:
	case *ast.IndexExpr:
		inspectSync(f.Index, visit)
		goTarget(f.X, visit)
	case *ast.IndexListExpr:
		goTarget(f.X, visit)
	case *ast.SelectorExpr:
		inspectSync(f.X, visit)
	default:
		inspectSync(f, visit)
	}
}

func commOperands(comm ast.Stmt) []ast.Node {
	switch c := comm.(type) {
	case *ast.SendStmt:
		return []ast.Node{c.Chan, c.Value}
	case *ast.ExprStmt:
		return []ast.Node{ast.Unparen(c.X).(*ast.UnaryExpr).X}
	case *ast.AssignStmt:
		operands := []ast.Node{ast.Unparen(c.Rhs[0]).(*ast.UnaryExpr).X}
		for _, lhs := range c.Lhs {
			operands = append(operands, lhs)
		}
		return operands
	}
	return nil
}

func (w *redlineWalk) walk(fn string, node ast.Node) {
	inspectSync(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SendStmt:
			w.bad = append(w.bad, fn+" sends on a channel")
		case *ast.UnaryExpr:
			if x.Op == gotoken.ARROW {
				w.bad = append(w.bad, fn+" receives from a channel")
			}
		case *ast.SelectStmt:
			blocking := true
			for _, clause := range x.Body.List {
				comm := clause.(*ast.CommClause)
				blocking = blocking && comm.Comm != nil
				for _, operand := range commOperands(comm.Comm) {
					w.walk(fn, operand)
				}
				for _, stmt := range comm.Body {
					w.walk(fn, stmt)
				}
			}
			if blocking {
				w.bad = append(w.bad, fn+" waits in a select")
			}
			return false
		case *ast.RangeStmt:
			w.rangeCheck(fn, x.X)
		case *ast.Ident:
			if decl := w.decls.declOf(x); decl != nil {
				w.follow(decl.Name.Pos(), []*ast.FuncDecl{decl})
			} else if w.decls.funcValue(x) {
				w.bad = append(w.bad, fn+" uses the function value "+x.Name)
			}
		case *ast.IndexExpr, *ast.TypeAssertExpr, *ast.StarExpr:
			if w.decls.opaqueValue(x) {
				w.bad = append(w.bad, fn+" uses a function value taken from an expression")
			}
		case *ast.CallExpr:
			w.call(fn, x)
		}
		return true
	})
}

func (w *redlineWalk) rangeCheck(fn string, x ast.Expr) {
	tv, ok := w.decls.types[x]
	if ok && tv.Type != nil && tv.Type != types.Typ[types.Invalid] {
		switch tv.Type.Underlying().(type) {
		case *types.Chan:
		case *types.Signature:
			w.bad = append(w.bad, fn+" ranges over a function")
			return
		default:
			return
		}
	}
	w.bad = append(w.bad, fn+" receives from a channel")
}

func (w *redlineWalk) follow(key gotoken.Pos, decls []*ast.FuncDecl) {
	if w.seen[key] {
		return
	}
	w.seen[key] = true
	for _, d := range decls {
		w.walk(d.Name.Name, d.Body)
	}
}

func (w *redlineWalk) call(fn string, x *ast.CallExpr) {
	name := render(x.Fun)
	obj := w.decls.object(x)
	key, decls := w.decls.lookup(x)
	if len(decls) == 0 || obj == nil {
		listed := slices.Contains(pureCalls, name) || slices.Contains(syscallCalls[fn], name)
		if listed && (obj == nil || obj.Parent() == types.Universe) {
			return
		}
	}
	if len(decls) == 0 {
		w.bad = append(w.bad, fmt.Sprintf("%s calls %s", fn, name))
		return
	}
	w.follow(key, decls)
}

func redlines(d *declSet) []string {
	var bad []string
	for _, fn := range d.funcs {
		flow := lockFlowOf(fn.Body)
		w := &redlineWalk{decls: d, seen: map[gotoken.Pos]bool{}}
		counts := map[string]int{}
		for _, root := range flow.roots {
			if root.may&lockBit("ioMu") == 0 {
				continue
			}
			w.walk(fn.Name.Name, root.node)
			if flow.ranges[root.node] {
				w.rangeCheck(fn.Name.Name, root.node.(ast.Expr))
			}
			weight := 1
			if root.looped {
				weight = 2
			}
			inspectSync(root.node, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					counts[render(call.Fun)] += weight
				}
				return true
			})
		}
		bad = append(bad, w.bad...)
		for _, block := range flow.blocks {
			if block.may&lockBit("ioMu") != 0 {
				bad = append(bad, fn.Name.Name+" waits in a select")
			}
		}
		for _, name := range []string{"os.Rename", "os.Remove"} {
			if counts[name] > 1 {
				bad = append(bad, fmt.Sprintf("%s calls %s %d times in one ioMu hold", fn.Name.Name, name, counts[name]))
			}
		}
		if fn.Name.Name == "stageDay" {
			if n := flow.locks("ioMu"); n != 1 {
				bad = append(bad, fmt.Sprintf("stageDay takes ioMu %d times", n))
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && strings.HasPrefix(render(call.Fun), "os.") && !flow.held(call.Pos(), "ioMu", false) {
					bad = append(bad, "stageDay calls "+render(call.Fun)+" outside its single ioMu hold")
				}
				return true
			})
		}
	}
	return bad
}

func isLog(call *ast.CallExpr) bool {
	return len(call.Args) > 0 && slices.Contains([]string{"Debug", "Info", "Warn", "Error", "DebugContext", "InfoContext", "WarnContext", "ErrorContext", "Log", "LogAttrs"}, last(render(call.Fun)))
}

func (d *declSet) effectsOf(n ast.Node, closure map[gotoken.Pos]map[string]bool) map[string]bool {
	out := map[string]bool{}
	merge := func(decls []*ast.FuncDecl) {
		for _, fn := range decls {
			for effect := range closure[fn.Name.Pos()] {
				out[effect] = true
			}
		}
	}
	switch x := n.(type) {
	case *ast.CallExpr:
		if _, mutex, op, ok := lockCall(x); ok {
			if !strings.HasSuffix(op, "Unlock") {
				out[mutex] = true
			}
			return out
		}
		if isLog(x) {
			out["log"] = true
		}
		if d.opaque(x) {
			out["unresolved"] = true
		}
		_, decls := d.lookup(x)
		merge(decls)
	case *ast.Ident:
		if decl := d.declOf(x); decl != nil {
			merge([]*ast.FuncDecl{decl})
		} else if d.funcValue(x) {
			out["unresolved"] = true
		}
	case *ast.IndexExpr, *ast.TypeAssertExpr, *ast.StarExpr:
		if d.opaqueValue(x) {
			out["unresolved"] = true
		}
	}
	return out
}

func (d *declSet) lockClosure() map[gotoken.Pos]map[string]bool {
	closure := map[gotoken.Pos]map[string]bool{}
	for _, fn := range d.funcs {
		closure[fn.Name.Pos()] = map[string]bool{}
	}
	for changed := true; changed; {
		changed = false
		for _, fn := range d.funcs {
			set := closure[fn.Name.Pos()]
			inspectSync(fn.Body, func(n ast.Node) bool {
				for effect := range d.effectsOf(n, closure) {
					if !set[effect] {
						set[effect] = true
						changed = true
					}
				}
				return true
			})
		}
	}
	return closure
}

func orderViolations(fn, acquired string, held uint8) []string {
	var bad []string
	for mutex, rank := range lockRank {
		if held&lockBit(mutex) != 0 && (lockRank[acquired] <= rank || (mutex == "mu" && acquired == "qmu" && fn != "activate")) {
			bad = append(bad, fmt.Sprintf("%s holds %s and reaches %s", fn, mutex, acquired))
		}
	}
	return bad
}

func (d *declSet) lockProblems() []string {
	var bad []string
	for _, file := range d.files {
		for _, decl := range file.Decls {
			if _, isFunc := decl.(*ast.FuncDecl); isFunc {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if _, ranked := lockRank[sel.Sel.Name]; ranked {
						bad = append(bad, "package-level code uses "+sel.Sel.Name)
					}
				}
				return true
			})
		}
	}
	closure := d.lockClosure()
	for _, fn := range d.funcs {
		flow := lockFlowOf(fn.Body)
		for _, msg := range slices.Concat(lockShapes(fn.Body), flow.bad) {
			bad = append(bad, fn.Name.Name+" "+msg)
		}
		for _, acq := range flow.acqs {
			bad = append(bad, orderViolations(fn.Name.Name, acq.mutex, acq.held)...)
		}
		for _, root := range flow.roots {
			if root.may == 0 {
				continue
			}
			inspectSync(root.node, func(n ast.Node) bool {
				for effect := range d.effectsOf(n, closure) {
					switch {
					case effect == "unresolved":
						bad = append(bad, fn.Name.Name+" holds "+lockNames(root.may)+" and reaches a function value it cannot resolve")
					case effect != "log":
						bad = append(bad, orderViolations(fn.Name.Name, effect, root.may)...)
					case root.may&(lockBit("mu")|lockBit("qmu")) != 0:
						bad = append(bad, fn.Name.Name+" logs while holding "+lockNames(root.may))
					}
				}
				return true
			})
		}
	}
	return bad
}

func TestWritePathHoldsOnlyAllowedCallsInsideTheIoLock(t *testing.T) {
	_, d := productionDecls(t)
	builtins := 0
	for _, fn := range d.funcs {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if obj := d.object(call); obj != nil && obj.Parent() == types.Universe && render(call.Fun) == "len" {
					builtins++
				}
			}
			return true
		})
	}
	if builtins == 0 {
		t.Fatal("the type information resolves no builtin call")
	}
	holders := 0
	for _, fn := range d.funcs {
		if slices.ContainsFunc(lockFlowOf(fn.Body).roots, func(r *lockRoot) bool { return r.may&lockBit("ioMu") != 0 }) {
			holders++
		}
	}
	if holders < 10 {
		t.Fatalf("only %d functions hold ioMu", holders)
	}
	if bad := redlines(d); len(bad) > 0 {
		t.Fatalf("ioMu holds reach calls outside the whitelist: %v", slices.Compact(bad))
	}
}

func TestLockCheckersRejectEveryKnownBypassShape(t *testing.T) {
	fixture := `package fixture
type sink interface{ Put(); Cmp(a, b int) int }
type callbacks[F ~func(int, int) int] struct{ cmp F }
type store struct {
	done chan int
	days map[string]int
}
func (s *store) held() {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	s.wait()
	s.log.Warn("held")
	os.Remove("a")
	os.Remove("b")
}
func (s *store) wait() { time.Sleep(1) }
func (s *store) fine(x bool) {
	s.ioMu.Lock()
	s.mu.Lock()
	s.mu.Unlock()
	select {
	case <-s.done:
	default:
	}
	s.ioMu.Unlock()
	s.log.Warn("outside")
	<-s.done
	for range 3 {
		s.ioMu.Lock()
		if x {
			s.ioMu.Unlock()
			continue
		}
		s.ioMu.Unlock()
	}
}
func (s *store) deferFirst() { defer s.ioMu.Unlock(); s.ioMu.Lock(); time.Sleep(1) }
func (s *store) tryLock()    { if s.ioMu.TryLock() { time.Sleep(1); s.ioMu.Unlock() } }
func (s *store) aliased()    { lk := &s.ioMu; lk.Lock(); time.Sleep(1) }
func (s *store) methodValue() { lock := s.ioMu.Lock; lock() }
func (s *store) lockOnly()   { s.ioMu.Lock() }
func (s *store) unlockOnly() { s.ioMu.Unlock() }
func (s *store) closure()    { func() { s.ioMu.Lock(); defer s.ioMu.Unlock(); time.Sleep(1) }() }
func (s *store) goArgument() { s.ioMu.Lock(); go work(slow()); s.ioMu.Unlock() }
func slow() int              { time.Sleep(1); return 0 }
func (s *store) relock(x bool) {
	s.ioMu.Lock()
	if x {
		s.ioMu.Unlock()
		s.ioMu.Lock()
		time.Sleep(1)
		return
	}
	s.ioMu.Unlock()
}
func (s *store) continued(xs []int, x bool) {
	for range xs {
		s.ioMu.Lock()
		if x {
			s.ioMu.Unlock()
			continue
		}
		time.Sleep(1)
		s.ioMu.Unlock()
	}
}
func (s *store) sibling(x bool) {
	s.ioMu.Lock()
	if x {
		s.ioMu.Unlock()
		return
	} else {
		time.Sleep(1)
	}
	s.ioMu.Unlock()
}
func (s *store) cases(x int) {
	s.ioMu.Lock()
	switch x {
	case 1:
		s.ioMu.Unlock()
		return
	case 2:
		time.Sleep(1)
	}
	s.ioMu.Unlock()
}
func (s *store) parks()    { s.ioMu.Lock(); select { case <-s.done: }; s.ioMu.Unlock() }
func (s *store) sends()    { s.ioMu.Lock(); s.out <- 1; s.ioMu.Unlock() }
func (s *store) receives() { s.ioMu.Lock(); <-s.done; s.ioMu.Unlock() }
func (s *store) renames()  { s.ioMu.Lock(); os.Rename("a", "b"); os.Rename("c", "d"); s.ioMu.Unlock() }
func (s *store) jumps()    { s.ioMu.Lock(); goto done; done: s.ioMu.Unlock() }
func (s *store) stageDay() { os.Stat("a"); s.ioMu.Lock(); os.Rename("a", "b"); s.ioMu.Unlock() }
func (s *store) reversed() { s.mu.Lock(); s.ioMu.Lock(); s.ioMu.Unlock(); s.mu.Unlock() }
func (s *store) nested()   { s.mu.Lock(); p.qmu.Lock(); p.qmu.Unlock(); s.mu.Unlock() }
func (s *store) viaCall()  { s.mu.Lock(); s.takeIo(); s.mu.Unlock() }
func (s *store) takeIo()   { s.ioMu.Lock(); s.ioMu.Unlock() }
func (s *store) firstCycle()  { p.qmu.Lock(); s.cycleB(); p.qmu.Unlock() }
func (s *store) cycleB()      { s.cycleC() }
func (s *store) cycleC()      { s.cycleB(); s.ioMu.Lock(); s.ioMu.Unlock() }
func (s *store) secondCycle() { s.mu.Lock(); s.cycleC(); s.mu.Unlock() }
func (s *store) logsUnderMu() { s.mu.Lock(); s.log.Warn("x"); s.mu.Unlock() }
func (s *store) deferredLock() { defer s.ioMu.Lock() }
func (s *store) conditionalDefer(x bool) { s.ioMu.Lock(); if x { defer s.ioMu.Unlock() }; s.ioMu.Unlock() }
func (s *store) self() *store { s.flush(); return s }
func (s *store) flush()       { <-s.done }
func (s *store) pick() int    { time.Sleep(1); return 0 }
func (s *store) compare(a, b int) int { <-s.done; return a - b }
func (s *store) sealed() bool { p.qmu.Lock(); p.qmu.Unlock(); return true }
func (s *store) note()        { s.log.Warn("x", 1) }
func (s *store) receiverCall() { s.ioMu.Lock(); s.self().mu.Lock(); s.mu.Unlock(); s.ioMu.Unlock() }
func (s *store) deferReceiver() { s.ioMu.Lock(); defer s.self().ioMu.Unlock() }
func (s *store) selectTarget(dst []int) { s.ioMu.Lock(); select { case dst[s.pick()] = <-s.done: default: }; s.ioMu.Unlock() }
func (s *store) shadowPanic() { panic := func(any) {}; panic(nil); s.ioMu.Lock(); time.Sleep(1); s.ioMu.Unlock() }
func (s *store) transitiveLog() { s.mu.Lock(); s.note(); s.mu.Unlock() }
func (s *store) viaValue() { s.mu.Lock(); check := s.sealed; _ = check(); s.mu.Unlock() }
func (s *store) callback(xs []int) { s.ioMu.Lock(); slices.SortFunc(xs, s.compare); s.ioMu.Unlock() }
func (s *store) rangeChannel() { s.ioMu.Lock(); for range s.done {}; s.ioMu.Unlock() }
func (s *store) rangeMap() { s.ioMu.Lock(); for range s.days {}; s.ioMu.Unlock() }
func (s *store) foreign(o *store) { s.ioMu.Lock(); o.ioMu.Unlock(); time.Sleep(1) }
var lockHook = func(s *store) { s.ioMu.Lock() }
func (s *store) takeValue() { s.mu.Lock(); take := s.takeIo; take(); s.mu.Unlock() }
func (s *store) noDefault(x int) { s.ioMu.Lock(); switch x { case 1: s.ioMu.Unlock() }; os.Getpid() }
func (s *store) breakHeld(x int) { s.ioMu.Lock(); switch x { case 1: break; default: s.ioMu.Unlock() }; os.Getppid(); s.ioMu.Unlock() }
func (s *store) forCond() { s.ioMu.Lock(); for os.Getuid() < 0 { break }; s.ioMu.Unlock() }
func (s *store) deferred() { s.ioMu.Lock(); defer os.Getgid(); s.ioMu.Unlock() }
func (s *store) returned() int { s.ioMu.Lock(); defer s.ioMu.Unlock(); return os.Geteuid() }
func (s *store) selectSend() { s.ioMu.Lock(); select { case s.done <- os.Getegid(): default: }; s.ioMu.Unlock() }
func (s *store) reenter() { s.ioMu.Lock(); s.ioMu.Lock(); s.ioMu.Unlock() }
func (s *store) switchTag() { s.ioMu.Lock(); switch os.Getpagesize() { case 1: }; s.ioMu.Unlock() }
func (s *store) typeTag() { s.ioMu.Lock(); switch os.Hostname().(type) { }; s.ioMu.Unlock() }
func (s *store) caseExpr(x int) { s.ioMu.Lock(); switch x { case os.Getpid(): }; s.ioMu.Unlock() }
func (s *store) continuePost(x bool) { s.ioMu.Lock(); for i := 0; i < 2; os.Getppid() { if x { continue }; s.ioMu.Unlock() } }
func (s *store) loopRemove(xs []int) { for range xs { s.ioMu.Lock(); os.Remove("a"); s.ioMu.Unlock() } }
func (s *store) debugLog() { s.mu.Lock(); s.log.Debug("x", 1); s.mu.Unlock() }
func (s *store) typed(v any) { switch v.(type) { case int: s.ioMu.Lock(); time.Sleep(1); s.ioMu.Unlock() } }
func (s *store) labeled(xs []int, x bool) {
outer:
	for range 2 {
		s.ioMu.Lock()
		for range xs {
			if x {
				s.ioMu.Unlock()
				continue outer
			}
		}
		time.Sleep(1)
		s.ioMu.Unlock()
	}
}
func (s *store) crossed(p *store) { s.ioMu.Lock(); p.ioMu.Unlock(); time.Sleep(1) }
func (s *store) fall(x int) { switch x { case 1: s.ioMu.Lock(); fallthrough; case 2: os.Getpid() }; s.ioMu.Unlock() }
func (s *store) prebound(xs []int) { cmp := s.compare; s.ioMu.Lock(); slices.SortFunc(xs, cmp); s.ioMu.Unlock() }
func (s *store) iter(yield func(int) bool) { yield(0) }
func (s *store) iterates() { it := s.iter; s.ioMu.Lock(); for range it {}; s.ioMu.Unlock() }
func invoke(fn func() bool) { _ = fn() }
func (s *store) helperCall() { check := s.sealed; s.mu.Lock(); invoke(check); s.mu.Unlock() }
func (s *store) indexCall(fns []func()) { s.mu.Lock(); fns[0](); s.mu.Unlock() }
func (s *store) assertCall(v any) { s.mu.Lock(); v.(func())(); s.mu.Unlock() }
func (s *store) parenCall() { check := s.sealed; s.mu.Lock(); (check)(); s.mu.Unlock() }
func (s *store) ctxDebug() { s.mu.Lock(); s.log.DebugContext(s.ctx, "x"); s.mu.Unlock() }
func (s *store) ctxInfo() { s.mu.Lock(); s.log.InfoContext(s.ctx, "x"); s.mu.Unlock() }
func (s *store) ctxWarn() { s.mu.Lock(); s.log.WarnContext(s.ctx, "x"); s.mu.Unlock() }
func (s *store) ctxError() { s.mu.Lock(); s.log.ErrorContext(s.ctx, "x"); s.mu.Unlock() }
func (s *store) goNamed() { s.ioMu.Lock(); go background(); s.ioMu.Unlock() }
func background() { time.Sleep(1) }
func gbg[T any](x T) { time.Sleep(1) }
func gbg2[A, B any](a A, b B) { time.Sleep(1) }
func (s *store) goGenericPair() { s.ioMu.Lock(); go gbg2[int, int](1, 2); s.ioMu.Unlock() }
func (s *store) sortSliceIo(xs []int, cbs []func(int, int) int) { s.ioMu.Lock(); slices.SortFunc(xs, cbs[0]); s.ioMu.Unlock() }
func (s *store) sortMapMu(xs []int, cbs map[string]func(int, int) int) { s.mu.Lock(); slices.SortFunc(xs, cbs["x"]); s.mu.Unlock() }
func (s *store) sortAssertIo(xs []int, v any) { s.ioMu.Lock(); slices.SortFunc(xs, v.(func(int, int) int)); s.ioMu.Unlock() }
func (s *store) sortStarMu(xs []int, pf *func(int, int) int) { s.mu.Lock(); slices.SortFunc(xs, *pf); s.mu.Unlock() }
func applyMap(xs []int, cbs map[string]func(int, int) int) { slices.SortFunc(xs, cbs["x"]) }
func (s *store) viaApplyMu(cbs map[string]func(int, int) int) { s.mu.Lock(); applyMap(nil, cbs); s.mu.Unlock() }
func (s *store) viaApplyIo(cbs map[string]func(int, int) int) { s.ioMu.Lock(); applyMap(nil, cbs); s.ioMu.Unlock() }
func (s *store) sortInstMu(xs []int) { s.mu.Lock(); slices.SortFunc(xs, ordered[int]); s.mu.Unlock() }
func ordered[T any](a, b T) int { return 0 }
func (s *store) parenIndexCall(fns []func()) { s.mu.Lock(); (fns)[0](); s.mu.Unlock() }
func (s *store) goParen() { s.ioMu.Lock(); go (background)(); s.ioMu.Unlock() }
func (s *store) goParenLiteral() { s.ioMu.Lock(); go (func() { time.Sleep(1) })(); s.ioMu.Unlock() }
func (s *store) goGeneric() { s.ioMu.Lock(); go gbg[int](1); s.ioMu.Unlock() }
func (s *store) parenLiteral() { s.mu.Lock(); (func() { s.n++ })(); s.mu.Unlock() }
func (s *store) peered() { s.ioMu.Lock(); s.peer.ioMu.Unlock(); time.Sleep(1) }
func (s *store) ifaceSortMu(xs []int, k sink) { s.mu.Lock(); slices.SortFunc(xs, k.Cmp); s.mu.Unlock() }
func (s *store) ifaceSortIo(xs []int, k sink) { s.ioMu.Lock(); slices.SortFunc(xs, k.Cmp); s.ioMu.Unlock() }
func sortVia(xs []int, k sink) { slices.SortFunc(xs, k.Cmp) }
func (s *store) viaSortHelper(k sink) { s.mu.Lock(); sortVia(nil, k); s.mu.Unlock() }
func genericBox[F ~func(int, int) int](b callbacks[F]) { slices.SortFunc([]int{1}, b.cmp) }
func (s *store) viaGeneric(b callbacks[func(int, int) int]) { s.mu.Lock(); genericBox(b); s.mu.Unlock() }
func (s *store) convert() { s.mu.Lock(); _ = []byte("x"); s.mu.Unlock() }
func (s *store) viaInterface(k sink) { s.mu.Lock(); k.Put(); s.mu.Unlock() }
func (s *store) viaParenInterface(k sink) { s.mu.Lock(); (k.Put)(); s.mu.Unlock() }
func (s *store) parenAssign() { s.ioMu.Lock(); select { case x := (<-s.done): _ = x; default: }; s.ioMu.Unlock() }
func (s *store) parenSelect() { s.ioMu.Lock(); select { case (<-s.done): default: }; s.ioMu.Unlock() }
`
	parsed := gotoken.NewFileSet()
	file, err := parser.ParseFile(parsed, "fixture.go", fixture, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := declsOf(parsed, []*ast.File{file}, true)
	for name, c := range map[string]struct{ got, want []string }{
		"redlines": {redlines(d), []string{
			"applyMap uses a function value taken from an expression", "breakHeld calls os.Getppid", "caseExpr calls os.Getpid", "cases calls time.Sleep", "closure calls time.Sleep", "compare receives from a channel",
			"continuePost calls os.Getppid", "continued calls time.Sleep", "crossed calls p.ioMu.Unlock", "crossed calls time.Sleep", "deferFirst calls time.Sleep", "deferReceiver calls s.self().ioMu.Unlock",
			"deferred calls os.Getgid", "fall calls os.Getpid", "flush receives from a channel", "forCond calls os.Getuid", "foreign calls o.ioMu.Unlock", "foreign calls time.Sleep",
			"held calls os.Remove", "held calls os.Remove 2 times in one ioMu hold", "held calls s.log.Warn", "ifaceSortIo uses the function value Cmp", "iterates ranges over a function", "iterates uses the function value it", "labeled calls time.Sleep",
			"loopRemove calls os.Remove", "loopRemove calls os.Remove 2 times in one ioMu hold", "noDefault calls os.Getpid", "parks waits in a select",
			"peered calls s.peer.ioMu.Unlock", "peered calls time.Sleep", "pick calls time.Sleep", "prebound uses the function value cmp", "rangeChannel receives from a channel", "receiverCall calls s.self().mu.Lock", "receives receives from a channel",
			"relock calls time.Sleep", "renames calls os.Rename", "renames calls os.Rename 2 times in one ioMu hold", "returned calls os.Geteuid",
			"selectSend calls os.Getegid", "sends sends on a channel", "shadowPanic calls time.Sleep", "sibling calls time.Sleep", "slow calls time.Sleep",
			"sortAssertIo uses a function value taken from an expression", "sortSliceIo uses a function value taken from an expression",
			"stageDay calls os.Stat outside its single ioMu hold", "switchTag calls os.Getpagesize", "typeTag calls os.Hostname", "typed calls time.Sleep",
			"wait calls time.Sleep",
		}},
		"lock rules": {d.lockProblems(), []string{
			"aliased uses ioMu outside a plain lock statement", "assertCall holds mu and reaches a function value it cannot resolve", "conditionalDefer defers an unlock below the top level", "continuePost returns holding ioMu",
			"crossed returns holding ioMu", "crossed uses ioMu outside a plain lock statement", "ctxDebug logs while holding mu", "ctxError logs while holding mu", "ctxInfo logs while holding mu", "ctxWarn logs while holding mu", "debugLog logs while holding mu", "deferReceiver returns holding ioMu", "deferReceiver uses ioMu outside a plain lock statement",
			"deferredLock uses ioMu outside a plain lock statement", "firstCycle holds qmu and reaches ioMu", "foreign returns holding ioMu",
			"foreign uses ioMu outside a plain lock statement", "helperCall holds mu and reaches a function value it cannot resolve",
			"ifaceSortIo holds ioMu and reaches a function value it cannot resolve", "ifaceSortMu holds mu and reaches a function value it cannot resolve",
			"indexCall holds mu and reaches a function value it cannot resolve", "iterates holds ioMu and reaches a function value it cannot resolve", "jumps uses goto", "lockOnly returns holding ioMu", "logsUnderMu logs while holding mu",
			"methodValue uses ioMu outside a plain lock statement", "nested holds mu and reaches qmu", "noDefault returns holding ioMu",
			"package-level code uses ioMu", "parenCall holds mu and reaches a function value it cannot resolve", "parenIndexCall holds mu and reaches a function value it cannot resolve",
			"peered returns holding ioMu", "peered uses ioMu outside a plain lock statement",
			"prebound holds ioMu and reaches a function value it cannot resolve", "receiverCall unlocks mu which is not held", "receiverCall uses mu outside a plain lock statement",
			"reenter holds ioMu and reaches ioMu", "relock returns holding ioMu", "reversed holds mu and reaches ioMu",
			"secondCycle holds mu and reaches ioMu",
			"sortAssertIo holds ioMu and reaches a function value it cannot resolve", "sortMapMu holds mu and reaches a function value it cannot resolve",
			"sortSliceIo holds ioMu and reaches a function value it cannot resolve", "sortStarMu holds mu and reaches a function value it cannot resolve", "takeValue holds mu and reaches a function value it cannot resolve", "takeValue holds mu and reaches ioMu",
			"transitiveLog logs while holding mu", "tryLock unlocks ioMu which is not held", "tryLock uses ioMu outside a plain lock statement",
			"unlockOnly unlocks ioMu which is not held", "viaApplyIo holds ioMu and reaches a function value it cannot resolve",
			"viaApplyMu holds mu and reaches a function value it cannot resolve", "viaCall holds mu and reaches ioMu",
			"viaGeneric holds mu and reaches a function value it cannot resolve", "viaInterface holds mu and reaches a function value it cannot resolve", "viaParenInterface holds mu and reaches a function value it cannot resolve",
			"viaSortHelper holds mu and reaches a function value it cannot resolve",
			"viaValue holds mu and reaches a function value it cannot resolve", "viaValue holds mu and reaches qmu",
		}},
	} {
		slices.Sort(c.got)
		if got := slices.Compact(c.got); !slices.Equal(got, c.want) {
			t.Errorf("%s reported %q, want %q", name, got, c.want)
		}
	}
}

func TestLocksFollowTheChainAndKeepTheirListedUsageSites(t *testing.T) {
	fset, d := productionDecls(t)
	sites := map[string][]string{}
	bad := d.lockProblems()
	for _, fn := range d.funcs {
		file := fset.Position(fn.Pos()).Filename
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if _, mutex, op, ok := lockCall(call); ok && !strings.HasSuffix(op, "Unlock") {
					sites[mutex] = append(sites[mutex], file+" "+fn.Name.Name+" "+op)
				}
			}
			return true
		})
	}
	disk := slices.Clone(sites["diskMu"])
	slices.Sort(disk)
	if want := []string{"maintenance.go compressDay Lock", "maintenance.go deleteDay Lock", "query.go readFull RLock"}; !slices.Equal(disk, want) {
		t.Fatalf("diskMu usage sites %v, want %v", disk, want)
	}
	for _, mutex := range []string{"ioMu", "mu", "qmu"} {
		slices.Sort(sites[mutex])
		t.Logf("%s sites: %s", mutex, strings.Join(slices.Compact(sites[mutex]), "; "))
	}
	ast.Inspect(d.method("activate").Body, func(n ast.Node) bool {
		if x, ok := n.(*ast.SelectorExpr); ok && (x.Sel.Name == "ioMu" || x.Sel.Name == "diskMu") {
			bad = append(bad, "activate references "+x.Sel.Name)
		}
		return true
	})
	reached := map[gotoken.Pos]bool{}
	var visit func(fn *ast.FuncDecl)
	visit = func(fn *ast.FuncDecl) {
		if reached[fn.Name.Pos()] {
			return
		}
		reached[fn.Name.Pos()] = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if x.Sel.Name == "ioMu" || x.Sel.Name == "diskMu" {
					bad = append(bad, fn.Name.Name+" is reachable from the index goroutine and references "+x.Sel.Name)
				}
			case *ast.CallExpr:
				_, decls := d.lookup(x)
				for _, callee := range decls {
					visit(callee)
				}
			case *ast.Ident:
				if decl := d.declOf(x); decl != nil {
					visit(decl)
				}
			}
			return true
		})
	}
	visit(d.method("applyLoop"))
	if len(reached) < 20 {
		t.Fatalf("the index goroutine closure reached only %d functions", len(reached))
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		t.Fatalf("lock rules violated: %v", slices.Compact(bad))
	}
}

func TestEntryIsDerivedAfterReservationAndBeforeTheLock(t *testing.T) {
	_, d := productionDecls(t)
	var order []string
	ast.Inspect(d.method("ObserveRecord").Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if name := last(render(call.Fun)); slices.Contains([]string{"reserveEntry", "deriveDetached", "appendRecord"}, name) {
				order = append(order, name)
			}
		}
		return true
	})
	if want := []string{"reserveEntry", "deriveDetached", "appendRecord"}; !slices.Equal(order, want) {
		t.Fatalf("ObserveRecord call order %v, want %v", order, want)
	}
	for name, want := range map[string][]string{"deriveDetached": {"ObserveRecord", "deriveEntry"}, "deriveEntry": {"scanLine"}, "summarize": {"deriveDetached"}} {
		var callers []string
		for _, fn := range d.funcs {
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && last(render(call.Fun)) == name {
					callers = append(callers, fn.Name.Name)
				}
				return true
			})
		}
		if slices.Sort(callers); !slices.Equal(slices.Compact(callers), want) {
			t.Errorf("%s is called from %v, want %v", name, callers, want)
		}
	}
}

func TestStopRunsItsFourStepsInTheDocumentedOrder(t *testing.T) {
	_, d := productionDecls(t)
	var order []string
	ast.Inspect(d.method("stop").Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			order = append(order, last(render(call.Fun)))
		}
		return true
	})
	if want := []string{"markClosed", "stopMaintenance", "seal", "drain"}; !slices.Equal(order, want) {
		t.Fatalf("stop runs %v, want %v", order, want)
	}
}
