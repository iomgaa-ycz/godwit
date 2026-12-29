package chat_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/plugins/auth/storekeys"
	"github.com/iomgaa-ycz/godwit/plugins/policy/online"
	"github.com/iomgaa-ycz/godwit/plugins/strategy/weighted"
)

const (
	cheapModel = "team-cheap"
	vipModel   = "team-vip"
)

var teamRoot = store.AuditActor{UserID: "usr_root", AuthMethod: store.AuthSession}

type team struct {
	*world
	st          *store.Store
	boss, alice store.User
	group       store.Group
	up          *upstream
}

func ok[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func teamAccount(u *upstream, id, tag string, models ...string) account.Account {
	a := account1(id, u.base(), "up-"+id)
	a.Models, a.SourceTags = append([]string{model}, models...), []string{tag}
	return a
}

func newTeam(t *testing.T, u *upstream, change func(*options)) *team {
	t.Helper()
	x := &team{st: store.OpenMemory(), up: u}
	x.boss = ok[store.User](t)(x.st.CreateUser("boss", "test-password-1", store.RoleAdmin, teamRoot, time.Now()))
	x.alice = ok[store.User](t)(x.st.CreateUser("alice", "test-password-1", store.RoleMember, teamRoot, time.Now()))
	for _, name := range []string{"p1", "p2"} {
		ok[store.Project](t)(x.st.CreateProject(name, store.ProjectSettings{}, nil, teamRoot, time.Now()))
		ok[store.Membership](t)(x.st.AddMembership(x.alice.ID, name, nil, teamRoot, time.Now()))
	}
	x.group = ok[store.Group](t)(x.st.CreateGroup(store.GroupSettings{
		Name: "standard", SourceAccess: &store.SourceAccess{SourceTags: []string{"standard"}}, ModelAccess: &store.ModelAccess{Models: []string{model, cheapModel}},
	}, []string{x.alice.ID}, teamRoot, time.Now()))
	o := options{
		stored: x.st, enabled: []string{storekeys.ID, weighted.ID, online.ID},
		accounts: []account.Account{
			teamAccount(u, "s1", "standard", cheapModel), teamAccount(u, "s2", "standard", cheapModel),
			teamAccount(u, "v1", "vip", vipModel), teamAccount(u, "v2", "vip", vipModel),
		},
		eng: engine.Options{Models: map[string]engine.ModelPolicy{model: {Strategy: weighted.ID, Affinity: engine.AffinityOff}}},
	}
	if change != nil {
		change(&o)
	}
	var err error
	if o.eng, err = o.eng.WithStoredProjects(admin.StoredProjects(x.st)); err != nil {
		t.Fatal(err)
	}
	x.world = newWorld(t, o)
	return x
}

func (x *team) key(owner store.User, access store.KeyAccess) (string, store.KeyMeta) {
	x.t.Helper()
	secret, meta, err := x.st.CreateKey(owner.ID, "k", access, store.KeyCatalog{SourceTags: x.acct.SourceTags().ByAccount}, teamRoot, time.Now())
	if err != nil {
		x.t.Fatal(err)
	}
	return secret, meta
}

func (x *team) ask(key, name, project string) reply {
	x.t.Helper()
	return x.callHeaders(strings.Replace(request(false, ""), model, name, 1), reservedHeaders(key, project))
}

func (x *team) sources(key string, calls int) []string {
	x.t.Helper()
	from := x.up.count()
	for range calls {
		if r := x.ask(key, model, ""); r.status != http.StatusOK {
			x.t.Fatalf("status %d %s", r.status, r.body)
		}
	}
	out := make([]string, 0, calls)
	for i := from; i < x.up.count(); i++ {
		out = append(out, strings.TrimPrefix(x.up.key(i), "up-"))
	}
	return out
}

func (x *team) wantRefused(what string, r reply, status int, code string) {
	x.t.Helper()
	if got := gjson.GetBytes(r.body, "error.code").Str; r.status != status || got != code {
		x.t.Fatalf("%s: %d %s, want %d %s", what, r.status, r.body, status, code)
	}
}

func (x *team) listed(key string) []string {
	x.t.Helper()
	r := x.get("/v1/models", reservedHeaders(key, ""))
	if r.status != http.StatusOK {
		x.t.Fatalf("list %d %s", r.status, r.body)
	}
	var out []string
	for _, m := range gjson.GetBytes(r.body, "data.#.id").Array() {
		out = append(out, m.Str)
	}
	slices.Sort(out)
	return out
}

func each(names []string) map[string]int {
	out := map[string]int{}
	for _, n := range names {
		out[n]++
	}
	return out
}

func TestTeamSourcesSplitAdminsFromMembers(t *testing.T) {
	x := newTeam(t, okUpstream(t), nil)
	boss, _ := x.key(x.boss, store.KeyAccess{NoProject: store.NoProjectAllow})
	alice, _ := x.key(x.alice, store.KeyAccess{NoProject: store.NoProjectAllow})
	if got := each(x.sources(boss, 8)); len(got) != 4 || got["s1"] != 2 || got["s2"] != 2 || got["v1"] != 2 || got["v2"] != 2 {
		t.Fatalf("the administrator reached %v, want every source twice", got)
	}
	if got := x.listed(boss); !slices.Equal(got, []string{model, cheapModel, vipModel}) {
		t.Fatalf("the administrator sees %v", got)
	}
	if got := x.listed(alice); !slices.Equal(got, []string{model, cheapModel}) {
		t.Fatalf("the member sees %v", got)
	}
	for name, status := range map[string]int{model: http.StatusOK, cheapModel: http.StatusOK, vipModel: http.StatusNotFound} {
		if r := x.get("/v1/models/"+name, reservedHeaders(alice, "")); r.status != status {
			t.Fatalf("GET /v1/models/%s: %d %s, want %d", name, r.status, r.body, status)
		}
	}
	if r := x.get("/v1/models/"+vipModel, reservedHeaders(boss, "")); r.status != http.StatusOK {
		t.Fatalf("the administrator reads %s: %d %s", vipModel, r.status, r.body)
	}
	x.wantRefused("a model outside the group", x.ask(alice, vipModel, ""), http.StatusForbidden, "model_not_allowed")

	first := x.sources(alice, 1)[0]
	other := map[string]string{"s1": "s2", "s2": "s1"}[first]
	want := first
	for i := range 6 {
		x.sources(boss, 1+i%3)
		want = map[string]string{first: other, other: first}[want]
		if got := x.sources(alice, 1)[0]; got != want {
			t.Fatalf("call %d of the member went to %s, want %s: the calls of the administrator moved its round", i+2, got, want)
		}
	}
	pools := map[string]map[string]bool{}
	for _, c := range x.m.snapshot().calls {
		if pools[c.Caller.KeyID] == nil {
			pools[c.Caller.KeyID] = map[string]bool{}
		}
		pools[c.Caller.KeyID][c.Pool] = true
	}
	if len(pools) != 2 {
		t.Fatalf("pools %v", pools)
	}
	seen := map[string]bool{}
	for id, p := range pools {
		if len(p) != 1 {
			t.Fatalf("key %s used the pools %v, want one", id, p)
		}
		for name := range p {
			seen[name] = true
		}
	}
	if len(seen) != 2 {
		t.Fatalf("both keys share the pool %v", seen)
	}
}

func TestTeamFallbackStaysInsideTheScope(t *testing.T) {
	sample := string(readSample(t, "glm_nonstream.json"))
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer up-s") {
			jsonReply(w, http.StatusServiceUnavailable, `{"error":{"message":"unavailable"}}`)
			return
		}
		jsonReply(w, http.StatusOK, sample)
	})
	x := newTeam(t, u, func(o *options) {
		o.eng.Models = map[string]engine.ModelPolicy{cheapModel: {Policy: online.ID, Fallback: []string{vipModel}}}
	})
	boss, _ := x.key(x.boss, store.KeyAccess{NoProject: store.NoProjectAllow})
	alice, _ := x.key(x.alice, store.KeyAccess{NoProject: store.NoProjectAllow})
	vipCalls := func() (n int) {
		for i := range u.count() {
			if strings.HasPrefix(u.key(i), "up-v") {
				n++
			}
		}
		return n
	}
	refused := func(what string) {
		t.Helper()
		if r := x.ask(alice, cheapModel, ""); r.status == http.StatusOK || vipCalls() != 0 {
			t.Fatalf("%s: %d %s with %d calls to a vip source", what, r.status, r.body, vipCalls())
		}
	}
	refused("the fallback model is outside the group")
	ok[store.User](t)(x.st.SetUserOverrides(x.alice.ID, store.UserOverrides{ExtraModels: &store.ModelAccess{Models: []string{vipModel}}}, teamRoot, time.Now()))
	refused("the fallback model has no source in the group")
	if r := x.ask(boss, cheapModel, ""); r.status != http.StatusOK || r.header.Get("X-Godwit-Model") != vipModel || vipCalls() != 1 {
		t.Fatalf("the administrator: %d %s", r.status, r.body)
	}
	ok[store.User](t)(x.st.SetUserOverrides(x.alice.ID, store.UserOverrides{
		ExtraModels: &store.ModelAccess{Models: []string{vipModel}}, ExtraSources: &store.SourceAccess{Accounts: []string{"v2"}},
	}, teamRoot, time.Now()))
	if r := x.ask(alice, cheapModel, ""); r.status != http.StatusOK || u.key(u.count()-1) != "up-v2" {
		t.Fatalf("with one extra source: %d %s", r.status, r.body)
	}
}

