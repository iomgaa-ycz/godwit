package admin_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

type manualUpstream struct {
	contract.Upstream
	reading *contract.QuotaSignal
}

func (*manualUpstream) ParseAccount(json.RawMessage) (any, error) { return struct{}{}, nil }
func (*manualUpstream) Protocol() string                          { return "openai-chat" }

func (*manualUpstream) RestoreInterval(contract.UpstreamAccount) time.Duration { return 0 }
func (u *manualUpstream) RestoreQuota(_ context.Context, _ contract.UpstreamAccount, cause contract.RestoreCause) (contract.RestoreResult, error) {
	if cause != contract.RestoreManual {
		return contract.RestoreResult{}, nil
	}
	return contract.RestoreResult{Restored: true, Quota: u.reading}, nil
}

func TestManualRestoreHTTPQuotaBoundary(t *testing.T) {
	for _, mode := range []string{"accepted", "invalid", "older", "missing"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now()
			signal := contract.QuotaSignal{ObservedAt: now, Complete: true, Windows: []contract.QuotaWindow{{Name: "week", Used: 12}}}
			u := &manualUpstream{reading: &signal}
			switch mode {
			case "invalid":
				signal.Windows[0].Used = -1
			case "older":
				signal.ObservedAt = now.Add(-time.Hour)
			case "missing":
				u.reading = nil
			}
			log := slog.New(slog.DiscardHandler)
			g := hook.NewGuard(log)
			manifests := append(contract.Registered(), contract.Manifest{ID: "manual-e2e", Slots: []string{"upstream"}, Apply: func(ctx contract.Ctx) error {
				undo, err := ctx.Registry().Upstream("manual-e2e", u)
				if err != nil {
					return fmt.Errorf("register manual test upstream: %w", err)
				}
				ctx.OnDispose(undo)
				return nil
			}})
			rt, err := pluginrt.New(manifests, g, log)
			if err != nil {
				t.Fatal(err)
			}
			entries := []pluginrt.Entry{{ID: "openai-chat"}, {ID: "chat"}, {ID: "manual-e2e"}, {ID: "static-keys", Config: json.RawMessage(`{"keys":[{"id":"test","key":"` + rand.Text() + `"}]}`)}}
			if err := rt.Reconcile(entries); err != nil {
				t.Fatal(err)
			}
			table, err := account.New([]account.Account{{ID: "a", Adapter: "manual-e2e", Models: []string{"m"}}})
			if err != nil {
				t.Fatal(err)
			}
			saver := persist.NewSaver(rt, table, g, log)
			eng, err := engine.New(rt, table, saver, g, log, engine.Options{AllowMemoryOnlyState: true}, entries)
			if err != nil {
				t.Fatal(err)
			}
			gen := table.AdminStatuses()[0].Generation
			if err := table.Quota("a", gen, contract.QuotaSignal{ObservedAt: now, Complete: true, Windows: []contract.QuotaWindow{{Name: "week", Used: 80}}}); err != nil {
				t.Fatal(err)
			}
			manual := eng.StartManualRestorations(t.Context())
			identities, key := memoryAdmin(t)
			handler := admin.New(identities, false, eng, manual, nil, g, log)
			server := httptest.NewServer(handler)
			t.Cleanup(func() {
				server.Close()
				handler.Close()
				<-manual.StopDispatch()
				if err := saver.Final(); err != nil {
					t.Error(err)
				}
				if err := rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			w := &world{server: server, adminKey: key}
			status, body := w.request(t, "POST", "/admin/v1/accounts/restore", `{"account":"a"}`, key)
			var result struct {
				Result string `json:"result"`
				Quota  *struct {
					Windows []struct {
						Used float64 `json:"used_percent"`
					} `json:"windows"`
				} `json:"quota"`
			}
			if status != 200 || json.Unmarshal([]byte(body), &result) != nil || result.Result != "restored" {
				t.Fatal(status, body)
			}
			if mode == "accepted" {
				if result.Quota == nil || len(result.Quota.Windows) != 1 || result.Quota.Windows[0].Used != 12 {
					t.Fatal(body)
				}
			} else if result.Quota != nil {
				t.Fatal("old reading exposed", body)
			}
		})
	}
}
