package statickeys

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const (
	keyA = "sk-test-a1"
	keyB = "sk-test-b1"
)

type fakeCtx struct {
	contract.Ctx
	cfg      json.RawMessage
	reg      *fakeRegistry
	disposed []func()
	provided map[string]any
}

func (c *fakeCtx) ID() string                  { return ID }
func (c *fakeCtx) Config() json.RawMessage     { return c.cfg }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(f func())          { c.disposed = append(c.disposed, f) }

func (c *fakeCtx) Provide(name string, v any) error {
	if c.provided == nil {
		c.provided = map[string]any{}
	}
	c.provided[name] = v
	return nil
}

type fakeRegistry struct {
	contract.Registry
	id   string
	auth contract.Auth
}

func (r *fakeRegistry) Auth(id string, a contract.Auth) (contract.Undo, error) {
	r.id, r.auth = id, a
	return func() {}, nil
}

func applyConfig(t *testing.T, cfg string) (*fakeCtx, error) {
	t.Helper()
	c := &fakeCtx{cfg: json.RawMessage(cfg), reg: &fakeRegistry{}}
	return c, apply(c)
}

func TestApplyRejectsBadConfig(t *testing.T) {
	cases := map[string]string{
		"empty keys":    `{"keys": []}`,
		"no keys field": `{}`,
		"null config":   `null`,
		"no config":     ``,
		"duplicate id":  `{"keys": [{"id": "a", "key": "` + keyA + `"}, {"id": "a", "key": "` + keyB + `"}]}`,
		"duplicate key": `{"keys": [{"id": "a", "key": "` + keyA + `"}, {"id": "b", "key": "` + keyA + `"}]}`,
		"unknown field": `{"keys": [{"id": "a", "key": "` + keyA + `", "name": "x"}]}`,
		"unknown top":   `{"keys": [{"id": "a", "key": "` + keyA + `"}], "extra": 1}`,
		"missing id":    `{"keys": [{"key": "` + keyA + `"}]}`,
		"missing key":   `{"keys": [{"id": "a"}]}`,
		"empty key":     `{"keys": [{"id": "a", "key": ""}]}`,

		"key with a leading space":    `{"keys": [{"id": "a", "key": " ` + keyA + `"}]}`,
		"key with a trailing space":   `{"keys": [{"id": "a", "key": "` + keyA + ` "}]}`,
		"key with a trailing newline": `{"keys": [{"id": "a", "key": "` + keyA + `\n"}]}`,
		"key with a leading tab":      `{"keys": [{"id": "a", "key": "\t` + keyA + `"}]}`,
		"key of white space only":     `{"keys": [{"id": "a", "key": "   "}]}`,
		"key as number":               `{"keys": [{"id": "a", "key": 98765432123}]}`,
		"trailing data":               `{"keys": [{"id": "a", "key": "` + keyA + `"}]} {}`,
		"syntax error":                `{"keys": [{"id": "a", "key": "` + keyA + `"`,
		"keys not a array":            `{"keys": "` + keyA + `"}`,

		"tags as the old list":     `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": ["proj-x"]}]}`,
		"tag value not a string":   `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": {"n": 1}}]}`,
		"tag key with a space":     `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": {"a b": "x"}}]}`,
		"tag key empty":            `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": {"": "x"}}]}`,
		"tag value too long":       `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": {"k": "` + strings.Repeat("x", 513) + `"}}]}`,
		"too many tags":            `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": ` + tagsJSON(51) + `}]}`,
		"project as a tag":         `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": {"` + contract.TagProject + `": "p1"}}]}`,
		"project as a tag, listed": `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": {"` + contract.TagProject + `": "p1"}, "projects": ["p1"]}]}`,

		"50 tags and a project":  `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": ` + tagsJSON(50) + `, "projects": ["p1"]}]}`,
		"empty project":          `{"keys": [{"id": "a", "key": "` + keyA + `", "projects": [""]}]}`,
		"project with spaces":    `{"keys": [{"id": "a", "key": "` + keyA + `", "projects": [" p1"]}]}`,
		"project listed twice":   `{"keys": [{"id": "a", "key": "` + keyA + `", "projects": ["p1", "p1"]}]}`,
		"project value too long": `{"keys": [{"id": "a", "key": "` + keyA + `", "projects": ["` + strings.Repeat("x", 513) + `"]}]}`,
		"projects not a list":    `{"keys": [{"id": "a", "key": "` + keyA + `", "projects": "p1"}]}`,
		"direct_key not a bool":  `{"keys": [{"id": "a", "key": "` + keyA + `", "direct_key": "yes"}]}`,
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			c, err := applyConfig(t, cfg)
			if err == nil {
				t.Fatal("Apply returned nil, want an error")
			}
			for _, k := range []string{keyA, keyB, "98765432123"} {
				if strings.Contains(err.Error(), k) {
					t.Fatalf("error holds a key: %s", strings.ReplaceAll(err.Error(), k, "<key>"))
				}
			}
			if c.reg.auth != nil {
				t.Fatal("Apply registered an auth part despite failing")
			}
		})
	}
}

