package watcher

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const evProbeID = "events-probe"

type evGate struct{ entered, release chan struct{} }

var (
	evProbeApplies atomic.Int64
	evProbeGate    atomic.Pointer[evGate]
)

func init() {
	contract.Register(contract.Manifest{ID: evProbeID, Slots: []string{}, Apply: func(contract.Ctx) error {
		evProbeApplies.Add(1)
		if g := evProbeGate.Load(); g != nil {
			g.entered <- struct{}{}
			<-g.release
		}
		return nil
	}})
}

const (
	evCore    = "  - id: openai-chat\n  - id: chat\n  - id: static-keys\n    config:\n      keys:\n        - id: test\n          key: fake-events-caller\n"
	evAdapter = "  - id: openai-compat\n"
	evProbe   = "  - id: " + evProbeID + "\n    config: {k: 1}\n"
	evAccount = `{"adapter":"openai-compat","models":["m"],"credential":"fake-events-account-key","settings":{"base_url":"https://api.example.com/v1"}}`
	evText1   = "events:\n  merge_gap: 7m\n"
	evText2   = "events:\n  merge_gap: 9m\n  running: false\n"
)

func evSet(mod func(*ledgerapi.EventConfig)) ledgerapi.EventConfig {
	c := ledgerapi.DefaultEventConfig()
	mod(&c)
	return c
}

var (
	evE1 = evSet(func(c *ledgerapi.EventConfig) { c.MergeGap = 7 * time.Minute })
	evE2 = evSet(func(c *ledgerapi.EventConfig) { c.MergeGap, c.InFlight = 9*time.Minute, false })
	evE3 = evSet(func(c *ledgerapi.EventConfig) { c.MergeGap, c.SlowFirstToken.Enabled = 11*time.Minute, false })
)

func evBody(w *Watcher, top, events string, plugins ...string) string {
	return "listen: 127.0.0.1:0\ndata_dir: " + w.dataDir + "\nallow_memory_only_state: true\n" + top + events + "plugins:\n" + evCore + strings.Join(plugins, "")
}

func eventsWatcher(t *testing.T, accounts ...string) *Watcher {
	t.Helper()
	w := managementWatcher(t)
	putManagementFile(t, w.configPath, evBody(w, "", "", evAdapter))
	cfg, err := config.Load(w.configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range accounts {
		putManagementFile(t, filepath.Join(w.accountsDir, id+".json"), evAccount)
	}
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
	w.publishEvents(evE1)
	return w
}

func evScan(t *testing.T, w *Watcher) []SourceResult {
	t.Helper()
	reply := make(chan reloadReply, 1)
	w.requests.waiting = []chan reloadReply{reply}
	w.manualReload()
	r := <-reply
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.result.Results
}

func TestStartRejectsInvalidEvents(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events ledgerapi.EventConfig
		ok     bool
	}{
		{"zero", ledgerapi.EventConfig{}, false},
		{"threshold_only", ledgerapi.EventConfig{SlowFirstToken: ledgerapi.SlowFirstTokenConfig{Enabled: true, Threshold: time.Second}}, false},
		{"negative_gap", func() ledgerapi.EventConfig { c := ledgerapi.DefaultEventConfig(); c.MergeGap = -7777777; return c }(), false},
		{"valid", evE2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "accounts"), 0o750); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "config.yaml")
			putManagementFile(t, path, "listen: 127.0.0.1:0\ndata_dir: "+dir+"\nallow_memory_only_state: true\n"+evText2+"plugins:\n"+evCore+evAdapter)
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			log := slog.New(slog.DiscardHandler)
			w, err := Start(t.Context(), Params{ConfigPath: path, ConfigHash: cfg.SourceHash, Listen: cfg.Listen, DataDir: dir, Events: tc.events, Guard: hook.NewGuard(log), Log: log})
			if !tc.ok {
				if err == nil {
					t.Error(w.StopWithin(context.Background()))
					t.Fatal("Start accepted an invalid events configuration")
				}
				if err.Error() != "watcher: the events configuration is not valid" {
					t.Fatalf("Start refused with %q", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := w.StopWithin(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			if got := w.Events(); got != tc.events {
				t.Fatalf("events %+v, want %+v", got, tc.events)
			}
		})
	}
}

