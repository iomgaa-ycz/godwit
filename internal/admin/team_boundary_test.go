package admin

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestUserRoutesNeedASecureTransportForEveryCredential(t *testing.T) {
	h := teamWorld(t)
	h.remote = true
	token := signedIn(t, h, fixtureUsername).token()
	for _, route := range []struct{ method, path string }{
		{"GET", "users"}, {"POST", "users"}, {"POST", "users/reset-password"}, {"POST", "users/enable"},
	} {
		for name, credential := range map[string]string{"no credential": "", "administrator token": token, "unknown token": "gwa_unknown"} {
			w := request(t, h, credential, route.method, routePrefix+route.path, `{}`, nil)
			if wantCode(t, w, 403, "insecure_transport"); len(h.peers) != 0 || h.loopback.failures != 0 {
				t.Fatalf("%s %s with %s left authentication state", route.method, route.path, name)
			}
		}
	}
	if w := request(t, h, token, "GET", routePrefix+"groups", "", nil); w.Code != 200 {
		t.Fatalf("a token on another route: %d", w.Code)
	}
}

func TestProjectNamesWithSlashesAreOnePathSegment(t *testing.T) {
	h := teamWorld(t)
	admin, alice, bob := signedIn(t, h, fixtureUsername), signedIn(t, h, "alice"), signedIn(t, h, "bob")
	for _, name := range []string{"lab/eval", "lab//eval", "../users", "50% done/ü"} {
		admin.write("projects/create", `{"name":"`+name+`"}`)
		admin.write("projects/members/grant", `{"user_id":"{{user:alice}}","project":"`+name+`"}`)
	}
	for path, name := range map[string]string{
		"lab%2Feval": "lab/eval", "lab%2feval": "lab/eval", "lab%2F%2Feval": "lab//eval", "%2E%2E%2Fusers": "../users", "50%25%20done%2F%C3%BC": "50% done/ü",
	} {
		if p := admin.read("projects/" + path); p["name"] != name {
			t.Fatalf("projects/%s: %v", path, p["name"])
		}
		if p := alice.read("my/projects/" + path); p["name"] != name {
			t.Fatalf("my/projects/%s: %v", path, p["name"])
		}
		wantCode(t, bob.send("GET", "my/projects/"+path, ""), 404, "not_found")
	}
	for _, path := range []string{"projects/lab/eval", "projects/lab%252Feval", "projects/lab%2Fother", "projects/lab%2Feval/", "projects/%2E%2E/users", "projects%2Fshared", "keys/a%2Fb", "users/a%2Fb", "groups/a%2Fb"} {
		wantCode(t, admin.send("GET", path, ""), 404, "not_found")
	}
	for _, path := range []string{"my/projects/lab/eval", "my/calls/1%2F7", "my/keys/a%2Fb"} {
		wantCode(t, alice.send("GET", path, ""), 404, "not_found")
	}
	wantCode(t, admin.send("DELETE", "projects/lab%2Feval", ""), 405, "method_not_allowed")
}

func TestRoutesRefuseBrokenEscapes(t *testing.T) {
	table, err := newRouteTable(defaultRoutes())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"projects/a%", "projects/a%2", "projects/%zz", "%zz/a", "accounts/%2"} {
		if rt, _, status := table.match("GET", routePrefix+path); rt != nil || status != 404 {
			t.Fatalf("%s: %v %d", path, rt, status)
		}
	}
	for path, want := range map[string]string{"projects/lab%2Feval": "lab/eval", "my/projects/lab%2Feval": "lab/eval", "accounts/a%20b": "a b"} {
		if _, args, status := table.match("GET", routePrefix+path); status != 200 || args["name"]+args["id"] != want {
			t.Fatalf("%s: %v %d", path, args, status)
		}
	}
}