const keyAsField = "sk-test-field"

var (
	knownTopFields   = []string{"keys", "no_project"}
	knownEntryFields = []string{"id", "key", "tenant", "group", "tags", "projects", "direct_key", "no_project"}
)

func TestApplyUnknownFieldIsNotNamed(t *testing.T) {
	notNamed := []string{"an unknown field", "name is not shown", strings.Join(knownTopFields, ", "), strings.Join(knownEntryFields, ", ")}

	typeError := []string{"keys.0.key"}
	cases := []struct {
		name  string
		cfg   string
		wants []string
	}{
		{"in an entry", `{"keys":[{"id":"a","key":"k","` + keyAsField + `":""}]}`, notNamed},
		{"at the top", `{"keys":[{"id":"a","key":"k"}],"` + keyAsField + `":1}`, notNamed},
		{"type error", `{"keys":[{"id":"a","key":1}]}`, typeError},
		{"unknown field before a type error", `{"keys":[{"id":"a","` + keyAsField + `":"","key":1}]}`, typeError},
		{"unknown field after a type error", `{"keys":[{"id":"a","key":1,"` + keyAsField + `":""}]}`, typeError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := applyConfig(t, tc.cfg)
			if err == nil {
				t.Fatal("Apply returned nil, want an error")
			}
			msg := err.Error()
			if strings.Contains(msg, keyAsField) {
				t.Errorf("error names the unknown field: %s", msg)
			}
			for _, w := range tc.wants {
				if !strings.Contains(msg, w) {
					t.Errorf("error %q lacks %q", msg, w)
				}
			}
		})
	}
}

func TestKnownFieldsMatchTheStructs(t *testing.T) {
	names := func(v any) []string {
		rt := reflect.TypeOf(v)
		out := make([]string, 0, rt.NumField())
		for i := range rt.NumField() {
			out = append(out, rt.Field(i).Tag.Get("json"))
		}
		return out
	}
	if got := names(config{}); !reflect.DeepEqual(got, knownTopFields) {
		t.Errorf("config fields = %q, want %q", got, knownTopFields)
	}
	if got := names(entry{}); !reflect.DeepEqual(got, knownEntryFields) {
		t.Errorf("entry fields = %q, want %q", got, knownEntryFields)
	}
}

