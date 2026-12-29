package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

const (
	pluginStoreKeys  = "  - id: store-keys\n"
	storedPlugins    = pluginIngress + pluginStoreKeys + pluginAuth + pluginKind + pluginAdapter
	staticKeyWithID  = "        - id: %s\n          key: sk-test-second\n"
	keyConflictWords = "static key id is already used by a stored key"
)

type storedTeam struct {
	yaml, token, secret string
	key                 store.KeyMeta
}

func seedTeam(t *testing.T) storedTeam {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := storedTeam{yaml: adminStateYAML(dir), token: issueAdminToken(t, st)}
	actor, now := store.AuditActor{AuthMethod: store.AuthCLIOffline}, time.Now()
	user, found := st.UserByUsername(testAdminName)
	if !found {
		t.Fatal("no administrator")
	}
	if _, err := st.CreateProject("team", store.ProjectSettings{Deadline: "10m"}, nil, actor, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddMembership(user.ID, "team", nil, actor, now); err != nil {
		t.Fatal(err)
	}
	out.secret, out.key, err = st.CreateKey(user.ID, "k", store.KeyAccess{BoundProject: "team", AllowedCIDRs: []string{"127.0.0.0/8"}}, store.KeyCatalog{}, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

func startAndWait(t *testing.T, config string) *running {
	t.Helper()
	r := start(t, config)
	t.Cleanup(func() {
		if err := r.stop(t, 5*time.Second); err != nil {
			t.Error(err)
		}
	})
	return r
}

func TestRunServesStoredKeys(t *testing.T) {
	team := seedTeam(t)
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", storedPlugins, map[string]string{"a": accountFile(up.URL)})
	write(t, d.config, readFile(t, d.config)+team.yaml)
	r := startAndWait(t, d.config)
	s := adminServer{addr: r.started(t), key: team.token, run: r}
	for _, key := range []string{team.secret, callerKey} {
		if status, body, err := postChatAs(s.addr, key); err != nil || status != http.StatusOK {
			t.Fatalf("status %d %s %v", status, body, err)
		}
	}
	if status, body, err := postChatAs(s.addr, team.token); err != nil || status != http.StatusUnauthorized {
		t.Fatalf("a management token: %d %s %v", status, body, err)
	}
	other := s.fetch(t, "GET", "/v1/models", func(q *http.Request) {
		q.Header.Set("Authorization", "Bearer "+team.secret)
		q.Header.Set("X-Godwit-Project", "other")
	})
	if other.status != http.StatusForbidden || gjson.Get(other.body, "error.code").Str != "project_not_allowed" {
		t.Fatalf("another project: %d %s", other.status, other.body)
	}
	cfg := s.fetch(t, "GET", "/admin/v1/config", s.bearer)
	if got := gjson.Get(cfg.body, "keys.#(id=="+team.key.ID+")"); got.Get("source").Str != "store-keys" || got.Get("projects").Raw != `["team"]` {
		t.Fatalf("the stored key in the configuration: %s", cfg.body)
	}
	if got := gjson.Get(cfg.body, `keys.#(id=="lab").source`).Str; got != "static-keys" || !gjson.Get(cfg.body, "keys_complete").Bool() {
		t.Fatalf("the static key in the configuration: %s", cfg.body)
	}
	if strings.Contains(r.logs.String(), team.secret) || strings.Contains(cfg.body, team.secret) {
		t.Fatal("the key escaped")
	}
}

func TestRunRefusesNamesTheStoreHoldsBeforeListening(t *testing.T) {
	team := seedTeam(t)
	for _, tc := range []struct{ name, plugins, tail, want string }{
		{"project", allPlugins, "projects:\n  team: {deadline: 5m}\n", engine.ReasonProjectConflict + `: "team"`},
		{"project with nothing set", allPlugins, "projects:\n  eval: {deadline: 5m}\n  team: {}\n", engine.ReasonProjectConflict + `: "team"`},
		{"static key", pluginIngress + pluginAuth + fmt.Sprintf(staticKeyWithID, team.key.ID) + pluginKind + pluginAdapter, "", keyConflictWords + `: "` + team.key.ID + `"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := taken.Close(); err != nil {
					t.Error(err)
				}
			}()
			d := deploy(t, taken.Addr().String(), tc.plugins, map[string]string{"a": accountFile("https://upstream.invalid")})
			write(t, d.config, readFile(t, d.config)+team.yaml+tc.tail)
			logs := &logBuf{}
			err = run(t.Context(), d.config, logs.logger(), &logBuf{})
			if err == nil || err.Error() != "config file "+d.config+": "+tc.want {
				t.Fatalf("run returned %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReloadRefusesNamesTheStoreHolds(t *testing.T) {
	team := seedTeam(t)
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", storedPlugins, map[string]string{"a": accountFile(up.URL)})
	base := readFile(t, d.config) + team.yaml
	write(t, d.config, base)
	r := startAndWait(t, d.config)
	s := adminServer{addr: r.started(t), key: team.token, run: r}
	reload := func(body string) string {
		t.Helper()
		atomicWrite(t, d.config, body)
		a := s.fetch(t, "POST", "/admin/v1/reload", s.bearer)
		if a.status != http.StatusOK {
			t.Fatalf("reload: %d %s", a.status, a.body)
		}
		return gjson.Get(a.body, "results.0").Raw
	}
	invalid := func(reason string) string {
		return `{"source":"config.yaml","result":"invalid","reason":"` + reason + `"}`
	}
	for _, block := range []string{"projects:\n  team: {deadline: 5m}\n", "projects:\n  eval: {deadline: 5m}\n  team: {}\n"} {
		if got := reload(base + block); got != invalid(engine.ReasonProjectConflict) {
			t.Fatalf("a project name of the store: %s", got)
		}
	}
	if got := reload(strings.Replace(base, pluginAuth, pluginAuth+fmt.Sprintf(staticKeyWithID, team.key.ID), 1)); got != invalid(keyConflictWords) {
		t.Fatalf("a static key id of the store: %s", got)
	}
	const stored = `[{"name":"team","origin":"store","policy":null,"deadline":"10m0s","models":null,"max_concurrency":null,"queue_limit":null,"queue_wait_s":null,"accounts":null},` + personalProject + `]`
	if got := projectsOf(s, t); got != stored {
		t.Fatalf("a refused file is in force: %s", got)
	}
	if status, _, err := postChatAs(s.addr, "sk-test-second"); err != nil || status != http.StatusUnauthorized {
		t.Fatalf("the key of a refused file: %d %v", status, err)
	}
	if status, _, err := postChatAs(s.addr, team.secret); err != nil || status != http.StatusOK {
		t.Fatalf("the stored key after the refusals: %d %v", status, err)
	}
	if got := reload(base + "projects:\n  eval: {deadline: 5m}\n"); gjson.Get(got, "result").Str != "applied" {
		t.Fatalf("a free name: %s", got)
	}
	if status, _, err := postChatAs(s.addr, team.secret); err != nil || status != http.StatusOK {
		t.Fatalf("the stored key after a reload: %d %v", status, err)
	}
}

func TestRunWithoutStoredKeysDoesNotWarnAboutTheirServices(t *testing.T) {
	team := seedTeam(t)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile("https://upstream.invalid")})
	write(t, d.config, readFile(t, d.config)+team.yaml)
	r := startAndWait(t, d.config)
	r.started(t)
	for _, name := range []string{authapi.AdminAuthSnapshotService, authapi.StoredKeysService, authapi.AccountSourceTagsService} {
		if strings.Contains(r.logs.String(), name) {
			t.Fatalf("the log names the service %s:\n%s", name, r.logs)
		}
	}
}

func TestRunRefusesStoredKeysWithoutTheManagementState(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", storedPlugins, map[string]string{"a": accountFile("https://upstream.invalid")})
	err := run(t.Context(), d.config, (&logBuf{}).logger(), &logBuf{})
	if err == nil || !strings.Contains(err.Error(), "store-keys") || !strings.Contains(err.Error(), authapi.AdminAuthSnapshotService) {
		t.Fatalf("run returned %v", err)
	}
}

func (s adminServer) signIn(t *testing.T) func(body string) func(*http.Request) {
	t.Helper()
	browser := func(body string) func(*http.Request) {
		return func(r *http.Request) {
			r.Header.Set("Origin", "http://"+s.addr)
			r.Header.Set("Content-Type", "application/json")
			r.Body = io.NopCloser(strings.NewReader(body))
		}
	}
	in := s.fetch(t, "POST", "/admin/v1/sign-in", browser(`{"username":"`+testAdminName+`","password":"`+testAdminPassword+`"}`))
	cookie, _, _ := strings.Cut(in.header.Get("Set-Cookie"), ";")
	if in.status != http.StatusOK || cookie == "" {
		t.Fatalf("sign-in: %d %s", in.status, in.body)
	}
	return func(body string) func(*http.Request) {
		return func(r *http.Request) {
			browser(body)(r)
			r.Header.Set("Cookie", cookie)
		}
	}
}

func TestStoredKeysStopWhenTheConfiguredProjectIsRemoved(t *testing.T) {
	team := seedTeam(t)
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", storedPlugins, map[string]string{"a": accountFile(up.URL)})
	base := readFile(t, d.config) + team.yaml
	write(t, d.config, base+"projects:\n  cfg: {models: [test-model], accounts: [a]}\n")
	r := startAndWait(t, d.config)
	s := adminServer{addr: r.started(t), key: team.token, run: r}
	signed := s.signIn(t)
	post := func(path, body string, status int, want string) string {
		t.Helper()
		a := s.fetch(t, "POST", "/admin/v1/"+path, signed(body))
		if a.status != status || !strings.Contains(a.body, want) {
			t.Fatalf("%s: %d %s, want %d and %s", path, a.status, a.body, status, want)
		}
		return a.body
	}
	grant := `{"user_id":"` + team.key.OwnerID + `","project":"cfg"}`
	post("projects/members/grant", grant, http.StatusOK, `"granted"`)
	secrets := make([]string, 0, 2)
	for _, scope := range []string{`"bound_project":"cfg"`, `"projects":["cfg","team"]`} {
		secrets = append(secrets, gjson.Get(post("my/keys", `{"name":"k",`+scope+`}`, http.StatusOK, "gwk_"), "key").Str)
	}
	ask := func(stage string, status int, code string) {
		t.Helper()
		for _, secret := range secrets {
			a := s.fetch(t, "GET", "/v1/models", func(q *http.Request) {
				q.Header.Set("Authorization", "Bearer "+secret)
				q.Header.Set("X-Godwit-Project", "cfg")
			})
			if a.status != status || gjson.Get(a.body, "error.code").Str != code {
				t.Fatalf("%s: %d %s", stage, a.status, a.body)
			}
		}
	}
	ask("configured", http.StatusOK, "")
	if status, body, err := postChatAs(s.addr, secrets[0]); err != nil || status != http.StatusOK {
		t.Fatalf("a call in the configured project: %d %s %v", status, body, err)
	}

	atomicWrite(t, d.config, base)
	if a := s.fetch(t, "POST", "/admin/v1/reload", s.bearer); gjson.Get(a.body, "results.0.result").Str != "applied" {
		t.Fatalf("reload: %d %s", a.status, a.body)
	}
	refused := func(stage string) {
		t.Helper()
		ask(stage, http.StatusForbidden, "project_not_allowed")
		if status, body, err := postChatAs(s.addr, secrets[0]); err != nil || status != http.StatusForbidden {
			t.Fatalf("%s: a call: %d %s %v", stage, status, body, err)
		}
		post("my/keys", `{"name":"k","bound_project":"cfg"}`, http.StatusBadRequest, `"invalid_scope"`)
	}
	refused("removed")
	if created := post("projects/create", `{"name":"cfg"}`, http.StatusOK, `"store"`); gjson.Get(created, "members").Raw != "[]" {
		t.Fatalf("the new project has members: %s", created)
	}
	refused("created in the store")
	post("projects/members/grant", grant, http.StatusOK, `"granted"`)
	ask("granted again", http.StatusOK, "")
}