func TestSecretsSentAsNamesStayOutOfTheLog(t *testing.T) {
	h := teamWorld(t)
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	secret, id := issued(t, alice.write("my/keys", `{"name":"server","no_project":"personal"}`))
	logs := captureLogs(h)
	send := func(person teamPerson, routes map[string]string, status int, code string) {
		t.Helper()
		for path, body := range routes {
			person.refused(path, strings.ReplaceAll(body, "@", secret), status, code)
			if strings.Contains(logs.String(), secret) {
				t.Fatalf("%s wrote the key to the log", path)
			}
		}
	}
	send(admin, map[string]string{ //nolint:gosec
		"keys/derive": `{"parent_id":"@","name":"child"}`, "keys/rotate": `{"id":"@"}`, "keys/access": `{"id":"@","no_project":"reject"}`, "keys/disable": `{"id":"@"}`,
		"keys": `{"owner_id":"@","name":"new"}`, "users/role": `{"id":"@","role":"member"}`, "users/reset-password": `{"id":"@","password":"new-password-2"}`,
		"users/enable": `{"id":"@","password":"new-password-2"}`, "users/disable": `{"id":"@"}`, "users/access": `{"id":"@","extra_models":null}`,
		"groups/update": `{"name":"@","description":"x"}`, "groups/delete": `{"name":"@"}`, "projects/update": `{"name":"@","policy":null}`, "projects/delete": `{"name":"@"}`,
		"projects/members/grant": `{"user_id":"{{user:alice}}","project":"@"}`, "projects/members/revoke": `{"user_id":"@","project":"shared"}`,
	}, 404, "not_found")
	send(alice, map[string]string{
		"my/keys/derive": `{"parent_id":"@","name":"child"}`, "my/keys/rotate": `{"id":"@"}`, "my/keys/narrow": `{"id":"@","no_project":"reject"}`, "my/keys/disable": `{"id":"@"}`,
	}, 404, "not_found")
	send(admin, map[string]string{
		"users": `{"username":"@","role":"member","password":"new-password-2"}`, "groups/create": `{"name":"@"}`, "projects/create": `{"name":"@","deadline":"never"}`,
	}, 400, "bad_request")
	admin.write("projects/create", `{"name":"`+secret+`","accounts":["`+secret+`"],"models":["`+secret+`"]}`)
	admin.write("projects/update", `{"name":"`+secret+`","accounts":["`+secret+`"],"models":["`+secret+`"]}`)
	admin.write("projects/members/grant", `{"user_id":"{{user:alice}}","project":"`+secret+`"}`)
	admin.write("projects/members/revoke", `{"user_id":"{{user:alice}}","project":"`+secret+`"}`)
	admin.write("projects/delete", `{"name":"`+secret+`"}`)
	if strings.Contains(logs.String(), secret) {
		t.Fatal("a project write wrote the key to the log")
	}
	for _, target := range []string{"rotate_my_key", "disable_key"} {
		if !strings.Contains(logs.String(), target) {
			t.Fatalf("the log lacks the refused %s", target)
		}
	}
	alice.write("my/keys/disable", `{"id":"`+id+`"}`)
	if !strings.Contains(logs.String(), `"target":"`+id+`"`) {
		t.Fatal("the log lacks the key of a write that succeeded")
	}
}

func TestSecretsSentAsAccountsStayOutOfTheLog(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	logs, secret := captureLogs(h), "gwk_"+strings.Repeat("aZ0_-", 8)
	for path, body := range map[string]string{
		"accounts/clear-cooldown": `{"account":"@"}`, "accounts/update": `{"account":"@","patch":{}}`, "accounts/delete": `{"account":"@"}`,
		"accounts/create": `{"account":"@","definition":null}`, "accounts/restore": `{"account":"@"}`, "accounts/refresh-models": `{"account":"@"}`, "codex/login/relogin": `{"account":"@"}`, "codex/login/start": `{"account":"@","surprise":1}`,
	} {
		request(t, h, key, "POST", routePrefix+path, strings.ReplaceAll(body, "@", secret), nil)
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("%s wrote the secret to the log", path)
		}
	}
}

