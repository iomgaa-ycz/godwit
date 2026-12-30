package admin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

type worldTags map[string][]string

func (w worldTags) AccountSourceTags() authapi.AccountSourceTagsSnapshot {
	return authapi.AccountSourceTagsSnapshot{ByAccount: w}
}

var teamTags = worldTags{"own-1": {}, "std-1": {"eu", "standard"}, "vip-1": {"vip"}}

type teamRuntime struct {
	fakeRuntime
	names []string
}

func (r *teamRuntime) ConfiguresProject(name string) bool { return slices.Contains(r.names, name) }

type teamBackend struct {
	callsBackend
	accounts []engine.AdminAccount
}

func (b *teamBackend) AdminAccounts(time.Time) []engine.AdminAccount { return b.accounts }

func teamAccounts(b *backend) []engine.AdminAccount {
	account := func(id string, models ...string) engine.AdminAccount {
		a := b.account(id)
		a.Models, a.ConfiguredModels, a.Servable = models, models, models
		return a
	}
	own, standard, vip := account("own-1", "m", "n"), account("std-1", "n", "m", "vip-model"), account("vip-1", "m", "vip-model")
	own.ModelCooldowns = map[string]time.Time{"n": stateFixtureNow.Add(90 * time.Second), "vip-model": stateFixtureNow.Add(time.Hour), "m": stateFixtureNow.Add(-time.Second)}
	own.Servable = []string{"m"}
	standard.Admission.InFlight, standard.Admission.Queued = 2, 1
	return []engine.AdminAccount{vip, standard, own}
}

type stateImage struct {
	files map[string][]byte
	err   error
}

func buildTeamState() (image stateImage) {
	dir, err := os.MkdirTemp("", "godwit-team-state-")
	if err != nil {
		return stateImage{err: err}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	s, err := store.Open(dir)
	if err != nil {
		return stateImage{err: err}
	}
	if err := errors.Join(fillTeamState(s), s.Close()); err != nil {
		return stateImage{err: err}
	}
	entries, err := os.ReadDir(dir)
	image = stateImage{files: map[string][]byte{}, err: err}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec
		image.files[e.Name()], image.err = raw, errors.Join(image.err, err)
	}
	return image
}

type fixtureSteps struct{ err error }

func step[T any](f *fixtureSteps, run func() (T, error)) (out T) {
	if f.err == nil {
		out, f.err = run()
	}
	return out
}

