package hook_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type prefillUpstream struct {
	boom
	prefill func(contract.UpstreamAccount, string) bool
}

func (u prefillUpstream) Prefill(account contract.UpstreamAccount, model string) bool {
	return u.prefill(account, model)
}

func TestPrefill(t *testing.T) {
	for _, want := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsupported", true: "supported"}[want], func(t *testing.T) {
			var logs bytes.Buffer
			g := hook.NewGuard(slog.New(slog.NewJSONHandler(&logs, nil)))
			account := contract.UpstreamAccount{ID: "account-a"}
			calls := 0
			up := prefillUpstream{prefill: func(got contract.UpstreamAccount, model string) bool {
				calls++
				if got.ID != account.ID || model != "model-a" {
					t.Fatalf("arguments = %q, %q", got.ID, model)
				}
				return want
			}}
			if got, v := g.Prefill(hook.Part[contract.Upstream]{PluginID: "up", Impl: up}, account, "model-a"); got != want || v.Kind != hook.VerdictOK {
				t.Fatalf("Prefill = %v, want %v", got, want)
			}
			if calls != 1 || len(g.Counts()) != 0 || logs.Len() != 0 {
				t.Fatalf("calls = %d, counts = %v, logs = %s", calls, g.Counts(), logs.String())
			}
		})
	}
	t.Run("panic", func(t *testing.T) {
		var logs bytes.Buffer
		g := hook.NewGuard(slog.New(slog.NewJSONHandler(&logs, nil)))
		if allow, v := g.Prefill(hook.Part[contract.Upstream]{PluginID: "up", Impl: boom{}}, contract.UpstreamAccount{}, "model-a"); allow || v.Kind != hook.VerdictDegraded {
			t.Fatal("panicking Prefill allowed continuation")
		}
		counts := g.Counts()
		if counts[hook.Key{Slot: hook.SlotUpstream, PluginID: "up", Event: hook.EventPanic}] != 1 ||
			counts[hook.Key{Slot: hook.SlotUpstream, PluginID: "up", Event: hook.EventDegraded}] != 1 || len(counts) != 2 {
			t.Fatalf("counts = %v, want one panic and one degradation", counts)
		}
		errorLogs := 0
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var entry map[string]any
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("decode log: %v", err)
			}
			if entry["level"] == "ERROR" {
				errorLogs++
				if entry["plugin"] != "up" || entry["slot"] != hook.SlotUpstream || entry["event"] != hook.EventPanic {
					t.Errorf("panic attribution = %v", entry)
				}
			}
		}
		if errorLogs != 1 {
			t.Fatalf("Error logs = %d, want 1: %s", errorLogs, logs.String())
		}
	})
	t.Run("protocol policy", func(t *testing.T) {
		if got := hook.UpstreamOther.String(); got != "upstream.upstream" {
			t.Fatalf("existing method = %q", got)
		}
		if got := hook.UpstreamPrefill.String(); got != "upstream.Prefill" {
			t.Fatalf("prefill method = %q", got)
		}
		var logs bytes.Buffer
		g := hook.NewGuard(slog.New(slog.NewJSONHandler(&logs, nil)))
		site := hook.Site{Method: hook.UpstreamOther, PluginID: "up"}
		_, err := hook.Do(g, site, func() (string, error) { return boom{}.Protocol(), nil })
		if v := g.Read(site, hook.Stop{}, err); v.Kind != hook.VerdictInternal {
			t.Fatalf("Protocol panic = %v, want internal", v.Kind)
		}
	})
}