func tagsJSON(n int) string {
	m := make(map[string]string, n)
	for i := range n {
		m["t"+strconv.Itoa(i)] = "v"
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

const goodConfig = `{"keys": [
	{"id": "lab-a", "key": "` + keyA + `", "tenant": "lab", "group": "default", "tags": {"team": "x", "tier": "y"},
	 "projects": ["p1", "p2"]},
	{"id": "lab-b", "key": "` + keyB + `"}
]}`

func authFrom(t *testing.T) contract.Auth {
	t.Helper()
	c, err := applyConfig(t, goodConfig)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if c.reg.id != ID || c.reg.auth == nil {
		t.Fatalf("registered %q %v, want %q and a part", c.reg.id, c.reg.auth, ID)
	}
	if len(c.disposed) != 1 {
		t.Fatalf("OnDispose called %d times, want 1", len(c.disposed))
	}
	return c.reg.auth
}

func verdict(t *testing.T, a contract.Auth, h http.Header, keys ...string) contract.AuthVerdict {
	t.Helper()
	env := &contract.Envelope{Kind: "k", Header: h}
	for _, k := range keys {
		env.Keys = append(env.Keys, contract.NewCredential([]byte(k)))
	}
	v, err := a.Authenticate(context.Background(), env)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	return v
}

func authenticate(t *testing.T, a contract.Auth, key string) contract.AuthVerdict {
	t.Helper()
	var keys []string
	if key != "" {
		keys = append(keys, key)
	}
	v := verdict(t, a, nil, keys...)
	if v.Reject != nil {
		t.Fatalf("Authenticate refused (%d %s) a request that names no project", v.Reject.Status, v.Reject.Message)
	}
	return v
}

func header(project ...string) http.Header {
	h := http.Header{}
	for _, p := range project {
		h.Add(contract.HeaderProject, p)
	}
	return h
}

func TestAuthenticateKnownKey(t *testing.T) {
	a := authFrom(t)
	want := map[string]contract.Caller{
		keyA: {Tenant: "lab", KeyID: "lab-a", Group: "default", Tags: map[string]string{"team": "x", "tier": "y"}},
		keyB: {KeyID: "lab-b"},
	}
	for key, w := range want {
		v := authenticate(t, a, key)
		if v.Caller == nil {
			t.Fatalf("key of %s not known", w.KeyID)
		}
		if !reflect.DeepEqual(*v.Caller, w) {
			t.Fatalf("caller %+v, want %+v", *v.Caller, w)
		}
	}

	v := authenticate(t, a, keyA)
	v.Caller.Tags["team"] = "changed"
	if got := authenticate(t, a, keyA).Caller.Tags["team"]; got != "x" {
		t.Fatalf("tags after a caller changed its copy: %q, want x", got)
	}
}

func TestAuthenticateUnknownKey(t *testing.T) {
	a := authFrom(t)
	for name, key := range map[string]string{
		"unknown": "sk-test-c1",
		"prefix":  keyA[:len(keyA)-1],
		"longer":  keyA + "a",
		"none":    "",
	} {
		v := authenticate(t, a, key)
		if v.Caller != nil {
			t.Fatalf("%s: known as %s", name, v.Caller.KeyID)
		}
	}
	v, err := a.Authenticate(context.Background(), nil)
	if err != nil || v.Caller != nil || v.Reject != nil {
		t.Fatalf("nil envelope: %+v, %v; want does not know", v, err)
	}
}

func TestRegistered(t *testing.T) {
	for _, m := range contract.Registered() {
		if m.ID != ID {
			continue
		}
		if !slices.Equal(m.Slots, []string{"auth"}) || !m.Builtin || !slices.Equal(m.Provides, []string{authapi.ServiceName}) {
			t.Errorf("manifest = slots %v, builtin %v, provides %v", m.Slots, m.Builtin, m.Provides)
		}
		return
	}
	t.Fatalf("%s not registered", ID)
}

func TestCompareHasNoEarlyExit(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "statickeys.go", nil, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	method := func(name string) *ast.FuncDecl {
		for _, d := range f.Decls {
			if d, ok := d.(*ast.FuncDecl); ok && d.Name.Name == name && d.Recv != nil {
				return d
			}
		}
		t.Fatalf("method %s not found", name)
		return nil
	}

	noExit := func(body ast.Node) {
		ast.Inspect(body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ReturnStmt:
				t.Errorf("return inside the loop at %s", fset.Position(n.Pos()))
			case *ast.BranchStmt:
				t.Errorf("%s inside the loop at %s", n.Tok, fset.Position(n.Pos()))
			case *ast.FuncLit:
				t.Errorf("function literal inside the loop at %s", fset.Position(n.Pos()))
			case *ast.CallExpr:
				if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "panic" {
					t.Errorf("panic inside the loop at %s", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}

	onlyLoop := func(fn *ast.FuncDecl, field string) *ast.RangeStmt {
		var loops []ast.Node
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n.(type) {
			case *ast.RangeStmt, *ast.ForStmt:
				loops = append(loops, n)
			}
			return true
		})
		if len(loops) != 1 {
			t.Fatalf("%s has %d loops, want 1", fn.Name.Name, len(loops))
		}
		loop, ok := loops[0].(*ast.RangeStmt)
		if !ok {
			t.Fatalf("the loop of %s is not a range loop", fn.Name.Name)
		}
		if sel, ok := loop.X.(*ast.SelectorExpr); !ok || sel.Sel.Name != field {
			t.Fatalf("the loop of %s does not range over .%s", fn.Name.Name, field)
		}
		return loop
	}
	calls := func(loop *ast.RangeStmt, pkgOrRecv, name string) int {
		n := 0
		ast.Inspect(loop.Body, func(x ast.Node) bool {
			if c, ok := x.(*ast.CallExpr); ok {
				if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == pkgOrRecv {
						n++
					}
				}
			}
			return true
		})
		return n
	}

	find := onlyLoop(method("find"), "keys")
	noExit(find.Body)
	if n := calls(find, "subtle", "ConstantTimeCompare"); n != 1 {
		t.Fatalf("subtle.ConstantTimeCompare called %d times in the loop, want 1", n)
	}

	var first *ast.RangeStmt
	ast.Inspect(method("Authenticate").Body, func(n ast.Node) bool {
		if r, ok := n.(*ast.RangeStmt); ok && first == nil {
			first = r
		}
		return true
	})
	if first == nil {
		t.Fatal("Authenticate has no loop")
	}
	if sel, ok := first.X.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Keys" {
		t.Fatal("the first loop of Authenticate does not range over env.Keys")
	}
	noExit(first.Body)
	if n := calls(first, "a", "find"); n != 1 {
		t.Fatalf("a.find called %d times in the loop over env.Keys, want 1", n)
	}
}

func TestAuthenticateSeveralKeys(t *testing.T) {
	a := authFrom(t)
	cases := []struct {
		name string
		keys []string
		want string
	}{
		{"unknown first, known after", []string{"tok-1", keyB}, "lab-b"},
		{"known first, unknown after", []string{keyA, "tok-1"}, "lab-a"},
		{"unknown, known, unknown", []string{"tok-1", keyA, "tok-2"}, "lab-a"},
		{"two known: the first", []string{keyB, keyA}, "lab-b"},
		{"two known, the other way", []string{keyA, keyB}, "lab-a"},
		{"only unknown", []string{"tok-1", "tok-2"}, ""},
		{"none", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := verdict(t, a, nil, c.keys...)
			if v.Reject != nil {
				t.Fatalf("refused: %+v", v.Reject)
			}
			if c.want == "" {
				if v.Caller != nil {
					t.Fatalf("known as %s, want does not know", v.Caller.KeyID)
				}
				return
			}
			if v.Caller == nil || v.Caller.KeyID != c.want {
				t.Fatalf("caller %+v, want key %s", v.Caller, c.want)
			}
		})
	}
}

