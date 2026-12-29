package store

import (
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestAuthenticateKeyProjects(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	bound, _ := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1"})
	own, _ := newKey(t, s, alice, "", KeyAccess{BoundProject: "~alice"})
	keys := map[KeyNoProject]string{}
	for _, mode := range []KeyNoProject{NoProjectAllow, NoProjectReject, NoProjectPersonal} {
		keys[mode], _ = newKey(t, s, alice, "", KeyAccess{Projects: []string{"p1"}, NoProject: mode})
	}
	listed, _ := newKey(t, s, alice, "", KeyAccess{Projects: []string{"~alice"}})
	for name, tc := range map[string]struct {
		secret, declared, project string
		reject                    KeyReject
		recorded                  string
	}{
		"bound, nothing declared":   {secret: bound, project: "p1"},
		"bound, the same, padded":   {secret: bound, declared: " p1 ", project: "p1"},
		"bound, another":            {secret: bound, declared: "p2", reject: KeyRejectProjectNotAllowed, recorded: "p2"},
		"bound to own":              {secret: own, project: "~alice"},
		"bound to own, declared":    {secret: own, declared: "~alice", project: "~alice"},
		"bound to own, someone's":   {secret: own, declared: "~root", reject: KeyRejectProjectNotAllowed, recorded: "~root"},
		"allow, nothing declared":   {secret: keys[NoProjectAllow]},
		"allow, listed":             {secret: keys[NoProjectAllow], declared: "p1", project: "p1"},
		"allow, not listed":         {secret: keys[NoProjectAllow], declared: "p2", reject: KeyRejectProjectNotAllowed, recorded: "p2"},
		"allow, own not listed":     {secret: keys[NoProjectAllow], declared: "~alice", reject: KeyRejectProjectNotAllowed, recorded: "~alice"},
		"reject, nothing declared":  {secret: keys[NoProjectReject], reject: KeyRejectProjectRequired},
		"reject, the reserved name": {secret: keys[NoProjectReject], declared: "none", reject: KeyRejectProjectNotAllowed},
		"personal, nothing":         {secret: keys[NoProjectPersonal], project: "~alice"},
		"personal, own declared":    {secret: keys[NoProjectPersonal], declared: "~alice", project: "~alice"},
		"personal, someone's":       {secret: keys[NoProjectPersonal], declared: "~root", reject: KeyRejectProjectNotAllowed, recorded: "~root"},
		"own listed":                {secret: listed, declared: "~alice", project: "~alice"},
	} {
		v := s.AuthenticateKey(tc.secret, testPeer, tc.declared, testTags, testNow)
		if !v.Known || v.Project != tc.project || v.Reject != tc.reject || v.DeclaredProject != tc.recorded || v.OwnerID != alice.ID || v.OwnerUsername != "alice" || v.KeyID == "" {
			t.Errorf("%s: %+v", name, v)
		}
		if tc.reject != "" && (v.AllowedAccounts == nil || v.AllowedModels == nil) {
			t.Errorf("%s: a refused key carries unlimited access", name)
		}
	}
	for _, secret := range []string{"", KeyPrefix, "gwk_unknown", "gwa_unknown", bound + "x"} {
		if v := s.AuthenticateKey(secret, testPeer, "", testTags, testNow); !reflect.DeepEqual(v, KeyVerdict{}) {
			t.Errorf("unknown key: %+v", v)
		}
	}
	if err := s.RemoveMembership(alice.ID, "p1", byRoot, testNow); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{bound, keys[NoProjectAllow]} {
		if v := s.AuthenticateKey(secret, testPeer, "p1", testTags, testNow); v.Reject != KeyRejectProjectNotAllowed {
			t.Errorf("after leaving the project: %+v", v)
		}
	}
}

func TestAuthenticateKeyAllowedSets(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	carol := seedUser(t, s, "carol", RoleMember)
	dave := seedUser(t, s, "dave", RoleMember)
	root, _ := s.UserByID("usr_root")
	must[Group](t)(s.CreateGroup(GroupSettings{Name: "no-source"}, []string{dave.ID}, byRoot, testNow))
	for name, tc := range map[string]struct {
		owner            User
		access           KeyAccess
		accounts, models []string
	}{
		"admin":                    {root, KeyAccess{BoundProject: "~root"}, nil, nil},
		"admin, key says all":      {root, KeyAccess{BoundProject: "~root", SourceAccess: &SourceAccess{All: true}, ModelAccess: &ModelAccess{All: true}}, nil, nil},
		"admin, narrow key":        {root, KeyAccess{BoundProject: "~root", SourceAccess: tagAccess("vip"), ModelAccess: modelAccess("model-z", "Model-Y")}, []string{"both-1", "vip-1"}, []string{"Model-Y", "model-z"}},
		"admin, closed key":        {root, KeyAccess{BoundProject: "~root", SourceAccess: &SourceAccess{}, ModelAccess: &ModelAccess{}}, []string{}, []string{}},
		"member":                   {alice, KeyAccess{BoundProject: "p1"}, []string{"both-1", "std-1", "std-2"}, []string{"model-a", "model-b"}},
		"member, narrow key":       {alice, KeyAccess{BoundProject: "p1", SourceAccess: accountAccess("std-2"), ModelAccess: modelAccess("MODEL-B")}, []string{"std-2"}, []string{"model-b"}},
		"member without groups":    {carol, KeyAccess{BoundProject: "~carol"}, []string{}, []string{}},
		"member of a plain group":  {dave, KeyAccess{BoundProject: "~dave"}, []string{}, nil},
		"plain group, key says so": {dave, KeyAccess{BoundProject: "~dave", ModelAccess: modelAccess("model-a")}, []string{}, []string{"model-a"}},
	} {
		secret, _ := newKey(t, s, tc.owner, "", tc.access)
		v := s.AuthenticateKey(secret, testPeer, "", testTags, testNow)
		if v.Reject != "" || !reflect.DeepEqual(v.AllowedAccounts, tc.accounts) || !reflect.DeepEqual(v.AllowedModels, tc.models) {
			t.Errorf("%s: %s accounts %#v models %#v", name, v.Reject, v.AllowedAccounts, v.AllowedModels)
		}
	}
	secret, _ := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1"})
	next := map[string][]string{"new-1": {"standard"}, "std-1": {"vip"}}
	if v := s.AuthenticateKey(secret, testPeer, "", next, testNow); !slices.Equal(v.AllowedAccounts, []string{"new-1"}) {
		t.Errorf("after the tags moved: %v", v.AllowedAccounts)
	}
	if v := s.AuthenticateKey(secret, testPeer, "", nil, testNow); v.AllowedAccounts == nil || len(v.AllowedAccounts) != 0 {
		t.Errorf("without a tag snapshot: %#v", v.AllowedAccounts)
	}
}

func TestAuthenticateKeyFollowsTheParentChain(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	_, parent := newKey(t, s, alice, "", KeyAccess{Projects: []string{"p1", "p2"}, NoProject: NoProjectAllow})
	bound, _ := newKey(t, s, alice, parent.ID, KeyAccess{BoundProject: "p2"})
	open, _ := newKey(t, s, alice, parent.ID, KeyAccess{Projects: []string{"p1", "p2"}, NoProject: NoProjectAllow, SourceAccess: accountAccess("std-1", "std-2"), ModelAccess: modelAccess("model-a", "model-b")})
	ask := func(secret, declared string) KeyVerdict {
		return s.AuthenticateKey(secret, testPeer, declared, testTags, testNow)
	}
	if v := ask(open, ""); v.Reject != "" || v.Project != "" || !slices.Equal(v.AllowedAccounts, []string{"std-1", "std-2"}) {
		t.Fatalf("child %+v", v)
	}
	adjust := func(change func(*KeyAccess)) {
		t.Helper()
		must[KeyMeta](t)(s.AdjustKeyAccess(alice.ID, parent.ID, change, testCatalog, byRoot, testNow))
	}
	before := s.AuthSnapshot()
	adjust(func(a *KeyAccess) {
		a.Projects, a.NoProject, a.SourceAccess, a.ModelAccess = []string{"p1"}, NoProjectReject, accountAccess("std-2", "both-1"), modelAccess("model-b")
	})
	if v := ask(open, "p1"); v.Reject != "" || !slices.Equal(v.AllowedAccounts, []string{"std-2"}) || !slices.Equal(v.AllowedModels, []string{"model-b"}) {
		t.Fatalf("child of a narrowed parent %+v", v)
	}
	if v := ask(open, ""); v.Reject != KeyRejectProjectRequired {
		t.Fatalf("no project under a parent that needs one %+v", v)
	}
	if v := ask(open, "p2"); v.Reject != KeyRejectProjectNotAllowed || v.DeclaredProject != "p2" {
		t.Fatalf("a project the parent lost %+v", v)
	}
	if v := ask(bound, ""); v.Reject != KeyRejectProjectNotAllowed || v.DeclaredProject != "" {
		t.Fatalf("bound to a project the parent lost %+v", v)
	}
	if v := before.AuthenticateKey(open, testPeer, "p2", testTags, testNow); v.Reject != "" || v.Project != "p2" {
		t.Fatalf("an earlier snapshot changed: %+v", v)
	}
	adjust(func(a *KeyAccess) { a.AllowedCIDRs = []string{"198.51.100.0/24"} })
	if v := ask(open, "p1"); v.Reject != KeyRejectAddress {
		t.Fatalf("an address the parent refuses %+v", v)
	}
	adjust(func(a *KeyAccess) { a.AllowedCIDRs, a.ExpiresAt = nil, ptr(testNow.Add(time.Minute)) })
	if v := ask(open, "p1"); v.Reject != "" {
		t.Fatalf("before the parent expires %+v", v)
	}
	if v := s.AuthenticateKey(open, testPeer, "p1", testTags, testNow.Add(time.Minute)); v.Reject != KeyRejectExpired {
		t.Fatalf("after the parent expired %+v", v)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, testNow))
	if v := ask(open, "p1"); v.Reject != KeyRejectDisabled {
		t.Fatalf("after the parent was disabled %+v", v)
	}
	orphan := *s.AuthSnapshot()
	orphan.keys = map[string]*storedKey{}
	for id, k := range before.keys {
		if id != parent.ID {
			orphan.keys[id] = k
		}
	}
	if v := orphan.AuthenticateKey(open, testPeer, "p1", testTags, testNow); v.Reject != KeyRejectDisabled {
		t.Fatalf("a child without its parent %+v", v)
	}
}

