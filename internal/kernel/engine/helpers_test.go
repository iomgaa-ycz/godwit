package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func sessionKey(model, session string) string { return modelkey.Key(model) + "|" + session }

const (
	callPath  = "/call"
	adminPath = "/test-api"
	kindName  = "k"
	protoIn   = "p-in"
	protoUp   = "p-up"
	goodKey   = "gk-good-1"

	headerUpstreamKey = "X-Upstream-Key"
)

var measures = []contract.Measure{{Name: "in", Unit: contract.UnitToken}, {Name: "out", Unit: contract.UnitToken}}

var cacheMeasures = []contract.Measure{
	{Name: "in", Unit: contract.UnitToken, Role: contract.RoleInput},
	{Name: "out", Unit: contract.UnitToken},
	{Name: "cr", Unit: contract.UnitToken, Role: contract.RoleCacheRead},
	{Name: "cw", Unit: contract.UnitToken, Role: contract.RoleCacheWrite},
}

func useCache(in, cr, cw float64) contract.Usage {
	m := contract.SourceMeasured
	return contract.Usage{"in": {Value: in, Source: m}, "out": {Value: 1, Source: m}, "cr": {Value: cr, Source: m}, "cw": {Value: cw, Source: m}}
}

func use(in, out float64) contract.Usage {
	return contract.Usage{
		"in":  {Value: in, Source: contract.SourceMeasured},
		"out": {Value: out, Source: contract.SourceMeasured},
	}
}

type journal struct {
	mu sync.Mutex
	l  []string
}

func (j *journal) add(s string) {
	j.mu.Lock()
	j.l = append(j.l, s)
	j.mu.Unlock()
}

func (j *journal) all() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.l)
}

func (j *journal) count(s string) int {
	n := 0
	for _, e := range j.all() {
		if e == s {
			n++
		}
	}
	return n
}

func (j *journal) index(s string) int { return slices.Index(j.all(), s) }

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

type fx struct {
	t    *testing.T
	j    *journal
	logs *logBuf
	g    *hook.Guard
	rt   *pluginrt.Runtime
	eng  *Engine
	acct *account.Table

	noAuth        bool
	noObserver    bool
	authResult    *contract.AuthVerdict
	accounts      []account.Account
	in            *fakeIngress
	auth          *fakeAuth
	kinds         map[string]contract.Kind
	kindCfg       string
	kind          *fakeKind
	ups           []*fakeUpstream
	translator    *fakeTranslator
	meters        []*fakeMeter
	transforms    []*fakeTransform
	cache         *fakeCache
	strategies    []*fakeStrategy
	policies      map[string]contract.Policy
	sparePolicies map[string]contract.Policy
	api           http.Handler
	obs           *fakeObserver
	entries       []pluginrt.Entry

	tracked      []string
	spare        []string
	stores       map[string]*fakeStore
	storeCfg     string
	upVariants   map[string]*fakeUpstream
	upstreamWrap func(contract.Upstream) contract.Upstream
	saver        *persist.Saver

	opts     Options
	noStream bool

	inPath string

	logWrap func(slog.Handler) slog.Handler

	expectNewErr bool
	newErr       error

	mu      sync.Mutex
	panicOn string
	stopped bool
}

func (f *fx) hit(point string) {
	f.j.add(point)
	f.mu.Lock()
	p := f.panicOn
	f.mu.Unlock()
	if p == point {
		panic("fake plugin panics at " + point)
	}
}

func (f *fx) panicAt(point string) {
	f.mu.Lock()
	f.panicOn = point
	f.mu.Unlock()
}

func newFx(t *testing.T, mods ...func(*fx)) *fx {
	t.Helper()

	f := &fx{t: t, j: &journal{}, logs: &logBuf{}, kindCfg: "v1", inPath: callPath, opts: Options{AllowMemoryOnlyState: true}}
	f.in = &fakeIngress{f: f, proto: protoIn}
	f.auth = &fakeAuth{f: f}
	f.kind = newFakeKind(f, "kind")
	f.kinds = map[string]contract.Kind{"v1": f.kind}
	f.ups = []*fakeUpstream{{f: f, name: "up", proto: protoIn}}
	f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m", "m2"}}}
	f.obs = &fakeObserver{}
	for _, m := range mods {
		m(f)
	}
	f.build()

	t.Cleanup(func() {
		f.stop()
		logs := f.logs.String()
		for _, k := range []string{upKey, poolKey, goodKey} {
			if strings.Contains(logs, k) {
				t.Errorf("the key %q is in the log:\n%s", k, logs)
			}
		}
	})
	return f
}

func plugin(id string, apply func(c contract.Ctx) error, slots ...string) contract.Manifest {
	if slots == nil && strings.HasPrefix(id, "policy-") {
		slots = []string{"policy"}
	}
	return contract.Manifest{ID: id, Slots: append([]string{}, slots...), Apply: apply}
}