func TestEventsNeverTears(t *testing.T) {
	a := ledgerapi.DefaultEventConfig()
	b := ledgerapi.EventConfig{
		SlowFirstToken: ledgerapi.SlowFirstTokenConfig{Enabled: false, Threshold: 2 * time.Minute},
		MergeGap:       time.Second, InFlight: false,
		Budget: ledgerapi.EventBudget{Records: 1, Fragments: 2, Associations: 3, Summaries: 4, Inflight: 5, DetailItems: 6, Edges: 7, Hits: 8, Groups: 9, OutputBytes: 10},
	}
	w := managementWatcher(t)
	w.publishEvents(a)
	var stop atomic.Bool
	var reads atomic.Int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			<-start
			for !stop.Load() {
				if got := w.Events(); got != a && got != b {
					t.Errorf("a torn read: %+v", got)
					return
				}
				reads.Add(1)
			}
		})
	}
	close(start)
	writes := 0
	for i := 0; i < 20000 || (reads.Load() == 0 && !t.Failed()); i++ {
		if i%2 == 0 {
			w.publishEvents(b)
		} else {
			w.publishEvents(a)
		}
		writes++
	}
	stop.Store(true)
	wg.Wait()
	if writes < 20000 || reads.Load() == 0 {
		t.Fatalf("%d writes and %d reads", writes, reads.Load())
	}
}

func TestEventsReturnsACopy(t *testing.T) {
	w := managementWatcher(t)
	c := evE1
	w.publishEvents(c)
	c.MergeGap, c.Budget.Records = time.Hour, 1
	got := w.Events()
	got.InFlight, got.Budget.Groups = false, 1
	if again := w.Events(); again != evE1 {
		t.Fatalf("the snapshot shares memory with its callers: %+v", again)
	}
}

