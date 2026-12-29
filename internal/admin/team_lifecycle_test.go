package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func gatewayAccepts(h *Handler, secret string) bool {
	verdict := h.store.AuthenticateKey(secret, netip.MustParseAddr("10.0.0.1"), "", teamTags, h.now())
	return verdict.Known && verdict.Reject == ""
}

func issued(t *testing.T, answer map[string]any) (secret, id string) {
	t.Helper()
	secret, _ = answer["key"].(string)
	id, _ = answer["item"].(map[string]any)["id"].(string)
	if !strings.HasPrefix(secret, "gwk_") || id == "" {
		t.Fatalf("no key was issued: %v", answer)
	}
	return secret, id
}

func (p teamPerson) signedOut() bool {
	p.t.Helper()
	return p.send("GET", "my/account", "").Code == 401
}

func TestNewUsersMustChangeTheirPassword(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	created := admin.write("users", `{"username":"dora","role":"member","password":"`+fixturePassword+`"}`)
	if created["must_change_password"] != true || created["status"] != "active" {
		t.Fatalf("created %v", created)
	}
	if live := h.team.Projects.(*teamRuntime).live; len(live) != 1 {
		t.Fatalf("the personal project is not live: %v", live)
	} else if _, ok := live["~dora"]; !ok {
		t.Fatalf("the personal project is not live: %v", live)
	}
	dora := signedIn(t, h, "dora")
	for _, path := range []string{"my/sources", "my/projects", "my/calls", "my/keys", "users"} {
		wantCode(t, dora.send("GET", path, ""), 403, "password_change_required")
	}
	dora.refused("my/keys", `{"name":"early"}`, 403, "password_change_required")
	admin.refused("users", `{"username":"dora","role":"member","password":"`+fixturePassword+`"}`, 409, "name_conflict")
	for _, body := range []string{
		`{"username":"x y","role":"member","password":"` + fixturePassword + `"}`, `{"username":"erin","role":"owner","password":"` + fixturePassword + `"}`,
		`{"username":"erin","role":"member","password":"short"}`, `{"username":"erin","role":"member"}`, `{"username":"erin","role":"member","password":"` + fixturePassword + `","status":"disabled"}`,
	} {
		admin.refused("users", body, 400, "bad_request")
	}
	if _, known := h.store.UserByUsername("erin"); known {
		t.Fatal("a refused user was created")
	}
}

func TestResetEndsSessionsAndTokensButKeepsKeys(t *testing.T) {
	h := teamWorld(t)
	admin, alice, bob := signedIn(t, h, fixtureUsername), signedIn(t, h, "alice"), signedIn(t, h, "bob")
	secret, _ := issued(t, alice.write("my/keys", `{"name":"server","no_project":"personal"}`))
	token := alice.token()
	changed := admin.write("users/reset-password", `{"id":"{{user:alice}}","password":"`+fixturePassword+`"}`)
	if changed["must_change_password"] != true || !alice.signedOut() || bob.signedOut() || h.store.LookupToken(token, h.now()).Active || !gatewayAccepts(h, secret) {
		t.Fatalf("after the reset: %v", changed)
	}
	wantCode(t, signedIn(t, h, "alice").send("GET", "my/keys", ""), 403, "password_change_required")
	admin.refused("users/reset-password", `{"id":"{{user:admin}}","password":"`+fixturePassword+`"}`, 400, "bad_request")
	admin.refused("users/reset-password", `{"id":"usr_unknown","password":"`+fixturePassword+`"}`, 404, "not_found")
	if admin.signedOut() {
		t.Fatal("the administrator's own session ended")
	}
}

