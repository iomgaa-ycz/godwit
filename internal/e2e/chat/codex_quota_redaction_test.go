package chat_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

func TestCodexQuotaOverlappingCredentialsSchedulerWarn(t *testing.T) {
	for _, mode := range []string{"short-control", "long-complete-echo", "proxy-offset-overlap", "access-before-refresh"} {
		t.Run(mode, func(t *testing.T) {
			credential := "12345678" + strings.Repeat("98765432", 8)
			if mode == "short-control" {
				credential = credential[:18]
			}
			user, password := "fake-review-user", credential
			echo := credential
			if mode == "proxy-offset-overlap" {
				user = "9123"
				echo = "9" + credential
			}
			if mode == "access-before-refresh" {
				password = "fake-review-password"
			}
			var queries atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Proxy-Authorization") == "" {
					t.Error("proxy authentication missing")
				}
				if r.URL.Path == "/wham/usage" {
					queries.Add(1)
					_, _ = io.WriteString(w, `{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":-`+echo+`}}}`)
					return
				}
				sse(w, codexText)
			}))
			defer proxy.Close()
			dir := t.TempDir()
			a := codexAccount(t, dir, "http://fake-review.invalid/codex", true)
			if mode == "access-before-refresh" {
				rec, err := codexauth.ParseSeed(a.Credential.Reveal())
				if err != nil {
					t.Fatal("invalid fake seed")
				}
				rec.AccessToken = contract.NewCredential([]byte(credential[:8]))
				rec.RefreshToken = contract.NewCredential([]byte(credential))
				rec.LastRefresh = time.Now()
				data, err := rec.AuthJSON()
				if err != nil || os.WriteFile(filepath.Join(dir, codexauth.Fingerprint(a.Credential.Reveal())+".token"), data, 0o600) != nil {
					t.Fatal("could not persist fake record")
				}
			}
			u, _ := url.Parse(proxy.URL)
			u.User = url.UserPassword(user, password)
			a.Proxy = u.String()
			w := newWorld(t, codexOptions(t, dir, a))

			w.acct.Restore(contract.State{Quotas: []contract.QuotaRecord{{AccountID: a.ID, ObservedAt: time.Now().Add(-time.Second), Windows: []contract.QuotaWindow{{Name: "5 hours", Used: 40, Span: 5 * time.Hour}}}}}, time.Now())
			if w.call(request(false, "")).status != 200 {
				t.Fatal("local model call failed")
			}
			before := w.acct.Snapshot(time.Now()).Quotas
			scheduler := w.eng.StartQuotaQueries(t.Context())
			deadline := time.Now().Add(3 * time.Second)
			for !strings.Contains(w.logs.String(), `"msg":"quota query failed"`) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			scheduler.Stop()
			logs := w.logs.String()
			if queries.Load() != 1 || !strings.Contains(logs, `"level":"WARN","msg":"quota query failed"`) {
				t.Fatal("actual scheduler Warn not reached")
			}
			if !reflect.DeepEqual(before, w.acct.Snapshot(time.Now()).Quotas) {
				t.Fatal("failed query changed saved windows")
			}
			var found bool
			for _, line := range strings.Split(logs, "\n") {
				var event map[string]any
				if json.Unmarshal([]byte(line), &event) == nil && event["msg"] == "quota query failed" {
					found = true
					text, _ := event["err"].(string)
					for _, want := range []string{"window=primary_window", "field=limit_window_seconds", "status 200"} {
						if !strings.Contains(text, want) {
							t.Fatal("actual Warn lost fixed evidence")
						}
					}
				}
			}
			if !found {
				t.Fatal("Warn was not structured output")
			}
			fragment := credential
			if len(fragment) > 32 {
				fragment = fragment[8:32]
			}
			if strings.Contains(logs, fragment) {
				t.Fatal("actual scheduler Warn exposed a 24-byte fragment from a complete credential echo")
			}
		})
	}
}
