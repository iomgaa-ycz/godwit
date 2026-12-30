package watcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	replaceCheckDelay        = 50 * time.Millisecond
	configReloadDebounce     = 150 * time.Millisecond
	authRemoveDebounceWindow = time.Second

	removeRetries    = 3
	removeRetryDelay = 25 * time.Millisecond
)

const Slot = "watcher"

const (
	EventConfigRefused = "config_refused"

	EventAccountRefused = "account_refused"

	EventReadFailed = "read_failed"

	EventWatchError = "watch_error"

	EventWatchLost = "watch_lost"
)

type Params struct {
	ConfigPath string

	ConfigHash string

	Listen, DataDir string
	Admin           *config.Admin

	AccountHashes map[string]string

	ShutdownWait time.Duration
	Events       ledgerapi.EventConfig
	Engine       *engine.Engine
	Guard        *hook.Guard
	Log          *slog.Logger
	Reloaded     func()
}

type Watcher struct {
	engine   *engine.Engine
	g        *hook.Guard
	log      *slog.Logger
	fsw      *fsnotify.Watcher
	reloaded func()

	reloadCtx context.Context //nolint:containedctx

	configPath, accountsDir string
	dirs                    []string
	listen, dataDir         string
	admin                   *config.Admin
	requests                reloadQueue
	report                  map[string]SourceResult
	stop                    chan struct{}
	ready                   chan struct{}

	stopped  atomic.Bool
	stopOnce sync.Once
	done     chan struct{}

	reloading atomic.Bool

	shutdownWait atomic.Int64
	events       atomic.Pointer[ledgerapi.EventConfig]

	debounce *time.Timer

	configHash    string
	accountHashes map[string]string
	hashesMu      sync.RWMutex

	configRefused bool
	refused       map[string]struct{}

	lastRemoved map[string]time.Time
}

func Start(ctx context.Context, p Params) (*Watcher, error) {
	if p.Events.Validate() != nil {
		return nil, errors.New("watcher: the events configuration is not valid")
	}
	cfgPath, err := filepath.Abs(p.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("watcher: resolve the configuration file path: %w", err)
	}
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("watcher: %w", err)
	}
	accountsDir := filepath.Join(p.DataDir, config.AccountsDir)
	for _, dir := range []string{filepath.Dir(cfgPath), accountsDir} {
		if err := fsw.Add(dir); err != nil {
			return nil, errors.Join(fmt.Errorf("watcher: watch %s: %w", dir, err), fsw.Close())
		}
	}
	w := &Watcher{
		engine: p.Engine, g: p.Guard, log: p.Log, fsw: fsw, reloaded: p.Reloaded,
		reloadCtx:  context.WithoutCancel(ctx),
		configPath: normalizeAuthPath(cfgPath), accountsDir: normalizeAuthPath(accountsDir),
		dirs:   []string{normalizeAuthPath(filepath.Dir(cfgPath)), normalizeAuthPath(accountsDir)},
		listen: p.Listen, dataDir: p.DataDir, admin: p.Admin,
		requests: reloadQueue{wake: make(chan struct{}, 1)}, stop: make(chan struct{}),
		done:       make(chan struct{}),
		ready:      make(chan struct{}),
		debounce:   time.NewTimer(configReloadDebounce),
		configHash: p.ConfigHash, accountHashes: maps.Clone(p.AccountHashes),
		refused: map[string]struct{}{}, lastRemoved: map[string]time.Time{},
	}
	if w.accountHashes == nil {
		w.accountHashes = map[string]string{}
	}
	w.debounce.Stop()
	w.shutdownWait.Store(int64(p.ShutdownWait))
	w.publishEvents(p.Events)
	go w.loop()
	select {
	case <-w.ready:
	case <-ctx.Done():
	}
	return w, nil
}

func (w *Watcher) ShutdownWait() time.Duration { return time.Duration(w.shutdownWait.Load()) }