func TestDisablingIsPermanentForKeysTokensAndSessions(t *testing.T) {
	h := teamWorld(t)
	admin, alice := signedIn(t, h, fixtureUsername), signedIn(t, h, "alice")
	parent, id := issued(t, alice.write("my/keys", `{"name":"parent","no_project":"personal"}`))
	child, _ := issued(t, alice.write("my/keys/derive", `{"parent_id":"`+id+`","name":"child","no_project":"personal"}`))
	token := alice.token()
	if !gatewayAccepts(h, parent) || !gatewayAccepts(h, child) {
		t.Fatal("a new key is refused")
	}
	revoked := func(when string) {
		t.Helper()
		if !alice.signedOut() || h.store.LookupToken(token, h.now()).Active || gatewayAccepts(h, parent) || gatewayAccepts(h, child) {
			t.Fatalf("%s an old credential works", when)
		}
		for _, k := range h.store.ListUserKeys(alice.user.ID, true) {
			if k.Status != store.KeyDisabled {
				t.Fatalf("%s the key %s is %s", when, k.Name, k.Status)
			}
		}
	}
	if disabled := admin.write("users/disable", `{"id":"{{user:alice}}"}`); disabled["status"] != "disabled" {
		t.Fatal(disabled)
	}
	revoked("after disabling")
	enabled := admin.write("users/enable", `{"id":"{{user:alice}}","password":"new-password-2"}`)
	if enabled["status"] != "active" || enabled["must_change_password"] != true {
		t.Fatal(enabled)
	}
	revoked("after enabling")
	admin.refused("users/enable", `{"id":"{{user:alice}}","password":"`+fixturePassword+`"}`, 409, "user_not_disabled")
	admin.refused("keys/rotate", `{"id":"`+id+`"}`, 409, "key_not_active")
	admin.refused("keys/access", `{"id":"`+id+`","no_project":"reject"}`, 409, "key_not_active")
}

func TestRoleUpgradeClearsTheExtraGrants(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	admin.write("users/access", `{"id":"{{user:alice}}","extra_models":{"models":["vip-model"]},"restrict_sources":{"accounts":["std-1"]}}`)
	upgraded := admin.write("users/role", `{"id":"{{user:alice}}","role":"admin"}`)
	if upgraded["role"] != "admin" || upgraded["extra_sources"] != nil || upgraded["extra_models"] != nil || upgraded["restrict_sources"] == nil {
		t.Fatalf("upgraded %v", upgraded)
	}
	for _, field := range []string{`"extra_sources":{"accounts":["own-1"]}`, `"extra_models":{"models":["m"]}`} {
		admin.refused("users/access", `{"id":"{{user:alice}}",`+field+`}`, 400, "bad_request")
	}
	if member := admin.write("users/role", `{"id":"{{user:alice}}","role":"member"}`); member["extra_sources"] != nil || member["extra_models"] != nil {
		t.Fatalf("a demotion brought grants back: %v", member)
	}
	admin.write("users/access", `{"id":"{{user:alice}}","extra_models":{"models":["m"]}}`)
}

func TestTheLastActiveAdministratorIsProtected(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	admin.refused("users/role", `{"id":"{{user:admin}}","role":"member"}`, 409, "last_admin_protected")
	admin.refused("users/disable", `{"id":"{{user:admin}}"}`, 409, "last_admin_protected")
	if admin.signedOut() {
		t.Fatal("a refused change ended the session")
	}
	admin.write("users/role", `{"id":"{{user:alice}}","role":"admin"}`)
	admin.write("users/role", `{"id":"{{user:admin}}","role":"member"}`)
	if !admin.signedOut() {
		t.Fatal("a demoted administrator kept the session")
	}
	wantCode(t, signedIn(t, h, fixtureUsername).send("GET", "users", ""), 403, "forbidden")
	alice := signedIn(t, h, "alice")
	alice.refused("users/role", `{"id":"{{user:alice}}","role":"member"}`, 409, "last_admin_protected")
}