func TestTeamSourceTagsApplyWithoutANewGeneration(t *testing.T) {
	u := okUpstream(t)
	x := newTeam(t, u, nil)
	alice, _ := x.key(x.alice, store.KeyAccess{NoProject: store.NoProjectAllow})
	generations := func() map[string]uint64 {
		out := map[string]uint64{}
		for _, q := range x.acct.QuotaAccounts() {
			out[q.Account.ID] = q.Generation
		}
		return out
	}
	before, tagsBefore := generations(), x.acct.SourceTags().Generation
	if got := each(x.sources(alice, 4)); got["s1"] != 2 || got["s2"] != 2 {
		t.Fatalf("sources %v", got)
	}
	for _, a := range []account.Account{teamAccount(u, "s1", "vip", cheapModel), teamAccount(u, "v1", "standard", vipModel)} {
		if err := x.eng.Reload(context.Background(), engine.PutAccount(a)); err != nil {
			t.Fatal(err)
		}
	}
	if got := each(x.sources(alice, 4)); got["s2"] != 2 || got["v1"] != 2 {
		t.Fatalf("sources after the change of tags %v", got)
	}
	after := generations()
	for id, gen := range before {
		if after[id] != gen {
			t.Fatalf("account %s went from generation %d to %d", id, gen, after[id])
		}
	}
	if x.acct.SourceTags().Generation <= tagsBefore {
		t.Fatal("the snapshot of the tags has no new generation")
	}
}

