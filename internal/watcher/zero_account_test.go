package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	_ "github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
	_ "github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	_ "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
)

func TestReloadLastAccountIsAppliedAndNotRefused(t *testing.T) {
	w := managementWatcher(t)
	putManagementFile(t, w.configPath, "listen: 127.0.0.1:0\ndata_dir: "+w.dataDir+"\nallow_memory_only_state: true\nplugins:\n  - id: openai-chat\n  - id: chat\n  - id: openai-compat\n  - id: static-keys\n    config:\n      keys:\n        - id: test\n          key: fake-zero-account-caller\n")
	cfg, err := config.Load(w.configPath)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.accountsDir, "a.json")
	const source = `{"adapter":"openai-compat","models":["m"],"credential":"fake-zero-account-key","settings":{"base_url":"https://api.example.com/v1"}}`
	putManagementFile(t, path, source)
	accts, hashes, err := config.LoadAccounts(w.dataDir, w.log)
	if err != nil {
		t.Fatal(err)
	}
	table, err := account.New(accts)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := pluginrt.New(contract.Registered(), w.g, w.log)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile(cfg.Plugins); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	w.engine, err = engine.New(rt, table, persist.NewSaver(rt, table, w.g, w.log), w.g, w.log, cfg.Options, cfg.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	w.configHash, w.listen, w.accountHashes, w.reloadCtx = cfg.SourceHash, cfg.Listen, hashes, context.Background()
	scan := func() SourceResult {
		t.Helper()
		reply := make(chan reloadReply, 1)
		w.requests.waiting = []chan reloadReply{reply}
		w.manualReload()
		r := <-reply
		if r.err != nil || len(r.result.Results) != 1 || r.result.Results[0].Source != "a.json" {
			t.Fatalf("reload: %+v", r)
		}
		return r.result.Results[0]
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := scan(); got.Result != "applied" || got.Reason != nil {
		t.Fatal(got)
	}
	if len(table.Accounts()) != 0 || len(w.refused) != 0 || len(w.accountHashes) != 0 {
		t.Fatal("last account deletion left an account, successful hash or refusal")
	}
	putManagementFile(t, path, source)
	if got := scan(); got.Result != "applied" {
		t.Fatal(got)
	}
	if cands, _ := table.Candidates("m", time.Now(), nil, nil); len(cands) != 1 || len(w.refused) != 0 {
		t.Fatal("account did not return as a candidate")
	}
}