func TestGroupUpdatesApplyTogetherOrNotAtAll(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	before := admin.read("groups/research")
	for body, want := range map[string]struct {
		status int
		code   string
	}{
		`{"name":"research","description":"changed","members":["{{user:alice}}","usr_unknown"]}`:    {404, "not_found"},
		`{"name":"research","description":"changed","new_name":"vip"}`:                              {409, "name_conflict"},
		`{"name":"research","description":"changed","source_access":{"all":true,"accounts":["x"]}}`: {400, "bad_request"},
		`{"name":"research","description":"changed","source_access":{"tags":["x"]}}`:                {400, "bad_request"},
		`{"name":"research"}`:                        {400, "bad_request"},
		`{"name":"missing","description":"changed"}`: {404, "not_found"},
	} {
		admin.refused("groups/update", body, want.status, want.code)
	}
	if after := admin.read("groups/research"); !equalJSON(t, before, after) {
		t.Fatalf("a refused update changed the group: %v", after)
	}
	changed := admin.write("groups/update", `{"name":"research","new_name":"science","members":["{{user:alice}}","{{user:bob}}"],"model_access":{"all":true}}`)
	if changed["name"] != "science" || changed["description"] != "Research team" || !equalJSON(t, changed["model_access"], modelAccessView{All: true, Models: []string{}}) || len(changed["members"].([]any)) != 2 {
		t.Fatalf("changed %v", changed)
	}
	wantCode(t, admin.send("GET", "groups/research", ""), 404, "not_found")
}

func TestConfiguredProjectsAreReadOnly(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	if p := admin.read("projects/eval"); p["origin"] != "config" || p["created_at"] != nil {
		t.Fatalf("project %v", p)
	}
	admin.refused("projects/update", `{"name":"eval","policy":"standard"}`, 409, "config_read_only")
	admin.refused("projects/delete", `{"name":"eval"}`, 409, "config_read_only")
	admin.refused("projects/create", `{"name":"eval"}`, 409, "name_conflict")
	admin.refused("projects/update", `{"name":"missing","policy":"standard"}`, 404, "not_found")
	admin.refused("projects/create", `{"name":"~alice"}`, 400, "bad_request")
	admin.write("projects/members/grant", `{"user_id":"{{user:bob}}","project":"eval"}`)
	if projects := signedIn(t, h, "bob").read("my/projects")["projects"].([]any); len(projects) != 3 {
		t.Fatalf("bob's projects: %v", projects)
	}
	admin.write("projects/members/revoke", `{"user_id":"{{user:bob}}","project":"eval"}`)
	wantCode(t, signedIn(t, h, "bob").send("GET", "my/projects/eval", ""), 404, "not_found")
}

func TestStoredProjectChangesReachTheRunningGateway(t *testing.T) {
	h := teamWorld(t)
	admin, runtime := signedIn(t, h, fixtureUsername), h.team.Projects.(*teamRuntime)
	admin.write("projects/create", `{"name":"fresh","policy":"standard","deadline":"30s","max_concurrency":1,"queue_limit":4,"queue_wait_s":5}`)
	if p := runtime.live["fresh"]; p.Policy != "standard" || p.Limits.QueueWait != 5*time.Second || !p.Written.QueueWait || p.Limits.QueueLimit != 4 {
		t.Fatalf("live project %+v", p)
	}
	changed := admin.write("projects/update", `{"name":"fresh","queue_wait_s":null,"max_concurrency":2}`)
	if p := runtime.live["fresh"]; p.Policy != "standard" || p.Written.QueueWait || p.Limits.MaxConcurrency != 2 || changed["deadline"] != "30s" {
		t.Fatalf("live project %+v, answer %v", p, changed)
	}
	runtime.refuse = &engine.ConflictError{Reason: "taken", Names: []string{"fresh"}}
	admin.refused("projects/update", `{"name":"fresh","policy":"fast"}`, 409, "config_read_only")
	admin.refused("projects/delete", `{"name":"fresh"}`, 409, "config_read_only")
	admin.refused("projects/create", `{"name":"other"}`, 409, "name_conflict")
	runtime.refuse = nil
	admin.write("projects/members/grant", `{"user_id":"{{user:alice}}","project":"fresh"}`)
	admin.write("projects/delete", `{"name":"fresh"}`)
	if _, live := runtime.live["fresh"]; live {
		t.Fatal("a deleted project is still live")
	}
	alice := signedIn(t, h, "alice")
	wantCode(t, alice.send("GET", "my/projects/fresh", ""), 404, "not_found")
}

