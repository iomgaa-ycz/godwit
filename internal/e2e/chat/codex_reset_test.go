package chat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func TestCodexAutomaticResetRestoresCallAndSurvivesReload(t *testing.T) {
	for _, initiallyCooling := range []bool{true, false} {
		t.Run(fmt.Sprintf("initial_cooldown_%t", initiallyCooling), func(t *testing.T) {
			var restored atomic.Bool
			var usage, lists, consumes, sends atomic.Int32
			var requestID atomic.Value
			resetAt := time.Now().Add(3 * 24 * time.Hour).Unix()
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("originator") != "codex_cli_rs" || r.Header.Get("chatgpt-account-id") != "chatgpt-test" || !strings.HasPrefix(r.Header.Get("User-Agent"), "codex_cli_rs/") {
					t.Error("reset/model request lost subscription identity")
				}
				switch r.URL.Path {
				case "/wham/usage":
					usage.Add(1)
					used := 100
					if restored.Load() {
						used = 0
					}
					jsonReply(w, 200, fmt.Sprintf(`{"rate_limit":{"secondary_window":{"used_percent":%d,"limit_window_seconds":604800,"reset_at":%d}},"rate_limit_reset_credits":{"available_count":2}}`, used, resetAt))
				case "/wham/rate-limit-reset-credits":
					lists.Add(1)
					jsonReply(w, 200, `{"credits":[{"id":"local-card","status":"available"}]}`)
				case "/wham/rate-limit-reset-credits/consume":
					consumes.Add(1)
					var body map[string]string
					if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&body) != nil || body["credit_id"] != "local-card" || body["redeem_request_id"] == "" {
						t.Error("invalid consume protocol")
					}
					requestID.Store(body["redeem_request_id"])
					restored.Store(true)
					jsonReply(w, 200, `{"code":"reset","windows_reset":1}`)
				case "/codex/responses":
					sends.Add(1)
					if !restored.Load() {
						w.Header().Set("x-codex-secondary-used-percent", "100")
						w.Header().Set("x-codex-secondary-window-minutes", "10080")
						w.Header().Set("x-codex-secondary-reset-at", fmt.Sprint(resetAt))
						jsonReply(w, 429, `{"error":{"type":"usage_limit_reached","message":"weekly limit"}}`)
						return
					}
					sse(w, codexText)
				default:
					t.Error("unexpected reset endpoint")
					http.Error(w, "unexpected test endpoint", 400)
				}
			}))
			defer up.Close()
			dir := t.TempDir()
			a := codexAccount(t, dir, up.URL+"/codex", true)
			a.ID = t.Name()
			a.Settings = json.RawMessage(`{"base_url":"` + up.URL + `/codex","instructions":"empty","auto_reset":"week"}`)
			o := codexOptions(t, dir, a)
			w := newWorld(t, o)
			cool := func() {
				t.Helper()
				v := w.acct.QuotaAccounts()[0]
				if err := w.acct.Fail(a.ID, v.Generation, model, &contract.Failure{Category: contract.Transient, Pushback: true, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(3 * 24 * time.Hour)}}, false, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if initiallyCooling {
				cool()
			}
			got := w.call(request(false, ""))
			wantSends := int32(2)
			if initiallyCooling {
				wantSends = 1
			}
			if got.status != 200 || !strings.Contains(string(got.body), "Hello!") || consumes.Load() != 1 || usage.Load() != 2 || lists.Load() != 1 || sends.Load() != wantSends {
				t.Fatal("reset did not restore call", got.status, usage.Load(), lists.Load(), consumes.Load(), sends.Load(), w.logs.String())
			}
			if strings.Contains(w.logs.String(), `"msg":"the call waits for the next round"`) || !strings.Contains(w.logs.String(), `"msg":"quota restored"`) {
				t.Fatal("restored call waited or lacked success event")
			}
			state := w.acct.Snapshot(time.Now())
			if len(state.Cooldowns) != 0 || len(state.Quotas) != 1 || len(state.Quotas[0].Windows) != 1 || state.Quotas[0].Windows[0].Used != 0 {
				t.Fatal("restored state missing or still cooling")
			}

			next := t.TempDir()
			if err := codexReload(t, w, codexOptions(t, next, a)); err != nil {
				t.Fatal(err)
			}
			var private strings.Builder
			for _, name := range []string{"codex-reset-autouse.json", "codex-resets-used.json"} {
				path := filepath.Join(next, name)
				b, err := os.ReadFile(path) //nolint:gosec
				if err != nil || !strings.Contains(string(b), a.ID) {
					t.Fatal("reset record not copied during reload", err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatal("private reset record permissions", err)
				}
				private.Write(b)
			}
			cool()
			before := usage.Load()
			second := w.call(request(false, ""))
			if second.status == 200 || consumes.Load() != 1 || usage.Load() != before {
				t.Fatal("reload reset the throttle or used another card")
			}
			private.WriteString(w.logs.String())
			private.Write(got.body)
			private.Write(second.body)
			if id, _ := requestID.Load().(string); id == "" || strings.Contains(private.String(), id) {
				t.Fatal("consume request ID escaped")
			}
			for _, secret := range []string{"access-e2e-", "refresh-e2e-", "id-e2e-"} {
				if strings.Contains(private.String(), secret) {
					t.Fatal("subscription credentials escaped")
				}
			}
			w.wantFailures(contract.OutcomeExhausted)
		})
	}
}

func TestCodexResetInvalidSettingsKeepActiveAccount(t *testing.T) {
	dir := t.TempDir()
	up, _ := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) { sse(w, codexText) })
	a := codexAccount(t, dir, up.URL+"/codex", true)
	w := newWorld(t, codexOptions(t, dir, a))
	for _, value := range []string{`null`, `true`, `"enabled"`} {
		bad := a
		bad.Settings = json.RawMessage(`{"base_url":"` + up.URL + `/codex","auto_reset":` + value + `}`)
		if err := w.eng.Reload(context.Background(), engine.PutAccount(bad)); err == nil {
			t.Fatal("invalid reset mode accepted")
		}
	}
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal("rejected reset settings damaged active snapshot")
	}
	w.wantFailures()
}
