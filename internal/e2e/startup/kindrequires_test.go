package startup_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/typesafesystemone"
	"github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	"github.com/iomgaa-ycz/godwit/plugins/kind/systemone"
)

func TestIngressRequiresItsKind(t *testing.T) {
	for _, tc := range []struct {
		name    string
		plugins []string

		pending map[string]string
	}{
		{"openai-chat without chat", []string{openaichat.ID}, map[string]string{openaichat.ID: "kind:chat"}},
		{"openai-chat with chat", []string{openaichat.ID, chat.ID}, nil},
		{"the kind first", []string{chat.ID, openaichat.ID}, nil},
		{"typesafe-systemone without systemone", []string{typesafesystemone.ID}, map[string]string{typesafesystemone.ID: "kind:systemone"}},
		{"typesafe-systemone with systemone", []string{typesafesystemone.ID, systemone.ID}, nil},
		{"openai-chat with the other ingress's kind", []string{openaichat.ID, systemone.ID}, map[string]string{openaichat.ID: "kind:chat"}},
		{"typesafe-systemone with the other ingress's kind", []string{typesafesystemone.ID, chat.ID}, map[string]string{typesafesystemone.ID: "kind:systemone"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := slog.New(slog.DiscardHandler)
			rt, err := pluginrt.New(contract.Registered(), hook.NewGuard(log), log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			var entries []pluginrt.Entry
			for _, id := range tc.plugins {
				entries = append(entries, pluginrt.Entry{ID: id})
			}
			if err := rt.Reconcile(entries); err != nil {
				t.Fatal(err)
			}
			states := map[string]pluginrt.Status{}
			for _, s := range rt.Statuses() {
				states[s.ID] = s
			}
			for _, id := range tc.plugins {
				s := states[id]
				if service, waits := tc.pending[id]; waits {
					if s.State != contract.PluginPending || !strings.Contains(s.Why, service) {
						t.Errorf("plugin %s is %s (%q), want pending with %q in its reason", id, s.State, s.Why, service)
					}
					continue
				}
				if s.State != contract.PluginActive {
					t.Errorf("plugin %s is %s (%q), want active", id, s.State, s.Why)
				}
			}
		})
	}
}