func TestNewKeysNeverTakeAStaticKeyID(t *testing.T) {
	for _, row := range []struct{ who, path, body string }{
		{fixtureUsername, "keys", `{"owner_id":"{{user:alice}}","name":"new"}`},
		{fixtureUsername, "keys/derive", `{"parent_id":"{{key:laptop}}","name":"new"}`},
		{"alice", "my/keys", `{"name":"new"}`},
		{"alice", "my/keys/derive", `{"parent_id":"{{key:laptop}}","name":"new"}`},
	} {
		t.Run(row.path, func(t *testing.T) {
			h := teamWorld(t)
			person, before := signedIn(t, h, row.who), h.store.ListKeys(true)
			body := fillTeamPlaceholders(t, h, row.body)
			takeNextKeyIDs(t, h)
			person.refused(row.path, body, 409, "name_conflict")
			if !equalJSON(t, before, h.store.ListKeys(true)) {
				t.Fatal("a refused key was stored")
			}
			free := standardGateway()
			free.view.service = fakeKeys{err: errFixtureRead}
			h.reads.Gateway = func() GatewayView { return free.view }
			person.refused(row.path, body, 500, "internal_error")
		})
	}
}

func TestStaticKeyIDsAreReadFromTheRunningGateway(t *testing.T) {
	h := teamWorld(t)
	gateway := standardGateway()
	gateway.view.service = fakeKeys{infos: []authapi.KeyInfo{{ID: "lab"}, {ID: "night"}}}
	h.reads.Gateway = func() GatewayView { return gateway.view }
	catalog, err := h.keyCatalog(t.Context())
	if err != nil || !catalog.IDTaken("lab") || !catalog.IDTaken("night") || catalog.IDTaken("other") || !catalog.ModelExists("VIP-Model") || catalog.ModelExists("no-such") {
		t.Fatalf("catalog: %v", err)
	}
}

func TestDerivedKeysStayInsideTheirParent(t *testing.T) {
	h := teamWorld(t)
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	for _, person := range []teamPerson{alice, admin} {
		path := "my/keys/derive"
		if person.user.Role == store.RoleAdmin {
			path = "keys/derive"
		}
		person.refused(path, `{"parent_id":"{{key:ci}}","name":"deep"}`, 400, "key_depth_exceeded")
		person.refused(path, `{"parent_id":"{{key:laptop}}","name":"wide","projects":["eval"]}`, 400, "invalid_scope")
		person.refused(path, `{"parent_id":"{{key:laptop}}","name":"wide","no_project":"allow"}`, 400, "invalid_scope")
		person.refused(path, `{"parent_id":"{{key:old}}","name":"late"}`, 409, "key_not_active")
	}
	alice.write("my/keys/disable", `{"id":"{{key:laptop}}"}`)
	for _, name := range []string{"laptop", "ci"} {
		if k := keyNamed(t, h, name); k.Status != store.KeyDisabled {
			t.Fatalf("%s is %s", name, k.Status)
		}
	}
	if keys := alice.read("my/keys")["keys"].([]any); len(keys) != 0 {
		t.Fatalf("archived keys are listed: %v", keys)
	}
	if keys := alice.read("my/keys?include_archived=true")["keys"].([]any); len(keys) != 3 {
		t.Fatalf("archived keys are missing: %v", keys)
	}
}

