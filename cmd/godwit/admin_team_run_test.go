package main

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

func TestTeamCommandsAgainstTheRunningGateway(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	admin := issueAdminToken(t, st)
	actor, now := store.AuditActor{AuthMethod: store.AuthCLIOffline}, time.Now()
	alice, err := st.CreateUser("alice", "test-password-1", store.RoleMember, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := testAdminHash()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ChangeOwnPasswordWithHash(alice.ID, hash, actor, now); err != nil {
		t.Fatal(err)
	}
	member, _, err := st.CreateToken(alice.ID, "cli", nil, nil, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	secret, key, err := st.CreateKey(alice.ID, "personal", store.KeyAccess{BoundProject: "~alice"}, store.KeyCatalog{}, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	up, _ := upstream(t, nil)
	plugins := pluginIngress + pluginStoreKeys + pluginKind + pluginAdapter + "  - id: ledger\n    config:\n      dir: \"" + t.TempDir() + "\"\n"
	d := deploy(t, "127.0.0.1:0", plugins, map[string]string{"a": accountFile(up.URL), "b": accountFile(up.URL)})
	write(t, d.config, readFile(t, d.config)+adminStateYAML(dir)+"projects:\n  eval: {deadline: 5m}\n")
	r := startAndWait(t, d.config)
	addr := r.started(t)
	t.Setenv("GODWIT_URL", "http://"+addr)
	run := func(token string, wantCode int, want string, args ...string) {
		t.Helper()
		t.Setenv(adminTokenEnv, token)
		var stdout, stderr bytes.Buffer
		if code := cli(t.Context(), args, &stdout, &stderr); code != wantCode || !strings.Contains(stdout.String()+stderr.String(), want) {
			t.Fatalf("%v: exit %d, want %d and %s\n%s%s", args, code, wantCode, want, &stdout, &stderr)
		}
	}
	call := func(want int) {
		t.Helper()
		if status, body, err := postChatAs(addr, secret); err != nil || status != want {
			t.Fatalf("a call with the stored key: %d %s %v, want %d", status, body, err, want)
		}
	}
	call(http.StatusForbidden)
	tags := filepath.Join(t.TempDir(), "tags.json")
	write(t, tags, `{"source_tags":["standard"]}`)
	run(admin, 0, `"applied"`, "accounts", "update", "a", "-patch", tags)
	run(admin, 0, `["standard"]`, "accounts", "list")
	run(admin, 0, `"store-keys"`, "config", "show")
	run(admin, 0, `"team":true`, "capabilities")
	run(admin, 0, `"alice"`, "users", "list")
	run(admin, 0, `"member"`, "users", "show", alice.ID)
	run(admin, 0, `"research"`, "groups", "create", "research", "-source-access", `{"source_tags":["standard"]}`, "-model-access", `{"models":["test-model"]}`, "-members", alice.ID)
	run(admin, 0, `{"source_tags":["standard"]}`, "groups", "list")
	call(http.StatusOK)
	run(admin, 0, `"night-run"`, "projects", "create", "night-run", "-policy", "standard", "-deadline", "6h", "-max-concurrency", "8")
	run(admin, 3, "name_conflict (HTTP 409)", "projects", "create", "eval")
	run(admin, 3, "config_read_only (HTTP 409)", "projects", "update", "eval", "-policy", "null")
	run(admin, 0, `"granted"`, "projects", "members", "grant", alice.ID, "night-run")
	run(admin, 0, `"granted"`, "projects", "members", "grant", alice.ID, "eval")
	run(admin, 0, `"config"`, "projects", "list")
	run(member, 0, `"night-run"`, "my", "projects", "list")
	run(admin, 0, `"lab/eval"`, "projects", "create", "lab/eval")
	run(admin, 0, `"granted"`, "projects", "members", "grant", alice.ID, "lab/eval")
	run(admin, 0, `"lab/eval"`, "projects", "show", "lab/eval")
	run(member, 0, `"lab/eval"`, "my", "projects", "show", "lab/eval")
	run(member, 0, `{"scoped_callable":1,"total":1}`, "my", "sources", "list")
	run(member, 0, `"~alice"`, "my", "projects", "show", "~alice")
	run(member, 0, "OUTCOME", "my", "calls", "list", "-project", "~alice")
	run(member, 0, "bucket_ms", "my", "calls", "stats", "-period", "7d", "-dimension", "project")
	run(member, 0, `"active"`, "my", "keys", "list", "-include-archived")
	run(member, 3, "forbidden (HTTP 403)", "users", "list")
	run(admin, 0, `"revoked"`, "projects", "members", "revoke", alice.ID, "night-run")
	run(admin, 0, `"deleted"`, "projects", "delete", "night-run")
	run(admin, 0, `{"accounts":["b"],"all":false,"source_tags":[]}`, "users", "access", alice.ID, "-restrict-sources", `{"accounts":["b"]}`)
	call(http.StatusNotFound)
	run(admin, 0, `"alice"`, "users", "access", alice.ID, "-restrict-sources", "null")
	call(http.StatusOK)
	run(admin, 0, key.ID, "keys", "list", "-owner", alice.ID)
	run(member, 0, `"disabled"`, "my", "keys", "disable", key.ID)
	call(http.StatusUnauthorized)
	run(admin, 0, `"disabled"`, "keys", "show", key.ID)
	run(admin, 0, `"disabled"`, "users", "disable", alice.ID)
	run(member, 3, "unauthorized (HTTP 401)", "my", "keys", "list")
	run(admin, 0, `"deleted"`, "groups", "delete", "research")
	for _, private := range []string{admin, member, secret} {
		if strings.Contains(r.logs.String(), private) {
			t.Fatal("a secret reached the log")
		}
	}
}

func TestManagementSecretsStayOutOfGatewayLogs(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	adminToken := issueAdminToken(t, st)
	actor, now := store.AuditActor{AuthMethod: store.AuthCLIOffline}, time.Now()
	alice, err := st.CreateUser("alice", "test-password-1", store.RoleMember, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	otherToken, _, err := st.CreateToken(alice.ID, "other", nil, nil, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	secretKey, _, err := st.CreateKey(alice.ID, "active", store.KeyAccess{BoundProject: "~alice"}, store.KeyCatalog{}, actor, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	up, _ := upstream(t, nil)
	plugins := pluginIngress + pluginStoreKeys + pluginKind + pluginAdapter
	d := deploy(t, "127.0.0.1:0", plugins, map[string]string{"a": accountFile(up.URL)})
	write(t, d.config, readFile(t, d.config)+adminStateYAML(dir))
	r := startAndWait(t, d.config)
	addr := r.started(t)
	t.Setenv("GODWIT_URL", "http://"+addr)
	t.Setenv(adminTokenEnv, adminToken)

	run := func(wantCode int, args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := cli(t.Context(), args, &stdout, &stderr); code != wantCode {
			t.Fatalf("%v: exit %d, want %d\n%s%s", args, code, wantCode, &stdout, &stderr)
		}
	}
	run(0, "projects", "create", secretKey, "-accounts", secretKey, "-models", secretKey)
	run(0, "projects", "update", secretKey, "-accounts", otherToken, "-models", otherToken)
	run(0, "projects", "members", "grant", alice.ID, secretKey)
	run(0, "projects", "members", "revoke", alice.ID, secretKey)
	run(0, "projects", "delete", secretKey)
	def := filepath.Join(t.TempDir(), "acct.json")
	write(t, def, accountFile(up.URL))
	run(0, "accounts", "add", secretKey, "-definition", def)
	run(0, "accounts", "clear-cooldown", secretKey)
	run(4, "accounts", "refresh-models", secretKey)
	run(0, "accounts", "delete", secretKey)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+"/v1/chat/completions", strings.NewReader(`{"model":"`+secretKey+`","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secretKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	logs := r.logs.String()
	for _, expected := range []string{"project model list names a model no account serves", "configuration reloaded", "model discovery failed", "account cooldown manually cleared"} {
		if !strings.Contains(logs, expected) {
			t.Fatalf("expected log line %q not observed in gateway log", expected)
		}
	}
	for name, private := range map[string]string{"gwk": secretKey, "gwa": adminToken, "gwa-other": otherToken} {
		if strings.Contains(logs, private) {
			t.Fatalf("%s secret leaked into gateway log", name)
		}
	}
}
