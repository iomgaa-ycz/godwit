package store

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	testPeer    = netip.MustParseAddr("192.0.2.7")
	testCatalog = KeyCatalog{SourceTags: testTags, ModelExists: func(name string) bool { return strings.HasPrefix(strings.ToLower(name), "model-") }}
)

func keyStore(t *testing.T) (*Store, User) {
	t.Helper()
	s, _, alice := openTeam(t, "")
	for _, name := range []string{"p1", "p2", "p3"} {
		must[Project](t)(s.CreateProject(name, ProjectSettings{}, nil, byRoot, testNow))
		if name != "p3" {
			must[Membership](t)(s.AddMembership(alice.ID, name, nil, byRoot, testNow))
		}
	}
	must[Group](t)(s.CreateGroup(GroupSettings{Name: "standard", SourceAccess: tagAccess("standard"), ModelAccess: modelAccess("model-a", "model-b")}, []string{alice.ID}, byRoot, testNow))
	return s, alice
}

func newKey(t *testing.T, s *Store, owner User, parentID string, access KeyAccess) (string, KeyMeta) {
	t.Helper()
	var secret string
	var meta KeyMeta
	var err error
	if parentID == "" {
		secret, meta, err = s.CreateKey(owner.ID, "k", access, testCatalog, byRoot, testNow)
	} else {
		secret, meta, err = s.DeriveKey(owner.ID, parentID, "k", access, testCatalog, byRoot, testNow)
	}
	if err != nil {
		t.Fatal(err)
	}
	return secret, meta
}

func TestCreateKeyShapeAndScope(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	secret, meta := newKey(t, s, alice, "", KeyAccess{Projects: []string{"p2", "~alice", "p1"}, AllowedCIDRs: []string{"10.1.2.3/8", "::ffff:192.0.2.7"}})
	if !strings.HasPrefix(secret, "gwk_") || len(meta.Prefix) != 12 || !strings.HasPrefix(secret, meta.Prefix) || !strings.HasPrefix(meta.ID, "key_") {
		t.Fatalf("secret and meta %+v", meta)
	}
	if meta.NoProject != NoProjectReject || !slices.Equal(meta.Projects, []string{"p1", "p2", "~alice"}) || !slices.Equal(meta.AllowedCIDRs, []string{"10.0.0.0/8", "192.0.2.7/32"}) || meta.Status != KeyActive {
		t.Fatalf("meta %+v", meta)
	}
	for name, tc := range map[string]struct {
		access KeyAccess
		want   error
	}{
		"bound with projects":   {KeyAccess{BoundProject: "p1", Projects: []string{"p2"}}, ErrInvalidKeyAccess},
		"bound with no_project": {KeyAccess{BoundProject: "p1", NoProject: NoProjectReject}, ErrInvalidKeyAccess},
		"unknown no_project":    {KeyAccess{NoProject: "maybe"}, ErrInvalidKeyAccess},
		"bad cidr":              {KeyAccess{BoundProject: "p1", AllowedCIDRs: []string{"10.0.0.0/33"}}, ErrInvalidKeyAccess},
		"cidr with a zone":      {KeyAccess{BoundProject: "p1", AllowedCIDRs: []string{"fe80::1%eth0"}}, ErrInvalidKeyAccess},
		"expired already":       {KeyAccess{BoundProject: "p1", ExpiresAt: ptr(testNow)}, ErrInvalidExpiry},
		"all with tags":         {KeyAccess{BoundProject: "p1", SourceAccess: &SourceAccess{All: true, SourceTags: []string{"standard"}}}, ErrInvalidSourceAccess},
		"no membership":         {KeyAccess{BoundProject: "p3"}, ErrInvalidScope},
		"no such project":       {KeyAccess{Projects: []string{"p9"}}, ErrInvalidScope},
		"someone's own project": {KeyAccess{BoundProject: "~root"}, ErrInvalidScope},
		"model not granted":     {KeyAccess{BoundProject: "p1", ModelAccess: modelAccess("model-c")}, ErrInvalidScope},
		"account not granted":   {KeyAccess{BoundProject: "p1", SourceAccess: accountAccess("vip-1")}, ErrInvalidScope},
		"no such account":       {KeyAccess{BoundProject: "p1", SourceAccess: accountAccess("missing")}, ErrInvalidScope},
		"tag not granted":       {KeyAccess{BoundProject: "p1", SourceAccess: tagAccess("vip")}, ErrInvalidScope},
	} {
		if _, _, err := s.CreateKey(alice.ID, "k", tc.access, testCatalog, byRoot, testNow); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if _, _, err := s.CreateKey(alice.ID, " ", KeyAccess{}, testCatalog, byRoot, testNow); !errors.Is(err, ErrInvalidKeyName) {
		t.Errorf("name: %v", err)
	}
	if _, _, err := s.CreateKey("usr_none", "k", KeyAccess{}, testCatalog, byRoot, testNow); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("owner: %v", err)
	}
	for name, access := range map[string]KeyAccess{
		"model": {BoundProject: "~root", ModelAccess: modelAccess("missing")}, "account": {BoundProject: "~root", SourceAccess: accountAccess("missing")}, "tag": {BoundProject: "~root", SourceAccess: tagAccess("missing")},
	} {
		if _, _, err := s.CreateKey("usr_root", "k", access, testCatalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
			t.Errorf("an unrestricted owner named a missing %s: %v", name, err)
		}
	}
	calls := 0
	taken := testCatalog
	taken.IDTaken = func(string) bool { calls++; return calls < 3 }
	if _, _, err := s.CreateKey(alice.ID, "k", KeyAccess{}, taken, byRoot, testNow); err != nil || calls != 3 {
		t.Fatalf("id conflict with configuration: %v after %d", err, calls)
	}
	taken.IDTaken = func(string) bool { return true }
	if _, _, err := s.CreateKey(alice.ID, "k", KeyAccess{}, taken, byRoot, testNow); !errors.Is(err, ErrNameConflict) {
		t.Fatalf("every id taken: %v", err)
	}
}

