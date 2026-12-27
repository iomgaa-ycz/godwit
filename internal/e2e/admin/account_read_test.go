package admin_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type detailAnswer struct {
	ID         string          `json:"id"`
	State      string          `json:"state"`
	Callable   bool            `json:"callable"`
	ProxySet   bool            `json:"proxy_set"`
	Preset     *string         `json:"preset"`
	Weight     int             `json:"weight"`
	File       json.RawMessage `json:"file"`
	FileStatus string          `json:"file_status"`
}

func (w *world) detail(t *testing.T, id string) (int, detailAnswer, string) {
	t.Helper()
	status, body := w.request(t, "GET", "/admin/v1/accounts/"+id, "", w.adminKey)
	var out detailAnswer
	if status == 200 {
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
	}
	return status, out, body
}

func TestAccountReadFollowsTheFileAndTheLiveTable(t *testing.T) {
	w := newWorld(t)
	status, got, body := w.detail(t, "a")
	if status != 200 || got.ID != "a" || got.State != "normal" || !got.Callable || got.ProxySet || got.Preset != nil || got.Weight != 1 || got.FileStatus != "current" {
		t.Fatal("loaded account", status, body)
	}
	for _, secret := range []string{w.upKey, w.callerKey, w.adminKey} {
		if strings.Contains(body, secret) {
			t.Fatal("a secret reached the account answer")
		}
	}
	if strings.Contains(string(got.File), "credential") || !strings.Contains(string(got.File), w.upURL) {
		t.Fatal("file content", string(got.File))
	}

	put(t, filepath.Join(w.dir, "accounts", "a.json"), strings.Replace(w.accountSource, `"models":["m"]`, `"models":["m","n"]`, 1))
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, got, body = w.detail(t, "a")
		if got.FileStatus == "current" && strings.Contains(string(got.File), `"n"`) {
			break
		}
		if got.FileStatus != "changed" && got.FileStatus != "current" || time.Now().After(deadline) {
			t.Fatal("edited file", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	put(t, filepath.Join(w.dir, "accounts", "a.json"), `{"adapter":"openai-compat","models":["m"]}`)
	if _, got, body = w.detail(t, "a"); got.FileStatus != "invalid" || string(got.File) != "null" {
		t.Fatal("file refused by the adapter", body)
	}
	put(t, filepath.Join(w.dir, "accounts", "a.json"), w.accountSource)
	for deadline = time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, got, body = w.detail(t, "a")
		if got.FileStatus == "current" {
			break
		}
		if got.FileStatus != "changed" && got.FileStatus != "invalid" || time.Now().After(deadline) {
			t.Fatal("restored file", body)
		}
	}
}

func TestAccountReadRefusals(t *testing.T) {
	w := newWorld(t)
	for path, want := range map[string]struct {
		status int
		code   string
	}{
		"missing":        {404, "account_not_found"},
		"b%2Fa":          {404, "not_found"},
		"Bad%20Id":       {404, "account_not_found"},
		"a?unknown=1":    {400, "bad_request"},
		"create":         {404, "account_not_found"},
		"clear-cooldown": {404, "account_not_found"},
	} {
		status, body := w.request(t, "GET", "/admin/v1/accounts/"+path, "", w.adminKey)
		if status != want.status || !strings.Contains(body, `"code":"`+want.code+`"`) {
			t.Fatal(path, status, body)
		}
	}
	if status, _ := w.request(t, "GET", "/admin/v1/accounts/a", "", w.callerKey); status != 401 {
		t.Fatal("a caller key read an account", status)
	}
}

func TestAccountReadDeletedAccountIsGoneWithItsFile(t *testing.T) {
	w := newWorld(t)
	if status, body := w.request(t, "POST", "/admin/v1/accounts/delete", `{"account":"b"}`, w.adminKey); status != 200 {
		t.Fatal(status, body)
	}
	if status, _, body := w.detail(t, "b"); status != 404 || !strings.Contains(body, "account_not_found") {
		t.Fatal("deleted account still readable", status, body)
	}
}

func TestAccountReadAfterWriteIsCurrent(t *testing.T) {
	w := newWorld(t)
	status, body := w.request(t, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"weight":3}}`, w.adminKey)
	if status != 200 {
		t.Fatal(status, body)
	}
	if _, got, body := w.detail(t, "a"); got.FileStatus != "current" || got.Weight != 3 || !strings.Contains(string(got.File), `"weight":3`) {
		t.Fatal("read after an account write", body)
	}
}
