package admin_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

var emptyAccountList = regexp.MustCompile(`^\{"accounts":\[\],"discovery_storage":"memory","snapshot_at":"[0-9TZ:.-]{30}"\}$`)

func TestZeroAccountManagementLifecycle(t *testing.T) {
	w := newWorld(t, true)
	call := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	if status, body := w.request(t, "POST", "/v1/chat/completions", call, w.callerKey); status != 404 || !strings.Contains(body, "model_not_found") {
		t.Fatal("empty start", status, body)
	}
	if status, body := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey); status != 200 || !emptyAccountList.MatchString(strings.TrimSpace(body)) {
		t.Fatal("nonempty start", status, body)
	}
	create := fmt.Sprintf(`{"account":"a","definition":%s}`, w.accountSource)
	for iteration := 0; iteration < 2; iteration++ {
		status, body := w.request(t, "POST", "/admin/v1/accounts/create", create, w.adminKey)
		if status != 200 || !strings.Contains(body, `"result":"applied"`) {
			t.Fatal("create", status, body)
		}
		if len(w.eng.AdminAccounts(time.Now())) != 1 {
			t.Fatal("new account not live")
		}
		if status, body := w.request(t, "POST", "/v1/chat/completions", call, w.callerKey); status != 200 {
			t.Fatal("call after create", status, body)
		}
		if iteration == 1 {
			break
		}
		status, body = w.request(t, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"models":[{"name":"m","alias":"n"}]}}`, w.adminKey)
		if status != 200 {
			t.Fatal("update", status, body)
		}
		if status, body := w.request(t, "POST", "/v1/chat/completions", strings.Replace(call, `"m"`, `"n"`, 1), w.callerKey); status != 200 {
			t.Fatal("call after patch", status, body)
		}
		status, body = w.request(t, "POST", "/admin/v1/accounts/delete", `{"account":"a"}`, w.adminKey)
		if status != 200 || !strings.Contains(body, `"result":"applied"`) {
			t.Fatal("delete last", status, body)
		}
		if status, body := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey); status != 200 || !emptyAccountList.MatchString(strings.TrimSpace(body)) {
			t.Fatal("deleted account remained", status, body)
		}
		if status, body := w.request(t, "POST", "/v1/chat/completions", call, w.callerKey); status != 404 || !strings.Contains(body, "model_not_found") {
			t.Fatal("call after delete", status, body)
		}
	}
	if strings.Count(w.logs.String(), `"msg":"no accounts loaded"`) < 2 {
		t.Fatal("missing empty-table warning")
	}
	for _, secret := range []string{w.upKey, w.callerKey, w.adminKey, w.upURL} {
		if strings.Contains(w.logs.String(), secret) {
			t.Fatal("private account input in logs")
		}
	}
}

func TestCodexTemplateManagementLifecycle(t *testing.T) {
	w := newWorld(t, true)
	tokenDir := t.TempDir()
	put(t, w.path, w.source+fmt.Sprintf("  - id: codex\n    config:\n      dir: %q\n", tokenDir))
	reload := w.reload(t)
	if len(reload.WatchErrors) != 0 {
		t.Fatal("could not watch local codex configuration")
	}
	for _, result := range reload.Results {
		if result.Result != "applied" {
			t.Fatal("could not enable local codex plugin")
		}
	}
	for _, step := range []struct{ operation, body, model string }{
		{"create", `{"account":"template","preset":"codex","definition":{"models":["m"],"template":true}}`, "m"},
		{"update", `{"account":"template","patch":{"models":["n"]}}`, "n"},
	} {
		status, body := w.request(t, "POST", "/admin/v1/accounts/"+step.operation, step.body, w.adminKey)
		if status != 200 || !strings.Contains(body, `"result":"applied"`) {
			t.Fatal("codex template write failed", step.operation, status, body)
		}
		accounts := w.table.Accounts()
		if len(accounts) != 1 || !accounts[0].Template || !accounts[0].Credential.IsZero() || len(accounts[0].Models) != 1 || accounts[0].Models[0] != step.model {
			t.Fatal("codex template did not enter account table correctly")
		}
		stored, _, err := config.ReadAccount(filepath.Join(w.dir, "accounts", "template.json"))
		if err != nil || !stored.Template || !stored.Credential.IsZero() {
			t.Fatal("codex template was not persisted correctly")
		}
	}

	for _, step := range []struct{ operation, body string }{
		{"create", `{"account":"ordinary","preset":"codex","definition":{"models":["m"],"credential":"test-only-invalid-seed"}}`},
		{"update", `{"account":"template","patch":{"template":false,"credential":"test-only-invalid-seed"}}`},
		{"update", `{"account":"template","patch":{"credential":"test-only-invalid-seed"}}`},
	} {
		status, body := w.request(t, "POST", "/admin/v1/accounts/"+step.operation, step.body, w.adminKey)
		if status != 400 || !strings.Contains(body, `"code":"invalid_account"`) || strings.Contains(body, "test-only-invalid-seed") {
			t.Fatal("invalid codex credential was not safely rejected")
		}
	}
	if w.sends.Load() != 0 || strings.Contains(w.logs.String(), "test-only-invalid-seed") {
		t.Fatal("template management performed upstream I/O or exposed input")
	}
}

func TestAccountWriteDoesNotApplyExternalVersion(t *testing.T) {
	for _, operation := range []string{"create", "update", "delete"} {
		t.Run(operation, func(t *testing.T) {
			w := newWorld(t, operation == "create")
			path := filepath.Join(w.dir, "accounts", "a.json")
			external := strings.Replace(w.accountSource, `"m"`, `"external"`, 1)
			callback := func() { put(t, path, external) }
			w.reloader.before.Store(&callback)
			body := `{"account":"a"}`
			switch operation {
			case "create":
				body = fmt.Sprintf(`{"account":"a","definition":%s}`, w.accountSource)
			case "update":
				body = `{"account":"a","patch":{"models":["changed"]}}`
			}
			status, reply := w.request(t, "POST", "/admin/v1/accounts/"+operation, body, w.adminKey)
			if status != 409 || !strings.Contains(reply, `"code":"account_refused"`) {
				t.Fatal("external version mistaken for request success", status, reply)
			}
			raw, err := os.ReadFile(path) //nolint:gosec
			if err != nil || string(raw) != external {
				t.Fatal("external file overwritten during recovery")
			}
			found := false
			for _, a := range w.table.Accounts() {
				if a.ID == "a" && len(a.Models) == 1 && a.Models[0] == "external" {
					found = true
				}
			}
			if !found {
				t.Fatal("real engine did not load external version")
			}
		})
	}
}

func TestManualModelListRefresh(t *testing.T) {
	w := newWorld(t)
	status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"a"}`, w.adminKey)
	if status != 200 || !strings.Contains(body, `"result":"succeeded"`) || !strings.Contains(body, `"models":["m"]`) || !strings.Contains(body, `"discovery":{`) {
		t.Fatal(status, body)
	}
	if status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"missing"}`, w.adminKey); status != 404 || !strings.Contains(body, "account_not_found") {
		t.Fatal(status, body)
	}
	status, body = w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	if status != 200 || !strings.Contains(body, `"discovery_storage":"memory"`) || !strings.Contains(body, `"models":["m"]`) {
		t.Fatal(status, body)
	}
	if w.sends.Load() != 0 {
		t.Fatal("model list discovery reached the call upstream")
	}
}

func TestCreateWithoutModelsServesDiscoveredModels(t *testing.T) {
	w := newWorld(t, true)
	definition := fmt.Sprintf(`{"adapter":"openai-compat","credential":%q,"settings":{"base_url":%q}}`, w.upKey, w.upURL)
	if status, body := w.request(t, "POST", "/admin/v1/accounts/create", `{"account":"n","definition":`+definition+`}`, w.adminKey); status != 200 {
		t.Fatal(status, body)
	}
	status, body := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	if status != 200 || !strings.Contains(body, `"auto_models":true`) || !strings.Contains(body, `"configured_models":[]`) {
		t.Fatal(status, body)
	}
	if status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"n"}`, w.adminKey); status != 200 || !strings.Contains(body, `"result":"succeeded"`) {
		t.Fatal(status, body)
	}
	status, body = w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	if status != 200 || !strings.Contains(body, `"models":["m"]`) {
		t.Fatal(status, body)
	}
	if status, body := w.request(t, "POST", "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, w.callerKey); status != 200 {
		t.Fatal(status, body)
	}
}