func TestDeriveKeyStaysWithinTheParent(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	_, parent := newKey(t, s, alice, "", KeyAccess{Projects: []string{"p1"}, ModelAccess: modelAccess("model-a"), SourceAccess: tagAccess("standard")})
	_, child := newKey(t, s, alice, parent.ID, KeyAccess{BoundProject: "p1", ModelAccess: modelAccess("MODEL-A"), SourceAccess: accountAccess("std-1")})
	if child.ParentID != parent.ID || child.OwnerID != alice.ID {
		t.Fatalf("child %+v", child)
	}
	for name, access := range map[string]KeyAccess{
		"project":            {BoundProject: "p2"},
		"own project":        {NoProject: NoProjectPersonal},
		"calls without any":  {Projects: []string{"p1"}, NoProject: NoProjectAllow},
		"model":              {BoundProject: "p1", ModelAccess: modelAccess("model-b")},
		"account of no tag":  {BoundProject: "p1", SourceAccess: accountAccess("bare-1")},
		"tag of no ancestor": {BoundProject: "p1", SourceAccess: tagAccess("vip")},
	} {
		if _, _, err := s.DeriveKey(alice.ID, parent.ID, "k", access, testCatalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
			t.Errorf("%s: %v", name, err)
		}
	}
	derive := func(owner, id string) error {
		_, _, err := s.DeriveKey(owner, id, "k", KeyAccess{BoundProject: "p1"}, testCatalog, byRoot, testNow)
		return err
	}
	if err := derive(alice.ID, child.ID); !errors.Is(err, ErrKeyDepthExceeded) {
		t.Errorf("grandchild: %v", err)
	}
	if err := derive(alice.ID, "key_none"); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("unknown parent: %v", err)
	}
	if err := derive("usr_root", child.ID); !errors.Is(err, ErrKeyNotFound) {
		t.Errorf("another owner's child key: %v", err)
	}
	_, short := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1", ExpiresAt: ptr(testNow.Add(time.Second))})
	if _, _, err := s.DeriveKey(alice.ID, short.ID, "k", KeyAccess{BoundProject: "p1"}, testCatalog, byRoot, testNow.Add(time.Second)); !errors.Is(err, ErrKeyNotActive) {
		t.Errorf("expired parent: %v", err)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, testNow))
	if err := derive(alice.ID, parent.ID); !errors.Is(err, ErrKeyNotActive) {
		t.Errorf("disabled parent: %v", err)
	}
}