func TestAuthenticateKeyAddresses(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	secret, _ := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1", AllowedCIDRs: []string{"192.0.2.0/28", "2001:db8::/32", "::ffff:198.51.100.0/120"}})
	for raw, want := range map[string]KeyReject{
		"192.0.2.7": "", "::ffff:192.0.2.7": "", "192.0.2.16": KeyRejectAddress, "2001:db8::1": "", "2001:db9::1": KeyRejectAddress, "198.51.100.9": "", "": KeyRejectAddress,
	} {
		addr, _ := netip.ParseAddr(raw)
		if v := s.AuthenticateKey(secret, addr, "", testTags, testNow); v.Reject != want {
			t.Errorf("%q: %q, want %q", raw, v.Reject, want)
		}
	}
}

func TestUsableKeysTellWhatAuthenticates(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	soon := testNow.Add(time.Minute)
	_, bound := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1"})
	_, parent := newKey(t, s, alice, "", KeyAccess{Projects: []string{"p1", "p2"}, NoProject: NoProjectAllow})
	_, child := newKey(t, s, alice, parent.ID, KeyAccess{Projects: []string{"p1", "p2"}, NoProject: NoProjectAllow})
	_, short := newKey(t, s, alice, "", KeyAccess{ExpiresAt: &soon})
	usable := func(now time.Time) map[string]UsableKey {
		out := map[string]UsableKey{}
		for _, k := range s.AuthSnapshot().UsableKeys(now) {
			out[k.ID] = k
		}
		return out
	}
	got := usable(testNow)
	if len(got) != 4 || !slices.Equal(got[bound.ID].Projects, []string{"p1"}) || !slices.Equal(got[child.ID].Projects, []string{"p1", "p2"}) || got[child.ID].NoProject != NoProjectAllow {
		t.Fatalf("keys %+v", got)
	}
	if _, ok := usable(soon)[short.ID]; ok {
		t.Fatal("an expired key is listed")
	}
	narrow := func(a *KeyAccess) { a.Projects, a.NoProject = []string{"p2"}, NoProjectReject }
	must[KeyMeta](t)(s.NarrowKeyAccess(alice.ID, parent.ID, narrow, testCatalog, byRoot, testNow))
	if got := usable(testNow)[child.ID]; !slices.Equal(got.Projects, []string{"p2"}) || got.NoProject != NoProjectReject {
		t.Fatalf("the child of a narrowed key %+v", got)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, testNow))
	if got := usable(testNow); len(got) != 2 {
		t.Fatalf("keys after the parent is disabled %+v", got)
	}
}