func (f *fx) build() {
	t := f.t
	t.Helper()
	var ms []contract.Manifest
	add := func(m contract.Manifest, cfg string) {
		ms = append(ms, m)
		f.entries = append(f.entries, pluginrt.Entry{ID: m.ID, Config: json.RawMessage(strconv.Quote(cfg))})
	}
	add(plugin("ingress", func(c contract.Ctx) error {
		var in contract.Ingress = f.in
		if f.noStream {
			in = plainIngress{f.in}
		}
		_, err := c.Registry().Ingress(contract.Route{Method: http.MethodPost, Path: f.inPath}, in)
		return err //nolint:wrapcheck
	}, "ingress"), "")
	if !f.noAuth {
		add(plugin("auth", func(c contract.Ctx) error {
			_, err := c.Registry().Auth("auth", f.auth)
			return err //nolint:wrapcheck
		}, "auth"), "")
	}
	add(plugin("kind", func(c contract.Ctx) error {
		var cfg string
		if err := json.Unmarshal(c.Config(), &cfg); err != nil {
			return err //nolint:wrapcheck
		}
		c.OnDispose(func() { f.j.add("dispose:kind:" + cfg) })
		_, err := c.Registry().Kind(kindName, f.kinds[cfg])
		return err //nolint:wrapcheck
	}, "kind"), f.kindCfg)
	for _, u := range f.ups {
		add(plugin("up-"+u.name, func(c contract.Ctx) error {
			var cfg string
			if err := json.Unmarshal(c.Config(), &cfg); err != nil {
				return err //nolint:wrapcheck
			}
			var impl contract.Upstream = u
			if v := f.upVariants[cfg]; v != nil {
				impl = v
			}
			if f.upstreamWrap != nil {
				impl = f.upstreamWrap(impl)
			}
			_, err := c.Registry().Upstream(u.name, impl)
			return err //nolint:wrapcheck
		}, "upstream"), "")
	}
	for _, id := range f.tracked {
		add(f.trackedPlugin(id), "ok")
	}
	for _, id := range f.spare {
		ms = append(ms, f.trackedPlugin(id))
	}
	if f.stores != nil {
		storePlugin := plugin("store", func(c contract.Ctx) error {
			var cfg string
			if err := json.Unmarshal(c.Config(), &cfg); err != nil {
				return err //nolint:wrapcheck
			}
			c.OnDispose(func() { f.j.add("dispose:store:" + cfg) })
			st := f.stores[cfg]
			if st == nil {
				return errors.New("no store is made for the configuration " + cfg)
			}
			_, err := c.Registry().Store(st)
			return err //nolint:wrapcheck
		}, "store")
		if f.storeCfg == "" {
			ms, f.spare = append(ms, storePlugin), append(f.spare, "store")
		} else {
			add(storePlugin, f.storeCfg)
		}
	}
	if f.translator != nil {
		add(plugin("tr", func(c contract.Ctx) error {
			_, err := c.Registry().Translator(protoIn, protoUp, f.translator)
			return err //nolint:wrapcheck
		}, "translator"), "")
	}
	for _, t := range f.transforms {
		add(plugin(t.id, func(c contract.Ctx) error {
			_, err := c.Registry().Transform(t.id, t.parts())
			return err //nolint:wrapcheck
		}, "transform"), "")
	}
	for _, m := range f.meters {
		add(plugin(m.id, func(c contract.Ctx) error {
			_, err := c.Registry().Meter(m.id, m)
			return err //nolint:wrapcheck
		}, "meter"), "")
	}
	if f.cache != nil {
		add(plugin("cache", func(c contract.Ctx) error {
			_, err := c.Registry().Cache(f.cache)
			return err //nolint:wrapcheck
		}, "cache"), "")
	}
	for _, st := range f.strategies {
		add(plugin("strategy-"+st.name, func(c contract.Ctx) error {
			_, err := c.Registry().Strategy(st.name, st)
			return err //nolint:wrapcheck
		}, "strategy"), "")
	}
	for name, impl := range f.policies {
		add(policyPlugin(name, impl), "")
	}
	for name, impl := range f.sparePolicies {
		ms = append(ms, policyPlugin(name, impl))
		f.spare = append(f.spare, "policy-"+name)
	}
	if f.api != nil {
		add(plugin("api", func(c contract.Ctx) error {
			_, err := c.Registry().API(contract.Route{Method: http.MethodGet, Path: adminPath}, f.api)
			return err //nolint:wrapcheck
		}, "api"), "")
	}
	if !f.noObserver {
		add(plugin("obs", func(c contract.Ctx) error {
			_, err := c.Registry().Observer("obs", f.obs)
			return err //nolint:wrapcheck
		}, "observer"), "")
	}

	var handler slog.Handler = slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})
	if f.logWrap != nil {
		handler = f.logWrap(handler)
	}
	log := slog.New(handler)
	f.g = hook.NewGuard(log)
	rt, err := pluginrt.New(ms, f.g, log)
	if err != nil {
		t.Fatal(err)
	}
	f.rt = rt
	if err := rt.Reconcile(f.entries); err != nil {
		t.Fatal(err)
	}
	for _, s := range rt.Statuses() {
		if s.State != contract.PluginActive && !slices.Contains(f.spare, s.ID) {
			t.Fatalf("plugin %s is %s: %s", s.ID, s.State, s.Why)
		}
	}
	if f.acct, err = account.New(f.accounts); err != nil {
		t.Fatal(err)
	}
	f.saver = persist.NewSaver(rt, f.acct, f.g, log)
	if f.stores != nil && f.storeCfg != "" {
		if _, err := f.saver.Restore(context.Background(), f.opts.AllowMemoryOnlyState, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	f.eng, f.newErr = New(rt, f.acct, f.saver, f.g, log, f.opts, f.entries)
	if f.newErr != nil && !f.expectNewErr {
		t.Fatal(f.newErr)
	}
}

func (f *fx) dropPlugin(id string) {
	f.t.Helper()
	var entries []pluginrt.Entry
	for _, e := range f.entries {
		if e.ID != id {
			entries = append(entries, e)
		}
	}
	if err := f.rt.Reconcile(entries); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fx) stop() {
	f.mu.Lock()
	done := f.stopped
	f.stopped = true
	f.mu.Unlock()
	if done {
		return
	}
	if err := f.rt.Stop(context.Background()); err != nil {
		f.t.Errorf("stop the runtime: %v", err)
	}
}

func body(model string, stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%t}`, model, stream)
}

func sessionBody(model, session string, turn int, within, stream bool) string {
	b, err := json.Marshal(reqIR{Model: model, Stream: stream, Session: session, Turn: turn, Within: within})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (f *fx) req(b string) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, callPath, strings.NewReader(b))
	r.Header.Set("X-Key", goodKey)
	return r
}

func (f *fx) serveReq(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.eng.ServeHTTP(rec, r)
	return rec
}

func (f *fx) serve(stream bool) *httptest.ResponseRecorder {
	return f.serveReq(f.req(body("m", stream)))
}

func (f *fx) records() []contract.Record {
	f.stop()
	return f.obs.records()
}

func recordsOf(recs []contract.Record, kind contract.RecordKind) []contract.Record {
	var out []contract.Record
	for _, r := range recs {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

func (f *fx) outcome() (contract.OutcomeKind, int) {
	f.t.Helper()
	fails := recordsOf(f.records(), contract.RecordCallFailure)
	switch len(fails) {
	case 0:
		return contract.OutcomeSuccess, http.StatusOK
	case 1:
		return fails[0].Outcome, fails[0].Status
	}
	f.t.Fatalf("%d call failure records for one call", len(fails))
	return "", 0
}

func (f *fx) wantOutcome(kind contract.OutcomeKind, status int) {
	f.t.Helper()
	if k, s := f.outcome(); k != kind || s != status {
		f.t.Fatalf("outcome %s %d, want %s %d\njournal: %v", k, s, kind, status, f.j.all())
	}
}

func (f *fx) count(slot, plugin, event string) uint64 {
	return f.g.Counts()[hook.Key{Slot: slot, PluginID: plugin, Event: event}]
}

func (f *fx) closes(m string) int { return f.j.count(m+".Settle") + f.j.count(m+".Refund") }

type reqIR struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
	Text   string `json:"text,omitempty"`

	Session string `json:"session,omitempty"`
	Turn    int    `json:"turn,omitempty"`
	Within  bool   `json:"within,omitempty"`
}

type fakeIngress struct {
	f     *fx
	proto string

	kind       string
	receiveErr error
	decodeErr  error
	eventErr   func(contract.Event) error
	keepalive  func() error
	resultErr  error

	keys []contract.Credential

	upstreamKey contract.Credential
	header      http.Header

	openBefore  func(http.ResponseWriter)
	openErr     error
	closePanics bool

	own map[string]string

	onResult   func()
	mu         sync.Mutex
	decoded    []contract.Envelope
	outcomes   []contract.Outcome
	streamErrs []contract.Outcome
	events     []contract.Event
	results    []*contract.Result
	started    int
	closes     int
}

var (
	_ contract.Ingress       = (*fakeIngress)(nil)
	_ contract.StreamIngress = (*fakeIngress)(nil)
)

type plainIngress struct{ contract.Ingress }

func (in *fakeIngress) Protocol() string { in.f.hit("ingress.Protocol"); return in.proto }

func (in *fakeIngress) Receive(ctx context.Context, r *http.Request) (contract.Envelope, error) {
	in.f.hit("ingress.Receive")
	if in.receiveErr != nil {
		return contract.Envelope{}, in.receiveErr
	}
	if err := ctx.Err(); err != nil {
		return contract.Envelope{}, fmt.Errorf("fake ingress: %w", err)
	}
	ctl, err := contract.ParseControls(r.Header)
	if err != nil {
		return contract.Envelope{}, &contract.Reject{Status: http.StatusBadRequest, Message: "bad control header", Err: err}
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return contract.Envelope{}, fmt.Errorf("fake ingress: %w", err)
	}
	k := in.kind
	if k == "" {
		k = kindName
	}
	keys := in.keys
	if keys == nil {
		keys = []contract.Credential{contract.NewCredential([]byte(r.Header.Get("X-Key")))}
	}
	h := in.header
	if h == nil {
		h = contract.EnvelopeHeader(r.Header)
	}
	up := in.upstreamKey
	if v := r.Header.Get(headerUpstreamKey); v != "" {
		up = contract.NewCredential([]byte(v))
	}
	return contract.Envelope{Kind: k, Keys: keys, Header: h, UpstreamKey: up, Controls: ctl, Body: b}, nil
}

func (in *fakeIngress) Decode(_ context.Context, env *contract.Envelope, b []byte) (contract.Decoded, error) {
	in.f.hit("ingress.Decode")
	snap := *env
	snap.Header = env.Header.Clone()
	in.mu.Lock()
	in.decoded = append(in.decoded, snap)
	in.mu.Unlock()
	if in.decodeErr != nil {
		return contract.Decoded{}, in.decodeErr
	}
	var ir reqIR
	if err := json.Unmarshal(b, &ir); err != nil {
		return contract.Decoded{}, &contract.Reject{Status: http.StatusBadRequest, Message: "body does not decode", Err: err}
	}
	return contract.Decoded{IR: ir, Model: ir.Model, Stream: ir.Stream, Session: ir.Session, Turn: ir.Turn, WithinTurn: ir.Within}, nil
}

func (in *fakeIngress) Encode(_ context.Context, _ *contract.Call, ir any) ([]byte, error) {
	in.f.hit("ingress.Encode")
	b, err := json.Marshal(ir)
	return b, err //nolint:wrapcheck
}

func (in *fakeIngress) WriteResult(_ context.Context, w http.ResponseWriter, _ *contract.Call, res *contract.Result) error {
	in.f.hit("ingress.WriteResult")
	in.mu.Lock()
	in.results = append(in.results, res)
	in.mu.Unlock()
	if in.onResult != nil {
		in.onResult()
	}
	if in.resultErr != nil {
		return in.resultErr
	}
	in.setOwn(w)
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(res.Raw)
	return err //nolint:wrapcheck
}

func (in *fakeIngress) setOwn(w http.ResponseWriter) {
	for k, v := range in.own {
		w.Header().Set(k, v)
	}
}

func (in *fakeIngress) OpenStream(_ context.Context, w http.ResponseWriter, _ *contract.Call) (contract.StreamWriter, error) {
	in.f.hit("ingress.OpenStream")
	in.mu.Lock()
	in.started++
	in.mu.Unlock()
	if in.openBefore != nil {
		in.openBefore(w)
	}
	if in.openErr != nil {
		return nil, in.openErr
	}
	in.setOwn(w)
	w.WriteHeader(http.StatusOK)
	return &fakeStreamWriter{in: in, w: w}, nil
}

type fakeStreamWriter struct {
	in *fakeIngress
	w  http.ResponseWriter
}

func (sw *fakeStreamWriter) Event(_ context.Context, ev contract.Event) error {
	in := sw.in
	in.f.hit("ingress.Event")
	in.f.j.add("write:" + string(ev.Class))
	in.mu.Lock()
	in.events = append(in.events, ev)
	in.mu.Unlock()
	if in.eventErr != nil {
		if err := in.eventErr(ev); err != nil {
			return err
		}
	}
	_, err := sw.w.Write(append(slices.Clone(ev.Raw), '\n'))
	return err //nolint:wrapcheck
}

func (sw *fakeStreamWriter) KeepAlive(context.Context) error {
	sw.in.f.hit("ingress.KeepAlive")
	if sw.in.keepalive != nil {
		return sw.in.keepalive()
	}
	_, err := sw.w.Write([]byte("alive\n"))
	return err //nolint:wrapcheck
}

func (sw *fakeStreamWriter) Fail(_ context.Context, o contract.Outcome) error {
	in := sw.in
	in.f.hit("ingress.Fail")
	in.mu.Lock()
	in.streamErrs = append(in.streamErrs, o)
	in.mu.Unlock()
	return nil
}

func (sw *fakeStreamWriter) Close() {
	sw.in.f.j.add("ingress.Close")
	sw.in.mu.Lock()
	sw.in.closes++
	sw.in.mu.Unlock()
	if sw.in.closePanics {
		panic("fake stream writer panics in Close")
	}
}

func (in *fakeIngress) closeCount() int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.closes
}

func (in *fakeIngress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	in.f.hit("ingress.WriteOutcome")
	in.mu.Lock()
	in.outcomes = append(in.outcomes, o)
	in.mu.Unlock()
	if o.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(o.RetryAfter.Seconds()))))
	}
	in.setOwn(w)
	w.WriteHeader(o.StatusCode())

	body := fmt.Sprintf("rebuilt:%s/%s/%s/%s", o.Type, o.Code, o.Param, o.Message)
	if o.Protocol == in.proto && len(o.Raw) > 0 {
		body = string(o.Raw)
	}
	_, err := io.WriteString(w, body)
	return err //nolint:wrapcheck
}

func (in *fakeIngress) written() (outcomes, streamErrs []contract.Outcome, events []contract.Event, results []*contract.Result, started int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.outcomes), slices.Clone(in.streamErrs), slices.Clone(in.events), slices.Clone(in.results), in.started
}

type fakeAuth struct {
	f *fx

	caller *contract.Caller
	err    error
	mu     sync.Mutex

	seen []contract.Envelope
}

func (a *fakeAuth) Authenticate(_ context.Context, env *contract.Envelope) (contract.AuthVerdict, error) {
	a.f.hit("auth.Authenticate")
	if a.err != nil {
		return contract.AuthVerdict{}, a.err
	}
	if a.f.authResult != nil {
		return *a.f.authResult, nil
	}
	snap := *env
	snap.Header = env.Header.Clone()
	a.mu.Lock()
	a.seen = append(a.seen, snap)
	a.mu.Unlock()
	for _, k := range env.Keys {
		if string(k.Reveal()) == goodKey {
			c := contract.Caller{KeyID: "key-1"}
			if a.caller != nil {
				c = *a.caller
			}
			return contract.AuthVerdict{Caller: &c}, nil
		}
	}
	return contract.AuthVerdict{}, nil
}

func (a *fakeAuth) envelopes() []contract.Envelope {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.seen)
}

type fakeKind struct {
	f        *fx
	tag      string
	caps     contract.Capabilities
	deadline time.Duration
	estimate contract.Usage

	retries                               int
	backoffBase, backoffMax, roundWaitMax time.Duration
	firstTimeout, gapTimeout              time.Duration

	measures []contract.Measure

	complete func(ctx context.Context, call *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error)

	onEstimate func(call *contract.Call)
	mu         sync.Mutex
	calls      []*contract.Call
	answers    []contract.Answer
}

func newFakeKind(f *fx, tag string) *fakeKind {
	return &fakeKind{
		f: f, tag: tag, caps: contract.Capabilities{Streamable: true}, estimate: use(1, 1),
		retries: 2, backoffBase: 2 * time.Second, backoffMax: 30 * time.Second, roundWaitMax: 30 * time.Second,
	}
}

func (k *fakeKind) Capabilities() contract.Capabilities {
	k.f.hit(k.tag + ".Capabilities")
	return k.caps
}

func (k *fakeKind) Measures() []contract.Measure {
	k.f.hit(k.tag + ".Measures")
	if k.measures != nil {
		return k.measures
	}
	return measures
}

func (k *fakeKind) Defaults() contract.GovernanceDefaults {
	k.f.hit(k.tag + ".Defaults")
	return contract.GovernanceDefaults{
		Retries: k.retries, BackoffBase: k.backoffBase, BackoffMax: k.backoffMax,
		RoundWaitMax: k.roundWaitMax, Deadline: k.deadline,
		FirstEventTimeout: k.firstTimeout, EventGapTimeout: k.gapTimeout,
	}
}

func (k *fakeKind) Estimate(_ context.Context, call *contract.Call) (contract.Usage, error) {
	k.f.hit(k.tag + ".Estimate")
	if k.onEstimate != nil {
		k.onEstimate(call)
	}
	return k.estimate, nil
}

func (k *fakeKind) Complete(ctx context.Context, call *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
	k.f.hit(k.tag + ".Complete")
	k.mu.Lock()
	k.calls = append(k.calls, call)
	k.answers = append(k.answers, ans)
	k.mu.Unlock()
	if k.complete != nil {
		return k.complete(ctx, call, ans, sub)
	}
	return ans, nil
}

type fakeCacheKind struct {
	*fakeKind

	replayBreak int
	replays     []*fakeStream

	mu sync.Mutex

	onReplay func()

	replayUsage contract.Usage

	onStorable func()
}

func (k *fakeCacheKind) CacheKey(context.Context, *contract.Call) (string, error) {
	k.f.hit("kind.CacheKey")
	return "key", nil
}

func (k *fakeCacheKind) Storable(context.Context, *contract.Call, contract.Answer) (bool, error) {
	k.f.hit("kind.Storable")
	if k.onStorable != nil {
		k.onStorable()
	}
	return true, nil
}

func (k *fakeCacheKind) Summarize(_ context.Context, _ *contract.Call, evs []contract.Event) (*contract.Result, error) {
	k.f.hit("kind.Summarize")
	var u contract.Usage
	var text []byte
	for _, ev := range evs {
		u = contract.MergeUsage(u, ev.Usage)
		if ev.Class == contract.EventContent {
			text = append(text, ev.Raw...)
		}
	}
	return &contract.Result{Raw: text, Usage: u}, nil
}

func (k *fakeCacheKind) Replay(_ context.Context, call *contract.Call, cached *contract.Result) (contract.Reply, error) {
	k.f.hit("kind.Replay")
	if k.onReplay != nil {
		k.onReplay()
	}
	shown := cached
	if k.replayUsage != nil {
		cp := *cached
		cp.Usage = k.replayUsage
		shown = &cp
	}
	if !call.Stream {
		return contract.Reply{Result: shown}, nil
	}
	evs := []contract.Event{
		{Class: contract.EventContent, Raw: shown.Raw},
		{Class: contract.EventUsage, Usage: shown.Usage},
		{Class: contract.EventEnd},
	}
	if k.replayBreak >= 0 {
		evs = append(evs[:k.replayBreak], contract.Event{Class: contract.EventError, Err: errors.New("replay broke")})
	}
	s := k.f.stream(evs...)
	k.mu.Lock()
	k.replays = append(k.replays, s)
	k.mu.Unlock()
	return contract.Reply{Stream: s}, nil
}

type fakeUpstream struct {
	f     *fx
	name  string
	proto string

	send func(ctx context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error)

	parseErr   error
	parsePanic bool

	parse  func(json.RawMessage) (any, error)
	parsed []json.RawMessage

	onProtocol func()
	thinking   func() (bool, error)
	prefill    func(contract.UpstreamAccount, string) bool
	mu         sync.Mutex
	tries      []*contract.Attempt
	snaps      []contract.Attempt
	calls      []*contract.Call
	accts      []contract.UpstreamAccount
}

func (u *fakeUpstream) Protocol() string {
	u.f.hit(u.name + ".Protocol")
	if u.onProtocol != nil {
		u.onProtocol()
	}
	return u.proto
}

func (u *fakeUpstream) ParseAccount(settings json.RawMessage) (any, error) {
	u.f.hit(u.name + ".ParseAccount")
	u.mu.Lock()
	u.parsed = append(u.parsed, slices.Clone(settings))
	u.mu.Unlock()
	if u.parsePanic {
		panic("fake adapter panics in ParseAccount")
	}
	if u.parse != nil {
		return u.parse(settings)
	}
	if u.parseErr != nil {
		return nil, u.parseErr
	}
	return parsedSettings{raw: string(settings)}, nil
}

type parsedSettings struct{ raw string }

func (u *fakeUpstream) ReleaseThinking(contract.UpstreamAccount, string) (bool, error) {
	u.f.hit(u.name + ".ReleaseThinking")
	if u.thinking != nil {
		return u.thinking()
	}
	return false, nil
}

func (u *fakeUpstream) Prefill(acct contract.UpstreamAccount, model string) bool {
	u.f.hit(u.name + ".Prefill")
	if u.prefill != nil {
		return u.prefill(acct, model)
	}
	return false
}

func (u *fakeUpstream) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, acct contract.UpstreamAccount) (contract.Reply, error) {
	u.f.hit(u.name + ".Send")
	if try.Sub {
		u.f.hit(u.name + ".SubSend")
	}
	snap := *try
	snap.Request.Body = slices.Clone(try.Request.Body)
	u.mu.Lock()
	u.tries = append(u.tries, try)
	u.snaps = append(u.snaps, snap)
	u.calls = append(u.calls, call)
	u.accts = append(u.accts, acct)
	u.mu.Unlock()
	if u.send != nil {
		return u.send(ctx, call, try)
	}
	if call.Stream {
		return contract.Reply{Stream: u.f.stream(defaultEvents()...)}, nil
	}
	return contract.Reply{Result: defaultResult()}, nil
}

func (u *fakeUpstream) sent() ([]*contract.Attempt, []contract.Attempt, []*contract.Call) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.tries), slices.Clone(u.snaps), slices.Clone(u.calls)
}

func defaultEvents() []contract.Event {
	return []contract.Event{
		{Class: contract.EventMetadata, Raw: []byte("head"), Protocol: protoIn, Usage: contract.Usage{"in": {Value: 3, Source: contract.SourceMeasured}}},
		{Class: contract.EventContent, Raw: []byte("hel"), Protocol: protoIn},
		{Class: contract.EventContent, Raw: []byte("lo"), Protocol: protoIn},
		{Class: contract.EventUsage, Raw: []byte("usage"), Protocol: protoIn, Usage: use(3, 5)},
		{Class: contract.EventEnd, Raw: []byte("end"), Protocol: protoIn, FinishReason: "stop"},
	}
}

func defaultResult() *contract.Result {
	return &contract.Result{Raw: []byte("hello"), Protocol: protoIn, Payload: "hello", Usage: use(3, 5)}
}

type fakeStream struct {
	f   *fx
	evs []contract.Event

	panicAt     int
	quota       *contract.QuotaSignal
	quotaPanics bool

	delays []time.Duration
	mu     sync.Mutex
	i      int
	last   bool
	nexts  int
	closes int
}

func (f *fx) stream(evs ...contract.Event) *fakeStream {
	return &fakeStream{f: f, evs: evs, panicAt: -1}
}

func (s *fakeStream) Next() (contract.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.i < len(s.delays) {
		time.Sleep(s.delays[s.i])
	}
	if s.last {
		s.f.t.Error("Next called after the end or error event")
		return contract.Event{}, io.EOF
	}
	s.nexts++
	s.f.hit("stream.Next")
	if s.i == s.panicAt {
		panic("fake stream panics in Next")
	}
	if s.i >= len(s.evs) {
		return contract.Event{}, io.EOF
	}
	ev := s.evs[s.i]
	s.i++
	if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
		s.last = true
	}
	return ev, nil
}

func (s *fakeStream) Quota() *contract.QuotaSignal {
	if s.quotaPanics {
		panic("fake stream panics in Quota")
	}
	return s.quota
}

func (s *fakeStream) Close() error {
	s.mu.Lock()
	s.closes++
	s.mu.Unlock()
	s.f.j.add("stream.Close")
	return nil
}

type fakeTranslator struct {
	f      *fx
	reqErr error

	subReqErr error

	reqNil, subReqNil bool
	eventErr          error
	resultErr         error

	class func(contract.EventClass) contract.EventClass

	outs func(translated contract.Event) []contract.Event
	mu   sync.Mutex

	reqTries  []*contract.Attempt
	reqBodies [][]byte
}

func (tr *fakeTranslator) Request(_ context.Context, _ *contract.Call, try *contract.Attempt, b []byte) ([]byte, error) {
	tr.f.hit("tr.Request")
	tr.mu.Lock()
	tr.reqTries = append(tr.reqTries, try)
	tr.reqBodies = append(tr.reqBodies, slices.Clone(try.Request.Body))
	tr.mu.Unlock()
	if tr.reqErr != nil {
		return nil, tr.reqErr
	}
	if tr.subReqErr != nil && try.Sub {
		return nil, tr.subReqErr
	}
	if tr.reqNil || tr.subReqNil && try.Sub {
		return nil, nil
	}
	return append([]byte("T:"), b...), nil
}

func (tr *fakeTranslator) Response(context.Context, *contract.Call, *contract.Attempt) (contract.ResponseTranslator, error) {
	tr.f.hit("tr.Response")
	return &fakeResponse{tr: tr}, nil
}

type fakeResponse struct{ tr *fakeTranslator }

func (r *fakeResponse) Event(_ context.Context, ev contract.Event) ([]contract.Event, error) {
	r.tr.f.hit("tr.Event")
	if r.tr.eventErr != nil {
		return nil, r.tr.eventErr
	}
	ev.Raw = append([]byte("t:"), ev.Raw...)
	ev.Protocol = protoIn
	if r.tr.class != nil {
		ev.Class = r.tr.class(ev.Class)
	}
	if r.tr.outs != nil {
		return r.tr.outs(ev), nil
	}
	return []contract.Event{ev}, nil
}

func (r *fakeResponse) Result(_ context.Context, res *contract.Result) (*contract.Result, error) {
	r.tr.f.hit("tr.Result")
	if r.tr.resultErr != nil {
		return nil, r.tr.resultErr
	}
	out := *res
	out.Raw = append([]byte("t:"), res.Raw...)
	out.Protocol = protoIn
	return &out, nil
}

func withTranslated(f *fx) {
	f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoUp})
	f.translator = &fakeTranslator{f: f}
	f.accounts = []account.Account{{ID: "a1", Adapter: "up2", Models: []string{"m", "m2"}}}
}

type fakeMeter struct {
	f          *fx
	id         string
	reserveErr error
	hold       chan struct{}
	mu         sync.Mutex

	reserved []bool
	recorded []contract.Usage
	tries    []contract.Attempt
	settled  []contract.Settlement

	scaleCached float64
}

func withMeter(ids ...string) func(*fx) {
	return func(f *fx) {
		for _, id := range ids {
			f.meters = append(f.meters, &fakeMeter{f: f, id: id})
		}
	}
}

func (m *fakeMeter) Reserve(_ context.Context, call *contract.Call) error {
	m.f.hit(m.id + ".Reserve")
	if m.hold != nil {
		<-m.hold
	}
	m.mu.Lock()
	m.reserved = append(m.reserved, call.DirectKey)
	m.mu.Unlock()
	return m.reserveErr
}

func (m *fakeMeter) Record(_ context.Context, _ *contract.Call, try *contract.Attempt, u contract.Usage) error {
	m.f.j.add(m.id + ".Record")
	m.mu.Lock()
	m.recorded = append(m.recorded, u)
	m.tries = append(m.tries, *try)
	m.mu.Unlock()
	return nil
}

func (m *fakeMeter) Settle(_ context.Context, _ *contract.Call, s contract.Settlement) error {
	m.f.j.add(m.id + ".Settle")
	if m.scaleCached != 0 && s.CacheHit {
		for k, q := range s.CachedUsage {
			q.Value *= m.scaleCached
			s.CachedUsage[k] = q
		}
	}
	m.mu.Lock()
	m.settled = append(m.settled, s)
	m.mu.Unlock()
	return nil
}

func (m *fakeMeter) Refund(context.Context, *contract.Call) error {
	m.f.j.add(m.id + ".Refund")
	return nil
}

type fakeTransform struct {
	f     *fx
	id    string
	req   func([]byte) ([]byte, error)
	try   func([]byte) ([]byte, error)
	reply bool

	wrapReply func(w http.ResponseWriter) (http.ResponseWriter, func())
}

func (t *fakeTransform) parts() contract.Transform {
	var p contract.Transform
	if t.req != nil {
		p.Request = reqRewriter{t}
	}
	if t.try != nil {
		p.Try = tryRewriter{t}
	}
	if t.reply {
		p.Reply = replyRewriter{t}
	}
	return p
}

type (
	reqRewriter   struct{ t *fakeTransform }
	tryRewriter   struct{ t *fakeTransform }
	replyRewriter struct{ t *fakeTransform }
)

func (r reqRewriter) RewriteRequest(_ context.Context, _ contract.RequestInfo, b []byte) ([]byte, error) {
	r.t.f.hit(r.t.id + ".RewriteRequest")
	return r.t.req(b)
}

func (r tryRewriter) RewriteTry(_ context.Context, _ *contract.Call, _ contract.Target, b []byte) ([]byte, error) {
	r.t.f.hit(r.t.id + ".RewriteTry")
	return r.t.try(b)
}

func (r replyRewriter) WrapReply(_ context.Context, _ *contract.Call, w http.ResponseWriter) (http.ResponseWriter, func()) {
	r.t.f.hit(r.t.id + ".WrapReply")
	if r.t.wrapReply != nil {
		return r.t.wrapReply(w)
	}
	return w, nil
}

type fakeCache struct {
	f      *fx
	mu     sync.Mutex
	m      map[string]*contract.Result
	stored []*contract.Result
}

func (c *fakeCache) Lookup(_ context.Context, _ *contract.Call, key string) (*contract.Result, error) {
	c.f.hit("cache.Lookup")
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key], nil
}

func (c *fakeCache) Store(_ context.Context, _ *contract.Call, key string, res *contract.Result) error {
	c.f.hit("cache.Store")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*contract.Result{}
	}
	c.m[key] = res
	c.stored = append(c.stored, res)
	return nil
}

func withCache(cached *contract.Result) func(*fx) {
	return func(f *fx) {
		f.kinds["v1"] = &fakeCacheKind{fakeKind: f.kind, replayBreak: -1}
		f.cache = &fakeCache{f: f}
		if cached != nil {
			f.cache.m = map[string]*contract.Result{"key": cached}
		}
	}
}

func (f *fx) cacheKind() *fakeCacheKind { return f.kinds["v1"].(*fakeCacheKind) }

type fakeStrategy struct {
	f    *fx
	name string

	order func(cands []contract.Candidate) ([]int, error)
	mu    sync.Mutex

	asked  [][]string
	models []string
}

func (s *fakeStrategy) Order(_ context.Context, call *contract.Call, cands []contract.Candidate) ([]int, error) {
	ids := make([]string, len(cands))
	for i, c := range cands {
		ids[i] = c.AccountID
	}
	s.mu.Lock()
	s.asked, s.models = append(s.asked, ids), append(s.models, call.Model)
	s.mu.Unlock()
	s.f.hit(s.name + ".Order")
	if s.order != nil {
		return s.order(cands)
	}
	order := make([]int, len(cands))
	for i := range order {
		order[i] = i
	}
	return order, nil
}

func (s *fakeStrategy) seen() (asked [][]string, models []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked), slices.Clone(s.models)
}

func withStrategies(names ...string) func(*fx) {
	return func(f *fx) {
		for _, n := range names {
			f.strategies = append(f.strategies, &fakeStrategy{f: f, name: n})
		}
	}
}

type fakeObserver struct {
	mu       sync.Mutex
	recs     []contract.Record
	evs      []contract.Event
	onRecord func(contract.Record)
}

func (o *fakeObserver) ObserveRecord(_ context.Context, rec contract.Record) {
	if o.onRecord != nil {
		o.onRecord(rec)
	}
	o.mu.Lock()
	o.recs = append(o.recs, rec)
	o.mu.Unlock()
}

func (o *fakeObserver) ObserveEvent(_ context.Context, _ *contract.Call, _ *contract.Attempt, ev contract.Event) {
	o.mu.Lock()
	o.evs = append(o.evs, ev)
	o.mu.Unlock()
}

func (o *fakeObserver) records() []contract.Record {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.recs)
}

func sendErr(err error) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			return contract.Reply{}, err
		}
	}
}

func sendStream(s **fakeStream, evs ...contract.Event) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			st := f.stream(evs...)
			if s != nil {
				*s = st
			}
			return contract.Reply{Stream: st}, nil
		}
	}
}

func content(raw string) contract.Event {
	return contract.Event{Class: contract.EventContent, Raw: []byte(raw), Protocol: protoIn}
}

func usageEv(u contract.Usage) contract.Event {
	return contract.Event{Class: contract.EventUsage, Usage: u}
}

func endEv() contract.Event {
	return contract.Event{Class: contract.EventEnd, Raw: []byte("end"), Protocol: protoIn}
}

func errEv(err error) contract.Event { return contract.Event{Class: contract.EventError, Err: err} }