func TestNullIsRefusedWhereTheContractHasNone(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	before := []any{admin.read("groups"), admin.read("users"), admin.read("projects"), h.store.ListKeys(true)}
	for path, bodies := range map[string][]string{
		"groups/create": {
			`{"name":null}`, `{"name":"night","description":null}`, `{"name":"night","source_access":null}`, `{"name":"night","model_access":null}`, `{"name":"night","members":null}`,
			`{"name":"night","members":[null]}`,
		},
		"groups/update": {
			`{"name":"research","members":null}`, `{"name":"research","model_access":null}`, `{"name":"research","source_access":null}`, `{"name":"research","description":null}`,
			`{"name":"research","new_name":null}`, `{"name":"research","members":["{{user:alice}}",null]}`, `{"name":"research","source_access":{"all":null}}`,
			`{"name":"research","source_access":{"source_tags":null}}`, `{"name":"research","source_access":{"accounts":[null]}}`, `{"name":"research","model_access":{"models":null}}`,
			`{"name":null,"description":"x"}`,
		},
		"groups/delete":          {`{"name":null}`},
		"users":                  {`{"username":null,"role":"member","password":"new-password-2"}`, `{"username":"dora","role":null,"password":"new-password-2"}`, `{"username":"dora","role":"member","password":null}`},
		"users/access":           {`{"id":null,"extra_models":null}`, `{"id":"{{user:alice}}","extra_sources":{"accounts":null}}`, `{"id":"{{user:alice}}","restrict_models":{"all":null}}`},
		"users/role":             {`{"id":null,"role":"member"}`, `{"id":"{{user:alice}}","role":null}`},
		"projects/create":        {`{"name":null}`, `{"name":"night","models":[null]}`, `{"name":"night","accounts":[null]}`},
		"projects/members/grant": {`{"user_id":null,"project":"shared"}`, `{"user_id":"{{user:alice}}","project":null}`},
		"keys":                   {`{"owner_id":null,"name":"new"}`, `{"owner_id":"{{user:alice}}","name":null}`, `{"owner_id":"{{user:alice}}","name":"new","projects":[null]}`},
		"keys/access":            {`{"id":null,"no_project":null}`, `{"id":"{{key:laptop}}","model_access":{"models":null}}`, `{"id":"{{key:laptop}}","allowed_cidrs":[null]}`},
	} {
		for _, body := range bodies {
			admin.refused(path, body, 400, "bad_request")
		}
	}
	if after := []any{admin.read("groups"), admin.read("users"), admin.read("projects"), h.store.ListKeys(true)}; !equalJSON(t, before, after) {
		t.Fatal("a refused null changed the state")
	}
	admin.write("users/access", `{"id":"{{user:alice}}","extra_sources":null,"restrict_sources":null,"extra_models":null,"restrict_models":null}`)
	admin.write("projects/update", `{"name":"shared","policy":null,"deadline":null,"models":null,"accounts":null,"max_concurrency":null,"queue_limit":null,"queue_wait_s":null}`)
	admin.write("keys", `{"owner_id":"{{user:alice}}","name":"open","bound_project":null,"projects":null,"no_project":null,"model_access":null,"source_access":null,"allowed_cidrs":null,"expires_at":null}`)
}

func TestMembersNeverSeeWhichAdapterJudgedAnAttempt(t *testing.T) {
	h := teamWorld(t)
	summaries, running := teamCalls(t, h)
	judged := []contract.AttemptRecord{}
	for i, row := range []struct {
		account, judge string
		status         int
	}{{"own-1", "up", 500}, {"vip-1", "up", 400}, {"own-1", "chat-anthropic", 400}, {"own-1", "chat", 200}, {"own-1", "", 200}} {
		judged = append(judged, contract.AttemptRecord{Seq: i + 1, Account: row.account, Adapter: "up", Model: "m", Judge: row.judge, Status: row.status, Start: callsAt(0), End: contract.AttemptFailure, Category: contract.Transient})
	}
	summaries[0].Record.Call.Attempts = judged
	live := make([]ledgerapi.AdminAttempt, 0, len(judged))
	for _, a := range judged {
		live = append(live, ledgerapi.AdminAttempt{Seq: a.Seq, Account: a.Account, Adapter: a.Adapter, Model: a.Model, Judge: a.Judge, Status: a.Status, Start: a.Start, End: a.End, Category: a.Category})
	}
	running[0].Attempts = live
	h.setCalls(CallsConfig{Location: time.UTC, Ledger: callsLedger(summaries)})
	h.backend.(*teamBackend).details = running
	alice, admin := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername)
	judges := func(call map[string]any) (out []any) {
		for _, a := range call["attempt_records"].([]any) {
			out = append(out, a.(map[string]any)["judge"])
		}
		return out
	}
	for _, id := range []string{"17", "21"} {
		if got := judges(alice.read("my/calls/" + id)); !slices.Equal(got, []any{nil, nil, nil, "chat", nil}) {
			t.Fatalf("a member's call %s: %v", id, got)
		}
		if got := judges(admin.read("calls/" + id)); !slices.Equal(got, []any{"up", "up", "chat-anthropic", "chat", nil}) {
			t.Fatalf("the administrator's call %s: %v", id, got)
		}
	}
}