const projectConfig = `{"keys": [
	{"id": "a", "key": "` + keyA + `", "tags": {"team": "x"}, "projects": ["p1", "p2"]},
	{"id": "b", "key": "` + keyB + `", "tags": {"team": "y"}},
	{"id": "c", "key": "tok-c", "projects": ["p3"], "direct_key": true},
	{"id": "d", "key": "tok-d", "projects": ["p1"]}
]}`

func projectAuth(t *testing.T) contract.Auth {
	t.Helper()
	c, err := applyConfig(t, projectConfig)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return c.reg.auth
}

func TestAuthenticateProject(t *testing.T) {
	a := projectAuth(t)

	v := verdict(t, a, header("p1"), keyA)
	if v.Reject != nil || v.Caller == nil {
		t.Fatalf("p1 for key a: %+v", v)
	}
	if want := map[string]string{"team": "x", contract.TagProject: "p1"}; !reflect.DeepEqual(v.Caller.Tags, want) {
		t.Errorf("tags %v, want %v", v.Caller.Tags, want)
	}
	if err := contract.ValidateTags(v.Caller.Tags); err != nil {
		t.Errorf("the tags are not valid: %v", err)
	}

	if v := verdict(t, a, header("  p2 "), keyA); v.Caller == nil || v.Caller.Tags[contract.TagProject] != "p2" {
		t.Errorf("p2 with spaces: %+v", v)
	}

	if v := verdict(t, a, header("p1"), "tok-d"); v.Caller == nil || !reflect.DeepEqual(v.Caller.Tags, map[string]string{contract.TagProject: "p1"}) {
		t.Errorf("key d: %+v", v)
	}

	v = verdict(t, a, nil, keyA)
	if _, has := v.Caller.Tags[contract.TagProject]; has || v.Reject != nil {
		t.Errorf("no header: %+v", v)
	}
	v = verdict(t, a, http.Header{}, "tok-d")
	if v.Caller == nil || v.Caller.Tags != nil {
		t.Errorf("no header, key d: %+v", v.Caller)
	}

	for name, c := range map[string]struct {
		key     string
		project string
	}{
		"a project of another key": {keyA, "p3"},
		"the next key's project":   {"tok-d", "p2"},
		"a key with no projects":   {keyB, "p1"},
		"the case is not folded":   {keyA, "P1"},
	} {
		v := verdict(t, a, header(c.project), c.key)
		if v.Caller != nil || v.Reject == nil {
			t.Errorf("%s: %+v", name, v)
			continue
		}
		r := v.Reject
		if r.Status != http.StatusForbidden || r.Type != "permission_error" || r.Code != "project_not_allowed" {
			t.Errorf("%s: refusal %d %q %q", name, r.Status, r.Type, r.Code)
		}
		if r.Validate() != nil {
			t.Errorf("%s: %v", name, r.Validate())
		}
	}

	if v := verdict(t, a, header("evil-name"), keyA); v.Reject == nil || strings.Contains(v.Reject.Message, "evil-name") {
		t.Errorf("refusal %+v echoes the value", v.Reject)
	}

	for _, h := range []http.Header{header("p1"), header(""), header("p1", "p2")} {
		if v := verdict(t, a, h, "tok-1"); v.Caller != nil || v.Reject != nil {
			t.Errorf("unknown key with %v: %+v", h, v)
		}
	}
}