func TestTeamKeysDecideTheProject(t *testing.T) {
	x := newTeam(t, okUpstream(t), nil)
	bound, boundMeta := x.key(x.alice, store.KeyAccess{BoundProject: "p1"})
	personal, personalMeta := x.key(x.alice, store.KeyAccess{Projects: []string{"p1", "p2"}, NoProject: store.NoProjectPersonal})
	strict, strictMeta := x.key(x.alice, store.KeyAccess{Projects: []string{"p1", "~alice"}, NoProject: store.NoProjectReject})
	open, openMeta := x.key(x.alice, store.KeyAccess{Projects: []string{"p1"}, NoProject: store.NoProjectAllow})
	token, _, err := x.st.CreateToken(x.alice.ID, "t", nil, nil, teamRoot, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		what, key, project       string
		status                   int
		code                     string
		keyID, billed, attempted string
	}
	cases := []want{
		{"bound, no header", bound, "", 200, "", boundMeta.ID, "p1", ""},
		{"bound, the same project", bound, "p1", 200, "", boundMeta.ID, "p1", ""},
		{"bound, another project", bound, "p2", 403, "project_not_allowed", boundMeta.ID, "", "p2"},
		{"personal, no header", personal, "", 200, "", personalMeta.ID, "~alice", ""},
		{"personal, a project", personal, "p2", 200, "", personalMeta.ID, "p2", ""},
		{"personal, someone's own", personal, "~boss", 403, "project_not_allowed", personalMeta.ID, "", "~boss"},
		{"strict, no header", strict, "", 400, "project_required", strictMeta.ID, "", ""},
		{"strict, own", strict, "~alice", 200, "", strictMeta.ID, "~alice", ""},
		{"strict, someone's own", strict, "~boss", 403, "project_not_allowed", strictMeta.ID, "", "~boss"},
		{"open, no header", open, "", 200, "", openMeta.ID, "", ""},
		{"a management token", token, "", 401, "", "", "", ""},
		{"an unknown key", store.KeyPrefix + strings.Repeat("a", 43), "p1", 401, "", "", "", ""},
		{"a static key", callerKey, "", 200, "", "lab-a", "", ""},
	}
	upstreamCalls := 0
	for _, tc := range cases {
		r := x.ask(tc.key, model, tc.project)
		if got := gjson.GetBytes(r.body, "error.code").Str; r.status != tc.status || tc.code != "" && got != tc.code {
			t.Fatalf("%s: %d %s, want %d %s", tc.what, r.status, r.body, tc.status, tc.code)
		}
		if tc.status == http.StatusOK {
			upstreamCalls++
		}
		if x.up.count() != upstreamCalls {
			t.Fatalf("%s: %d upstream requests, want %d", tc.what, x.up.count(), upstreamCalls)
		}
	}
	for _, sent := range x.up.heads {
		for name := range sent {
			if strings.EqualFold(name, contract.HeaderProject) {
				t.Fatal("the project reached the upstream")
			}
		}
	}
	logs := x.logs.String()
	for _, secret := range []string{bound, personal, strict, open, token} {
		if strings.Contains(logs, secret) {
			t.Fatal("a key is in the log")
		}
	}
	ends := callEnds(x.world)
	if len(ends) != len(cases) {
		t.Fatalf("%d call end records, want %d", len(ends), len(cases))
	}
	for i, tc := range cases {
		if c := ends[i].Call; c.KeyID != tc.keyID || c.Project != tc.billed || c.DeclaredProject != tc.attempted {
			t.Errorf("%s: key %q project %q declared %q, want %q, %q and %q", tc.what, c.KeyID, c.Project, c.DeclaredProject, tc.keyID, tc.billed, tc.attempted)
		}
	}
}