func TestKeyLimits(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	at := testNow
	access := KeyAccess{BoundProject: "p1"}
	create := func(parentID string) (KeyMeta, error) {
		at = at.Add(KeyCreateWindow / KeyCreateLimit)
		var meta KeyMeta
		var err error
		if parentID == "" {
			_, meta, err = s.CreateKey(alice.ID, "k", access, testCatalog, byRoot, at)
		} else {
			_, meta, err = s.DeriveKey(alice.ID, parentID, "k", access, testCatalog, byRoot, at)
		}
		return meta, err
	}
	parent := must[KeyMeta](t)(create(""))
	var child KeyMeta
	for range MaxActiveChildKeys {
		child = must[KeyMeta](t)(create(parent.ID))
	}
	if _, err := create(parent.ID); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("child %d: %v", MaxActiveChildKeys+1, err)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, child.ID, byRoot, at))
	must[KeyMeta](t)(create(parent.ID))
	for range MaxActiveKeysPerUser - MaxActiveChildKeys - 1 {
		must[KeyMeta](t)(create(""))
	}
	if _, err := create(""); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("key %d: %v", MaxActiveKeysPerUser+1, err)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, at))
	if left := len(s.ListUserKeys(alice.ID, false)); left != MaxActiveKeysPerUser-MaxActiveChildKeys-1 {
		t.Fatalf("%d keys are active after disabling a parent with its children", left)
	}
	must[KeyMeta](t)(create(""))
}

func TestExpiredKeysLeaveTheKeyLimits(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	issue := func(at time.Time, parentID string, expiry *time.Time) (KeyMeta, error) {
		access := KeyAccess{BoundProject: "p1", ExpiresAt: expiry}
		if parentID != "" {
			_, meta, err := s.DeriveKey(alice.ID, parentID, "k", access, testCatalog, byRoot, at)
			return meta, err
		}
		_, meta, err := s.CreateKey(alice.ID, "k", access, testCatalog, byRoot, at)
		return meta, err
	}
	at := testNow
	next := func() time.Time { at = at.Add(KeyCreateWindow); return at }
	expiry := testNow.Add(24 * time.Hour)
	parent := must[KeyMeta](t)(issue(next(), "", nil))
	var expiredChild, expiredRoot KeyMeta
	for i := range MaxActiveChildKeys {
		meta := must[KeyMeta](t)(issue(next(), parent.ID, &expiry))
		if i == 0 {
			expiredChild = meta
		}
	}
	for i := range MaxActiveKeysPerUser - MaxActiveChildKeys - 1 {
		meta := must[KeyMeta](t)(issue(next(), "", &expiry))
		if i == 0 {
			expiredRoot = meta
		}
	}
	if _, err := issue(expiry.Add(-time.Nanosecond), "", nil); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("before the keys expire: %v", err)
	}
	at = expiry
	firstChild := must[KeyMeta](t)(issue(at, parent.ID, nil))
	for range MaxActiveChildKeys - 1 {
		must[KeyMeta](t)(issue(next(), parent.ID, nil))
	}
	if _, err := s.AdjustKeyAccess(alice.ID, expiredChild.ID, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, at); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("extending expired child at parent child limit: %v", err)
	}
	var spareRoot KeyMeta
	for i := range MaxActiveKeysPerUser - MaxActiveChildKeys - 1 {
		meta := must[KeyMeta](t)(issue(next(), "", nil))
		if i == 0 {
			spareRoot = meta
		}
	}
	if _, err := issue(next(), "", nil); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("with %d keys that work: %v", MaxActiveKeysPerUser, err)
	}
	if _, err := s.AdjustKeyAccess(alice.ID, expiredRoot.ID, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, at); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("extending expired key at user limit: %v", err)
	}
	if _, err := s.AdjustKeyAccess(alice.ID, firstChild.ID, func(a *KeyAccess) { a.AllowedCIDRs = []string{"192.0.2.0/24"} }, testCatalog, byRoot, at); err != nil {
		t.Fatalf("adjusting an already active key at limit: %v", err)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, spareRoot.ID, byRoot, at))
	if _, err := s.AdjustKeyAccess(alice.ID, expiredChild.ID, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, at); !errors.Is(err, ErrKeyLimitExceeded) {
		t.Fatalf("extending expired child when parent is still at %d children: %v", MaxActiveChildKeys, err)
	}
	if _, err := s.AdjustKeyAccess(alice.ID, expiredRoot.ID, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, at); err != nil {
		t.Fatalf("extending expired root after freeing a slot: %v", err)
	}
	must[KeyMeta](t)(s.DisableKey(alice.ID, firstChild.ID, byRoot, at))
	if _, err := s.AdjustKeyAccess(alice.ID, expiredChild.ID, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, at); err != nil {
		t.Fatalf("extending expired child after freeing a child slot: %v", err)
	}
}