func fillTeamState(s *store.Store) error {
	f, day := &fixtureSteps{}, stateFixtureNow.Add(-24*time.Hour)
	hash := step(f, fixtureHashOnce)
	admin := step(f, func() (store.User, error) {
		return s.InitFirstAdminWithHash(fixtureUsername, hash, store.AuditActor{AuthMethod: store.AuthCLIOffline}, day)
	})
	actor := store.AuditActor{UserID: admin.ID, AuthMethod: store.AuthSession}
	users := map[string]store.User{}
	for _, name := range []string{"alice", "bob", "carol"} {
		u := step(f, func() (store.User, error) { return s.CreateUser(name, fixturePassword, store.RoleMember, actor, day) })
		users[name] = step(f, func() (store.User, error) {
			return s.ChangeOwnPasswordWithHash(u.ID, hash, store.AuditActor{UserID: u.ID, AuthMethod: store.AuthSession}, day)
		})
	}
	alice, bob, carol := users["alice"].ID, users["bob"].ID, users["carol"].ID
	step(f, func() (store.User, error) {
		return s.SetUserOverrides(alice, store.UserOverrides{ExtraSources: &store.SourceAccess{Accounts: []string{"own-1"}}}, actor, day)
	})
	step(f, func() (store.Group, error) {
		return s.CreateGroup(store.GroupSettings{Name: "research", Description: "Research team", SourceAccess: &store.SourceAccess{SourceTags: []string{"standard"}}, ModelAccess: &store.ModelAccess{Models: []string{"m", "n"}}}, []string{alice}, actor, day)
	})
	step(f, func() (store.Group, error) {
		return s.CreateGroup(store.GroupSettings{Name: "vip", SourceAccess: &store.SourceAccess{SourceTags: []string{"vip"}}}, []string{bob}, actor, day)
	})
	concurrent := 3
	step(f, func() (store.Project, error) {
		return s.CreateProject("shared", store.ProjectSettings{Policy: "standard", Deadline: "90s", Models: []string{"n", "m", "vip-model"}, Accounts: []string{"std-1", "vip-1"}, MaxConcurrency: &concurrent}, nil, actor, day)
	})
	step(f, func() (store.Project, error) {
		return s.CreateProject("hidden", store.ProjectSettings{}, nil, actor, day)
	})
	step(f, func() (store.Project, error) {
		return s.CreateProject("departed", store.ProjectSettings{}, nil, actor, day)
	})
	for user, projects := range map[string][]string{alice: {"eval", "shared"}, bob: {"hidden"}} {
		for _, project := range projects {
			step(f, func() (store.Membership, error) {
				return s.AddMembership(user, project, func(name string) bool { return name == "eval" }, actor, day)
			})
		}
	}
	catalog := store.KeyCatalog{SourceTags: teamTags}
	key := func(owner, parent, name string, after time.Duration, access store.KeyAccess) store.KeyMeta {
		return step(f, func() (store.KeyMeta, error) {
			if parent != "" {
				_, k, err := s.DeriveKey(owner, parent, name, access, catalog, actor, day.Add(after))
				return k, err //nolint:wrapcheck
			}
			_, k, err := s.CreateKey(owner, name, access, catalog, actor, day.Add(after))
			return k, err //nolint:wrapcheck
		})
	}
	old := key(alice, "", "old", time.Hour, store.KeyAccess{BoundProject: "shared"})
	step(f, func() (store.KeyMeta, error) { return s.DisableKey(alice, old.ID, actor, day.Add(2*time.Hour)) })
	laptop := key(alice, "", "laptop", 3*time.Hour, store.KeyAccess{
		Projects: []string{"shared"}, NoProject: store.NoProjectPersonal, ModelAccess: &store.ModelAccess{Models: []string{"m", "n"}},
		SourceAccess: &store.SourceAccess{SourceTags: []string{"standard"}, Accounts: []string{"own-1"}}, AllowedCIDRs: []string{"10.0.0.0/8"},
	})
	key(alice, laptop.ID, "ci", 4*time.Hour, store.KeyAccess{Projects: []string{"shared"}})
	key(bob, "", "bob-key", 5*time.Hour, store.KeyAccess{Projects: []string{"hidden"}})
	key(carol, "", "carol-key", 6*time.Hour, store.KeyAccess{})
	step(f, func() (store.User, error) { return s.DisableUser(carol, actor, day.Add(7*time.Hour)) })
	return f.err
}

var teamState = sync.OnceValue(buildTeamState)