func TestMembersOnlyNarrowWhatAdministratorsMayWiden(t *testing.T) {
	h := teamWorld(t)
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	widenings := []string{
		`"projects":["shared","eval"]`, `"no_project":"allow"`, `"model_access":null`, `"source_access":null`, `"source_access":{"source_tags":["standard"],"accounts":["own-1","std-1"]}`,
		`"allowed_cidrs":[]`, `"allowed_cidrs":["0.0.0.0/0"]`,
	}
	before := keyNamed(t, h, "laptop")
	for _, field := range widenings {
		alice.refused("my/keys/narrow", `{"id":"{{key:laptop}}",`+field+`}`, 400, "invalid_scope")
	}
	alice.refused("my/keys/narrow", `{"id":"{{key:laptop}}"}`, 400, "bad_request")
	alice.refused("my/keys/narrow", `{"id":"{{key:laptop}}","name":"renamed"}`, 400, "bad_request")
	if !equalJSON(t, before, keyNamed(t, h, "laptop")) {
		t.Fatal("a refused change was stored")
	}
	for _, field := range widenings {
		admin.write("keys/access", `{"id":"{{key:laptop}}",`+field+`}`)
	}
	admin.refused("keys/access", `{"id":"{{key:laptop}}","projects":["hidden"]}`, 400, "invalid_scope")
	narrowed := alice.write("my/keys/narrow", `{"id":"{{key:laptop}}","projects":["shared"],"no_project":"reject","model_access":{"models":["m"]},"source_access":{"source_tags":["standard"]},"expires_at":"2026-02-01T00:00:00Z","allowed_cidrs":["10.9.0.0/16"]}`)
	if !equalJSON(t, narrowed["projects"], []string{"shared"}) || narrowed["no_project"] != "reject" || narrowed["expires_at"] != "2026-02-01T00:00:00.000Z" {
		t.Fatalf("narrowed %v", narrowed)
	}
	alice.refused("my/keys/narrow", `{"id":"{{key:laptop}}","expires_at":null}`, 400, "invalid_scope")
	alice.refused("my/keys/narrow", `{"id":"{{key:laptop}}","expires_at":"2026-02-01T08:00:00+08:00"}`, 400, "bad_request")
}

func TestKeySecretsAppearOnceAndNeverInLogs(t *testing.T) {
	h := teamWorld(t)
	logs := captureLogs(h)
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	var secrets []string
	keep := func(answer map[string]any) string {
		secret, id := issued(t, answer)
		secrets = append(secrets, secret)
		return id
	}
	own := keep(alice.write("my/keys", `{"name":"server","no_project":"personal"}`))
	keep(alice.write("my/keys/derive", `{"parent_id":"`+own+`","name":"job","no_project":"personal"}`))
	if rotated := keep(alice.write("my/keys/rotate", `{"id":"`+own+`"}`)); rotated != own {
		t.Fatalf("rotation changed the ID from %s to %s", own, rotated)
	}
	if gatewayAccepts(h, secrets[0]) || !gatewayAccepts(h, secrets[2]) {
		t.Fatal("rotation did not replace the secret")
	}
	theirs := keep(admin.write("keys", `{"owner_id":"{{user:bob}}","name":"given"}`))
	keep(admin.write("keys/derive", `{"parent_id":"`+theirs+`","name":"given-child"}`))
	keep(admin.write("keys/rotate", `{"id":"`+theirs+`"}`))
	admin.write("users/reset-password", `{"id":"{{user:bob}}","password":"`+fixturePassword+`"}`)
	var seen strings.Builder
	for _, path := range []string{"keys?include_archived=true", "keys/" + own, "keys?owner={{user:bob}}", "users", "users/{{user:bob}}", "groups", "projects", "config"} {
		seen.Write(admin.send("GET", path, "").Body.Bytes())
	}
	for _, path := range []string{"my/keys?include_archived=true", "my/keys/" + own} {
		seen.Write(alice.send("GET", path, "").Body.Bytes())
	}
	seen.WriteString(logs.String())
	for _, secret := range append(secrets, fixturePassword, fixtureHash(t)) {
		if strings.Contains(seen.String(), secret) {
			t.Fatal("a secret is shown again")
		}
	}
	for _, field := range []string{`"hash"`, `"password_hash"`, `"secret"`, `"secret_hash"`, "argon2"} {
		if strings.Contains(seen.String(), field) {
			t.Fatalf("an answer or a log holds %s", field)
		}
	}
	for _, text := range []string{"create_my_key", "rotate_key", "reset_user_password", own, theirs} {
		if !strings.Contains(logs.String(), text) {
			t.Fatalf("the log lacks %s", text)
		}
	}
}

type changingBody struct {
	io.Reader
	change func()
}

func (b *changingBody) Read(p []byte) (int, error) {
	if b.change != nil {
		b.change()
		b.change = nil
	}
	return b.Reader.Read(p) //nolint:wrapcheck
}

func (*changingBody) Close() error { return nil }

type callerChange struct {
	name   string
	apply  func(*Handler, store.User, store.AuditActor) error
	status int
	code   string
}