func TestMembersNameOnlyModelsTheirAccountsServe(t *testing.T) {
	h := teamWorld(t)
	accounts := h.backend.(*teamBackend).accounts
	accounts[0].Models = append(slices.Clone(accounts[0].Models), "vipm")
	view := h.reads.Gateway().(*fakeView)
	view.models = append(slices.Clone(view.models),
		engine.AdminModel{Model: "alias-ok", Fallback: []string{"VIP-Model"}, Policy: "online"},
		engine.AdminModel{Model: "alias-foreign", Fallback: []string{"vipm"}, Policy: "online"},
		engine.AdminModel{Model: "alias-denied", Fallback: []string{"n"}, Policy: "online"},
	)
	admin, bob := signedIn(t, h, fixtureUsername), signedIn(t, h, "bob")
	admin.write("groups/update", `{"name":"vip","source_access":{"source_tags":["standard"]},"model_access":{"models":["VIP-Model","alias-ok","alias-foreign","alias-denied","vipm"]}}`)
	_, wide := issued(t, bob.write("my/keys", `{"name":"wide"}`))
	_, narrowA := issued(t, bob.write("my/keys", `{"name":"narrow-a"}`))
	_, narrowB := issued(t, bob.write("my/keys", `{"name":"narrow-b"}`))
	for _, route := range []struct{ path, body string }{
		{"my/keys", `{"name":"new",@}`},
		{"my/keys/derive", `{"parent_id":"` + wide + `","name":"new",@}`},
		{"my/keys/narrow", `{"id":"__ID__",@}`},
	} {
		send := func(model string) (int, string) {
			target := route.body
			if strings.Contains(target, "__ID__") {
				id := narrowA
				if model == "alias-ok" {
					id = narrowB
				}
				target = strings.ReplaceAll(target, "__ID__", id)
			}
			w := bob.send("POST", route.path, strings.ReplaceAll(target, "@", `"model_access":{"models":["`+model+`"]}`))
			return w.Code, w.Body.String()
		}
		unknownStatus, unknown := send("nomodel")
		for _, blocked := range []string{"vipm", "alias-foreign", "alias-denied"} {
			status, answer := send(blocked)
			if status != 400 || unknownStatus != 400 || answer != unknown || !strings.Contains(answer, `"invalid_scope"`) {
				t.Fatalf("%s (%s): %d %s vs %d %s", route.path, blocked, status, answer, unknownStatus, unknown)
			}
		}
		for _, allowed := range []string{"VIP-Model", "alias-ok"} {
			if status, answer := send(allowed); status != 200 {
				t.Fatalf("%s (%s): %d %s", route.path, allowed, status, answer)
			}
		}
	}
	admin.write("keys", `{"owner_id":"{{user:bob}}","name":"given","model_access":{"models":["vipm"]}}`)
	admin.refused("keys", `{"owner_id":"{{user:bob}}","name":"given","model_access":{"models":["nomodel"]}}`, 400, "invalid_scope")
}