func TestAuthenticateProjectMalformed(t *testing.T) {
	a := projectAuth(t)
	for name, h := range map[string]http.Header{
		"empty":               header(""),
		"white only":          header("   "),
		"twice":               header("p1", "p2"),
		"twice, one the same": header("p1", "p1"),
	} {
		v := verdict(t, a, h, keyA)
		if v.Caller != nil || v.Reject == nil || v.Reject.Status != http.StatusBadRequest {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

func TestAuthenticateRefusalIsNotOutvoted(t *testing.T) {
	a := projectAuth(t)
	for name, keys := range map[string][]string{"a then c": {keyA, "tok-c"}, "c then a": {"tok-c", keyA}} {
		v := verdict(t, a, header("p1"), keys...)
		if v.Caller != nil || v.Reject == nil || v.Reject.Status != http.StatusForbidden {
			t.Errorf("%s: %+v", name, v)
		}
	}
	if v := verdict(t, a, header("p1"), keyA); v.Caller == nil || v.Reject != nil {
		t.Errorf("key a alone: %+v", v)
	}

	v := verdict(t, a, header("p1"), "tok-d", keyA)
	if v.Caller == nil || v.Caller.KeyID != "d" {
		t.Errorf("both allowed: %+v", v)
	}
}

func TestAuthenticateDirectKey(t *testing.T) {
	a := projectAuth(t)
	for key, want := range map[string]bool{keyA: false, keyB: false, "tok-c": true, "tok-d": false} {
		if v := authenticate(t, a, key); v.Caller == nil || v.Caller.DirectKey != want {
			t.Errorf("key %s: %+v, want DirectKey %v", key[:5], v.Caller, want)
		}
	}

	if v := authenticate(t, a, keyA); v.Caller.DirectKey {
		t.Error("DirectKey leaked to another key")
	}
}

func TestAuthenticateProjectConcurrent(t *testing.T) {
	c, err := applyConfig(t, projectConfig)
	if err != nil {
		t.Fatal(err)
	}
	a := c.reg.auth
	configured := c.reg.auth.(*auth).keys[0].caller.Tags
	before := maps.Clone(configured)

	const goroutines, rounds = 16, 200
	var wg sync.WaitGroup
	errs := make(chan string, goroutines)
	for g := range goroutines {
		wg.Go(func() {
			project := []string{"p1", "p2"}[g%2]
			for range rounds {
				env := &contract.Envelope{
					Keys:   []contract.Credential{contract.NewCredential([]byte(keyA))},
					Header: header(project),
				}
				v, err := a.Authenticate(context.Background(), env)
				if err != nil || v.Caller == nil {
					errs <- fmt.Sprintf("goroutine %d: %+v, %v", g, v, err)
					return
				}
				if v.Caller.Tags[contract.TagProject] != project || v.Caller.Tags["team"] != "x" || len(v.Caller.Tags) != 2 {
					errs <- fmt.Sprintf("goroutine %d asked for %s and got tags %v", g, project, v.Caller.Tags)
					return
				}

				v.Caller.Tags["scribble"] = project
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if !reflect.DeepEqual(configured, before) {
		t.Errorf("the configured tags changed: %v, were %v", configured, before)
	}
}

func TestApplyAcceptsFiftyTags(t *testing.T) {
	cfg := `{"keys": [{"id": "a", "key": "` + keyA + `", "tags": ` + tagsJSON(50) + `}]}`
	c, err := applyConfig(t, cfg)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if v := authenticate(t, c.reg.auth, keyA); v.Caller == nil || len(v.Caller.Tags) != 50 {
		t.Errorf("caller %+v", v.Caller)
	}
}

func TestApplyKeyWithWhiteSpaceNamesTheEntry(t *testing.T) {
	_, err := applyConfig(t, `{"keys": [{"id": "ok", "key": "`+keyB+`"}, {"id": "pasted", "key": " `+keyA+`\n"}]}`)
	if err == nil {
		t.Fatal("Apply returned nil")
	}
	if strings.Contains(err.Error(), strings.TrimSpace(keyA)) {
		t.Errorf("the error holds the key: %s", strings.ReplaceAll(err.Error(), keyA, "<key>"))
	}
	for _, want := range []string{"keys[1]", `"pasted"`, "white space"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not say %q", err, want)
		}
	}
}

func TestApplyProjectErrorsHoldNoKey(t *testing.T) {
	_, err := applyConfig(t, `{"keys": [{"id": "a", "key": "`+keyA+`", "tags": {"`+contract.TagProject+`": "p1"}}]}`)
	if err == nil {
		t.Fatal("Apply returned nil")
	}
	if strings.Contains(err.Error(), keyA) {
		t.Error("the error holds the key")
	}
	if !strings.Contains(err.Error(), contract.TagProject) {
		t.Errorf("the error does not name the tag: %v", err)
	}
}

func TestRejectedProjectRecordIdentity(t *testing.T) {
	a, err := parse(json.RawMessage(`{"keys":[{"id":"first-id","key":"fake-first","projects":["allowed"]},{"id":"second-id","key":"fake-second","projects":["denied"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		headers      []string
		project, key string
	}{
		{[]string{" denied "}, "denied", "first-id"},
		{[]string{""}, "", "second-id"},
		{[]string{"denied", "allowed"}, "", "second-id"},
	} {
		verdict, err := a.Authenticate(t.Context(), &contract.Envelope{Keys: []contract.Credential{contract.NewCredential([]byte("fake-second")), contract.NewCredential([]byte("fake-first"))}, Header: http.Header{contract.HeaderProject: tc.headers}})
		if err != nil || verdict.Reject == nil || verdict.Caller != nil || verdict.DeclaredProject != tc.project || verdict.KeyID != tc.key {
			t.Fatalf("verdict %+v %v", verdict, err)
		}
	}
}

const listConfig = `{"keys": [
	{"id": "zeta", "key": "` + keyA + `", "projects": ["p2", "p1"]},
	{"id": "alpha", "key": "` + keyB + `", "direct_key": true},
	{"id": "mid", "key": "fake-key-c", "projects": ["only"]}
]}`

func providedLister(t *testing.T, cfg string) authapi.KeyLister {
	t.Helper()
	c, err := applyConfig(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	lister, ok := c.provided[authapi.ServiceName].(authapi.KeyLister)
	if !ok {
		t.Fatalf("the service %s is %T, want an authapi.KeyLister", authapi.ServiceName, c.provided[authapi.ServiceName])
	}
	return lister
}

func TestListKeysReportsEntriesInConfiguredOrder(t *testing.T) {
	got, err := providedLister(t, listConfig).ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []authapi.KeyInfo{
		{ID: "zeta", Projects: []string{"p1", "p2"}, NoProject: "allow"},
		{ID: "alpha", Projects: []string{}, DirectKey: true, NoProject: "allow"},
		{ID: "mid", Projects: []string{"only"}, NoProject: "allow"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListKeys = %+v, want %+v", got, want)
	}
}

func TestListKeysGivesAnEmptyProjectListNotNil(t *testing.T) {
	lister := providedLister(t, `{"keys": [{"id": "only", "key": "`+keyA+`"}]}`)
	got, err := lister.ListKeys(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "only" || got[0].Projects == nil || len(got[0].Projects) != 0 {
		t.Errorf("ListKeys = %+v, %v; want one entry with an empty, non-nil Projects", got, err)
	}
}

func TestListKeysReturnsIndependentCopies(t *testing.T) {
	lister := providedLister(t, listConfig)
	first, err := lister.ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first[0].Projects[0] = "changed"
	first[0].ID = "changed"
	first[1].DirectKey = false
	first[2].Projects = append(first[2].Projects[:0], "changed")
	second, err := lister.ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []authapi.KeyInfo{
		{ID: "zeta", Projects: []string{"p1", "p2"}, NoProject: "allow"},
		{ID: "alpha", Projects: []string{}, DirectKey: true, NoProject: "allow"},
		{ID: "mid", Projects: []string{"only"}, NoProject: "allow"},
	}
	if !reflect.DeepEqual(second, want) {
		t.Errorf("ListKeys after the caller edited the first answer = %+v, want %+v", second, want)
	}
}

func TestKeyInfoHasNoKeyValue(t *testing.T) {
	typ := reflect.TypeFor[authapi.KeyInfo]()
	var names []string
	for i := range typ.NumField() {
		names = append(names, typ.Field(i).Name)
	}
	if !slices.Equal(names, []string{"ID", "Projects", "DirectKey", "NoProject"}) {
		t.Fatalf("KeyInfo fields = %v", names)
	}
	got, err := providedLister(t, listConfig).ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("%+v %#v", got, got)
	for _, secret := range []string{keyA, keyB, "fake-key-c"} {
		if strings.Contains(text, secret) {
			t.Errorf("the key list contains a key value: %s", text)
		}
	}
}

func TestServiceReachesTheRuntimeAndNeedsProvides(t *testing.T) {
	var m contract.Manifest
	for _, r := range contract.Registered() {
		if r.ID == ID {
			m = r
		}
	}
	log := slog.New(slog.DiscardHandler)
	entries := []pluginrt.Entry{{ID: ID, Config: json.RawMessage(listConfig)}}

	rt, err := pluginrt.New([]contract.Manifest{m}, hook.NewGuard(log), log, authapi.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile(entries); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	set, release := rt.Acquire()
	v, ok := set.Service(authapi.ServiceName)
	by, _ := set.ServiceProvider(authapi.ServiceName)
	release()
	if _, isLister := v.(authapi.KeyLister); !ok || !isLister || by != ID {
		t.Errorf("service = %T (found %v) from %q, want a KeyLister from %s", v, ok, by, ID)
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Error(err)
	}

	m.Provides = nil
	rt, err = pluginrt.New([]contract.Manifest{m}, hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile(entries); err == nil && rt.CheckActive(entries) == nil {
		t.Error("static-keys applied although its manifest does not list the service")
	}
	var st pluginrt.Status
	for _, x := range rt.Statuses() {
		if x.ID == ID {
			st = x
		}
	}
	if st.State != contract.PluginFailed || !strings.Contains(st.Why, authapi.ServiceName) {
		t.Errorf("status = %v %q, want failed and naming %s", st.State, st.Why, authapi.ServiceName)
	}
	failed, relFailed := rt.Acquire()
	if n := len(failed.Auth()); n != 0 {
		t.Errorf("%d auth parts are live after the failed apply", n)
	}
	relFailed()
	if err := rt.Stop(context.Background()); err != nil {
		t.Error(err)
	}
}

const (
	fakeKeyOne = "fake-key-one"
	fakeKeyTwo = "fake-key-two"
	fakeKeyNew = "fake-key-unknown"
)

func oneKeyConfig(projects string) string {
	return `{"keys": [{"id": "ent-a", "key": "` + fakeKeyOne + `", "projects": ` + projects + `}]}`
}

func TestApplyRejectsReservedProjects(t *testing.T) {
	const whiteSpaceRule = "is empty or has white space around it"
	cases := []struct {
		name     string
		projects string
		want     []string
		hidden   []string
	}{
		{"none", `["none"]`, []string{"projects[0]", "reserved"}, []string{"none"}},
		{"none second", `["p1", "none"]`, []string{"projects[1]", "reserved"}, []string{"none"}},
		{"tilde alone", `["~"]`, []string{"projects[0]", "reserved"}, nil},
		{"tilde prefix", `["~x"]`, []string{"projects[0]", "reserved"}, []string{"~x"}},
		{"tilde then none", `["~none"]`, []string{"projects[0]", "reserved"}, []string{"~none", "none"}},
		{"tilde second", `["p1", "~team"]`, []string{"projects[1]", "reserved"}, []string{"~team"}},
		{"leading space before tilde", `[" ~x"]`, []string{whiteSpaceRule}, []string{"reserved"}},
		{"trailing space after tilde name", `["~x "]`, []string{whiteSpaceRule}, []string{"reserved"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := applyConfig(t, oneKeyConfig(tc.projects))
			if err == nil {
				t.Fatal("Apply returned nil, want an error")
			}
			if c.reg.auth != nil {
				t.Fatal("Apply registered an auth part despite failing")
			}
			msg := err.Error()
			for _, want := range append([]string{"keys[0]", `id "ent-a"`}, tc.want...) {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q lacks %q", msg, want)
				}
			}
			for _, hidden := range append([]string{fakeKeyOne}, tc.hidden...) {
				if strings.Contains(msg, hidden) {
					t.Errorf("error %q holds %q", msg, hidden)
				}
			}
		})
	}
}

func TestApplyAcceptsNearReservedProjects(t *testing.T) {
	for _, p := range []string{"None", "NONE", "none-x", "nonexistent", "x~", "a~b"} {
		t.Run(p, func(t *testing.T) {
			c, err := applyConfig(t, oneKeyConfig(`["`+p+`"]`))
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			v := verdict(t, c.reg.auth, header(p), fakeKeyOne)
			if v.Reject != nil || v.Caller == nil || v.Caller.Tags[contract.TagProject] != p {
				t.Errorf("project %q: %+v", p, v)
			}
		})
	}
	c, err := applyConfig(t, oneKeyConfig(`["p1", "p2"]`))
	if err != nil || c.reg.auth == nil {
		t.Fatalf("Apply: %v", err)
	}

	for _, bad := range []string{"none", "~x"} {
		t.Run("second entry "+bad, func(t *testing.T) {
			cfg := `{"keys": [{"id": "ent-a", "key": "` + fakeKeyOne + `", "projects": ["p1"]}, {"id": "ent-b", "key": "` + fakeKeyTwo + `", "projects": ["p2", "` + bad + `"]}]}`
			c, err := applyConfig(t, cfg)
			if err == nil || !strings.Contains(err.Error(), "keys[1]") {
				t.Fatalf("Apply = %v, want an error naming keys[1]", err)
			}
			if c.reg.auth != nil {
				t.Fatal("the entries before the bad one were registered")
			}
		})
	}
}

const reservedConfig = `{"keys": [
	{"id": "ent-a", "key": "` + fakeKeyOne + `", "projects": ["allowed"]},
	{"id": "ent-b", "key": "` + fakeKeyTwo + `", "projects": ["other"]}
]}`

func reservedAuth(t *testing.T) contract.Auth {
	t.Helper()
	c, err := applyConfig(t, reservedConfig)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return c.reg.auth
}

func wantRefusal(t *testing.T, v contract.AuthVerdict, declared, keyID string) {
	t.Helper()
	r := v.Reject
	if r == nil || v.Caller != nil {
		t.Fatalf("verdict %+v, want a refusal and no caller", v)
	}
	if r.Status != http.StatusForbidden || r.Type != "permission_error" || r.Code != "project_not_allowed" {
		t.Errorf("refusal %d %q %q", r.Status, r.Type, r.Code)
	}
	if v.DeclaredProject != declared || v.KeyID != keyID {
		t.Errorf("declared %q key %q, want %q and %q", v.DeclaredProject, v.KeyID, declared, keyID)
	}
}

func TestAuthenticateReservedDeclarations(t *testing.T) {
	a := reservedAuth(t)
	for _, tc := range []struct {
		name     string
		header   string
		declared string
	}{
		{"none", "none", ""},
		{"none with spaces", "  none ", ""},
		{"none with tabs", "\tnone\t", ""},
		{"none with a no-break space", " none", ""},
		{"tilde alone", "~", "~"},
		{"tilde prefix", "~x", "~x"},
		{"tilde then none", "~none", "~none"},
		{"tilde with spaces", " ~x ", "~x"},
		{"ordinary refused", "denied", "denied"},
		{"None", "None", "None"},
		{"NONE", "NONE", "NONE"},
		{"none-x", "none-x", "none-x"},
		{"tilde at the end", "x~", "x~"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := verdict(t, a, header(tc.header), fakeKeyOne)
			wantRefusal(t, v, tc.declared, "ent-a")
			if v.Reject.Validate() != nil {
				t.Errorf("refusal: %v", v.Reject.Validate())
			}
			if trimmed := strings.TrimSpace(tc.header); strings.Contains(v.Reject.Message, trimmed) {
				t.Errorf("message %q echoes the header", v.Reject.Message)
			}
		})
	}

	v := verdict(t, a, header("allowed"), fakeKeyOne)
	if v.Reject != nil || v.Caller == nil || v.Caller.Tags[contract.TagProject] != "allowed" || v.DeclaredProject != "" {
		t.Errorf("allowed project: %+v", v)
	}
	v = verdict(t, a, nil, fakeKeyOne)
	if v.Reject != nil || v.Caller == nil || v.DeclaredProject != "" {
		t.Errorf("no header: %+v", v)
	}
	if _, has := v.Caller.Tags[contract.TagProject]; has {
		t.Errorf("no header gave the tag: %v", v.Caller.Tags)
	}
}

func TestAuthenticateUnrecognizedKeyGivesNothing(t *testing.T) {
	a := reservedAuth(t)
	for name, h := range map[string]http.Header{
		"none":    header("none"),
		"tilde":   header("~x"),
		"denied":  header("denied"),
		"absent":  nil,
		"allowed": header("allowed"),
	} {
		t.Run(name, func(t *testing.T) {
			v := verdict(t, a, h, fakeKeyNew)
			if v.Caller != nil || v.Reject != nil || v.DeclaredProject != "" || v.KeyID != "" {
				t.Errorf("verdict %+v, want nothing", v)
			}
		})
	}
	for name, keys := range map[string][]string{
		"unknown then known": {fakeKeyNew, fakeKeyOne},
		"known then unknown": {fakeKeyOne, fakeKeyNew},
	} {
		t.Run(name, func(t *testing.T) {
			wantRefusal(t, verdict(t, a, header("none"), keys...), "", "ent-a")
			wantRefusal(t, verdict(t, a, header("denied"), keys...), "denied", "ent-a")
			if v := verdict(t, a, header("allowed"), keys...); v.Caller == nil || v.Caller.KeyID != "ent-a" {
				t.Errorf("allowed: %+v", v)
			}
		})
	}
}

func TestAuthenticateMalformedProjectKeepsKeyID(t *testing.T) {
	a := reservedAuth(t)
	for name, h := range map[string]http.Header{
		"empty":              header(""),
		"white space only":   header("   "),
		"none twice":         header("none", "none"),
		"two tilde names":    header("~a", "~b"),
		"none and a project": header("none", "allowed"),
	} {
		t.Run(name, func(t *testing.T) {
			v := verdict(t, a, h, fakeKeyOne)
			if v.Caller != nil || v.Reject == nil || v.Reject.Status != http.StatusBadRequest {
				t.Fatalf("verdict %+v, want a 400", v)
			}
			if v.DeclaredProject != "" || v.KeyID != "ent-a" {
				t.Errorf("declared %q key %q, want an empty declaration and ent-a", v.DeclaredProject, v.KeyID)
			}
		})
	}
}

func TestAuthenticateSeveralKeysOrdinaryProject(t *testing.T) {
	a, err := parse(json.RawMessage(`{"keys": [
		{"id": "ent-a", "key": "` + fakeKeyOne + `", "projects": ["p1"]},
		{"id": "ent-b", "key": "` + fakeKeyTwo + `"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, keys := range map[string][]string{
		"refusing-key-second": {fakeKeyOne, fakeKeyTwo},
		"refusing-key-first":  {fakeKeyTwo, fakeKeyOne},
	} {
		t.Run(name, func(t *testing.T) {
			wantRefusal(t, verdict(t, a, header("p1"), keys...), "p1", "ent-b")
		})
	}
}

func TestAuthenticateSeveralKeysReservedProject(t *testing.T) {
	a := reservedAuth(t)
	for _, tc := range []struct {
		header   string
		declared string
	}{{"none", ""}, {"~x", "~x"}} {
		for name, keys := range map[string][]string{
			"a then b": {fakeKeyOne, fakeKeyTwo},
			"b then a": {fakeKeyTwo, fakeKeyOne},
		} {
			t.Run(tc.header+" "+name, func(t *testing.T) {
				want := map[string]string{fakeKeyOne: "ent-a", fakeKeyTwo: "ent-b"}[keys[0]]
				wantRefusal(t, verdict(t, a, header(tc.header), keys...), tc.declared, want)
			})
		}
	}
}

func TestManagementTokensAreNeverCallerKeys(t *testing.T) {
	const token = "gwa_management-token-value"
	_, err := applyConfig(t, `{"keys": [{"id": "ok", "key": "`+keyA+`"}, {"id": "bad", "key": "`+token+`"}]}`)
	if err == nil || !strings.Contains(err.Error(), `keys[1] (id "bad")`) || !strings.Contains(err.Error(), "reserved for management API tokens") || strings.Contains(err.Error(), "management-token-value") {
		t.Fatalf("error %v", err)
	}
	a := &auth{keys: []known{{key: []byte(token), caller: contract.Caller{KeyID: "bad"}}, {key: []byte(keyA), caller: contract.Caller{KeyID: "ok"}}}}
	if v := verdict(t, a, nil, token); v.Caller != nil || v.Reject != nil || v.KeyID != "" {
		t.Fatalf("a management token authenticated a model call: %+v", v)
	}
	if v := verdict(t, a, nil, token, keyA); v.Caller == nil || v.Caller.KeyID != "ok" {
		t.Fatalf("a management token beside a caller key: %+v", v)
	}
	if v := verdict(t, a, nil, "gwk_model-call-key"); v.Caller != nil {
		t.Fatalf("an unknown call key authenticated: %+v", v)
	}
}