func (w *Watcher) Events() ledgerapi.EventConfig { return *w.events.Load() }

func (w *Watcher) publishEvents(c ledgerapi.EventConfig) { w.events.Store(&c) }

func (w *Watcher) StopWithin(ctx context.Context) error {
	w.stopOnce.Do(func() {
		w.stopped.Store(true)
		if w.stop != nil {
			close(w.stop)
		}
		if err := w.fsw.Close(); err != nil {
			w.fail(EventWatchError, "could not close the file watcher", err)
		}
	})
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
	}
	if w.reloading.Load() {
		return fmt.Errorf("watcher: a Reload is still running: %w", ctx.Err())
	}
	return nil
}

func (w *Watcher) loop() {
	defer close(w.done)
	defer w.debounce.Stop()
	w.catchUp()
	close(w.ready)
	for {
		select {
		case ev, ok := <-w.fsw.Events:
			if !ok {
				return
			}
			w.handle(ev)
		case err, ok := <-w.fsw.Errors:
			if !ok {
				return
			}
			w.fail(EventWatchError, "file watcher error", err)

			if errors.Is(err, fsnotify.ErrEventOverflow) {
				w.catchUp()
			}
		case <-w.requests.wake:
			w.manualReload()
		case <-w.debounce.C:
			w.reloadConfig(false)
		}
	}
}

func (w *Watcher) fail(event, msg string, err error, attrs ...any) {
	w.refuse(event, msg, append(attrs, "err", err)...)
}

func (w *Watcher) refuse(event, msg string, attrs ...any) {
	w.log.Error(msg, attrs...)
	w.g.Count(hook.Key{Slot: Slot, Event: event})
}

func (w *Watcher) reload(c engine.Change) (ran bool, err error) {
	w.reloading.Store(true)
	defer w.reloading.Store(false)
	if w.stopped.Load() {
		return false, nil
	}
	if err := w.engine.Reload(w.reloadCtx, c); err != nil {
		return true, err //nolint:wrapcheck
	}
	if w.reloaded != nil {
		w.reloaded()
	}
	return true, nil
}

func (w *Watcher) handle(ev fsnotify.Event) {
	if w.stopped.Load() {
		return
	}
	name := normalizeAuthPath(ev.Name)

	if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 && slices.Contains(w.dirs, name) {
		w.fail(EventWatchLost, "a watched directory was removed or renamed; watching it again",
			errors.New("the directory is gone or has another name"), "dir", ev.Name)
		if err := w.fsw.Add(ev.Name); err != nil {
			w.fail(EventWatchError, "could not watch the directory again; changes in it are not seen until Godwit restarts", err, "dir", ev.Name)
			return
		}
		w.catchUp()
		return
	}

	if name == w.configPath && ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0 {
		w.debounce.Reset(configReloadDebounce)
		return
	}

	id, ok := config.AccountID(filepath.Base(ev.Name))
	if !ok || filepath.Dir(name) != w.accountsDir || ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
		return
	}
	if ev.Op&(fsnotify.Remove|fsnotify.Rename) == 0 {

		delete(w.lastRemoved, id)
		w.putAccount(id, false)
		return
	}

	if w.shouldDebounceRemove(id, time.Now()) {
		w.log.Debug("debouncing remove event", "file", ev.Name)
		return
	}

	time.Sleep(replaceCheckDelay)
	_, statErr := os.Stat(ev.Name)
	if _, known := w.accountHashes[id]; statErr != nil && known {
		for range removeRetries {
			time.Sleep(removeRetryDelay)
			if _, statErr = os.Stat(ev.Name); statErr == nil {
				break
			}
		}
	}
	if statErr == nil {
		delete(w.lastRemoved, id)
		w.putAccount(id, false)
		return
	}
	w.removeAccount(id, false)
}

