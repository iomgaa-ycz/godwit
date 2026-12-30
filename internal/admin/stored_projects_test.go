package admin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

var teamActor = store.AuditActor{UserID: "usr_root", AuthMethod: store.AuthSession}

func teamStore(t *testing.T) (*store.Store, store.User) {
	t.Helper()
	s := store.OpenMemory()
	u, err := s.CreateUser("alice", "test-password-1", store.RoleMember, teamActor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return s, u
}

func whole(n int) *int { return &n }

func TestStoredProjectsBecomeEngineProjects(t *testing.T) {
	s, alice := teamStore(t)
	if _, err := s.CreateProject("shared", store.ProjectSettings{Policy: "p", Deadline: "90s", Models: []string{"m"}, Accounts: []string{"a"}, MaxConcurrency: whole(3), QueueLimit: whole(0), QueueWaitS: whole(20)}, nil, teamActor, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject("~alice", store.ProjectSettings{MaxConcurrency: whole(1)}, teamActor, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DisableUser(alice.ID, teamActor, time.Now()); err != nil {
		t.Fatal(err)
	}
	deadline := 90 * time.Second
	want := map[string]engine.Project{
		"shared": {
			Policy: "p", Deadline: &deadline, Models: []string{"m"}, Accounts: []string{"a"},
			Limits:  admission.Limits{MaxConcurrency: 3, QueueWait: 20 * time.Second},
			Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true, QueueWait: true},
		},
		"~alice": {Limits: admission.Limits{MaxConcurrency: 1}, Written: engine.LimitFields{MaxConcurrency: true}},
	}
	if got := StoredProjects(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("projects %+v, want %+v", got, want)
	}
}

func TestCheckKeyIDsFindsStaticKeysNamedLikeStoredOnes(t *testing.T) {
	s, alice := teamStore(t)
	_, active, err := s.CreateKey(alice.ID, "k", store.KeyAccess{}, store.KeyCatalog{}, teamActor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, archived, err := s.CreateKey(alice.ID, "k", store.KeyAccess{}, store.KeyCatalog{}, teamActor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DisableKey(alice.ID, archived.ID, teamActor, time.Now()); err != nil {
		t.Fatal(err)
	}
	set := func(t *testing.T, service any) *pluginrt.Set {
		t.Helper()
		log := slog.New(slog.DiscardHandler)
		rt, err := pluginrt.New([]contract.Manifest{{ID: "keys", Slots: []string{}, Provides: []string{authapi.ServiceName}, Apply: func(c contract.Ctx) error {
			return c.Provide(authapi.ServiceName, service)
		}}}, hook.NewGuard(log), log, authapi.ServiceName)
		if err != nil {
			t.Fatal(err)
		}
		entries := []pluginrt.Entry{{ID: "keys", Config: json.RawMessage(`{}`)}}
		if service == nil {
			entries = nil
		}
		if err := rt.Reconcile(entries); err != nil {
			t.Fatal(err)
		}
		got, release := rt.Acquire()
		t.Cleanup(func() {
			release()
			if err := rt.Stop(context.Background()); err != nil {
				t.Error(err)
			}
		})
		return got
	}
	check := CheckKeyIDs(t.Context(), s)
	for name, service := range map[string]any{"no static keys": nil, "not a lister": 1, "free names": fakeKeys{infos: []authapi.KeyInfo{{ID: "lab"}}}} {
		if err := check(set(t, service)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	taken := []string{active.ID, archived.ID}
	slices.Sort(taken)
	err = check(set(t, fakeKeys{infos: []authapi.KeyInfo{{ID: taken[1]}, {ID: "lab"}, {ID: taken[0]}}}))
	if conflict := (*engine.ConflictError)(nil); !errors.As(err, &conflict) || conflict.Reason != reasonKeyConflict || !slices.Equal(conflict.Names, taken) {
		t.Fatalf("two taken names: %v", err)
	}
	if err := check(set(t, fakeKeys{err: errFixtureRead})); err == nil {
		t.Fatal("a list that cannot be read passed")
	}
}

type fakeRuntime struct {
	configured string
	refuse     error
	live       map[string]engine.Project
}

func (r *fakeRuntime) ConfiguresProject(name string) bool { return name == r.configured }

func (r *fakeRuntime) ChangeStoredProject(name string, project *engine.Project, commit func() error) error {
	if r.refuse != nil {
		return r.refuse
	}
	if err := commit(); err != nil {
		return err
	}
	if project == nil {
		delete(r.live, name)
	} else {
		r.live[name] = *project
	}
	return nil
}

func TestProjectWriterSavesAndAppliesTogether(t *testing.T) {
	s, _ := teamStore(t)
	rt := &fakeRuntime{configured: "eval", live: map[string]engine.Project{}}
	w := ProjectWriter{Identities: s, Runtime: rt}
	now := time.Now()
	if p, err := w.Create("team", store.ProjectSettings{Policy: "p"}, teamActor, now); err != nil || p.Name != "team" || rt.live["team"].Policy != "p" {
		t.Fatalf("create %+v %v, live %+v", p, err, rt.live)
	}
	if _, err := w.Update("team", store.ProjectSettings{Policy: "q"}, teamActor, now); err != nil || rt.live["team"].Policy != "q" {
		t.Fatalf("update %v, live %+v", err, rt.live)
	}
	for _, name := range []string{"team", "eval"} {
		if _, err := w.Create(name, store.ProjectSettings{}, teamActor, now); !errors.Is(err, store.ErrNameConflict) {
			t.Errorf("create %s again: %v", name, err)
		}
	}
	if _, err := w.Update("absent", store.ProjectSettings{}, teamActor, now); !errors.Is(err, store.ErrProjectNotFound) {
		t.Errorf("update of no project: %v", err)
	}
	rt.refuse = &engine.ConflictError{Reason: engine.ReasonProjectConflict, Names: []string{"other"}}
	if _, err := w.Create("other", store.ProjectSettings{}, teamActor, now); !errors.Is(err, store.ErrNameConflict) {
		t.Errorf("a name the file took: %v", err)
	}
	rt.refuse = errors.New("policy is not defined")
	if _, err := w.Update("team", store.ProjectSettings{Policy: "nope"}, teamActor, now); !errors.Is(err, store.ErrInvalidProject) || !errors.Is(err, rt.refuse) {
		t.Errorf("a refused change: %v", err)
	}
	if p, ok := s.GetProject("team"); !ok || p.Policy != "q" {
		t.Fatalf("the refused change was saved: %+v", p)
	}
	rt.refuse = nil
	if err := w.Delete("team", teamActor, now); err != nil {
		t.Fatal(err)
	}
	if _, stays := rt.live["team"]; stays || !errors.Is(w.Delete("team", teamActor, now), store.ErrProjectNotFound) {
		t.Fatal("the project was not deleted once")
	}
}