func TestPublishEventsHasTwoCallSites(t *testing.T) {
	raw, err := os.ReadFile("watcher.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if n := strings.Count(src, "publishEvents("); n != 3 {
		t.Fatalf("publishEvents( appears %d times, want a definition and two calls", n)
	}
	if n := strings.Count(src, "func (w *Watcher) publishEvents("); n != 1 {
		t.Fatalf("%d definitions", n)
	}
	if n := strings.Count(src, "w.publishEvents("); n != 2 {
		t.Fatalf("%d calls", n)
	}
}

func evKept(t *testing.T, w *Watcher, hash string, want ledgerapi.EventConfig) {
	t.Helper()
	if w.Events() != want || w.configHash != hash || w.ShutdownWait() != 0 {
		t.Fatalf("a reload that did not succeed changed the state: %+v %q %v", w.Events(), w.configHash, w.ShutdownWait())
	}
}

func TestEventsKeptWhenAReloadDoesNotSucceed(t *testing.T) {
	setup := func(t *testing.T) (*Watcher, string) {
		w := eventsWatcher(t)
		return w, w.configHash
	}
	t.Run("missing_file", func(t *testing.T) {
		w, hash := setup(t)
		if err := os.Remove(w.configPath); err != nil {
			t.Fatal(err)
		}
		if w.reloadConfig(false) {
			t.Fatal("a missing file reloaded")
		}
		evKept(t, w, hash, evE1)
	})
	t.Run("empty_file", func(t *testing.T) {
		w, hash := setup(t)
		putManagementFile(t, w.configPath, "")
		if w.reloadConfig(false) {
			t.Fatal("an empty file reloaded")
		}
		evKept(t, w, hash, evE1)
	})
	t.Run("invalid_events", func(t *testing.T) {
		for _, tc := range []struct{ name, top, events, reason string }{
			{"unknown_key", "", evText2 + "  ZQX7: 1\n", "events is invalid (line 7)"},
			{"key_anchor", "", "&k events: {}\n", "events is invalid (line 4)"},
			{"merge_source", "<<: {!ZQX7 events: {}}\n", "", "events is invalid (line 4)"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w, hash := setup(t)
				putManagementFile(t, w.configPath, evBody(w, tc.top, tc.events, evAdapter))
				w.report = map[string]SourceResult{}
				if w.reloadConfig(false) {
					t.Fatal("an invalid events section reloaded")
				}
				got := w.report[w.configPath]
				if got.Result != "invalid" || got.Reason == nil || *got.Reason != tc.reason {
					t.Fatalf("result %+v", got)
				}
				evKept(t, w, hash, evE1)
			})
		}
	})
	t.Run("data_dir_change", func(t *testing.T) {
		w, hash := setup(t)
		putManagementFile(t, w.configPath, strings.Replace(evBody(w, "", evText2, evAdapter), "data_dir: "+w.dataDir, "data_dir: "+filepath.Join(w.dataDir, "elsewhere"), 1))
		w.report = map[string]SourceResult{}
		if w.reloadConfig(false) {
			t.Fatal("a data_dir change reloaded")
		}
		if got := w.report[w.configPath]; got.Result != "invalid" || got.Reason == nil || *got.Reason != config.ErrRestartRequired.Error() {
			t.Fatalf("result %+v", got)
		}
		evKept(t, w, hash, evE1)
	})
	t.Run("unchanged_file", func(t *testing.T) {
		w, hash := setup(t)
		w.publishEvents(evE3)
		if w.reloadConfig(false) {
			t.Fatal("an unchanged file reloaded")
		}
		evKept(t, w, hash, evE3)
	})
	t.Run("listen_change", func(t *testing.T) {
		w, hash := setup(t)
		putManagementFile(t, w.configPath, strings.Replace(evBody(w, "", evText2, evAdapter), "127.0.0.1:0", "127.0.0.1:1", 1))
		w.report = map[string]SourceResult{}
		if w.reloadConfig(false) {
			t.Fatal("a listen change reloaded")
		}
		if got := w.report[w.configPath]; got.Result != "invalid" || got.Reason == nil || *got.Reason != config.ErrRestartRequired.Error() {
			t.Fatalf("result %+v", got)
		}
		evKept(t, w, hash, evE1)
	})
	t.Run("stopped_watcher", func(t *testing.T) {
		w, hash := setup(t)
		putManagementFile(t, w.configPath, evBody(w, "", evText2, evAdapter))
		w.stopped.Store(true)
		if w.reloadConfig(false) {
			t.Fatal("a stopped watcher reloaded")
		}
		evKept(t, w, hash, evE1)
	})
	t.Run("unregistered_plugin", func(t *testing.T) {
		w, hash := setup(t)
		putManagementFile(t, w.configPath, evBody(w, "", evText2, evAdapter, "  - id: no-such-plugin\n"))
		for _, retry := range []bool{false, true} {
			w.report = map[string]SourceResult{}
			if w.reloadConfig(retry) {
				t.Fatal("an unregistered plugin reloaded")
			}
			if got, ok := w.report[w.configPath]; !ok || got.Result != "refused" || got.Reason != nil {
				t.Fatalf("result %+v", got)
			}
			evKept(t, w, hash, evE1)
		}
	})
	t.Run("S", func(t *testing.T) {
		w, hash := setup(t)
		putManagementFile(t, w.configPath, evBody(w, "", evText2, evAdapter))
		if !w.reloadConfig(false) {
			t.Fatal("a valid change did not reload")
		}
		if w.Events() != evE2 || w.configHash == hash {
			t.Fatalf("events %+v, hash kept %v", w.Events(), w.configHash == hash)
		}
	})
}

func TestEventsFollowARetrySuccess(t *testing.T) {
	w := eventsWatcher(t, "a", "b")
	putManagementFile(t, w.configPath, evBody(w, "", evText2))
	got := evScan(t, w)
	if len(got) != 1 || got[0].Source != "config.yaml" || got[0].Result != "refused" || got[0].Reason != nil {
		t.Fatalf("the first scan: %+v", got)
	}
	if w.Events() != evE1 {
		t.Fatalf("a refused reload changed the events: %+v", w.Events())
	}
	for _, id := range []string{"a", "b"} {
		if err := os.Remove(filepath.Join(w.accountsDir, id+".json")); err != nil {
			t.Fatal(err)
		}
	}
	got = evScan(t, w)
	if len(got) != 3 {
		t.Fatalf("the second scan: %+v", got)
	}
	for i, source := range []string{"a.json", "b.json", "config.yaml"} {
		if got[i].Source != source || got[i].Result != "applied" {
			t.Fatalf("the second scan: %+v", got)
		}
	}
	if w.Events() != evE2 {
		t.Fatalf("a retry that succeeded left the events at %+v", w.Events())
	}
}

