package pluginrt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type fakeStrat struct {
	contract.Strategy
	tag     string
	cleaned *atomic.Bool
}

type (
	fakeAuth    struct{ contract.Auth }
	fakeIngress struct{ contract.Ingress }
	fakeCache   struct{ contract.Cache }
	fakeStore   struct{ contract.Store }
	fakeKind    struct{ contract.Kind }
	fakeTrans   struct{ contract.Translator }
	fakeMeter   struct{ contract.Meter }
)

type nopObserver struct{}

func (nopObserver) ObserveRecord(context.Context, contract.Record) {}

func (nopObserver) ObserveEvent(context.Context, *contract.Call, *contract.Attempt, contract.Event) {
}

type notes struct {
	mu sync.Mutex
	l  []string
}

func (n *notes) add(s string) {
	n.mu.Lock()
	n.l = append(n.l, s)
	n.mu.Unlock()
}

func (n *notes) note(s string) func() { return func() { n.add(s) } }

func (n *notes) get() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.l)
}

func (n *notes) reset() {
	n.mu.Lock()
	n.l = nil
	n.mu.Unlock()
}

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p) //nolint:wrapcheck
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newRT(t *testing.T, ms ...contract.Manifest) *Runtime {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	rt, err := New(ms, hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func newRTLog(t *testing.T, ms ...contract.Manifest) (*Runtime, *logBuf) {
	t.Helper()
	var lb logBuf
	log := slog.New(slog.NewJSONHandler(&lb, nil))
	rt, err := New(ms, hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	return rt, &lb
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("fake plugin: %w", err)
}

func ent(id, cfg string) Entry { return Entry{ID: id, Config: json.RawMessage(cfg)} }

func reconcile(t *testing.T, rt *Runtime, es ...Entry) {
	t.Helper()
	if err := rt.Reconcile(es); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
}

func settle(t *testing.T, rt *Runtime) {
	t.Helper()
	select {
	case <-rt.cl.idleCh():
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup goroutine still busy after 10s")
	}
}

func status(t *testing.T, rt *Runtime, id string) Status {
	t.Helper()
	for _, s := range rt.Statuses() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no status for %s", id)
	return Status{}
}

func runtimeCount(rt *Runtime, id, event string) uint64 {
	return rt.guard.Counts()[hook.Key{Slot: hook.SlotRuntime, PluginID: id, Event: event}]
}

func strat(rt *Runtime, name string) string {
	s, release := rt.Acquire()
	defer release()
	return stratIn(s, name)
}

func stratIn(s *Set, name string) string {
	p, ok := s.Strategy(name)
	if !ok {
		return ""
	}
	return p.Impl.(*fakeStrat).tag
}

func gen(rt *Runtime) uint64 { return rt.cur.Load().Gen() }

func stratPlugin(id, name string, applies *atomic.Int32, n *notes) contract.Manifest {
	return contract.Manifest{ID: id, Slots: []string{"strategy"}, Apply: func(c contract.Ctx) error {
		if applies != nil {
			applies.Add(1)
		}
		cfg := string(c.Config())
		if _, err := c.Registry().Strategy(name, &fakeStrat{tag: cfg}); err != nil {
			return wrap(err)
		}
		if n != nil {
			c.OnDispose(n.note(id + ":" + cfg))
		}
		return nil
	}}
}