func TestSharedProjectsMustStillExist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _, alice := openTeam(t, dir)
	configured := true
	inConfig := func(name string) bool { return configured && name == "cfg" }
	catalog := KeyCatalog{ConfiguresProject: inConfig}
	must[Project](t)(s.CreateProject("p1", ProjectSettings{}, nil, byRoot, testNow))
	for _, name := range []string{"p1", "cfg"} {
		must[Membership](t)(s.AddMembership(alice.ID, name, inConfig, byRoot, testNow))
	}
	bound, _, err := s.CreateKey(alice.ID, "bound", KeyAccess{BoundProject: "cfg"}, catalog, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	listed, parent, err := s.CreateKey(alice.ID, "listed", KeyAccess{Projects: []string{"cfg", "p1"}, NoProject: NoProjectPersonal}, catalog, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	check := func(stage string, want KeyReject, usable ...string) {
		t.Helper()
		live := s.AuthSnapshot().WithConfigProjects(inConfig)
		for _, secret := range []string{bound, listed} {
			if v := live.AuthenticateKey(secret, testPeer, "cfg", testTags, testNow); v.Reject != want {
				t.Fatalf("%s: %+v, want %q", stage, v, want)
			}
		}
		for declared, project := range map[string]string{"p1": "p1", "": "~alice"} {
			if v := live.AuthenticateKey(listed, testPeer, declared, testTags, testNow); v.Reject != "" || v.Project != project {
				t.Fatalf("%s: %+v, want project %q", stage, v, project)
			}
		}
		for _, k := range live.UsableKeys(testNow) {
			if k.ID == parent.ID && !slices.Equal(k.Projects, usable) {
				t.Fatalf("%s: usable projects %v, want %v", stage, k.Projects, usable)
			}
		}
	}
	check("in the configuration", "", "cfg", "p1", "~alice")
	if v := s.AuthenticateKey(bound, testPeer, "", testTags, testNow); v.Reject != KeyRejectProjectNotAllowed {
		t.Fatalf("without the configured names: %+v", v)
	}

	configured = false
	check("removed", KeyRejectProjectNotAllowed, "p1", "~alice")
	refused := func(stage string) {
		t.Helper()
		for _, access := range []KeyAccess{{BoundProject: "cfg"}, {Projects: []string{"cfg"}}} {
			if _, _, err := s.CreateKey(alice.ID, "k", access, catalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
				t.Fatalf("%s: create %+v: %v", stage, access, err)
			}
			if _, _, err := s.DeriveKey(alice.ID, parent.ID, "k", access, catalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
				t.Fatalf("%s: derive %+v: %v", stage, access, err)
			}
		}
		change := func(a *KeyAccess) { a.Projects = []string{"cfg"} }
		if _, err := s.AdjustKeyAccess(alice.ID, parent.ID, change, catalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
			t.Fatalf("%s: adjust: %v", stage, err)
		}
		if _, err := s.NarrowKeyAccess(alice.ID, parent.ID, change, catalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
			t.Fatalf("%s: narrow: %v", stage, err)
		}
	}
	refused("removed")
	if _, err := s.AddMembership(alice.ID, "cfg", inConfig, byRoot, testNow); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("a membership in a removed project: %v", err)
	}

	must[Project](t)(s.CreateProject("cfg", ProjectSettings{}, inConfig, byRoot, testNow))
	for _, stage := range []string{"created in the store", "reopened"} {
		if members := s.ListProjectMemberships("cfg"); len(members) != 0 {
			t.Fatalf("%s: the new project has members %+v", stage, members)
		}
		check(stage, KeyRejectProjectNotAllowed, "p1", "~alice")
		refused(stage)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = must[*Store](t)(Open(dir))
	}
	defer func() { _ = s.Close() }()
	must[Membership](t)(s.AddMembership(alice.ID, "cfg", inConfig, byRoot, testNow))
	check("granted again", "", "cfg", "p1", "~alice")
	must[Project](t)(s.UpdateProject("cfg", ProjectSettings{Deadline: "5m"}, byRoot, testNow))
	check("updated", "", "cfg", "p1", "~alice")
}