func TestExtendingExpiredKeyIgnoresCreateRateLimit(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	expiry := testNow.Add(time.Hour)
	_, expired, err := s.CreateKey(alice.ID, "old", KeyAccess{BoundProject: "p1", ExpiresAt: &expiry}, testCatalog, byRoot, testNow)
	if err != nil {
		t.Fatal(err)
	}
	burst := expiry.Add(time.Minute)
	for i := range KeyCreateLimit {
		if _, _, err := s.CreateKey(alice.ID, "k", KeyAccess{BoundProject: "p1"}, testCatalog, byRoot, burst.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.CreateKey(alice.ID, "blocked", KeyAccess{BoundProject: "p1"}, testCatalog, byRoot, burst.Add(15*time.Second)); !errors.Is(err, ErrKeyRateLimited) {
		t.Fatalf("expected create rate limit: %v", err)
	}
	if _, err := s.AdjustKeyAccess(alice.ID, expired.ID, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, burst.Add(15*time.Second)); err != nil {
		t.Fatalf("extending expired key during create rate window: %v", err)
	}
}

func TestKeyCreationRateIsASlidingWindow(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	parentID := ""
	issue := func(owner string, at time.Time) error {
		access := KeyAccess{NoProject: NoProjectAllow}
		if owner == alice.ID && parentID != "" {
			_, _, err := s.DeriveKey(owner, parentID, "k", access, testCatalog, byRoot, at)
			return err
		}
		_, meta, err := s.CreateKey(owner, "k", access, testCatalog, byRoot, at)
		if owner == alice.ID {
			parentID = meta.ID
		}
		return err
	}
	for i := range KeyCreateLimit {
		if err := issue(alice.ID, testNow.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	for at, want := range map[time.Duration]error{10 * time.Second: ErrKeyRateLimited, KeyCreateWindow - 1: ErrKeyRateLimited} {
		if err := issue(alice.ID, testNow.Add(at)); !errors.Is(err, want) {
			t.Fatalf("after %s: %v", at, err)
		}
	}
	if err := issue("usr_root", testNow.Add(10*time.Second)); err != nil {
		t.Fatalf("another user: %v", err)
	}
	if err := issue(alice.ID, testNow.Add(KeyCreateWindow)); err != nil {
		t.Fatalf("after the first creation left the window: %v", err)
	}
	if err := issue(alice.ID, testNow.Add(KeyCreateWindow)); !errors.Is(err, ErrKeyRateLimited) {
		t.Fatalf("only one place opened: %v", err)
	}
}

func TestRotateAndDisableKey(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	old, parent := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1"})
	childSecret, child := newKey(t, s, alice, parent.ID, KeyAccess{BoundProject: "p1"})
	reject := func(secret string) KeyReject {
		return s.AuthenticateKey(secret, testPeer, "", testTags, testNow).Reject
	}

	fresh, meta, err := s.RotateKey(alice.ID, parent.ID, byRoot, testNow)
	if err != nil || meta.ID != parent.ID || fresh == old || !strings.HasPrefix(fresh, meta.Prefix) {
		t.Fatalf("rotated %+v %v", meta, err)
	}
	if s.AuthenticateKey(old, testPeer, "", testTags, testNow).Known || reject(fresh) != "" || reject(childSecret) != "" {
		t.Fatal("rotation left the old secret valid or broke a key")
	}
	if _, _, err := s.RotateKey("usr_root", parent.ID, byRoot, testNow); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("another owner: %v", err)
	}
	if _, err := s.DisableKey("usr_root", parent.ID, byRoot, testNow); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("another owner: %v", err)
	}
	disabled := must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, testNow))
	if disabled.Status != KeyDisabled || disabled.ArchivedAt == nil || reject(fresh) != KeyRejectDisabled || reject(childSecret) != KeyRejectDisabled {
		t.Fatalf("disabled %+v", disabled)
	}
	seq := s.seq
	must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, testNow))
	for _, id := range []string{parent.ID, child.ID} {
		if _, _, err := s.RotateKey(alice.ID, id, byRoot, testNow); !errors.Is(err, ErrKeyNotActive) {
			t.Errorf("rotate a disabled key: %v", err)
		}
		if _, err := s.AdjustKeyAccess(alice.ID, id, func(a *KeyAccess) { a.ExpiresAt = nil }, testCatalog, byRoot, testNow); !errors.Is(err, ErrKeyNotActive) {
			t.Errorf("adjust a disabled key: %v", err)
		}
	}
	if s.seq != seq {
		t.Fatal("a refused or repeated operation wrote an event")
	}
	if len(s.ListKeys(false)) != 0 || len(s.ListUserKeys(alice.ID, true)) != 2 || len(s.ListUserKeys("usr_root", true)) != 0 {
		t.Fatal("key lists")
	}
	if _, ok := s.GetUserKey("usr_root", parent.ID); ok {
		t.Fatal("another user can read the key")
	}
	if got, ok := s.GetUserKey(alice.ID, parent.ID); !ok || got.Status != KeyDisabled {
		t.Fatalf("archived key %+v %v", got, ok)
	}
}

