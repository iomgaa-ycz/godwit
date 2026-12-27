package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAccountViewShowsDiscoveryAndStorage(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	h.backend = &contractBackend{fixture: "normal"}
	w := request(t, h, key, "GET", "/admin/v1/accounts", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"discovery":null`) || !strings.Contains(w.Body.String(), `"discovery_storage":"memory"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	h.backend = &contractBackend{fixture: "discovery"}
	w = request(t, h, key, "GET", "/admin/v1/accounts", "", nil)
	var wire struct {
		Storage  string `json:"discovery_storage"`
		Accounts []struct {
			Models           []string `json:"models"`
			ConfiguredModels []string `json:"configured_models"`
			AutoModels       bool     `json:"auto_models"`
			ExcludeModels    []string `json:"exclude_models"`
			Discovery        *struct {
				Models          []string `json:"models"`
				FetchedAt       *string  `json:"fetched_at"`
				AttemptedAt     *string  `json:"attempted_at"`
				LastError       *string  `json:"last_error"`
				LastErrorStatus *int     `json:"last_error_status"`
			} `json:"discovery"`
		} `json:"accounts"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &wire) != nil || wire.Storage != "memory" || len(wire.Accounts) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	a := wire.Accounts[0]
	if !a.AutoModels || strings.Join(a.Models, ",") != "m,auto-1" || strings.Join(a.ConfiguredModels, ",") != "m" || strings.Join(a.ExcludeModels, ",") != "re:^x-.*$" {
		t.Fatal(w.Body.String())
	}
	if a.Discovery == nil || strings.Join(a.Discovery.Models, ",") != "auto-1,auto-2" || a.Discovery.FetchedAt == nil || *a.Discovery.FetchedAt != "1970-01-01T00:00:02Z" ||
		a.Discovery.AttemptedAt == nil || *a.Discovery.AttemptedAt != "1970-01-01T00:00:03Z" || a.Discovery.LastError == nil || *a.Discovery.LastError != "http_status" ||
		a.Discovery.LastErrorStatus == nil || *a.Discovery.LastErrorStatus != 502 {
		t.Fatal(w.Body.String())
	}
	h.writes = WriteConfig{DiscoveryDir: true}
	w = request(t, h, key, "GET", "/admin/v1/accounts", "", nil)
	if !strings.Contains(w.Body.String(), `"discovery_storage":"file"`) {
		t.Fatal(w.Body.String())
	}
}

func TestRefreshModelsMapsEveryOutcome(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		status  int
		code    string
		result  string
	}{
		{"refresh_success", 200, "", "succeeded"},
		{"refresh_failed", 200, "", "failed"},
		{"refresh_account_not_found", 404, "account_not_found", ""},
		{"refresh_account_gone", 404, "account_not_found", ""},
		{"refresh_template_account", 400, "template_account", ""},
		{"refresh_discovery_unsupported", 400, "discovery_unsupported", ""},
		{"refresh_discovery_in_progress", 409, "discovery_in_progress", ""},
		{"refresh_generation_changed", 409, "generation_changed", ""},
		{"refresh_discovery_unavailable", 503, "discovery_unavailable", ""},
		{"refresh_shutting_down", 503, "discovery_unavailable", ""},
		{"refresh_internal_error", 500, "internal_error", ""},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			h, key, _ := adminFixture(t, false)
			h.writes = WriteConfig{Discovery: refreshFixture(t, tc.fixture)}
			var logs bytes.Buffer
			h.log = slog.New(slog.NewJSONHandler(&logs, nil))
			w := request(t, h, key, "POST", "/admin/v1/accounts/refresh-models", `{"account":"a"}`, nil)
			if tc.status == 200 {
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"result":"`+tc.result+`"`) || !strings.Contains(w.Body.String(), `"discovery":{`) {
					t.Fatal(w.Code, w.Body.String())
				}
			} else {
				wantCode(t, w, tc.status, tc.code)
			}
			if !strings.Contains(logs.String(), `"operation":"/admin/v1/accounts/refresh-models"`) || !strings.Contains(logs.String(), `"account":"a"`) {
				t.Fatal("missing operation audit", logs.String())
			}
		})
	}
	h, key, _ := adminFixture(t, false)
	wantCode(t, request(t, h, key, "POST", "/admin/v1/accounts/refresh-models", `{"account":"a"}`, nil), 503, "discovery_unavailable")
}

func TestRefreshModelsClientCancelIsNotInternalError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		deadline bool
	}{
		{"cancelled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, key, _ := adminFixture(t, false)
			h.writes = WriteConfig{Discovery: &fakeRefresher{err: tc.err}}
			var logs bytes.Buffer
			h.log = slog.New(slog.NewJSONHandler(&logs, nil))
			var ctx context.Context
			var cancel context.CancelFunc
			if tc.deadline {
				ctx, cancel = context.WithTimeout(t.Context(), 0)
			} else {
				ctx, cancel = context.WithCancel(t.Context())
			}
			cancel()
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/admin/v1/accounts/refresh-models", strings.NewReader(`{"account":"a"}`))
			r.Host = "localhost"
			r.RemoteAddr = "127.0.0.1:1000"
			r.Header.Set("Authorization", "Bearer "+key)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 || w.Body.Len() != 0 || !strings.Contains(logs.String(), `"result":"cancelled"`) {
				t.Fatal(w.Code, w.Body.String(), logs.String())
			}
		})
	}
}

