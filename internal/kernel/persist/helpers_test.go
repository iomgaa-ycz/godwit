package persist_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const storeID = "fake-store"

var errDisk = errors.New("disk full")

const (
	outcomeErr   = "error"
	outcomePanic = "panic"

	outcomeBlock = "block"
)

type fakeStore struct {
	state   contract.State
	loadErr error
	script  []string

	gate chan struct{}

	openOnce sync.Once

	mu         sync.Mutex
	loads      int
	saves      int
	running    int
	maxRunning int
	saved      []contract.State

	disposed       bool
	disposedAtSave []bool
}

func newFakeStore(script ...string) *fakeStore {
	return &fakeStore{script: script, gate: make(chan struct{})}
}

func (f *fakeStore) Load(context.Context) (contract.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	return f.state, f.loadErr
}

func (f *fakeStore) Save(_ context.Context, s contract.State) error {
	f.mu.Lock()
	n := f.saves
	f.saves++
	f.running++
	f.maxRunning = max(f.maxRunning, f.running)
	f.saved = append(f.saved, s)
	f.disposedAtSave = append(f.disposedAtSave, f.disposed)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()
	outcome := ""
	if n < len(f.script) {
		outcome = f.script[n]
	}
	switch outcome {
	case outcomeErr:
		return errDisk
	case outcomePanic:
		panic("fake store panics in Save")
	case outcomeBlock:
		<-f.gate
	}
	return nil
}

func (f *fakeStore) dispose() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disposed = true
}

func (f *fakeStore) openGate() { f.openOnce.Do(func() { close(f.gate) }) }

func (f *fakeStore) stats() (saves, maxRunning int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saves, f.maxRunning
}

func (f *fakeStore) firstSaved() contract.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saved[0]
}

func (f *fakeStore) wasDisposed() (now bool, atSave []bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.disposed, slices.Clone(f.disposedAtSave)
}

func (f *fakeStore) loadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loads
}

type logRec struct {
	level slog.Level
	msg   string
	keys  []string
	attrs map[string]any
}

type recorder struct {
	mu   sync.Mutex
	recs []logRec
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	lr := logRec{level: rec.Level, msg: rec.Message, attrs: map[string]any{}}
	rec.Attrs(func(a slog.Attr) bool {
		lr.add("", a)
		return true
	})
	r.mu.Lock()
	r.recs = append(r.recs, lr)
	r.mu.Unlock()
	return nil
}

func (lr *logRec) add(prefix string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			lr.add(prefix+a.Key+".", g)
		}
		return
	}
	lr.keys = append(lr.keys, prefix+a.Key)
	lr.attrs[prefix+a.Key] = v.Any()
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { panic("recorder: WithAttrs is not used") }
func (r *recorder) WithGroup(string) slog.Handler      { panic("recorder: WithGroup is not used") }

func (r *recorder) at(level slog.Level) []logRec {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []logRec
	for _, rec := range r.recs {
		if rec.level == level {
			out = append(out, rec)
		}
	}
	return out
}

func (r *recorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := ""
	for _, rec := range r.recs {
		s += fmt.Sprintf("%s %s %v\n", rec.level, rec.msg, rec.attrs)
	}
	return s
}

type world struct {
	rt    *pluginrt.Runtime
	g     *hook.Guard
	logs  *recorder
	acct  *account.Table
	saver *persist.Saver
}

func accts(n int) []account.Account {
	var as []account.Account
	for i := range n {
		as = append(as, account.Account{
			ID: fmt.Sprintf("a%d", i), Adapter: "fake-adapter", Models: []string{"m"},
			Credential: contract.NewCredential([]byte("sk-secret-do-not-print")),
		})
	}
	return as
}

