package budgets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const (
	accountName = "acct-secret-name"
	actualCost  = 777_777_777
)

var epoch = time.Date(2031, 3, 5, 12, 0, 0, 0, time.UTC)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long: %s", what)
		}
	}
}

type liveHost struct {
	atomic.Pointer[budgetstest.FakeHost]
}

func (h *liveHost) ProcessStart() time.Time                { return h.Load().ProcessStart() }
func (h *liveHost) StoredRules() *budgetsapi.StoredRules   { return h.Load().StoredRules() }
func (h *liveHost) Routes(model string) []budgetsapi.Route { return h.Load().Routes(model) }

func (h *liveHost) KeyLineage(keyID string) (parentID, userID string, ok bool) {
	return h.Load().KeyLineage(keyID)
}

func (h *liveHost) ServedModel(account, upstreamModel string) (string, bool) {
	return h.Load().ServedModel(account, upstreamModel)
}

func (h *liveHost) ListPrices() (budgetsapi.ListPrices, string, bool) { return h.Load().ListPrices() }

func (h *liveHost) change(change func(*budgetstest.FakeHost)) {
	next := *h.Load()
	next.Stored.Rules = append([]budgetsapi.Rule(nil), next.Stored.Rules...)
	next.Stored.Resets = maps.Clone(next.Stored.Resets)
	if next.Stored.Resets == nil {
		next.Stored.Resets = map[string]time.Time{}
	}
	change(&next)
	h.Store(&next)
}

type logText struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.Write(p)
	return len(p), nil
}

func (l *logText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

var captured = map[*testing.T]*logText{}

func captureLog(t *testing.T) *logText {
	t.Helper()
	if out := captured[t]; out != nil {
		return out
	}
	out, saved := &logText{}, slog.Default()
	captured[t] = out
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(saved); delete(captured, t) })
	return out
}

type world struct {
	t     *testing.T
	dir   string
	env   *environment
	now   atomic.Int64
	sync  atomic.Pointer[func() error]
	host  *liveHost
	relay *pricingapi.Relay
	guard *hook.Guard
	rt    *pluginrt.Runtime
	calls atomic.Int64
	log   *logText

	tick, save, retry chan time.Time
}

func newWorld(t *testing.T, dir string, at time.Time) *world {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	w := &world{
		t: t, log: captureLog(t), dir: dir, env: newEnvironment(), host: &liveHost{}, relay: pricingtest.Relay(), guard: hook.NewGuard(log),
		tick: make(chan time.Time), save: make(chan time.Time), retry: make(chan time.Time),
	}
	w.now.Store(at.UnixNano())
	w.host.Store(&budgetstest.FakeHost{
		Start: at.Add(-time.Minute), Currency: "USD",
		Prices:  budgetstest.Prices{"up-big": price(7, 11), "up-small": price(1, 2)},
		Serving: map[string][]budgetsapi.Route{"big": {{Account: accountName, UpstreamModel: "up-big"}}, "small": {{Account: accountName, UpstreamModel: "up-small"}}},
		Callers: map[budgetstest.Served]string{{Account: accountName, UpstreamModel: "up-big"}: "big", {Account: accountName, UpstreamModel: "up-small"}: "small"},
		Keys:    map[string]budgetstest.Owner{"key": {UserID: "usr"}, "child": {ParentID: "key", UserID: "usr"}},
	})
	w.env.now = func() time.Time { return time.Unix(0, w.now.Load()) }
	w.env.after = func(d time.Duration) <-chan time.Time {
		return map[time.Duration]chan time.Time{flushEvery: w.tick, snapshotEvery: w.save, retryAfter: w.retry}[d]
	}
	w.env.sync = func(f *os.File) error {
		if hook := w.sync.Load(); hook != nil {
			return (*hook)()
		}
		return f.Sync()
	}
	var err error
	w.rt, err = pluginrt.NewWithHost([]contract.Manifest{w.env.manifest()}, w.guard, log, pluginrt.Host{
		Reads:    []string{budgetsapi.ServiceState},
		Provides: map[string]any{budgetsapi.ServiceHost: w.host, pricingapi.ServiceCosts: w.relay.Reader()},
	})
	must(t, err)
	t.Cleanup(w.stop)
	return w
}

