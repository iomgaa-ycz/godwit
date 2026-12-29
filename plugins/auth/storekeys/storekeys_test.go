package storekeys

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const (
	otherID  = "other-keys"
	otherKey = "sk-other-caller"
)

type otherAuth struct{}

func (otherAuth) Authenticate(_ context.Context, env *contract.Envelope) (contract.AuthVerdict, error) {
	for _, k := range env.Keys {
		if string(k.Reveal()) == otherKey {
			return contract.AuthVerdict{Caller: &contract.Caller{KeyID: "lab"}}, nil
		}
	}
	return contract.AuthVerdict{}, nil
}

var otherPlugin = contract.Manifest{ID: otherID, Slots: []string{"auth"}, Apply: func(c contract.Ctx) error {
	undo, err := c.Registry().Auth(otherID, otherAuth{})
	if err == nil {
		c.OnDispose(undo)
	}
	return err //nolint:wrapcheck
}}

var (
	root  = store.AuditActor{UserID: "usr_root", AuthMethod: store.AuthSession}
	inLab = netip.MustParseAddr("192.0.2.7")
)

type liveTags struct{ byAccount map[string][]string }

func (l *liveTags) AccountSourceTags() authapi.AccountSourceTagsSnapshot {
	return authapi.AccountSourceTagsSnapshot{Generation: 1, ByAccount: l.byAccount}
}

