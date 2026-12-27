package watcher

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func managementWatcher(t *testing.T) *Watcher {
	t.Helper()
	dir := t.TempDir()
	accounts := filepath.Join(dir, "accounts")
	if err := os.Mkdir(accounts, 0o700); err != nil {
		t.Fatal(err)
	}
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := fsw.Close(); err != nil {
			t.Error(err)
		}
	})
	log := slog.New(slog.DiscardHandler)
	return &Watcher{configPath: filepath.Join(dir, "config.yaml"), accountsDir: accounts, dataDir: dir, dirs: []string{dir, accounts}, fsw: fsw, log: log, g: hook.NewGuard(log), requests: reloadQueue{wake: make(chan struct{}, 1)}, stop: make(chan struct{}), done: make(chan struct{}), refused: map[string]struct{}{}, accountHashes: map[string]string{}}
}

func putManagementFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestManagementCatchUpClassificationsAndNonblockingCoalescing(t *testing.T) {
	w := managementWatcher(t)
	putManagementFile(t, w.configPath, "listen: [\n")
	putManagementFile(t, filepath.Join(w.accountsDir, "bad.json"), `{"credential":"opaque-account-marker",`)
	putManagementFile(t, filepath.Join(w.accountsDir, "empty.json"), "")
	putManagementFile(t, filepath.Join(w.accountsDir, "ignore.txt"), "not an account")
	a, b := make(chan reloadReply, 1), make(chan reloadReply, 1)
	full := make(chan reloadReply, 1)
	full <- reloadReply{}
	w.requests.waiting = []chan reloadReply{a, b, full}
	w.manualReload()
	x, y := <-a, <-b
	if !reflect.DeepEqual(x, y) || x.err != nil || len(x.result.Results) != 3 {
		t.Fatalf("coalesced results %+v %+v", x, y)
	}
	for _, r := range x.result.Results {
		if r.Source != filepath.Base(r.Source) {
			t.Fatal("absolute source exposed", r.Source)
		}
		switch filepath.Base(r.Source) {
		case "config.yaml":
			if r.Result != "invalid" || r.Reason == nil {
				t.Fatal(r)
			}
		case "bad.json":
			if r.Result != "invalid" || r.Reason == nil || *r.Reason != "account file is invalid" {
				t.Fatal(r)
			}
		case "empty.json":
			if r.Result != "skipped" || r.Reason != nil {
				t.Fatal(r)
			}
		default:
			t.Fatal("non-account entry reported")
		}
		if r.Reason != nil && strings.Contains(*r.Reason, "opaque-account-marker") {
			t.Fatal("account parse fragment exposed")
		}
	}

	if err := os.Remove(w.configPath); err != nil {
		t.Fatal(err)
	}
	before := w.g.Counts()[hook.Key{Slot: Slot, Event: EventReadFailed}]
	w.manualReload()
	if w.g.Counts()[hook.Key{Slot: Slot, Event: EventReadFailed}] != before {
		t.Fatal("empty queue ran another scan")
	}
}