func callerChanges() []callerChange {
	return []callerChange{
		{"disabled", func(h *Handler, u store.User, by store.AuditActor) error {
			_, err := h.store.DisableUser(u.ID, by, h.now())
			return err //nolint:wrapcheck
		}, 401, "unauthorized"},
		{"signed out", func(h *Handler, u store.User, _ store.AuditActor) error { h.sessions.revokeUser(u.ID); return nil }, 401, "unauthorized"},
		{"demoted", func(h *Handler, u store.User, by store.AuditActor) error {
			_, err := h.store.SetUserRole(u.ID, store.RoleMember, by, h.now())
			return err //nolint:wrapcheck
		}, 401, "unauthorized"},
	}
}

func secondAdmin(t *testing.T, h *Handler) (teamPerson, store.AuditActor) {
	t.Helper()
	by := store.AuditActor{UserID: userNamed(t, h, fixtureUsername).ID, AuthMethod: store.AuthSession}
	if _, err := h.store.SetUserRole(userNamed(t, h, "alice").ID, store.RoleAdmin, by, h.now()); err != nil {
		t.Fatal(err)
	}
	return signedIn(t, h, "alice"), by
}

func wantNothingNamedLate(t *testing.T, h *Handler) {
	t.Helper()
	state, err := json.Marshal([]any{h.store.ListUsers(), h.store.ListGroups(), h.store.ListProjects(), h.store.ListKeys(true)})
	if err != nil || strings.Contains(string(state), `"late"`) {
		t.Fatalf("a refused write was stored: %v", err)
	}
}

func TestWritesCheckTheCallerAgainAfterTheBody(t *testing.T) {
	for _, change := range callerChanges() {
		for path, body := range map[string]string{
			"groups/create": `{"name":"late"}`, "projects/create": `{"name":"late"}`, "keys": `{"owner_id":"{{user:bob}}","name":"late"}`,
			"users": `{"username":"late","role":"member","password":"` + fixturePassword + `"}`,
		} {
			t.Run(change.name+" "+path, func(t *testing.T) {
				h := teamWorld(t)
				alice, by := secondAdmin(t, h)
				var failure error
				late := &changingBody{Reader: strings.NewReader(fillTeamPlaceholders(t, h, body)), change: func() { failure = change.apply(h, alice.user, by) }}
				w := alice.send("POST", path, "", func(r *http.Request) { r.Body, r.ContentLength = late, -1 })
				if wantCode(t, w, change.status, change.code); failure != nil {
					t.Fatal(failure)
				}
				wantNothingNamedLate(t, h)
			})
		}
	}
}

func TestADemotionAfterTheBodyEndsTheTokenToo(t *testing.T) {
	h := teamWorld(t)
	alice, by := secondAdmin(t, h)
	var failure error
	late := &changingBody{Reader: strings.NewReader(`{"name":"late"}`), change: func() {
		_, failure = h.store.SetUserRole(alice.user.ID, store.RoleMember, by, h.now())
	}}
	w := request(t, h, alice.token(), "POST", routePrefix+"groups/create", "", func(r *http.Request) { r.Body, r.ContentLength = late, -1 })
	if wantCode(t, w, 401, "unauthorized"); failure != nil {
		t.Fatal(failure)
	}
	wantNothingNamedLate(t, h)
}

func TestTheStoreChecksTheCallerAgainWhenItCommits(t *testing.T) {
	for _, change := range callerChanges() {
		t.Run(change.name, func(t *testing.T) {
			h := teamWorld(t)
			alice, by := secondAdmin(t, h)
			view := standardGateway().view
			var failure error
			changed := false
			h.reads.Gateway = func() GatewayView {
				if !changed {
					changed, failure = true, change.apply(h, alice.user, by)
				}
				return view
			}
			w := alice.send("POST", "keys", `{"owner_id":"{{user:bob}}","name":"late"}`)
			if wantCode(t, w, change.status, change.code); failure != nil || !changed {
				t.Fatalf("changed %t: %v", changed, failure)
			}
			wantNothingNamedLate(t, h)
		})
	}
}