type world struct {
	t       *testing.T
	st      *store.Store
	tags    *liveTags
	alice   store.User
	guard   *hook.Guard
	runtime *pluginrt.Runtime
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func newWorld(t *testing.T, entries ...pluginrt.Entry) *world {
	t.Helper()
	w := &world{t: t, st: store.OpenMemory(), tags: &liveTags{byAccount: map[string][]string{"s1": {"standard"}, "s2": {"standard", "eu"}, "v1": {"vip"}}}}
	w.alice = must[store.User](t)(w.st.CreateUser("alice", "test-password-1", store.RoleMember, root, time.Now()))
	for _, name := range []string{"p1", "p2", "p3"} {
		must[store.Project](t)(w.st.CreateProject(name, store.ProjectSettings{}, nil, root, time.Now()))
		if name != "p3" {
			must[store.Membership](t)(w.st.AddMembership(w.alice.ID, name, nil, root, time.Now()))
		}
	}
	must[store.Group](t)(w.st.CreateGroup(store.GroupSettings{
		Name: "standard", SourceAccess: &store.SourceAccess{SourceTags: []string{"standard"}}, ModelAccess: &store.ModelAccess{Models: []string{"model-a", "model-b"}},
	}, []string{w.alice.ID}, root, time.Now()))
	if entries == nil {
		entries = []pluginrt.Entry{{ID: ID}}
	}
	log := slog.New(slog.DiscardHandler)
	w.guard = hook.NewGuard(log)
	var err error
	w.runtime, err = pluginrt.NewWithHost(append(contract.Registered(), otherPlugin), w.guard, log, pluginrt.Host{
		Provides: map[string]any{authapi.AccountSourceTagsService: w.tags, authapi.AdminAuthSnapshotService: w.st},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.runtime.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.runtime.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return w
}

func (w *world) catalog() store.KeyCatalog {
	return store.KeyCatalog{SourceTags: w.tags.byAccount, ModelExists: func(string) bool { return true }}
}

func (w *world) key(parent string, access store.KeyAccess) (string, store.KeyMeta) {
	w.t.Helper()
	var secret string
	var meta store.KeyMeta
	var err error
	if parent == "" {
		secret, meta, err = w.st.CreateKey(w.alice.ID, "k", access, w.catalog(), root, time.Now())
	} else {
		secret, meta, err = w.st.DeriveKey(w.alice.ID, parent, "k", access, w.catalog(), root, time.Now())
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return secret, meta
}

type request struct {
	keys   []string
	peer   netip.Addr
	header http.Header
}

func (w *world) authenticate(r request) (*contract.Caller, hook.Verdict) {
	w.t.Helper()
	set, release := w.runtime.Acquire()
	defer release()
	env := &contract.Envelope{Kind: "k", Header: r.header, PeerIP: r.peer}
	for _, k := range r.keys {
		env.Keys = append(env.Keys, contract.NewCredential([]byte(k)))
	}
	scope := hook.NewCallScope(w.t.Context(), time.Time{})
	defer scope.End()
	return w.guard.Authenticate(scope, set.Auth(), env)
}

func with(secret string, projects ...string) request {
	r := request{keys: []string{secret}, peer: inLab, header: http.Header{}}
	for _, p := range projects {
		r.header.Add(contract.HeaderProject, p)
	}
	return r
}

type outcome struct {
	project, declared, code string
	status                  int
}

func (w *world) want(name string, r request, want outcome) {
	w.t.Helper()
	caller, v := w.authenticate(r)
	got := outcome{declared: v.DeclaredProject}
	if caller != nil {
		got.project = caller.Tags[contract.TagProject]
	}
	if v.Reject != nil {
		got.code, got.status = v.Reject.Code, v.Reject.Status
	}
	if got != want {
		w.t.Errorf("%s: %+v, want %+v", name, got, want)
	}
	if v.Reject != nil && (caller != nil || v.AllowedAccounts != nil || v.AllowedModels != nil) {
		w.t.Errorf("%s: a refusal carries a scope: %+v", name, v)
	}
}

func refusedProject(declared string) outcome {
	return outcome{declared: declared, code: "project_not_allowed", status: http.StatusForbidden}
}

func TestProjectsOfAKey(t *testing.T) {
	w := newWorld(t)
	bound, meta := w.key("", store.KeyAccess{BoundProject: "p1"})
	caller, v := w.authenticate(with(bound))
	if caller == nil || !reflect.DeepEqual(*caller, contract.Caller{KeyID: meta.ID, Tags: map[string]string{contract.TagProject: "p1"}}) {
		t.Fatalf("caller %+v, verdict %+v", caller, v)
	}
	if v.AuthPlugin != ID || v.KeyID != meta.ID || !slices.Equal(v.AllowedAccounts, []string{"s1", "s2"}) || !slices.Equal(v.AllowedModels, []string{"model-a", "model-b"}) {
		t.Fatalf("verdict %+v", v)
	}
	w.want("bound, declared", with(bound, "p1"), outcome{project: "p1"})
	w.want("bound, another", with(bound, "p2"), refusedProject("p2"))
	w.want("bound, declared twice", with(bound, "p1", "p1"), outcome{status: http.StatusBadRequest})
	w.want("bound, declared empty", with(bound, " "), outcome{status: http.StatusBadRequest})

	for mode, nothing := range map[store.KeyNoProject]outcome{
		store.NoProjectAllow:    {},
		store.NoProjectReject:   {code: "project_required", status: http.StatusBadRequest},
		store.NoProjectPersonal: {project: "~alice"},
	} {
		secret, meta := w.key("", store.KeyAccess{Projects: []string{"p1", "p2"}, NoProject: mode})
		name := string(mode)
		w.want(name+", nothing", with(secret), nothing)
		w.want(name+", listed", with(secret, "p2"), outcome{project: "p2"})
		w.want(name+", not listed", with(secret, "p3"), refusedProject("p3"))
		w.want(name+", someone's own", with(secret, "~bob"), refusedProject("~bob"))
		if caller, v := w.authenticate(with(secret, "p3")); caller != nil || v.KeyID != meta.ID {
			t.Errorf("%s: the refusal does not name the key: %+v", name, v)
		}
	}

	own, _ := w.key("", store.KeyAccess{Projects: []string{"~alice"}})
	w.want("own", with(own, "~alice"), outcome{project: "~alice"})
	w.want("own, someone's", with(own, "~bob"), refusedProject("~bob"))

	if err := w.st.RemoveMembership(w.alice.ID, "p1", root, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.want("no longer a member", with(bound), outcome{code: "project_not_allowed", status: http.StatusForbidden})
}

func TestADerivedKeyFollowsItsParent(t *testing.T) {
	w := newWorld(t)
	_, parent := w.key("", store.KeyAccess{Projects: []string{"p1", "p2"}})
	child, meta := w.key(parent.ID, store.KeyAccess{BoundProject: "p2"})
	scope := func(accounts, models []string) {
		t.Helper()
		if caller, v := w.authenticate(with(child)); caller == nil || caller.KeyID != meta.ID || !slices.Equal(v.AllowedAccounts, accounts) || !slices.Equal(v.AllowedModels, models) {
			t.Fatalf("caller %+v with %+v, want accounts %q and models %q", caller, v, accounts, models)
		}
	}
	scope([]string{"s1", "s2"}, []string{"model-a", "model-b"})
	w.tags.byAccount = map[string][]string{"s1": {"vip"}, "s2": {"standard", "eu"}, "v1": {"vip"}}
	scope([]string{"s2"}, []string{"model-a", "model-b"})
	narrow := func(change func(*store.KeyAccess)) {
		t.Helper()
		must[store.KeyMeta](t)(w.st.NarrowKeyAccess(w.alice.ID, parent.ID, change, w.catalog(), root, time.Now()))
	}
	narrow(func(a *store.KeyAccess) { a.ModelAccess = &store.ModelAccess{Models: []string{"model-b"}} })
	scope([]string{"s2"}, []string{"model-b"})
	narrow(func(a *store.KeyAccess) { a.Projects = []string{"p1"} })
	w.want("the project is gone from the parent", with(child), outcome{code: "project_not_allowed", status: http.StatusForbidden})
	must[store.KeyMeta](t)(w.st.DisableKey(w.alice.ID, parent.ID, root, time.Now()))
	w.want("the parent is disabled", with(child), outcome{code: "key_disabled", status: http.StatusUnauthorized})
}

func TestStateOfAKey(t *testing.T) {
	w := newWorld(t)
	soon := time.Now().Add(50 * time.Millisecond)
	short, _ := w.key("", store.KeyAccess{ExpiresAt: &soon})
	time.Sleep(time.Until(soon) + time.Millisecond)
	w.want("expired", with(short), outcome{code: "key_expired", status: http.StatusUnauthorized})

	home, _ := w.key("", store.KeyAccess{AllowedCIDRs: []string{"192.0.2.0/24"}, NoProject: store.NoProjectAllow})
	w.want("inside the network", with(home), outcome{})
	for name, peer := range map[string]netip.Addr{"outside the network": netip.MustParseAddr("198.51.100.1"), "no address": {}} {
		r := with(home)
		r.peer = peer
		w.want(name, r, outcome{code: "address_not_allowed", status: http.StatusForbidden})
	}

	anywhere, _ := w.key("", store.KeyAccess{NoProject: store.NoProjectAllow})
	r := with(anywhere)
	r.peer = netip.Addr{}
	w.want("no networks, no address", r, outcome{})

	must[store.User](t)(w.st.DisableUser(w.alice.ID, root, time.Now()))
	w.want("the owner is disabled", with(anywhere), outcome{code: "key_disabled", status: http.StatusUnauthorized})
	w.want("disabled comes before a malformed project", with(anywhere, "p1", "p2"), outcome{code: "key_disabled", status: http.StatusUnauthorized})
}

func TestOtherKeysFallThroughToTheNextPlugin(t *testing.T) {
	other := pluginrt.Entry{ID: otherID}
	for name, entries := range map[string][]pluginrt.Entry{"store first": {{ID: ID}, other}, "store last": {other, {ID: ID}}} {
		w := newWorld(t, entries...)
		token, _, err := w.st.CreateToken(w.alice.ID, "t", nil, nil, root, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		stored, meta := w.key("", store.KeyAccess{NoProject: store.NoProjectAllow})
		if caller, v := w.authenticate(with(otherKey)); caller == nil || caller.KeyID != "lab" || v.AuthPlugin != otherID || v.AllowedAccounts != nil || v.AllowedModels != nil {
			t.Errorf("%s: the key of the other plugin: %+v %+v", name, caller, v)
		}
		if caller, v := w.authenticate(with(stored)); caller == nil || caller.KeyID != meta.ID || v.AuthPlugin != ID {
			t.Errorf("%s: the stored key: %+v %+v", name, caller, v)
		}
		for _, unknown := range []string{token, "gwk_", store.KeyPrefix + strings.Repeat("a", 43), "", "sk-unknown"} {
			if caller, v := w.authenticate(with(unknown)); caller != nil || v.Reject == nil || v.Reject.Status != http.StatusUnauthorized || v.AuthPlugin != "" || v.KeyID != "" {
				t.Errorf("%s: an unknown key: %+v %+v", name, caller, v)
			}
		}
		if caller, _ := w.authenticate(request{}); caller != nil {
			t.Errorf("%s: no key was accepted", name)
		}
	}
}

func TestListKeysTellsWhatAuthenticates(t *testing.T) {
	w := newWorld(t)
	_, bound := w.key("", store.KeyAccess{BoundProject: "p1"})
	_, open := w.key("", store.KeyAccess{Projects: []string{"p1", "~alice"}, NoProject: store.NoProjectPersonal})
	_, gone := w.key("", store.KeyAccess{})
	must[store.KeyMeta](t)(w.st.DisableKey(w.alice.ID, gone.ID, root, time.Now()))
	set, release := w.runtime.Acquire()
	defer release()
	v, _ := set.Service(authapi.StoredKeysService)
	infos, err := v.(authapi.KeyLister).ListKeys(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]authapi.KeyInfo{}
	for _, info := range infos {
		got[info.ID] = info
	}
	if len(got) != 2 || !slices.Equal(got[bound.ID].Projects, []string{"p1"}) || !slices.Equal(got[open.ID].Projects, []string{"p1", "~alice"}) || got[open.ID].NoProject != "personal" {
		t.Fatalf("keys %+v", infos)
	}
}

func TestConfigTakesNothing(t *testing.T) {
	for _, ok := range []string{``, `null`, `{}`, ` {} `} {
		if err := checkConfig([]byte(ok)); err != nil {
			t.Errorf("config %q: %v", ok, err)
		}
	}
	for _, bad := range []string{`{"keys":[]}`, `[]`, `{} {}`, `1`} {
		if err := checkConfig([]byte(bad)); err == nil {
			t.Errorf("config %q taken", bad)
		}
	}
}