func TestManagementCatchUpMissingDirectoriesAndStoppedWaiter(t *testing.T) {
	w := managementWatcher(t)
	if err := os.Remove(w.accountsDir); err != nil {
		t.Fatal(err)
	}
	reply := make(chan reloadReply, 1)
	w.requests.waiting = []chan reloadReply{reply}
	w.manualReload()
	r := <-reply
	if len(r.result.WatchErrors) != 1 || len(r.result.Results) != 2 {
		t.Fatal(r)
	}
	if r.result.WatchErrors[0] != "accounts" {
		t.Fatal("watch error path exposed", r.result.WatchErrors)
	}
	for _, source := range r.result.Results {
		if source.Source != filepath.Base(source.Source) {
			t.Fatal(source)
		}
		if source.Result != "failed" || source.Reason != nil {
			t.Fatal(source)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	ch := make(chan error, 1)
	go func() { _, err := w.Reload(ctx); ch <- err }()
	select {
	case <-w.requests.wake:
	case <-ctx.Done():
		t.Fatal("reload did not queue")
	}
	w.stopped.Store(true)
	close(w.stop)
	if err := <-ch; !errors.Is(err, ErrReloadUnavailable) {
		t.Fatal(err)
	}
	if _, err := w.Reload(t.Context()); !errors.Is(err, ErrReloadUnavailable) {
		t.Fatal("stopped watcher queued work")
	}
}

func TestCanceledReloadStillParticipatesAndReasonIsAFixedPhrase(t *testing.T) {
	w := managementWatcher(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := w.Reload(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(w.requests.waiting) != 1 || cap(w.requests.waiting[0]) != 1 {
		t.Fatal("departed request did not retain bounded reply")
	}
	w.manualReload()
	w.report = map[string]SourceResult{}
	w.invalid("config", errors.New(strings.Repeat("字", 600)), false)
	if got := *w.report["config"].Reason; got != config.ReasonFallback {
		t.Fatalf("reason %q, want the fixed phrase", got)
	}
}

func TestReloadChangedDataDirAlwaysRequiresRestart(t *testing.T) {
	w := managementWatcher(t)
	for _, value := range []string{`"/a-missing-directory-for-reload"`, `""`, `null`, `[]`, `42`, `"~someone"`} {
		putManagementFile(t, w.configPath, "listen: 127.0.0.1:0\ndata_dir: "+value+"\n")
		reply := make(chan reloadReply, 1)
		w.requests.waiting = []chan reloadReply{reply}
		w.manualReload()
		r := <-reply
		if len(r.result.Results) != 1 {
			t.Fatal(r)
		}
		got := r.result.Results[0]
		if got.Source != "config.yaml" || got.Result != "invalid" || got.Reason == nil || *got.Reason != "listen, data_dir and admin changes require a restart" {
			t.Fatalf("%s: %+v", value, got)
		}
	}
}

func adminConfig(dir, proxies string) string {
	return "listen: \"127.0.0.1:0\"\ndata_dir: \"" + dir + "\"\nadmin:\n  secret_env: WATCHER_TEST_ADMIN_KEY\n" + proxies
}

func loadedAdmin(t *testing.T, w *Watcher, proxies string) *config.Admin {
	t.Helper()
	putManagementFile(t, w.configPath, adminConfig(w.dataDir, proxies))
	cfg, err := config.LoadForReload(w.configPath, w.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Admin
}

func reloadOutcome(t *testing.T, w *Watcher, proxies string) (refused, reachedEngine bool) {
	t.Helper()
	putManagementFile(t, w.configPath, adminConfig(w.dataDir, proxies))
	defer func() {
		if recover() != nil {
			refused, reachedEngine = false, true
		}
	}()
	reply := make(chan reloadReply, 1)
	w.requests.waiting = []chan reloadReply{reply}
	w.manualReload()
	r := <-reply
	got := r.result.Results[0]
	return got.Result == "invalid" && got.Reason != nil && *got.Reason == "listen, data_dir and admin changes require a restart", false
}

func TestReloadAdminProxyStateChangesRequireRestartButSameValuesPass(t *testing.T) {
	const list = "  trusted_proxies: [\"10.0.0.0/8\"]\n"
	for name, tc := range map[string]struct{ running, next string }{
		"omitted to empty": {"", "  trusted_proxies: []\n"},
		"empty to omitted": {"  trusted_proxies: []\n", ""},
		"omitted to list":  {"", list},
		"list to omitted":  {list, ""},
		"empty to list":    {"  trusted_proxies: []\n", list},
		"list content":     {list, "  trusted_proxies: [\"10.0.0.0/16\"]\n"},
		"list order":       {"  trusted_proxies: [\"10.0.0.0/8\", \"192.0.2.1\"]\n", "  trusted_proxies: [\"192.0.2.1\", \"10.0.0.0/8\"]\n"},
		"remote flag":      {"", "  allow_remote: true\n"},
		"list grows":       {list, "  trusted_proxies: [\"10.0.0.0/8\", \"172.16.0.0/12\"]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := managementWatcher(t)
			w.listen = "127.0.0.1:0"
			w.admin = loadedAdmin(t, w, tc.running)
			if refused, reached := reloadOutcome(t, w, tc.next); !refused || reached {
				t.Fatalf("refused=%t reachedEngine=%t", refused, reached)
			}
		})
	}
	for name, same := range map[string]string{"omitted": "", "empty": "  trusted_proxies: []\n", "list": list} {
		t.Run("same "+name, func(t *testing.T) {
			w := managementWatcher(t)
			w.listen = "127.0.0.1:0"
			w.admin = loadedAdmin(t, w, same)
			if refused, reached := reloadOutcome(t, w, same+"\n"); refused || !reached {
				t.Fatalf("an identical admin section was refused: refused=%t reachedEngine=%t", refused, reached)
			}
		})
	}
}