func TestTeamProjectSettingsApplyToTheKeysOfTheProject(t *testing.T) {
	x := newTeam(t, okUpstream(t), nil)
	alice, _ := x.key(x.alice, store.KeyAccess{BoundProject: "p1"})
	w := admin.ProjectWriter{Identities: x.st, Runtime: x.eng}
	if got := each(x.sources(alice, 4)); len(got) != 2 {
		t.Fatalf("sources %v", got)
	}
	if _, err := w.Update("p1", store.ProjectSettings{Models: []string{cheapModel}}, teamRoot, time.Now()); err != nil {
		t.Fatal(err)
	}
	x.wantRefused("a model outside the project", x.ask(alice, model, ""), http.StatusForbidden, "model_not_allowed")
	if got := x.listed(alice); !slices.Equal(got, []string{cheapModel}) {
		t.Fatalf("listed %v", got)
	}
	if _, err := w.Update("p1", store.ProjectSettings{Accounts: []string{"s2", "v1"}}, teamRoot, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := each(x.sources(alice, 4)); got["s2"] != 4 {
		t.Fatalf("sources %v, want only what both the project and the group allow", got)
	}
	if _, err := w.Update("p1", store.ProjectSettings{Policy: "nope"}, teamRoot, time.Now()); err == nil {
		t.Fatal("an undefined policy was accepted")
	}
	if got := each(x.sources(alice, 2)); got["s2"] != 2 {
		t.Fatalf("sources after the refused change %v", got)
	}
}

func TestTeamKeysStopWithTheConfiguredProject(t *testing.T) {
	var before options
	x := newTeam(t, okUpstream(t), func(o *options) {
		o.eng.Projects = map[string]engine.Project{"cfg": {Models: []string{cheapModel}, Accounts: []string{"s2"}}}
		o.eng.ProjectNames = []string{"cfg"}
		before = *o
	})
	ok[store.Membership](t)(x.st.AddMembership(x.alice.ID, "cfg", x.eng.ConfiguresProject, teamRoot, time.Now()))
	key := func(access store.KeyAccess) (string, error) {
		secret, _, err := x.st.CreateKey(x.alice.ID, "k", access, store.KeyCatalog{SourceTags: x.acct.SourceTags().ByAccount, ConfiguresProject: x.eng.ConfiguresProject}, teamRoot, time.Now())
		return secret, err //nolint:wrapcheck
	}
	bound := ok[string](t)(key(store.KeyAccess{BoundProject: "cfg"}))
	listed := ok[string](t)(key(store.KeyAccess{Projects: []string{"cfg", "p1"}}))
	refused := func(stage string) {
		t.Helper()
		from := x.up.count()
		for _, secret := range []string{bound, listed} {
			for _, name := range []string{model, cheapModel} {
				x.wantRefused(stage, x.ask(secret, name, "cfg"), http.StatusForbidden, "project_not_allowed")
			}
		}
		x.wantRefused(stage, x.ask(bound, cheapModel, ""), http.StatusForbidden, "project_not_allowed")
		if x.up.count() != from {
			t.Fatalf("%s: a refused call reached the upstream", stage)
		}
		if _, err := key(store.KeyAccess{BoundProject: "cfg"}); !errors.Is(err, store.ErrInvalidScope) {
			t.Fatalf("%s: a new key: %v", stage, err)
		}
		if r := x.ask(listed, model, "p1"); r.status != http.StatusOK {
			t.Fatalf("%s: the other project: %d %s", stage, r.status, r.body)
		}
	}
	for _, secret := range []string{bound, listed} {
		if r := x.ask(secret, cheapModel, "cfg"); r.status != http.StatusOK {
			t.Fatalf("status %d %s", r.status, r.body)
		}
		x.wantRefused("a model outside the project", x.ask(secret, model, "cfg"), http.StatusForbidden, "model_not_allowed")
	}

	before.eng.Projects, before.eng.ProjectNames = nil, nil
	if err := codexReload(t, x.world, before); err != nil {
		t.Fatal(err)
	}
	refused("removed from the configuration")

	w := admin.ProjectWriter{Identities: x.st, Runtime: x.eng}
	ok[store.Project](t)(w.Create("cfg", store.ProjectSettings{Accounts: []string{"s1"}}, teamRoot, time.Now()))
	if members := x.st.ListProjectMemberships("cfg"); len(members) != 0 {
		t.Fatalf("the new project has members %+v", members)
	}
	refused("created in the store")
	ok[store.Membership](t)(x.st.AddMembership(x.alice.ID, "cfg", x.eng.ConfiguresProject, teamRoot, time.Now()))
	if got := each(x.sources(bound, 3)); got["s1"] != 3 {
		t.Fatalf("sources %v after a new grant", got)
	}
}