func openTeamStore(t *testing.T) *store.Store {
	t.Helper()
	image := teamState()
	if image.err != nil {
		t.Fatal(image.err)
	}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, raw := range image.files {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func userNamed(t *testing.T, h *Handler, name string) store.User {
	t.Helper()
	u, ok := h.store.UserByUsername(name)
	if !ok {
		t.Fatalf("no user %q", name)
	}
	return u
}

func keyNamed(t *testing.T, h *Handler, name string) store.KeyMeta {
	t.Helper()
	keys := h.store.ListKeys(true)
	i := slices.IndexFunc(keys, func(k store.KeyMeta) bool { return k.Name == name })
	if i < 0 {
		t.Fatalf("no key %q", name)
	}
	return keys[i]
}

func teamCalls(t *testing.T, h *Handler) ([]ledgerapi.Summary, []ledgerapi.AdminCallDetail) {
	t.Helper()
	rename := func(s ledgerapi.Summary, project, key string) ledgerapi.Summary {
		call := *s.Record.Call
		call.Project, call.KeyID, call.Attempts = project, keyNamed(t, h, key).ID, slices.Clone(call.Attempts)
		for i := range call.Attempts {
			call.Attempts[i].Account = map[string]string{"a1": "vip-1", "a2": "own-1"}[call.Attempts[i].Account]
		}
		call.Waits = slices.Clone(call.Waits)
		for i := range call.Waits {
			call.Waits[i].Account = "vip-1"
		}
		s.Record.Call = &call
		s.Record.AccountID = map[string]string{"a1": "vip-1", "a2": "own-1"}[s.Record.AccountID]
		return s
	}
	first, foreign, last := rename(recoveredSummary(), "shared", "laptop"), rename(firstTrySummary(), "hidden", "bob-key"), rename(exhaustedSummary(), "departed", "old")
	first.Record.Call.SentHeaders = map[string]string{
		"X-Godwit-Call-Id": "17", "X-Godwit-Outcome": "success", "X-Godwit-Policy": "standard", "X-Godwit-Model": "m", "X-Godwit-Upstream-Model": "m", "X-Godwit-Project": "shared",
		"X-Godwit-Account": "own-1", "X-Godwit-Request-Id": "private-request", "X-Godwit-Error": "private error",
	}
	last.Record.Call.SentHeaders = map[string]string{"X-Godwit-Outcome": "exhausted", "X-Godwit-Account": "vip-1"}
	running := runningDetails()
	running[0].Call.Project, running[0].Call.KeyID = "shared", keyNamed(t, h, "ci").ID
	running[0].Call.LastFailure.Account, running[0].Attempts[0].Account, running[0].Waits[0].Account = "vip-1", "vip-1", "vip-1"
	running[1].Call.Project, running[1].Call.KeyID, running[1].Call.Account = "hidden", keyNamed(t, h, "bob-key").ID, "vip-1"
	return []ledgerapi.Summary{first, foreign, last}, running
}

func teamWorld(t *testing.T) *Handler {
	t.Helper()
	h, _, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	h.store = openTeamStore(t)
	gateway := standardGateway()
	config := gateway.config()
	config.apply(h)
	configured := []string{"bare"}
	for _, p := range gateway.view.projects {
		configured = append(configured, p.Name)
	}
	TeamConfig{Projects: &teamRuntime{fakeRuntime: fakeRuntime{live: map[string]engine.Project{}}, names: configured}, SourceTags: teamTags}.apply(h)
	summaries, running := teamCalls(t, h)
	h.backend = &teamBackend{callsBackend: callsBackend{backend: b, measures: callsMeasures, start: callsProcessStart, details: running}, accounts: teamAccounts(b)}
	h.setCalls(CallsConfig{Location: time.UTC, Ledger: callsLedger(summaries)})
	return h
}

type takenKeys struct {
	t   *testing.T
	ids []string
}

func (k takenKeys) ListKeys(context.Context) ([]authapi.KeyInfo, error) {
	infos := make([]authapi.KeyInfo, len(k.ids))
	for i, id := range k.ids {
		infos[i] = authapi.KeyInfo{ID: id}
	}
	cryptotest.SetGlobalRandom(k.t, 7)
	return infos, nil
}

func takeNextKeyIDs(t *testing.T, h *Handler) {
	t.Helper()
	service := takenKeys{t: t}
	cryptotest.SetGlobalRandom(t, 7)
	_, _, err := h.store.CreateKey(userNamed(t, h, "alice").ID, "probe", store.KeyAccess{}, store.KeyCatalog{IDTaken: func(id string) bool {
		service.ids = append(service.ids, id)
		return true
	}}, store.AuditActor{}, h.now())
	if !errors.Is(err, store.ErrNameConflict) || len(service.ids) == 0 {
		t.Fatalf("probe for the next key IDs: %v", err)
	}
	w := standardGateway()
	w.view.service = service
	h.reads.Gateway = func() GatewayView { return w.view }
}

func addKeys(t *testing.T, h *Handler, owner string, n int, at time.Time) {
	t.Helper()
	for i := range n {
		when := at.Add(-time.Duration(i) * 2 * store.KeyCreateWindow)
		if n <= store.KeyCreateLimit {
			when = at
		}
		if _, _, err := h.store.CreateKey(userNamed(t, h, owner).ID, "extra", store.KeyAccess{}, store.KeyCatalog{}, store.AuditActor{}, when); err != nil {
			t.Fatal(err)
		}
	}
}

func addSlashProject(t *testing.T, h *Handler) {
	t.Helper()
	if _, err := h.store.CreateProject("lab/eval", store.ProjectSettings{Deadline: "5m"}, nil, store.AuditActor{}, h.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.AddMembership(userNamed(t, h, "alice").ID, "lab/eval", nil, store.AuditActor{}, h.now()); err != nil {
		t.Fatal(err)
	}
}

func teamCostedCalls(t *testing.T, h *Handler) []ledgerapi.Summary {
	t.Helper()
	names := map[string]string{"alpha": "shared", "beta": "eval", "gamma": "~alice", "delta": "departed", "a1": "vip-1", "a2": "own-1", "a3": "vip-1"}
	foreign := costedCall{"70", "hidden", "success", "a1 - 1 999 999 catalog"}.summary(t, names, keyNamed(t, h, "bob-key").ID)
	return append([]ledgerapi.Summary{foreign}, costedSummaries(t, names, keyNamed(t, h, "laptop").ID)...)
}

func teamFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	h := teamWorld(t)
	actor, scenario, _ := strings.Cut(strings.TrimSuffix(name, "_cookie"), "_")
	username := fixtureUsername
	if actor == "member" {
		username = "alice"
	}
	var permissions []string
	switch scenario {
	case "", "cookie":
	case "insecure_transport":
		h.remote = true
	case "narrow_token":
		permissions = []string{"auth.manage_own_tokens"}
	case "slash_project":
		addSlashProject(t, h)
	case "key_limit":
		expiredAt := h.now().Add(-24 * time.Hour)
		if _, _, err := h.store.CreateKey(userNamed(t, h, "alice").ID, "expired", store.KeyAccess{ExpiresAt: &expiredAt}, store.KeyCatalog{}, store.AuditActor{}, h.now().Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
		active := 0
		for _, k := range h.store.ListUserKeys(userNamed(t, h, "alice").ID, false) {
			if k.ExpiresAt == nil || h.now().Before(*k.ExpiresAt) {
				active++
			}
		}
		addKeys(t, h, "alice", store.MaxActiveKeysPerUser-active, h.now().Add(-time.Hour))
	case "key_rate":
		addKeys(t, h, "alice", store.KeyCreateLimit, h.now())
	case "key_taken":
		takeNextKeyIDs(t, h)
	case "pricing":
		h.setCalls(CallsConfig{Location: time.UTC, Ledger: callsLedger(teamCostedCalls(t, h))})
		pricedBy(&pricingtest.FakeTable{Snapshot: pricingapi.State{Display: configDisplay}}).apply(h)
	case "ledger_unavailable":
		h.setCalls(CallsConfig{Location: time.UTC})
	case "ledger_not_ready", "ledger_failed":
		failure := map[string]error{"ledger_not_ready": ledgerapi.ErrNotReady, "ledger_failed": errFixtureRead}[scenario]
		h.setCalls(CallsConfig{Location: time.UTC, Ledger: func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
			return ledgerapi.Result{}, failure
		}})
	default:
		if !strings.HasPrefix(scenario, "budgets") {
			t.Fatalf("unknown team fixture %q", name)
		}
		addBudgets(t, h, scenario)
	}
	return h, issueToken(t, h.store, userNamed(t, h, username).ID, permissions, nil, h.now())
}

func isTeamFixture(name string) bool {
	actor, _, _ := strings.Cut(name, "_")
	return actor == "team" || actor == "member"
}

var teamPlaceholder = regexp.MustCompile(`\{\{(user|key):([a-z-]+)\}\}`)

func fillTeamPlaceholders(t *testing.T, h *Handler, text string) string {
	t.Helper()
	return teamPlaceholder.ReplaceAllStringFunc(text, func(found string) string {
		part := teamPlaceholder.FindStringSubmatch(found)
		if part[1] == "user" {
			return userNamed(t, h, part[2]).ID
		}
		return keyNamed(t, h, part[2]).ID
	})
}

func fixtureSession(t *testing.T, h *Handler, fixture string) string {
	t.Helper()
	if fixture != "cookie" && !strings.HasSuffix(fixture, "_cookie") {
		return ""
	}
	username := fixtureUsername
	if strings.HasPrefix(fixture, "member_") {
		username = "alice"
	}
	session, _, err := h.sessions.create(userNamed(t, h, username), h.now())
	if err != nil {
		t.Fatal(err)
	}
	return session
}
