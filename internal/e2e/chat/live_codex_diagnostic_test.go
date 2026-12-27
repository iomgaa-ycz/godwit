//go:build live

package chat_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

func TestLiveCodexQuotaDiagnostic(t *testing.T) {
	vars := dotenv(t, envCodexAccount, envCodexDir, envCodexModel)
	if !filepath.IsAbs(vars[envCodexAccount]) || !filepath.IsAbs(vars[envCodexDir]) {
		t.Fatal("Codex diagnostic paths must be absolute")
	}
	b, err := os.ReadFile(vars[envCodexAccount])
	if err != nil {
		t.Fatal("read Codex diagnostic account failed")
	}
	var raw struct {
		Adapter    string   `json:"adapter"`
		Models     []string `json:"models"`
		Credential string   `json:"credential"`
	}
	if json.Unmarshal(b, &raw) != nil || raw.Adapter != codex.ID || !slices.Contains(raw.Models, vars[envCodexModel]) {
		t.Fatal("Codex diagnostic account or selected model is invalid")
	}
	seed, err := codexauth.ParseSeed([]byte(raw.Credential))
	if err != nil {
		t.Fatal("Codex diagnostic seed is invalid")
	}
	if info, err := os.Stat(vars[envCodexDir]); err != nil || !info.IsDir() {
		t.Fatal("dedicated token directory must already exist")
	}
	d := &codexQuotaDiagnostic{
		keys:       []contract.Credential{seed.AccessToken, seed.RefreshToken, seed.IDToken},
		credential: contract.NewCredential([]byte(raw.Credential)),
	}
	relay := d.relay("https://chatgpt.com/backend-api")
	defer relay.Close()
	defer func() {
		report, err := d.report()
		if err != nil {
			t.Error("encode Codex diagnostic report failed")
			return
		}
		t.Logf("Codex quota diagnostic: %s", report)
	}()
	cfg, _ := json.Marshal(map[string]string{"base_url": relay.URL + "/codex", "instructions": "codex"})
	a := account.Account{ID: "codex-diagnostic", Adapter: codex.ID, Models: []string{vars[envCodexModel]}, Credential: contract.NewCredential([]byte(raw.Credential)), Settings: cfg}
	o := codexOptions(t, vars[envCodexDir], a)
	rounds := contract.Limit(1)
	deadline := 2 * time.Minute
	o.eng.Policies = map[string]engine.PolicyDefinition{"codex-diagnostic": {Base: "standard", Table: contract.PolicyTable{MaxRounds: &rounds, Deadline: &deadline}}}
	o.eng.Models = map[string]engine.ModelPolicy{vars[envCodexModel]: {Policy: "codex-diagnostic"}}
	w := newWorld(t, o)
	body, err := json.Marshal(map[string]any{"model": vars[envCodexModel], "stream": true, "messages": []map[string]string{{"role": "user", "content": "OK"}}})
	if err != nil {
		t.Fatal("encode Codex diagnostic request failed")
	}
	quotaLogs := &logBuf{}
	oldLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(quotaLogs, nil)))
	defer slog.SetDefault(oldLog)
	got := w.call(string(body))
	t.Logf("Codex diagnostic model status=%d", got.status)
	if got.status != http.StatusOK {
		t.Error("Codex diagnostic model failed; no automatic rerun")
	}
	foundWeek := false
	for _, record := range w.acct.Snapshot(time.Now()).Quotas {
		if record.AccountID == a.ID {
			for _, window := range record.Windows {
				foundWeek = foundWeek || (window.Name == "7 days" && window.Span == 7*24*time.Hour)
			}
		}
	}
	if !foundWeek {
		t.Error("Codex diagnostic response quota did not populate the 7 days account window")
	}
	if strings.Contains(quotaLogs.String(), "invalid codex response quota") || strings.Contains(w.logs.String(), "quota query failed") {
		t.Error("Codex diagnostic emitted a quota warning")
	}
	set, release := w.rt.Acquire()
	defer release()
	part, ok := set.Upstream(codex.ID)
	if !ok {
		t.Fatal("Codex diagnostic adapter missing")
	}
	parsed, err := part.Impl.ParseAccount(a.Settings)
	if err != nil {
		t.Fatal("Codex diagnostic settings rejected")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	q, err := part.Impl.(contract.QuotaQuerier).QueryQuota(ctx, contract.UpstreamAccount{ID: a.ID, Settings: parsed, Credential: a.Credential})
	if err != nil || len(q.Windows) == 0 {
		t.Errorf("Codex diagnostic quota query failed: %s; no automatic rerun", diagnosticQuotaError(err, a.Credential))
	} else if !q.Complete || contract.ValidateQuota(q) != nil {
		t.Error("Codex diagnostic quota signal invalid")
	}
}
