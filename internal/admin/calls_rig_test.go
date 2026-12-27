package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type callsRig struct {
	t       *testing.T
	h       *Handler
	key     string
	be      *callsBackend
	logs    *bytes.Buffer
	mu      sync.Mutex
	ledger  func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error)
	asked   []ledgerapi.Request
	qctx    []ledgerapi.QueryContext
	reads   int
	readsAt []time.Time
	now     time.Time
}

func newCallsRig(t *testing.T, now time.Time) *callsRig {
	t.Helper()
	h, key, b := adminFixture(t, false)
	r := &callsRig{t: t, h: h, key: key, logs: &bytes.Buffer{}, now: now}
	h.log = slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.now = func() time.Time { return r.now }
	r.be = &callsBackend{backend: b, measures: callsMeasures, start: callsProcessStart, onRead: func(at time.Time) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.reads++
		r.readsAt = append(r.readsAt, at)
	}}
	h.backend = r.be
	h.reads.Events = ledgerapi.DefaultEventConfig
	r.ledger = callsLedger(nil)
	h.setCalls(CallsConfig{Location: time.UTC, Ledger: func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		r.mu.Lock()
		r.asked = append(r.asked, req)
		r.qctx = append(r.qctx, q)
		fn := r.ledger
		r.mu.Unlock()
		return fn(ctx, q, req)
	}})
	return r
}

func (r *callsRig) withoutLedger() {
	r.h.setCalls(CallsConfig{Location: time.UTC})
}

func (r *callsRig) get(path string) (int, map[string]any) {
	r.t.Helper()
	w := request(r.t, r.h, r.key, "GET", path, "", nil)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		r.t.Fatalf("%s: %v: %s", path, err, w.Body.String())
	}
	return w.Code, body
}

func (r *callsRig) calls() (ledger, engine int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.asked), r.reads
}

func (r *callsRig) lastRequest() ledgerapi.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asked[len(r.asked)-1]
}

func (r *callsRig) count(event string) uint64 {
	return r.h.guard.Counts()[hook.Key{Slot: "admin", Event: event}]
}

func objectAt(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("not an object: %v", v)
	}
	return m
}

func listAt(t *testing.T, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("not a list: %v", v)
	}
	return l
}

func (h *Handler) setCalls(c CallsConfig) { c.apply(h) }
