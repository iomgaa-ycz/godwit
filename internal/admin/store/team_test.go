package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	testNow = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	byRoot  = AuditActor{UserID: "usr_root", AuthMethod: AuthSession}
)

func ptr[T any](v T) *T { return &v }

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func seedUser(t *testing.T, s *Store, name string, role Role) User {
	t.Helper()
	u := User{ID: "usr_" + name, Username: name, Role: role, Status: UserActive, PasswordHash: "x", AuthEpoch: 1, CreatedAt: testNow, UpdatedAt: testNow}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.commitLocked(auditEvent{At: testNow, Op: "create_user", Actor: byRoot, User: &u}, false); err != nil {
		t.Fatal(err)
	}
	return u
}

func openTeam(t *testing.T, dir string) (s *Store, admin, member User) {
	t.Helper()
	s = OpenMemory()
	if dir != "" {
		s = must[*Store](t)(Open(dir))
	}
	return s, seedUser(t, s, "root", RoleAdmin), seedUser(t, s, "alice", RoleMember)
}

func TestUserOverridesAndRoleChange(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, admin, alice := openTeam(t, dir)
	for _, o := range []UserOverrides{{ExtraSources: &SourceAccess{}}, {ExtraModels: modelAccess("model-a")}} {
		if _, err := s.SetUserOverrides(admin.ID, o, byRoot, testNow); !errors.Is(err, ErrExtraAccessForbidden) {
			t.Fatalf("extra access on an admin: %v", err)
		}
	}
	must[User](t)(s.SetUserOverrides(admin.ID, UserOverrides{RestrictSources: &SourceAccess{All: true}, RestrictModels: &ModelAccess{All: true}}, byRoot, testNow))
	if _, err := s.SetUserOverrides(alice.ID, UserOverrides{RestrictSources: tagAccess("Bad")}, byRoot, testNow); !errors.Is(err, ErrInvalidSourceAccess) {
		t.Fatalf("invalid override: %v", err)
	}
	if _, err := s.SetUserOverrides("usr_none", UserOverrides{}, byRoot, testNow); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	restrict, restrictModels := tagAccess("standard"), modelAccess("model-a", "model-b")
	set := must[User](t)(s.SetUserOverrides(alice.ID, UserOverrides{
		ExtraSources: tagAccess("standard", "vip"), ExtraModels: modelAccess("model-a"), RestrictSources: restrict, RestrictModels: restrictModels,
	}, byRoot, testNow))
	set.ExtraSources.SourceTags[0] = "changed-by-caller"
	if u, _ := s.UserByID(alice.ID); u.ExtraSources.SourceTags[0] != "standard" || u.AuthEpoch != alice.AuthEpoch {
		t.Fatalf("stored user %+v", u)
	}

	seq := s.seq
	up := must[User](t)(s.SetUserRole(alice.ID, RoleAdmin, byRoot, testNow))
	if s.seq != seq+1 {
		t.Fatalf("the upgrade took %d events", s.seq-seq)
	}
	if up.ExtraSources != nil || up.ExtraModels != nil || up.RestrictSources == nil || up.RestrictModels == nil {
		t.Fatalf("upgraded user %+v", up)
	}
	must[User](t)(s.SetUserRole(alice.ID, RoleMember, byRoot, testNow))
	if err := os.Remove(filepath.Join(dir, snapshotFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	s.sinceSnapshot = 0
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	defer func() { _ = s.Close() }()
	down, _ := s.UserByID(alice.ID)
	if down.Role != RoleMember || down.ExtraSources != nil || down.ExtraModels != nil || !slices.Equal(down.RestrictSources.SourceTags, restrict.SourceTags) || !slices.Equal(down.RestrictModels.Models, restrictModels.Models) {
		t.Fatalf("after demotion and replay %+v", down)
	}
	access := must[UserEffectiveAccess](t)(s.ResolveUserEffectiveAccess(alice.ID, testTags))
	if access.AccountsAll || access.ModelsAll || len(access.Accounts)+len(access.Models) != 0 {
		t.Fatalf("old personal grants came back: %+v", access)
	}
	if _, err := s.ResolveUserEffectiveAccess("usr_none", testTags); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestResetUserPasswordKeepsKeysAndRevokesTokens(t *testing.T) {
	t.Parallel()
	s, _, alice := openTeam(t, "")
	token, _, err := s.CreateToken(alice.ID, "cli", nil, nil, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := s.CreateKey(alice.ID, "agent", KeyAccess{BoundProject: "~alice"}, KeyCatalog{}, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	u := must[User](t)(s.ResetUserPassword(alice.ID, "temporary-1", byRoot, testNow))
	if ok, _ := VerifyPassword("temporary-1", u.PasswordHash); !ok || !u.MustChangePassword || u.AuthEpoch != alice.AuthEpoch+1 {
		t.Fatalf("reset user %+v", u)
	}
	if s.LookupToken(token, testNow).Active {
		t.Fatal("the reset kept a management token")
	}
	if v := s.AuthenticateKey(key, testPeer, "", testTags, testNow); v.Reject != "" || !v.Known {
		t.Fatalf("the reset touched a key: %+v", v)
	}
	if _, err := s.ResetUserPassword("usr_none", "temporary-1", byRoot, testNow); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if _, err := s.ResetUserPassword(alice.ID, "short", byRoot, testNow); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("short password: %v", err)
	}
	if users := s.ListUsers(); len(users) != 2 || users[0].Username != "alice" || users[1].Username != "root" {
		t.Fatalf("users %+v", users)
	}
}

func TestDisableUserRevokesTokensAndKeysInOneEvent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, admin, alice := openTeam(t, dir)
	token, _, err := s.CreateToken(alice.ID, "cli", nil, nil, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	root, rootMeta, err := s.CreateKey(alice.ID, "root", KeyAccess{BoundProject: "~alice"}, KeyCatalog{}, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	child, _, err := s.DeriveKey(alice.ID, rootMeta.ID, "child", KeyAccess{BoundProject: "~alice"}, KeyCatalog{}, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := s.CreateKey(admin.ID, "other", KeyAccess{BoundProject: "~root"}, KeyCatalog{}, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	seq := s.seq
	must[User](t)(s.DisableUser(alice.ID, byRoot, testNow.Add(time.Minute)))
	if s.seq != seq+1 {
		t.Fatalf("disabling took %d events", s.seq-seq)
	}
	check := func(stage string) {
		t.Helper()
		if s.LookupToken(token, testNow).Active {
			t.Fatalf("%s: token active", stage)
		}
		for _, secret := range []string{root, child} {
			if v := s.AuthenticateKey(secret, testPeer, "", testTags, testNow); v.Reject != KeyRejectDisabled || v.AllowedAccounts == nil || v.AllowedModels == nil {
				t.Fatalf("%s: key verdict %+v", stage, v)
			}
		}
		if v := s.AuthenticateKey(other, testPeer, "", testTags, testNow); v.Reject != "" {
			t.Fatalf("%s: another user's key: %+v", stage, v)
		}
		if active := s.ListUserKeys(alice.ID, false); len(active) != 0 {
			t.Fatalf("%s: active keys %+v", stage, active)
		}
	}
	check("disabled")
	must[User](t)(s.EnableUser(alice.ID, "temporary-1", byRoot, testNow.Add(2*time.Minute)))
	check("enabled again")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	defer func() { _ = s.Close() }()
	check("reopened")
	for _, k := range s.ListUserKeys(alice.ID, true) {
		if k.Status != KeyDisabled || k.ArchivedAt == nil || !k.ArchivedAt.Equal(testNow.Add(time.Minute)) {
			t.Fatalf("archived key %+v", k)
		}
	}
}

func TestGroupLifecycle(t *testing.T) {
	t.Parallel()
	s, _, alice := openTeam(t, "")
	g := must[Group](t)(s.CreateGroup(GroupSettings{Name: "standard"}, []string{alice.ID, alice.ID}, byRoot, testNow))
	if !strings.HasPrefix(g.ID, "grp_") || !slices.Equal(g.Members, []string{alice.ID}) || g.SourceAccess == nil || g.SourceAccess.All || !g.ModelAccess.All {
		t.Fatalf("group %+v", g)
	}
	if _, err := s.CreateGroup(GroupSettings{Name: "standard"}, nil, byRoot, testNow); !errors.Is(err, ErrNameConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	for _, name := range []string{"", "Has Space", "~x", " pad", strings.Repeat("a", 65)} {
		if _, err := s.CreateGroup(GroupSettings{Name: name}, nil, byRoot, testNow); !errors.Is(err, ErrInvalidGroup) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if _, err := s.CreateGroup(GroupSettings{Name: "x"}, []string{"usr_none"}, byRoot, testNow); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown member: %v", err)
	}
	vip := must[Group](t)(s.CreateGroup(GroupSettings{Name: "vip", SourceAccess: tagAccess("vip"), ModelAccess: modelAccess("model-a")}, nil, byRoot, testNow))
	must[Group](t)(s.AddGroupMember(vip.ID, alice.ID, byRoot, testNow))
	seq := s.seq
	must[Group](t)(s.AddGroupMember(vip.ID, alice.ID, byRoot, testNow))
	if s.seq != seq || len(s.ListUserGroups(alice.ID)) != 2 {
		t.Fatalf("membership in two groups: %+v", s.ListUserGroups(alice.ID))
	}
	access := must[UserEffectiveAccess](t)(s.ResolveUserEffectiveAccess(alice.ID, testTags))
	if !access.ModelsAll || !slices.Equal(keysOf(access.Accounts), []string{"both-1", "vip-1"}) {
		t.Fatalf("access %+v", access)
	}
	if _, err := s.UpdateGroup(vip.ID, GroupSettings{Name: "standard"}, byRoot, testNow); !errors.Is(err, ErrNameConflict) {
		t.Fatalf("rename onto another group: %v", err)
	}
	up := must[Group](t)(s.UpdateGroup(vip.ID, GroupSettings{Name: "gold", Description: "d", SourceAccess: tagAccess("standard")}, byRoot, testNow.Add(time.Hour)))
	if up.ID != vip.ID || up.Name != "gold" || !up.ModelAccess.All || !slices.Equal(up.Members, []string{alice.ID}) || !up.CreatedAt.Equal(testNow) {
		t.Fatalf("updated group %+v", up)
	}
	must[Group](t)(s.RemoveGroupMember(vip.ID, alice.ID, byRoot, testNow))
	if _, err := s.RemoveGroupMember(vip.ID, alice.ID, byRoot, testNow); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("second removal: %v", err)
	}
	if err := s.DeleteGroup(g.ID, byRoot, testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(g.ID, byRoot, testNow); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if access = must[UserEffectiveAccess](t)(s.ResolveUserEffectiveAccess(alice.ID, testTags)); access.ModelsAll || len(access.Accounts) != 0 {
		t.Fatalf("access without groups %+v", access)
	}
}

func TestProjectLifecycleAndValidation(t *testing.T) {
	t.Parallel()
	s, _, alice := openTeam(t, "")
	taken := func(name string) bool { return name == "from-config" }
	for _, name := range []string{"", "none", "~alice", " eval", "eval ", strings.Repeat("a", 513)} {
		if _, err := s.CreateProject(name, ProjectSettings{}, nil, byRoot, testNow); !errors.Is(err, ErrInvalidProjectName) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	for name, bad := range map[string]ProjectSettings{
		"empty models":         {Models: []string{}},
		"same model twice":     {Models: []string{"model-a", "MODEL-A"}},
		"blank model":          {Models: []string{" "}},
		"empty accounts":       {Accounts: []string{}},
		"same account twice":   {Accounts: []string{"a", "a"}},
		"negative deadline":    {Deadline: "-1s"},
		"deadline not a time":  {Deadline: "abc"},
		"concurrency too high": {MaxConcurrency: ptr(1001)},
		"negative concurrency": {MaxConcurrency: ptr(-1)},
		"queue without limit":  {QueueLimit: ptr(1)},
		"wait without limit":   {MaxConcurrency: ptr(0), QueueWaitS: ptr(1)},
		"wait too long":        {MaxConcurrency: ptr(1), QueueWaitS: ptr(3601)},
	} {
		if _, err := s.CreateProject("eval", bad, nil, byRoot, testNow); !errors.Is(err, ErrInvalidProject) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.CreateProject("from-config", ProjectSettings{}, taken, byRoot, testNow); !errors.Is(err, ErrNameConflict) {
		t.Fatalf("config conflict: %v", err)
	}
	p := must[Project](t)(s.CreateProject("eval", ProjectSettings{
		Policy: "experiment", Deadline: "360m", Models: []string{"model-b", "model-a"}, Accounts: []string{"std-1"}, MaxConcurrency: ptr(4), QueueLimit: ptr(0), QueueWaitS: ptr(30),
	}, taken, byRoot, testNow))
	if p.Origin != OriginStore || p.Deadline != "6h0m0s" || *p.DeadlineDuration() != 6*time.Hour || !slices.Equal(p.Models, []string{"model-b", "model-a"}) {
		t.Fatalf("project %+v", p)
	}
	if _, err := s.CreateProject("eval", ProjectSettings{}, nil, byRoot, testNow); !errors.Is(err, ErrNameConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	p = must[Project](t)(s.UpdateProject("eval", ProjectSettings{Deadline: "0s"}, byRoot, testNow))
	if p.Deadline != "none" || *p.DeadlineDuration() != 0 || p.Policy != "" || p.MaxConcurrency != nil {
		t.Fatalf("updated project %+v", p)
	}

	if own, ok := s.GetProject("~alice"); !ok || own.Origin != OriginStore || own.DeadlineDuration() != nil {
		t.Fatalf("implicit personal project %+v %v", own, ok)
	}
	must[Project](t)(s.UpdateProject("~alice", ProjectSettings{MaxConcurrency: ptr(2)}, byRoot, testNow))
	if own, _ := s.GetProject("~alice"); own.MaxConcurrency == nil || *own.MaxConcurrency != 2 {
		t.Fatalf("personal project settings %+v", own)
	}
	if err := s.DeleteProject("~alice", byRoot, testNow); !errors.Is(err, ErrInvalidProjectName) {
		t.Fatalf("personal project deleted: %v", err)
	}
	if _, err := s.UpdateProject("~nobody", ProjectSettings{}, byRoot, testNow); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("personal project without a user: %v", err)
	}
	if shared, personal := s.ListProjects(), s.ListPersonalProjects(); len(shared) != 1 || shared[0].Name != "eval" || len(personal) != 2 || personal[0].Name != PersonalProjectName(alice.Username) {
		t.Fatalf("shared %+v personal %+v", shared, personal)
	}

	must[Membership](t)(s.AddMembership(alice.ID, "eval", nil, byRoot, testNow))
	if err := s.DeleteProject("eval", byRoot, testNow); err != nil {
		t.Fatal(err)
	}
	must[Project](t)(s.CreateProject("eval", ProjectSettings{}, nil, byRoot, testNow))
	if left := s.ListUserMemberships(alice.ID); len(left) != 0 {
		t.Fatalf("a project of the same name revived %+v", left)
	}
}

func TestMemberships(t *testing.T) {
	t.Parallel()
	s, admin, alice := openTeam(t, "")
	must[Project](t)(s.CreateProject("eval", ProjectSettings{}, nil, byRoot, testNow))
	inConfig := func(name string) bool { return name == "from-config" }
	first := must[Membership](t)(s.AddMembership(alice.ID, "eval", inConfig, byRoot, testNow))
	if again := must[Membership](t)(s.AddMembership(alice.ID, "eval", inConfig, byRoot, testNow.Add(time.Hour))); again != first {
		t.Fatalf("second add %+v, first %+v", again, first)
	}
	must[Membership](t)(s.AddMembership(alice.ID, "from-config", inConfig, byRoot, testNow))
	must[Membership](t)(s.AddMembership(admin.ID, "eval", inConfig, byRoot, testNow))
	for want, call := range map[error][2]string{ErrProjectNotFound: {alice.ID, "missing"}, ErrUserNotFound: {"usr_none", "eval"}, ErrInvalidProjectName: {alice.ID, "~root"}} {
		if _, err := s.AddMembership(call[0], call[1], inConfig, byRoot, testNow); !errors.Is(err, want) {
			t.Errorf("%v: %v", call, err)
		}
	}
	if of := s.ListUserMemberships(alice.ID); len(of) != 2 || of[0].ProjectName != "eval" || of[1].ProjectName != "from-config" {
		t.Fatalf("memberships %+v", of)
	}
	if of := s.ListProjectMemberships("eval"); len(of) != 2 || of[0].UserID != alice.ID || of[1].UserID != admin.ID {
		t.Fatalf("project members %+v", of)
	}
	if err := s.RemoveMembership(alice.ID, "eval", byRoot, testNow); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMembership(alice.ID, "eval", byRoot, testNow); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("second removal: %v", err)
	}
}

func teamState(s *Store) []any {
	return []any{s.ListUsers(), s.ListGroups(), s.ListProjects(), s.ListPersonalProjects(), s.ListUserMemberships("usr_alice"), s.ListKeys(true)}
}

func TestTeamStateSurvivesReplayAndSnapshot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _, alice := openTeam(t, dir)
	must[User](t)(s.SetUserOverrides(alice.ID, UserOverrides{ExtraSources: &SourceAccess{}, RestrictModels: &ModelAccess{All: true}}, byRoot, testNow))
	must[Group](t)(s.CreateGroup(GroupSettings{Name: "standard", SourceAccess: tagAccess("standard")}, []string{alice.ID}, byRoot, testNow))
	gone := must[Group](t)(s.CreateGroup(GroupSettings{Name: "gone"}, nil, byRoot, testNow))
	for _, name := range []string{"eval", "old", "left"} {
		must[Project](t)(s.CreateProject(name, ProjectSettings{MaxConcurrency: ptr(3)}, nil, byRoot, testNow))
		must[Membership](t)(s.AddMembership(alice.ID, name, nil, byRoot, testNow))
	}
	secret, meta, err := s.CreateKey(alice.ID, "agent", KeyAccess{
		Projects: []string{"eval", "~alice"}, ModelAccess: modelAccess("model-a"), SourceAccess: accountAccess("std-1"), ExpiresAt: ptr(testNow.Add(time.Hour)), AllowedCIDRs: []string{"192.0.2.7"},
	}, KeyCatalog{SourceTags: testTags}, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	rotated, _, err := s.RotateKey(alice.ID, meta.ID, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.DeleteGroup(gone.ID, byRoot, testNow), s.DeleteProject("old", byRoot, testNow), s.RemoveMembership(alice.ID, "left", byRoot, testNow)); err != nil {
		t.Fatal(err)
	}
	want := teamState(s)
	wantVerdict := s.AuthenticateKey(rotated, testPeer, "eval", testTags, testNow)
	if wantVerdict.Reject != "" || wantVerdict.Project != "eval" {
		t.Fatalf("verdict %+v", wantVerdict)
	}
	check := func(stage string) {
		t.Helper()
		if got := teamState(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s:\n got %+v\nwant %+v", stage, got, want)
		}
		if got := s.AuthenticateKey(rotated, testPeer, "eval", testTags, testNow); !reflect.DeepEqual(got, wantVerdict) {
			t.Fatalf("%s: verdict %+v", stage, got)
		}
		if s.AuthenticateKey(secret, testPeer, "eval", testTags, testNow).Known {
			t.Fatalf("%s: the rotated secret came back", stage)
		}
	}
	s.sinceSnapshot = 0
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, snapshotFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a snapshot exists before the replay check: %v", err)
	}
	s = must[*Store](t)(Open(dir))
	check("audit log replay")
	s.sinceSnapshot = 1
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, auditLogFile)); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	defer func() { _ = s.Close() }()
	check("snapshot")
	raw := must[[]byte](t)(os.ReadFile(filepath.Join(dir, snapshotFile))) //nolint:gosec
	if strings.Contains(string(raw), rotated) || strings.Contains(string(raw), secret) {
		t.Fatal("the snapshot holds a key in plain text")
	}
}

func TestVersionOneSnapshotLoads(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := `{"version":1,"seq":2,"users":[{"id":"usr_root","username":"root","role":"admin","status":"active","password_hash":"x","must_change_password":false,"auth_epoch":1,"created_at":"2026-12-28T10:00:00Z","updated_at":"2026-12-28T10:00:00Z"}],"tokens":[]}`
	path := filepath.Join(dir, snapshotFile)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := must[*Store](t)(Open(dir))
	if access, err := s.ResolveUserEffectiveAccess("usr_root", nil); err != nil || !access.AccountsAll || !access.ModelsAll {
		t.Fatalf("access %+v %v", access, err)
	}
	must[Project](t)(s.CreateProject("eval", ProjectSettings{}, nil, byRoot, testNow))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	if _, ok := s.GetProject("eval"); !ok {
		t.Fatal("the project was lost")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":3,"seq":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("a snapshot of a later version was accepted")
	}
}

func TestCommitRechecksTheActorAndBoundsTheEvent(t *testing.T) {
	t.Parallel()
	s, admin, _ := openTeam(t, t.TempDir())
	defer func() { _ = s.Close() }()
	refused := errors.New("session revoked")
	actor := AuditActor{UserID: admin.ID, AuthMethod: AuthSession, Recheck: func(u User, _ *TokenMeta) error {
		if u.ID != admin.ID {
			t.Errorf("rechecked %+v", u)
		}
		return refused
	}}
	if _, err := s.CreateProject("eval", ProjectSettings{}, nil, actor, testNow); !errors.Is(err, refused) {
		t.Fatalf("refused actor: %v", err)
	}
	actor.UserID = "usr_none"
	if _, err := s.CreateProject("eval", ProjectSettings{}, nil, actor, testNow); !errors.Is(err, ErrSessionInvalidated) {
		t.Fatalf("unknown actor: %v", err)
	}
	if _, err := s.CreateProject("eval", ProjectSettings{Policy: strings.Repeat("x", maxAuditLineBytes)}, nil, byRoot, testNow); !errors.Is(err, ErrAuditEventTooLarge) {
		t.Fatalf("oversized event: %v", err)
	}
	if len(s.ListProjects()) != 0 {
		t.Fatal("a refused change was applied")
	}
	s.writeFile = func(*os.File, []byte) (int, error) { return 0, errors.New("disk full") }
	if _, err := s.CreateProject("eval", ProjectSettings{}, nil, byRoot, testNow); err == nil || len(s.ListProjects()) != 0 {
		t.Fatalf("a change that was not persisted was applied: %v", err)
	}
}