func TestAdjustAndNarrowKeyAccess(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	soon, later := testNow.Add(time.Hour), testNow.Add(2*time.Hour)
	base := KeyAccess{
		Projects: []string{"p1", "p2"}, NoProject: NoProjectPersonal, ModelAccess: modelAccess("model-a"),
		SourceAccess: tagAccess("standard"), ExpiresAt: &soon, AllowedCIDRs: []string{"192.0.2.0/24"},
	}
	for name, tc := range map[string]struct {
		change         func(*KeyAccess)
		narrow, adjust error
	}{
		"nothing":               {func(*KeyAccess) {}, nil, nil},
		"drop a project":        {func(a *KeyAccess) { a.Projects = []string{"p1"} }, nil, nil},
		"refuse without one":    {func(a *KeyAccess) { a.NoProject = NoProjectReject }, nil, nil},
		"allow without one":     {func(a *KeyAccess) { a.NoProject = NoProjectAllow }, ErrKeyWidened, nil},
		"own project by name":   {func(a *KeyAccess) { a.Projects, a.NoProject = []string{"~alice"}, NoProjectReject }, nil, nil},
		"no model":              {func(a *KeyAccess) { a.ModelAccess = &ModelAccess{} }, nil, nil},
		"another model":         {func(a *KeyAccess) { a.ModelAccess = modelAccess("model-a", "model-b") }, ErrKeyWidened, nil},
		"every model":           {func(a *KeyAccess) { a.ModelAccess = nil }, ErrKeyWidened, nil},
		"every model, all":      {func(a *KeyAccess) { a.ModelAccess = &ModelAccess{All: true} }, ErrKeyWidened, nil},
		"model out of scope":    {func(a *KeyAccess) { a.ModelAccess = modelAccess("model-c") }, ErrInvalidScope, ErrInvalidScope},
		"no source":             {func(a *KeyAccess) { a.SourceAccess = &SourceAccess{} }, nil, nil},
		"tag to an account":     {func(a *KeyAccess) { a.SourceAccess = accountAccess("std-1") }, ErrKeyWidened, nil},
		"every source":          {func(a *KeyAccess) { a.SourceAccess = nil }, ErrKeyWidened, nil},
		"source out of scope":   {func(a *KeyAccess) { a.SourceAccess = tagAccess("vip") }, ErrInvalidScope, ErrInvalidScope},
		"earlier expiry":        {func(a *KeyAccess) { a.ExpiresAt = ptr(testNow.Add(time.Minute)) }, nil, nil},
		"later expiry":          {func(a *KeyAccess) { a.ExpiresAt = &later }, ErrKeyWidened, nil},
		"no expiry":             {func(a *KeyAccess) { a.ExpiresAt = nil }, ErrKeyWidened, nil},
		"past expiry":           {func(a *KeyAccess) { a.ExpiresAt = &testNow }, ErrInvalidExpiry, ErrInvalidExpiry},
		"smaller range":         {func(a *KeyAccess) { a.AllowedCIDRs = []string{"192.0.2.128/25", "192.0.2.7"} }, nil, nil},
		"larger range":          {func(a *KeyAccess) { a.AllowedCIDRs = []string{"192.0.0.0/16"} }, ErrKeyWidened, nil},
		"any address":           {func(a *KeyAccess) { a.AllowedCIDRs = nil }, ErrKeyWidened, nil},
		"project out of scope":  {func(a *KeyAccess) { a.Projects = []string{"p3"} }, ErrInvalidScope, ErrInvalidScope},
		"another shape of key":  {func(a *KeyAccess) { *a = KeyAccess{BoundProject: "p1"} }, ErrInvalidKeyAccess, ErrInvalidKeyAccess},
		"an invalid no_project": {func(a *KeyAccess) { a.NoProject = "x" }, ErrInvalidKeyAccess, ErrInvalidKeyAccess},
	} {
		s, alice := keyStore(t)
		_, key := newKey(t, s, alice, "", base)
		if _, err := s.NarrowKeyAccess(alice.ID, key.ID, tc.change, testCatalog, byRoot, testNow); !errors.Is(err, tc.narrow) {
			t.Errorf("%s: narrow %v, want %v", name, err, tc.narrow)
		}
		if _, err := s.AdjustKeyAccess(alice.ID, key.ID, tc.change, testCatalog, byRoot, testNow); !errors.Is(err, tc.adjust) {
			t.Errorf("%s: adjust %v, want %v", name, err, tc.adjust)
		}
	}

	_, bound := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1"})
	rebind := func(a *KeyAccess) { a.BoundProject = "p2" }
	if _, err := s.NarrowKeyAccess(alice.ID, bound.ID, rebind, testCatalog, byRoot, testNow); !errors.Is(err, ErrKeyWidened) {
		t.Fatalf("narrow to another project: %v", err)
	}
	if got := must[KeyMeta](t)(s.AdjustKeyAccess(alice.ID, bound.ID, rebind, testCatalog, byRoot, testNow)); got.BoundProject != "p2" {
		t.Fatalf("rebound key %+v", got)
	}
	if _, err := s.NarrowKeyAccess("usr_root", bound.ID, rebind, testCatalog, byRoot, testNow); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("another owner: %v", err)
	}

	_, parent := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1", ModelAccess: modelAccess("model-a")})
	_, child := newKey(t, s, alice, parent.ID, KeyAccess{BoundProject: "p1", ModelAccess: &ModelAccess{}})
	if _, err := s.AdjustKeyAccess(alice.ID, child.ID, func(a *KeyAccess) { a.ModelAccess = modelAccess("model-b") }, testCatalog, byRoot, testNow); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("a child was widened past its parent: %v", err)
	}
	must[KeyMeta](t)(s.AdjustKeyAccess(alice.ID, child.ID, func(a *KeyAccess) { a.ModelAccess = modelAccess("model-a") }, testCatalog, byRoot, testNow))

	_, revoked := newKey(t, s, alice, "", KeyAccess{BoundProject: "p1", ModelAccess: modelAccess("model-b")})
	must[User](t)(s.SetUserOverrides(alice.ID, UserOverrides{RestrictModels: modelAccess("model-a")}, byRoot, testNow))
	must[KeyMeta](t)(s.NarrowKeyAccess(alice.ID, revoked.ID, func(a *KeyAccess) { a.ExpiresAt = &soon }, testCatalog, byRoot, testNow))
}

func TestStoreConcurrentKeyUse(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	secret, key := newKey(t, s, alice, "", KeyAccess{Projects: []string{"p1"}, SourceAccess: tagAccess("standard")})
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 50 {
				if v := s.AuthenticateKey(secret, testPeer, "p1", testTags, testNow); !v.Known || v.Reject != "" {
					t.Errorf("verdict %+v", v)
				}
				_, _ = s.AdjustKeyAccess(alice.ID, key.ID, func(a *KeyAccess) { a.ModelAccess = modelAccess("model-a") }, testCatalog, byRoot, testNow)
				_, _ = s.CreateProject(fmt.Sprintf("c-%d-%d", i, j), ProjectSettings{}, nil, byRoot, testNow)
				_ = s.ListUserKeys(alice.ID, true)
			}
		})
	}
	wg.Wait()
}