func price(input, output int64) pricingapi.Price {
	return pricingapi.Price{Rates: pricingapi.Rates{Input: input * microsPerUnit, Output: output * microsPerUnit}}
}

func (w *world) stop() {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must(w.t, w.rt.Stop(ctx))
}

func (w *world) config(more string) []pluginrt.Entry {
	storage := `"memory_only": true`
	if w.dir != "" {
		storage = fmt.Sprintf(`"dir": %q`, w.dir)
	}
	if !strings.Contains(more, `"timezone"`) {
		more = `, "timezone": "UTC"` + more
	}
	return []pluginrt.Entry{{ID: ID, Config: json.RawMessage(`{` + storage + more + `}`)}}
}

func (w *world) load(more string) {
	w.t.Helper()
	entries := w.config(more)
	must(w.t, w.rt.Reconcile(entries))
	must(w.t, w.rt.CheckActive(entries))
	p, _ := w.state().(*instance)
	eventually(w.t, "the configuration is in force", func() bool { set := p.domain.set.Load(); return set != nil && set.owner == p })
	w.counted()
}

func (w *world) abandoned() {
	w.t.Helper()
	eventually(w.t, "the directory is released", func() bool {
		w.env.domains.mu.Lock()
		defer w.env.domains.mu.Unlock()
		return w.dir == "" || len(w.env.domains.domains) == 0
	})
}

func (w *world) counted() {
	w.t.Helper()
	eventually(w.t, "the budgets are counted from the log", func() bool {
		for _, r := range w.view().Rules {
			if r.Backfilling {
				return false
			}
		}
		return true
	})
}

func (w *world) advance(d time.Duration) { w.now.Add(int64(d)) }

func (w *world) flush() { w.tick <- time.Time{}; w.tick <- time.Time{} }

func (w *world) snapshot() { w.save <- time.Time{}; w.tick <- time.Time{} }

func (w *world) state() budgetsapi.State {
	w.t.Helper()
	set, release := w.rt.Acquire()
	defer release()
	return stateOf(w.t, set)
}

func stateOf(t *testing.T, set *pluginrt.Set) budgetsapi.State {
	t.Helper()
	service, _ := set.Service(budgetsapi.ServiceState)
	state, ok := service.(budgetsapi.State)
	if !ok {
		t.Fatalf("the state is %T", service)
	}
	return state
}

func (w *world) view() budgetsapi.View { w.t.Helper(); return w.state().View() }

func (w *world) rule(id string) budgetsapi.RuleState {
	w.t.Helper()
	for _, r := range w.view().Rules {
		if r.ID == id {
			return r
		}
	}
	w.t.Fatalf("no budget %q", id)
	return budgetsapi.RuleState{}
}

func (w *world) store(rules ...budgetsapi.Rule) {
	w.host.change(func(h *budgetstest.FakeHost) { h.Stored.Rules = rules })
}

func (w *world) reset(id string) {
	at := w.env.now()
	w.host.change(func(h *budgetstest.FakeHost) { h.Stored.Resets[id] = at })
}

func stored(id, metric string, limit int64, cycle string) budgetsapi.Rule {
	r := budgetsapi.Rule{ID: "bud_" + id, Origin: "store", ManagedBy: "admin", Metric: metric, Cap: limit, Cycle: cycle, Enforce: true, CreatedAt: epoch.Add(-time.Hour)}
	if metric == "list_cost" {
		r.CapCurrency = "USD"
	}
	return r
}

func written(id, metric, limit, cycle string, more ...string) string {
	return fmt.Sprintf(`{"id": %q, "metric": %q, "cap": %s, "cycle": %q%s}`, id, metric, limit, cycle, strings.Join(more, ""))
}

func rules(list ...string) string { return `, "rules": [` + strings.Join(list, ", ") + `]` }

type running struct {
	*hook.MeterSession
	w       *world
	call    *contract.Call
	verdict hook.Verdict
	release func()
	seq     int
}

type caller struct {
	key, project, model string
	input               float64
	direct              bool
}