func TestCreateDefaultsAutoModels(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"omitted models", `{"account":"a","definition":{"adapter":"up","credential":"test-only-credential"}}`, `"auto_models": true`, 200},
		{"empty models", `{"account":"a","definition":{"adapter":"up","models":[],"credential":"test-only-credential"}}`, `"auto_models": true`, 200},
		{"null models", `{"account":"a","definition":{"adapter":"up","models":null,"credential":"test-only-credential"}}`, `"auto_models": true`, 200},
		{"preset supplies the adapter", `{"account":"a","preset":"openai","definition":{"credential":"test-only-credential"}}`, `"auto_models": true`, 200},
		{"written models", `{"account":"a","definition":{"adapter":"up","models":["m"],"credential":"test-only-credential"}}`, "", 200},
		{"explicit auto models", `{"account":"a","definition":{"adapter":"up","auto_models":false,"credential":"test-only-credential"}}`, "models: required", 400},
		{"template", `{"account":"a","definition":{"adapter":"up","template":true,"credential":"test-only-credential"}}`, "models: required", 400},
		{"unlisted adapter", `{"account":"a","definition":{"adapter":"unlisted","credential":"test-only-credential"}}`, "models: required", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "create", "success")
			w := request(t, h, key, "POST", "/admin/v1/accounts/create", tc.body, nil)
			if w.Code != tc.status {
				t.Fatal(w.Code, w.Body.String())
			}
			if tc.status != 200 {
				if !strings.Contains(w.Body.String(), tc.want) {
					t.Fatal(w.Body.String())
				}
				return
			}
			got, err := os.ReadFile(f.path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(got), "auto_models") != (tc.want != "") {
				t.Fatal("unexpected auto models in the written account", string(got))
			}
		})
	}
}

func TestUpdateDoesNotDefaultAutoModels(t *testing.T) {
	h, key, f := accountWriteFixture(t, "update", "success")
	w := request(t, h, key, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"proxy":"direct"}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, err := os.ReadFile(f.path)
	if err != nil || strings.Contains(string(got), "auto_models") {
		t.Fatal("update wrote auto models", string(got))
	}
}

func TestWriteValidationMessagesForAutoFields(t *testing.T) {
	for _, tc := range []struct{ body, message string }{
		{`{"account":"a","definition":{"adapter":"up","auto_models":false}}`, "models: required"},
		{`{"account":"a","definition":{"adapter":"up","models":["m"],"exclude_models":["x"]}}`, "exclude_models: requires auto_models"},
		{`{"account":"a","definition":{"adapter":"up","models":["m"],"template":true,"auto_models":true}}`, "auto_models: forbidden for template"},
		{`{"account":"a","definition":{"adapter":"up","models":["m"],"template":true,"exclude_models":[]}}`, "exclude_models: forbidden for template"},
		{`{"account":"a","definition":{"adapter":"unlisted","auto_models":true}}`, "auto_models: unsupported by adapter"},
		{`{"account":"a","definition":{"adapter":"up","auto_models":true,"exclude_models":["re:("]}}`, "exclude_models: invalid"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "create", "success")
			w := request(t, h, key, "POST", "/admin/v1/accounts/create", tc.body, nil)
			wantCode(t, w, 400, "invalid_account")
			if !strings.Contains(w.Body.String(), tc.message) {
				t.Fatal(w.Body.String())
			}
			if _, err := os.Stat(f.path); !os.IsNotExist(err) {
				t.Fatal("invalid definition was written")
			}
		})
	}
	for _, tc := range []struct{ before, patch, message string }{
		{`{"adapter":"up","models":["m"],"credential":"test-only-credential"}`, `{"models":[]}`, "models: required"},
		{`{"adapter":"up","models":["m"],"credential":"test-only-credential"}`, `{"exclude_models":["x"]}`, "exclude_models: requires auto_models"},
		{`{"adapter":"up","models":["m"],"template":true}`, `{"auto_models":true}`, "auto_models: forbidden for template"},
		{`{"adapter":"up","models":["m"],"template":true}`, `{"exclude_models":[]}`, "exclude_models: forbidden for template"},
		{`{"adapter":"up","models":["m"],"credential":"test-only-credential"}`, `{"adapter":"unlisted","auto_models":true}`, "auto_models: unsupported by adapter"},
		{`{"adapter":"up","models":["m"],"credential":"test-only-credential"}`, `{"auto_models":true,"exclude_models":["re:("]}`, "exclude_models: invalid"},
	} {
		t.Run("patch "+tc.message, func(t *testing.T) {
			h, key, f := accountWriteFixture(t, "update", "success")
			before := []byte(tc.before)
			f.put(before)
			w := request(t, h, key, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":`+tc.patch+`}`, nil)
			wantCode(t, w, 400, "invalid_account")
			if !strings.Contains(w.Body.String(), tc.message) {
				t.Fatal(w.Body.String())
			}
			got, err := os.ReadFile(f.path)
			if err != nil || !bytes.Equal(got, before) {
				t.Fatal("invalid patch was written", string(got))
			}
		})
	}
	h, key, f := accountWriteFixture(t, "update", "success")
	f.put([]byte(`{"adapter":"up","models":["m"],"credential":"test-only-credential"}`))
	w := request(t, h, key, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"auto_models":true,"exclude_models":["*image*"]}}`, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, err := os.ReadFile(f.path)
	if err != nil || !strings.Contains(string(got), `"auto_models": true`) || !strings.Contains(string(got), `"*image*"`) {
		t.Fatal("patch did not write the auto model fields", string(got))
	}
}