func evNewBody(w *Watcher) string {
	return evBody(w, "shutdown_wait: 20m\n", evText2, evAdapter, evProbe)
}

func TestStopBeforeAReloadKeepsTheEvents(t *testing.T) {
	w := eventsWatcher(t)
	putManagementFile(t, w.configPath, evNewBody(w))
	hash, before := w.configHash, evProbeApplies.Load()
	w.stopped.Store(true)
	if w.reloadConfig(false) {
		t.Fatal("a stopped watcher reloaded")
	}
	if w.Events() != evE1 || w.ShutdownWait() != 0 || w.configHash != hash || evProbeApplies.Load() != before {
		t.Fatal("a reload that never ran changed the state")
	}
}

func TestAnInFlightReloadStillPublishesAfterStop(t *testing.T) {
	w := eventsWatcher(t)
	putManagementFile(t, w.configPath, evNewBody(w))
	hash, before := w.configHash, evProbeApplies.Load()
	gate := &evGate{entered: make(chan struct{}, 1), release: make(chan struct{})}
	evProbeGate.Store(gate)
	t.Cleanup(func() { evProbeGate.Store(nil) })
	release := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(release)
	done := make(chan bool, 1)
	go func() { done <- w.reloadConfig(false) }()
	<-gate.entered
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := w.StopWithin(ctx); err == nil || !strings.Contains(err.Error(), "a Reload is still running") {
		t.Fatalf("StopWithin: %v", err)
	}
	if !w.stopped.Load() {
		t.Fatal("the watcher is not stopped")
	}
	release()
	if !<-done {
		t.Fatal("the reload that had begun did not complete")
	}
	if w.Events() != evE2 || w.ShutdownWait() != 20*time.Minute || w.configHash == hash || evProbeApplies.Load() != before+1 {
		t.Fatalf("events %+v, wait %v, applies %d", w.Events(), w.ShutdownWait(), evProbeApplies.Load()-before)
	}
}

type evDeadline struct {
	context.Context
	done chan struct{}
}

func (c evDeadline) Done() <-chan struct{} { return c.done }

func (c evDeadline) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestARequesterThatLeftDoesNotUndoTheReload(t *testing.T) {
	for _, tracked := range []bool{true, false} {
		name := map[bool]string{true: "tracked", false: "untracked_control"}[tracked]
		t.Run(name, func(t *testing.T) {
			w := eventsWatcher(t)
			putManagementFile(t, w.configPath, evNewBody(w))
			gate := &evGate{entered: make(chan struct{}, 1), release: make(chan struct{})}
			evProbeGate.Store(gate)
			t.Cleanup(func() { evProbeGate.Store(nil) })
			release := sync.OnceFunc(func() { close(gate.release) })
			t.Cleanup(release)
			ctx := evDeadline{Context: t.Context(), done: make(chan struct{})}
			errc := make(chan error, 1)
			go func() {
				call := w.Reload
				if tracked {
					call = w.ReloadRequested
				}
				_, err := call(ctx)
				errc <- err
			}()
			for {
				w.requests.mu.Lock()
				n := len(w.requests.waiting)
				w.requests.mu.Unlock()
				if n == 1 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				w.manualReload()
			}()
			<-gate.entered
			close(ctx.done)
			if err := <-errc; !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("the requester left with %v", err)
			}
			release()
			<-finished
			if w.Events() != evE2 {
				t.Fatalf("a requester that left undid the reload: %+v", w.Events())
			}
			last, ok := w.LastReload()
			if ok != tracked {
				t.Fatalf("LastReload ok = %v, want %v", ok, tracked)
			}
			if tracked {
				found := false
				for _, r := range last.Result.Results {
					found = found || r.Source == "config.yaml" && r.Result == "applied"
				}
				if !found {
					t.Fatalf("last reload %+v", last.Result)
				}
			}
		})
	}
}