func (w *Watcher) shouldDebounceRemove(id string, now time.Time) bool {
	if last, ok := w.lastRemoved[id]; ok && now.Sub(last) < authRemoveDebounceWindow {
		return true
	}
	w.lastRemoved[id] = now
	if len(w.lastRemoved) > 128 {
		cutoff := now.Add(-2 * authRemoveDebounceWindow)
		maps.DeleteFunc(w.lastRemoved, func(_ string, t time.Time) bool { return t.Before(cutoff) })
	}
	return false
}

func normalizeAuthPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if runtime.GOOS == "windows" {
		cleaned = strings.TrimPrefix(cleaned, `\\?\`)
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

func (w *Watcher) catchUp() {
	w.reloadConfig(false)
	entries, err := os.ReadDir(w.accountsDir)
	if err != nil {
		w.note(w.accountsDir, "failed", nil)
		w.fail(EventReadFailed, "could not read the accounts directory", err, "dir", w.accountsDir)
		return
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if id, ok := config.AccountID(e.Name()); ok {
			seen[id] = true
			w.putAccount(id, false)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(w.accountHashes)) {
		if !seen[id] {
			w.removeAccount(id, false)
		}
	}
}

func (w *Watcher) reloadConfig(retry bool) (loaded bool) {
	if w.stopped.Load() {
		return false
	}
	path := w.configPath
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		w.note(path, "failed", nil)
		w.fail(EventReadFailed, "could not read the configuration file", err, "file", path)
		return false
	}
	if len(data) == 0 {
		w.note(path, "skipped", nil)
		w.log.Info("ignoring an empty configuration file; an editor may be writing it", "file", path)
		return false
	}
	cfg, err := config.LoadForReload(path, w.dataDir)
	if err != nil {
		w.configLoadFailed(path, err, retry)
		return false
	}
	if cfg.SourceHash == w.configHash {
		w.configRefused = false
		w.log.Debug("configuration file unchanged (hash match), skipping reload", "file", path)
		return false
	}

	if cfg.Listen != w.listen || cfg.DataDir != w.dataDir || !config.SameAdmin(cfg.Admin, w.admin) {
		reason := "listen, data_dir and admin changes require a restart"
		w.note(path, "invalid", &reason)
		w.configRefused = false
		if !retry {
			w.fail(EventConfigRefused, "configuration file refused; the configuration in force stays",
				errors.New("listen and data_dir cannot be changed while Godwit runs; admin changes also require a restart"),
				"file", path, "listen_in_use", w.listen, "data_dir_in_use", w.dataDir)
		}
		return false
	}
	ran, err := w.reload(engine.ReplaceConfig(cfg.Plugins, cfg.Options))
	if !ran {
		return false
	}
	if err != nil {
		result, reason := "refused", (*string)(nil)
		if conflict := (*engine.ConflictError)(nil); errors.As(err, &conflict) {
			result, reason = "invalid", &conflict.Reason
		}
		w.note(path, result, reason)
		w.configRefused = true
		w.refusedByReload(EventConfigRefused, "configuration file refused; the configuration in force stays", err, retry, "file", path)
		return false
	}
	w.note(path, "applied", nil)
	w.configHash, w.configRefused = cfg.SourceHash, false
	w.shutdownWait.Store(int64(cfg.ShutdownWait))
	w.publishEvents(cfg.Events)
	if !retry {
		w.settle()
	}
	return true
}

const configRefusedMsg = "configuration file refused; the configuration in force stays"

func (w *Watcher) configLoadFailed(path string, err error, retry bool) {
	w.configRefused = false
	if errors.Is(err, config.ErrRestartRequired) {
		reason := config.ErrRestartRequired.Error()
		w.note(path, "invalid", &reason)
		if !retry {
			w.fail(EventConfigRefused, configRefusedMsg, err, "file", path)
		}
		return
	}
	reason := w.invalid(path, err, false)
	switch {
	case retry:
	case config.IsReadFailure(err):
		w.fail(EventConfigRefused, configRefusedMsg, err, "file", path)
	default:
		w.refuse(EventConfigRefused, configRefusedMsg, "file", path, "reason", reason)
	}
}

func (w *Watcher) putAccount(id string, retry bool) (loaded bool) {
	if w.stopped.Load() {
		return false
	}
	path := config.AccountPath(w.dataDir, id)
	a, hash, err := config.ReadAccount(path)
	var pathErr *fs.PathError
	switch {
	case errors.Is(err, config.ErrEmptyAccountFile):
		w.note(path, "skipped", nil)
		w.log.Info("ignoring an empty account file; an editor may be writing it", "file", path)
		return false
	case errors.Is(err, config.ErrNotAccountFile):
		w.log.Debug("ignoring an entry that is not an account file", "file", path, "err", err)
		return false
	case err != nil:
		reason := w.invalid(path, err, true)

		delete(w.refused, id)
		switch ioFailure := errors.As(err, &pathErr); {
		case retry && ioFailure:
			w.log.Debug("account file not usable on a retry", "file", path, "err", err)
		case retry:
			w.log.Debug("account file not usable on a retry", "file", path, "reason", reason)
		case ioFailure:
			w.fail(EventReadFailed, "could not read an account file; the version in force stays", err, "file", path)
		default:
			w.refuse(EventAccountRefused, "account file refused; the version in force stays", "file", path, "reason", reason)
		}
		return false
	}
	if prev, known := w.accountHashes[id]; known && prev == hash {
		delete(w.refused, id)
		w.log.Debug("account file unchanged (hash match), skipping reload", "file", path)
		return false
	}
	ran, err := w.reload(engine.PutAccount(a))
	if !ran {
		return false
	}
	if err != nil {
		w.note(path, "refused", nil)
		w.refused[id] = struct{}{}
		w.refusedByReload(EventAccountRefused, "account file refused; the version in force stays", err, retry, "file", path)
		return false
	}
	w.note(path, "applied", nil)
	w.hashesMu.Lock()
	w.accountHashes[id] = hash
	w.hashesMu.Unlock()
	delete(w.refused, id)
	if !retry {
		w.settle()
	}
	return true
}

func (w *Watcher) removeAccount(id string, retry bool) (loaded bool) {
	if _, known := w.accountHashes[id]; !known {
		delete(w.refused, id)
		w.log.Debug("ignoring the removal of an unknown account file", "id", id)
		return false
	}
	path := config.AccountPath(w.dataDir, id)
	ran, err := w.reload(engine.RemoveAccount(id))
	if !ran {
		return false
	}
	if err != nil {
		w.note(path, "refused", nil)
		w.refused[id] = struct{}{}
		w.refusedByReload(EventAccountRefused, "removal of an account refused; the account stays in force", err, retry, "file", path)
		return false
	}
	w.note(path, "applied", nil)
	w.hashesMu.Lock()
	delete(w.accountHashes, id)
	w.hashesMu.Unlock()
	delete(w.refused, id)
	if len(w.accountHashes) == 0 {
		w.log.Warn("no accounts loaded", "dir", w.accountsDir)
	}
	if !retry {
		w.settle()
	}
	return true
}

func (w *Watcher) refusedByReload(event, msg string, err error, retry bool, attrs ...any) {
	if retry {
		w.log.Warn("still refused; the configuration in force stays", append(attrs, "err", err)...)
		return
	}
	w.fail(event, msg, err, attrs...)
}

func (w *Watcher) settle() {
	for progress := true; progress && !w.stopped.Load(); {
		progress = false
		if w.configRefused && w.reloadConfig(true) {
			progress = true
		}
		for _, id := range slices.Sorted(maps.Keys(w.refused)) {
			if w.retryAccount(id) {
				progress = true
			}
		}
	}
}

func (w *Watcher) retryAccount(id string) bool {
	if _, err := os.Stat(config.AccountPath(w.dataDir, id)); errors.Is(err, fs.ErrNotExist) {
		return w.removeAccount(id, true)
	}
	return w.putAccount(id, true)
}
