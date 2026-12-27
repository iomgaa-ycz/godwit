package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	secretCredential = "test-only-credential"
	secretProxy      = "test-only-proxy"
)

func detailAnswer(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()
	h, key, _ := detailFixture(t, name)
	w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secretCredential) || strings.Contains(w.Body.String(), secretProxy) {
		t.Fatalf("%s: a secret reached the answer", name)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAccountDetailFileStatuses(t *testing.T) {
	for name, want := range map[string]struct {
		status string
		file   bool
	}{
		"detail_current":    {"current", true},
		"detail_changed":    {"changed", true},
		"detail_missing":    {"missing", false},
		"detail_unreadable": {"unreadable", false},
		"detail_invalid":    {"invalid", false},
		"detail_rejected":   {"invalid", false},
	} {
		t.Run(name, func(t *testing.T) {
			got := detailAnswer(t, name)
			if string(got["file_status"]) != `"`+want.status+`"` {
				t.Fatalf("status %s", got["file_status"])
			}
			if (string(got["file"]) != "null") != want.file {
				t.Fatalf("file %s", got["file"])
			}
		})
	}
}

func TestAccountDetailFileWithoutSecretsKeepsOrderAndContent(t *testing.T) {
	got := detailAnswer(t, "detail_current")
	if string(got["file"]) != `{"adapter":"up","models":["m"],"settings":{"base_url":"https://upstream.invalid/v1"},"weight":2}` {
		t.Fatalf("%s", got["file"])
	}
}

func TestAccountDetailSettingsAreReportedExactlyAsWritten(t *testing.T) {
	for name, want := range map[string]string{
		"detail_settings_absent": `{"adapter":"up","models":["m"]}`,
		"detail_settings_empty":  `{"adapter":"up","models":["m"],"settings":{}}`,
		"detail_settings_null":   `{"adapter":"up","models":["m"],"settings":null}`,
	} {
		if got := detailAnswer(t, name); string(got["file"]) != want || string(got["file_status"]) != `"current"` {
			t.Fatalf("%s: %s %s", name, got["file"], got["file_status"])
		}
	}
}

func TestAccountDetailNoneIsAValidAccount(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_none")
	w := request(t, h, key, "GET", "/admin/v1/accounts/none", "", nil)
	var got struct {
		ID         string `json:"id"`
		FileStatus string `json:"file_status"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID != "none" || got.FileStatus != "current" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestAccountDetailSecretKeysAreStrippedCaseInsensitively(t *testing.T) {
	for _, content := range []string{
		`{"adapter":"up","models":["m"],"Credential":"` + secretCredential + `","PROXY":"http://u:` + secretProxy + `@p.invalid:1"}`,
		`{"credential":"` + secretCredential + `","adapter":"up","proxy":"direct","models":["m"]}`,
		`{"adapter":"up","models":["m"],"CREDENTIAL":"` + secretCredential + `","Proxy":"http://u:` + secretProxy + `@p.invalid:1"}`,
	} {
		h, key, _ := detailFixture(t, "detail_current")
		path := filepath.Join(h.writes.DataDir, "accounts", "a.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), secretCredential) || strings.Contains(w.Body.String(), secretProxy) || strings.Contains(strings.ToLower(w.Body.String()), `"credential"`) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}

func TestAccountDetailInvalidFilesNeverLeak(t *testing.T) {
	for name, content := range map[string]string{
		"invalid utf-8":      "{\"adapter\":\"up\",\"models\":[\"m\"],\"credential\":\"" + secretCredential + "\",\"settings\":{\"k\":\"\xff\"}}",
		"duplicate key":      `{"adapter":"up","models":["m"],"credential":"` + secretCredential + `","adapter":"other"}`,
		"top level array":    `["` + secretCredential + `"]`,
		"top level null":     `null`,
		"top level string":   `"` + secretCredential + `"`,
		"truncated":          `{"adapter":"up","models":["m"],"credential":"` + secretCredential,
		"unknown field":      `{"adapter":"up","models":["m"],"credential":"` + secretCredential + `","surprise":1}`,
		"credential on tmpl": `{"adapter":"up","template":true,"credential":"` + secretCredential + `"}`,
		"empty":              ``,
		"trailing data":      `{"adapter":"up","models":["m"],"credential":"` + secretCredential + `"} x`,
	} {
		t.Run(name, func(t *testing.T) {
			h, key, _ := detailFixture(t, "detail_current")
			if err := os.WriteFile(filepath.Join(h.writes.DataDir, "accounts", "a.json"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
			var got struct {
				File       json.RawMessage `json:"file"`
				FileStatus string          `json:"file_status"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.FileStatus != "invalid" || string(got.File) != "null" || strings.Contains(w.Body.String(), secretCredential) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAccountDetailLoneSurrogateEscapeIsAcceptedLikeTheLoader(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_current")
	content := `{"adapter":"up","models":["m"],"credential":"` + secretCredential + `","settings":{"k":"\ud800"}}`
	if err := os.WriteFile(filepath.Join(h.writes.DataDir, "accounts", "a.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), secretCredential) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var got struct {
		File       json.RawMessage `json:"file"`
		FileStatus string          `json:"file_status"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.FileStatus == "invalid" || !strings.Contains(string(got.File), "\ufffd") {
		t.Fatalf("%s", w.Body.String())
	}
}

func TestAccountDetailHashComparisonUsesTheBytesRead(t *testing.T) {
	h, key, files := detailFixture(t, "detail_current")
	reads := 0
	first := []byte(detailBase)
	second := []byte(strings.Replace(detailBase, `"weight":2`, `"weight":3`, 1))
	h.readFile = func(string) ([]byte, error) {
		reads++
		return first, nil
	}
	files.hashes["a"] = fileHash(string(first))
	w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	if reads != 1 || !strings.Contains(w.Body.String(), `"file_status":"current"`) {
		t.Fatalf("reads %d %s", reads, w.Body.String())
	}
	h.readFile = func(string) ([]byte, error) {
		reads++
		return second, nil
	}
	reads = 0
	w = request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	if reads != 1 || !strings.Contains(w.Body.String(), `"file_status":"changed"`) || !strings.Contains(w.Body.String(), `"weight":3`) {
		t.Fatalf("reads %d %s", reads, w.Body.String())
	}
	delete(files.hashes, "a")
	w = request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	if !strings.Contains(w.Body.String(), `"file_status":"changed"`) {
		t.Fatalf("an unregistered account must read as changed: %s", w.Body.String())
	}
}

func TestAccountDetailReadFailures(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_current")
	for name, err := range map[string]error{"missing": os.ErrNotExist, "permission": os.ErrPermission, "other": errors.New("test-only-failure")} {
		h.readFile = func(string) ([]byte, error) { return nil, err }
		w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
		want := "unreadable"
		if name == "missing" {
			want = "missing"
		}
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"file_status":"`+want+`"`) || strings.Contains(w.Body.String(), "test-only-failure") {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	h.writes.DataDir = ""
	w := request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"file_status":"unreadable"`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestAccountDetailRefusals(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_current")
	for path, want := range map[string]string{
		"/admin/v1/accounts/missing":                     "account_not_found",
		"/admin/v1/accounts/tpl":                         "template_account",
		"/admin/v1/accounts/A":                           "account_not_found",
		"/admin/v1/accounts/a%20b":                       "account_not_found",
		"/admin/v1/accounts/a.b":                         "account_not_found",
		"/admin/v1/accounts/" + strings.Repeat("x", 300): "account_not_found",
	} {
		w := request(t, h, key, "GET", path, "", nil)
		status := 404
		if want == "template_account" {
			status = 400
		}
		wantCode(t, w, status, want)
	}
}

func TestAccountReadsLeaveNoWriteTraces(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_current")
	var logs bytes.Buffer
	h.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for _, path := range []string{"/admin/v1/accounts", "/admin/v1/accounts/a", "/admin/v1/presets", "/admin/v1/counters", "/admin/v1/accounts/missing"} {
		w := request(t, h, key, "GET", path, "", nil)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: cache control %q", path, w.Header().Get("Cache-Control"))
		}
	}
	if strings.Contains(logs.String(), "management operation") {
		t.Fatalf("a read logged a management operation: %s", logs.String())
	}
	for key, n := range h.guard.Counts() {
		if strings.HasPrefix(key.Event, "write_") {
			t.Fatalf("a read counted %s %d", key.Event, n)
		}
	}
}

func TestSecretsAreAbsentFromEveryReadAnswer(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_current")
	for _, path := range []string{"/admin/v1/accounts", "/admin/v1/accounts/a", "/admin/v1/presets", "/admin/v1/counters"} {
		w := request(t, h, key, "GET", path, "", nil)
		for _, secret := range []string{secretCredential, secretProxy, "proxy-user"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatalf("%s leaked %s", path, secret)
			}
		}
	}
}

func TestAccountDetailAnswerIsAStatusAnswerPlusFileFields(t *testing.T) {
	h, key, _ := detailFixture(t, "detail_current")
	var list struct {
		Accounts []map[string]json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(request(t, h, key, "GET", "/admin/v1/accounts", "", nil).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(request(t, h, key, "GET", "/admin/v1/accounts/a", "", nil).Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	delete(detail, "file")
	delete(detail, "file_status")
	delete(detail, "snapshot_at")
	if len(detail) != len(list.Accounts[0]) {
		t.Fatalf("detail %d fields, list %d", len(detail), len(list.Accounts[0]))
	}
	for name, value := range list.Accounts[0] {
		if string(detail[name]) != string(value) {
			t.Fatalf("%s: %s vs %s", name, detail[name], value)
		}
	}
}