func TestExtendingExpiredKeysChecksActiveLimits(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	alice := userNamed(t, h, "alice").ID
	laptop := keyNamed(t, h, "laptop").ID
	expiredAt := h.now().Add(-36 * time.Hour)
	createdAt := h.now().Add(-48 * time.Hour)
	_, expiredChild, err := h.store.DeriveKey(alice, laptop, "exp-child", store.KeyAccess{Projects: []string{"shared"}, ExpiresAt: &expiredAt}, store.KeyCatalog{}, store.AuditActor{}, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	_, expiredRoot, err := h.store.CreateKey(alice, "exp-root", store.KeyAccess{Projects: []string{"shared"}, ExpiresAt: &expiredAt}, store.KeyCatalog{}, store.AuditActor{}, createdAt.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	at := h.now().Add(-24 * time.Hour)
	for range store.MaxActiveChildKeys - 1 {
		at = at.Add(2 * store.KeyCreateWindow)
		if _, _, err := h.store.DeriveKey(alice, laptop, "child", store.KeyAccess{Projects: []string{"shared"}}, store.KeyCatalog{}, store.AuditActor{}, at); err != nil {
			t.Fatal(err)
		}
	}
	admin.refused("keys/access", `{"id":"`+expiredChild.ID+`","expires_at":null}`, 409, "key_limit_exceeded")
	admin.write("keys/access", `{"id":"`+expiredRoot.ID+`","expires_at":null}`)
	_, secondExpired, err := h.store.CreateKey(alice, "exp-root-2", store.KeyAccess{Projects: []string{"shared"}, ExpiresAt: &expiredAt}, store.KeyCatalog{}, store.AuditActor{}, createdAt.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	active := 0
	for _, k := range h.store.ListUserKeys(alice, false) {
		if k.ExpiresAt == nil || h.now().Before(*k.ExpiresAt) {
			active++
		}
	}
	addKeys(t, h, "alice", store.MaxActiveKeysPerUser-active, h.now().Add(-time.Hour))
	admin.refused("keys/access", `{"id":"`+secondExpired.ID+`","expires_at":null}`, 409, "key_limit_exceeded")
}

func TestKeysCannotNameAProjectTheConfigurationLost(t *testing.T) {
	h := teamWorld(t)
	alice, admin, runtime := signedIn(t, h, "alice"), signedIn(t, h, fixtureUsername), h.team.Projects.(*teamRuntime)
	bodies := []struct {
		person     teamPerson
		path, body string
	}{
		{alice, "my/keys", `{"name":"new","bound_project":"eval"}`},
		{alice, "my/keys", `{"name":"new","projects":["shared","eval"]}`},
		{alice, "my/keys/derive", `{"parent_id":"{{key:parent}}","name":"new","bound_project":"eval"}`},
		{alice, "my/keys/narrow", `{"id":"{{key:parent}}","projects":["eval"]}`},
		{admin, "keys", `{"owner_id":"{{user:alice}}","name":"new","bound_project":"eval"}`},
		{admin, "keys/derive", `{"parent_id":"{{key:parent}}","name":"new","projects":["eval"]}`},
		{admin, "keys/access", `{"id":"{{key:laptop}}","projects":["eval"]}`},
	}
	alice.write("my/keys", `{"name":"parent","projects":["shared","eval"]}`)
	runtime.names = slices.DeleteFunc(slices.Clone(runtime.names), func(name string) bool { return name == "eval" })
	h.reads.Gateway().(*fakeView).projects = nil
	for _, stage := range []string{"removed", "created in the store"} {
		for _, row := range bodies {
			row.person.refused(row.path, row.body, 400, "invalid_scope")
		}
		wantCode(t, alice.send("GET", "my/projects/eval", ""), 404, "not_found")
		if stage == "removed" {
			admin.refused("projects/members/grant", `{"user_id":"{{user:alice}}","project":"eval"}`, 404, "not_found")
			if p := admin.write("projects/create", `{"name":"eval"}`); len(p["members"].([]any)) != 0 {
				t.Fatalf("the new project has members: %v", p["members"])
			}
		}
	}
	admin.write("projects/members/grant", `{"user_id":"{{user:alice}}","project":"eval"}`)
	alice.write("my/keys", `{"name":"again","bound_project":"eval"}`)
}

func TestEnablingNeedsAPasswordTheUserDidNotHave(t *testing.T) {
	h := teamWorld(t)
	admin := signedIn(t, h, fixtureUsername)
	admin.refused("users/enable", `{"id":"{{user:carol}}","password":"`+fixturePassword+`"}`, 400, "bad_request")
	if carol := userNamed(t, h, "carol"); carol.Status != store.UserDisabled {
		t.Fatalf("a refused password left carol %s", carol.Status)
	}
	admin.write("users/enable", `{"id":"{{user:carol}}","password":"new-password-2"}`)
}