func newWorld(t *testing.T, st contract.Store, as []account.Account) *world {
	t.Helper()
	var ms []contract.Manifest
	var entries []pluginrt.Entry
	if st != nil {
		ms = append(ms, contract.Manifest{ID: storeID, Slots: []string{"store"}, Apply: func(c contract.Ctx) error {
			if d, ok := st.(interface{ dispose() }); ok {
				c.OnDispose(d.dispose)
			}
			_, err := c.Registry().Store(st)
			return err //nolint:wrapcheck
		}})
		entries = append(entries, pluginrt.Entry{ID: storeID, Config: json.RawMessage(`{}`)})
	}
	return buildWorld(t, ms, entries, as)
}

func storeEntry(name string) pluginrt.Entry {
	return pluginrt.Entry{ID: storeID, Config: json.RawMessage(strconv.Quote(name))}
}

func newSwapWorld(t *testing.T, stores map[string]*fakeStore, first string, as []account.Account) *world {
	t.Helper()
	ms := []contract.Manifest{{ID: storeID, Slots: []string{"store"}, Apply: func(c contract.Ctx) error {
		var name string
		if err := json.Unmarshal(c.Config(), &name); err != nil {
			return err //nolint:wrapcheck
		}
		st := stores[name]
		c.OnDispose(st.dispose)
		_, err := c.Registry().Store(st)
		return err //nolint:wrapcheck
	}}}
	var entries []pluginrt.Entry
	if first != "" {
		entries = append(entries, storeEntry(first))
	}
	return buildWorld(t, ms, entries, as)
}

func buildWorld(t *testing.T, ms []contract.Manifest, entries []pluginrt.Entry, as []account.Account) *world {
	t.Helper()
	logs := &recorder{}
	log := slog.New(logs)
	g := hook.NewGuard(log)
	rt, err := pluginrt.New(ms, g, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	logs.mu.Lock()
	logs.recs = nil
	logs.mu.Unlock()
	acct, err := account.New(as)
	if err != nil {
		t.Fatal(err)
	}
	return &world{rt: rt, g: g, logs: logs, acct: acct, saver: persist.NewSaver(rt, acct, g, log)}
}

func (w *world) useStore(t *testing.T, name string) {
	t.Helper()
	if err := w.rt.Reconcile([]pluginrt.Entry{storeEntry(name)}); err != nil {
		t.Fatal(err)
	}
}

func (w *world) choose(t *testing.T, allowMemoryOnly bool) {
	t.Helper()
	set, release := w.rt.Acquire()
	defer release()
	c, err := persist.Select(set, allowMemoryOnly)
	if err != nil {
		t.Fatal(err)
	}
	w.saver.SetChoice(c)
}

func (w *world) prepareStore(t *testing.T, name string) (*pluginrt.Prepared, hook.Part[contract.Store]) {
	t.Helper()
	pr, err := w.rt.Prepare([]pluginrt.Entry{storeEntry(name)})
	if err != nil {
		t.Fatal(err)
	}
	part, ok := pr.Set().Store()
	if !ok {
		t.Fatal("the prepared set has no store part")
	}
	return pr, part
}

func (w *world) discard(t *testing.T, pr *pluginrt.Prepared) {
	t.Helper()
	if err := pr.Discard(); err != nil {
		t.Errorf("discard the prepared set: %v", err)
	}
}

func (w *world) stop(t *testing.T) {
	t.Helper()
	if err := w.rt.Stop(context.Background()); err != nil {
		t.Errorf("stop the runtime: %v", err)
	}
}

func (w *world) finish(t *testing.T, st *fakeStore) {
	t.Helper()
	if st != nil {
		st.openGate()
	}
	if err := w.saver.Final(); err != nil {
		t.Errorf("Final at the end of the test: %v", err)
	}
}

func (w *world) rateLimit(t *testing.T, id string) {
	t.Helper()
	f := &contract.Failure{Category: contract.Transient, Pushback: true, RetryAfter: time.Hour}
	if err := w.acct.Fail(id, 1, "m", f, false, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func (w *world) count(event string) uint64 {
	return w.g.Counts()[hook.Key{Slot: hook.SlotStore, PluginID: storeID, Event: event}]
}