func (w *world) session(c caller, after ...contract.Meter) *running {
	if c.model == "" {
		c.model = "big"
	}
	call := &contract.Call{
		ID: fmt.Sprintf("call-%d", w.calls.Add(1)), Model: c.model, DirectKey: c.direct,
		Caller: contract.Caller{KeyID: c.key, Tags: map[string]string{}}, Estimate: contract.Usage{"input_tokens": {Value: c.input, Source: contract.SourceEstimated}},
	}
	if c.project != "" {
		call.Caller.Tags[contract.TagProject] = c.project
	}
	set, release := w.rt.Acquire()
	meters := append([]hook.Part[contract.Meter]{}, set.Meter()...)
	for _, m := range after {
		meters = append(meters, hook.Part[contract.Meter]{PluginID: "after", Impl: m})
	}
	scope := hook.NewCallScope(w.t.Context(), time.Time{})
	return &running{MeterSession: w.guard.NewMeterSession(scope, meters, call), w: w, call: call, release: func() {
		w.relay.Seal(call.ID)
		scope.End()
		release()
	}}
}

func (w *world) begin(c caller, after ...contract.Meter) *running {
	r := w.session(c, after...)
	r.verdict = r.Reserve()
	return r
}

func (r *running) admitted() bool { return r.verdict.Kind == hook.VerdictOK }

func tokens(input, output float64) contract.Usage {
	return contract.Usage{"input_tokens": {Value: input, Source: contract.SourceMeasured}, "output_tokens": {Value: output, Source: contract.SourceMeasured}}
}

func (r *running) try(upstream string, u contract.Usage, listCost int64, currency string) *running {
	r.seq++
	if !r.call.DirectKey {
		paid := int64(actualCost)
		cost := pricingapi.AttemptCost{Seq: r.seq, Account: accountName, CostMicros: &paid}
		if listCost >= 0 {
			cost.ListCostMicros = &listCost
		}
		r.w.relay.Put(r.call.ID, currency, "v", cost)
	}
	r.Record(&contract.Attempt{CallID: r.call.ID, Seq: r.seq, Target: contract.Target{AccountID: accountName, Model: upstream}}, u)
	return r
}

func (r *running) end(outcome contract.OutcomeKind) {
	r.End(outcome)
	r.release()
}

func (w *world) spend(c caller, input, output float64, listCost int64) {
	w.t.Helper()
	r := w.begin(c)
	if !r.admitted() {
		w.t.Fatalf("the call is refused: %+v", r.verdict)
	}
	r.try("up-"+r.call.Model, tokens(input, output), listCost, "USD").end(contract.OutcomeSuccess)
}

func (w *world) expect(id string, used, estimated, unpriced, wouldReject int64) {
	w.t.Helper()
	r := w.rule(id)
	if got, want := [4]int64{r.Used, r.Estimated, r.UnpricedAttempts, r.WouldRejectCalls}, [4]int64{used, estimated, unpriced, wouldReject}; got != want {
		w.t.Errorf("%s: used, estimated, unpriced, would reject = %v, want %v", id, got, want)
	}
}

func (w *world) nothingReserved() {
	w.t.Helper()
	for _, r := range w.view().Rules {
		if r.Reserved != 0 {
			w.t.Errorf("%s still has %d reserved", r.ID, r.Reserved)
		}
	}
}

func (w *world) killed() *world {
	w.t.Helper()
	dir := w.t.TempDir()
	must(w.t, os.CopyFS(dir, os.DirFS(w.dir)))
	next := newWorld(w.t, dir, w.env.now())
	next.host.Store(w.host.Load())
	next.host.change(func(h *budgetstest.FakeHost) { h.Start = w.env.now() })
	return next
}

func (w *world) restarted() *world {
	w.t.Helper()
	w.stop()
	next := newWorld(w.t, w.dir, w.env.now())
	next.host.Store(w.host.Load())
	next.host.change(func(h *budgetstest.FakeHost) { h.Start = w.env.now() })
	return next
}

func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := os.DirFS(dir)
	entries, err := fs.ReadDir(root, ".")
	must(t, err)
	for _, entry := range entries {
		raw, err := fs.ReadFile(root, entry.Name())
		if !errors.Is(err, fs.ErrNotExist) {
			must(t, err)
			out[entry.Name()] = string(raw)
		}
	}
	return out
}

func (w *world) write(name, text string) {
	w.t.Helper()
	root, err := os.OpenRoot(w.dir)
	must(w.t, err)
	must(w.t, root.WriteFile(name, []byte(text), 0o600))
	must(w.t, root.Close())
}
