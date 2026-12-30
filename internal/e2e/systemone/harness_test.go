package systemone_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/typesafesystemone"
	"github.com/iomgaa-ycz/godwit/plugins/kind/systemone"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/typesafe"
)

const (
	model     = "jev-latest"
	callerKey = "sk-caller-e2e"

	upKey   = "sk-upstream-e2e"
	meterID = "e2e-meter"
	obsID   = "e2e-observer"
)

var authConfig = `{"keys":[{"id":"lab-a","key":"` + callerKey + `","tenant":"lab","group":"default"}]}`

var projectAuthConfig = `{"keys":[{"id":"lab-a","key":"` + callerKey + `","tenant":"lab","group":"default","projects":["p1"]}]}`

type meter struct {
	mu       sync.Mutex
	journal  []string
	reserves int
	recorded []contract.Usage
	settled  []contract.Settlement
	refunds  int

	refuse func(context.Context) error
}

func (m *meter) note(s string) {
	m.journal = append(m.journal, s)
}

func (m *meter) Reserve(ctx context.Context, _ *contract.Call) error {
	m.mu.Lock()
	m.note("Reserve")
	m.reserves++
	m.mu.Unlock()
	if m.refuse != nil {
		return m.refuse(ctx)
	}
	return nil
}

func (m *meter) Record(_ context.Context, _ *contract.Call, _ *contract.Attempt, u contract.Usage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.note("Record")
	m.recorded = append(m.recorded, u)
	return nil
}

func (m *meter) Settle(_ context.Context, _ *contract.Call, s contract.Settlement) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.note("Settle")
	m.settled = append(m.settled, s)
	return nil
}

func (m *meter) Refund(context.Context, *contract.Call) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.note("Refund")
	m.refunds++
	return nil
}

func (m *meter) snapshot() meter {
	m.mu.Lock()
	defer m.mu.Unlock()
	return meter{
		journal: slices.Clone(m.journal), reserves: m.reserves,
		recorded: slices.Clone(m.recorded), settled: slices.Clone(m.settled), refunds: m.refunds,
	}
}

type observer struct {
	mu   sync.Mutex
	recs []contract.Record
}

func (o *observer) ObserveRecord(_ context.Context, rec contract.Record) {
	o.mu.Lock()
	o.recs = append(o.recs, rec)
	o.mu.Unlock()
}

func (*observer) ObserveEvent(context.Context, *contract.Call, *contract.Attempt, contract.Event) {}

type wrapReg struct {
	contract.Registry
	up   func(contract.Upstream) contract.Upstream
	in   func(contract.Ingress) contract.Ingress
	auth func(contract.Auth) contract.Auth
	kind func(contract.Kind) contract.Kind
}

func (r wrapReg) Kind(name string, k contract.Kind) (contract.Undo, error) {
	if r.kind != nil {
		k = r.kind(k)
	}
	return r.Registry.Kind(name, k) //nolint:wrapcheck
}

type quickBackoff struct{ contract.Kind }

func (q quickBackoff) Defaults() contract.GovernanceDefaults {
	d := q.Kind.Defaults()
	d.BackoffBase, d.BackoffMax = 10*time.Millisecond, 40*time.Millisecond
	return d
}

func (r wrapReg) Upstream(name string, u contract.Upstream) (contract.Undo, error) {
	if r.up != nil {
		u = r.up(u)
	}
	return r.Registry.Upstream(name, u) //nolint:wrapcheck
}

func (r wrapReg) Ingress(route contract.Route, in contract.Ingress) (contract.Undo, error) {
	if r.in != nil {
		in = r.in(in)
	}
	return r.Registry.Ingress(route, in) //nolint:wrapcheck
}

func (r wrapReg) Auth(pluginID string, a contract.Auth) (contract.Undo, error) {
	if r.auth != nil {
		a = r.auth(a)
	}
	return r.Registry.Auth(pluginID, a) //nolint:wrapcheck
}

type wrapCtx struct {
	contract.Ctx
	reg contract.Registry
}

func (c wrapCtx) Registry() contract.Registry { return c.reg }

func wrapManifest(m contract.Manifest, r wrapReg) contract.Manifest {
	apply := m.Apply
	m.Apply = func(c contract.Ctx) error {
		r.Registry = c.Registry()
		return apply(wrapCtx{Ctx: c, reg: r})
	}
	return m
}

type outcomes struct {
	contract.Ingress
	mu   sync.Mutex
	seen []contract.Outcome
}

func (o *outcomes) WriteOutcome(ctx context.Context, w http.ResponseWriter, oc contract.Outcome) error {
	o.mu.Lock()
	o.seen = append(o.seen, oc)
	o.mu.Unlock()
	return o.Ingress.WriteOutcome(ctx, w, oc) //nolint:wrapcheck
}

func (o *outcomes) all() []contract.Outcome {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.seen)
}

type authSpy struct {
	contract.Auth
	mu   sync.Mutex
	seen []contract.Envelope
}

func (a *authSpy) Authenticate(ctx context.Context, env *contract.Envelope) (contract.AuthVerdict, error) {
	if env != nil {
		c := *env
		c.Header = env.Header.Clone()
		a.mu.Lock()
		a.seen = append(a.seen, c)
		a.mu.Unlock()
	}
	return a.Auth.Authenticate(ctx, env) //nolint:wrapcheck
}

func (a *authSpy) envelopes() []contract.Envelope {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.seen)
}

type options struct {
	accounts []account.Account
	authCfg  string
	wrapUp   func(contract.Upstream) contract.Upstream

	eng engine.Options

	refuse func(context.Context) error

	enabled []string
}

type world struct {
	t     *testing.T
	logs  *logBuf
	g     *hook.Guard
	rt    *pluginrt.Runtime
	eng   *engine.Engine
	m     *meter
	obs   *observer
	outs  *outcomes
	spy   *authSpy
	srv   *httptest.Server
	wrote *tee

	once sync.Once
}

func account1(id, base, key string) account.Account {
	return account.Account{
		ID: id, Adapter: typesafe.Name, Models: []string{model},
		Credential: contract.NewCredential([]byte(key)),
		Settings:   json.RawMessage(`{"base_url":"` + base + `"}`),
	}
}

func (w *world) plugins(o options) error {
	t := w.t
	t.Helper()
	var ms []contract.Manifest
	for _, m := range contract.Registered() {
		switch m.ID {
		case typesafe.ID:
			m = wrapManifest(m, wrapReg{up: o.wrapUp})
		case typesafesystemone.ID:
			m = wrapManifest(m, wrapReg{in: func(in contract.Ingress) contract.Ingress {
				w.outs = &outcomes{Ingress: in}
				return w.outs
			}})
		case statickeys.ID:
			m = wrapManifest(m, wrapReg{auth: func(a contract.Auth) contract.Auth {
				w.spy = &authSpy{Auth: a}
				return w.spy
			}})
		case systemone.ID:
			m = wrapManifest(m, wrapReg{kind: func(k contract.Kind) contract.Kind { return quickBackoff{k} }})
		}
		ms = append(ms, m)
	}
	ms = append(ms,
		contract.Manifest{ID: meterID, Slots: []string{"meter"}, Apply: func(c contract.Ctx) error {
			_, err := c.Registry().Meter(meterID, w.m)
			return err //nolint:wrapcheck
		}},
		contract.Manifest{ID: obsID, Slots: []string{"observer"}, Apply: func(c contract.Ctx) error {
			_, err := c.Registry().Observer(obsID, w.obs)
			return err //nolint:wrapcheck
		}},
	)
	cfg := o.authCfg
	if cfg == "" {
		cfg = authConfig
	}
	entries := []pluginrt.Entry{
		{ID: typesafesystemone.ID},
		{ID: statickeys.ID, Config: json.RawMessage(cfg)},
		{ID: systemone.ID},
		{ID: typesafe.ID},
		{ID: meterID},
		{ID: obsID},
	}
	for _, id := range o.enabled {
		entries = append(entries, pluginrt.Entry{ID: id})
	}
	log := slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w.g = hook.NewGuard(log)
	rt, err := pluginrt.New(ms, w.g, log)
	if err != nil {
		t.Fatal(err)
	}
	w.rt = rt
	if err := rt.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	for _, s := range rt.Statuses() {
		if slices.ContainsFunc(entries, func(e pluginrt.Entry) bool { return e.ID == s.ID }) && s.State != contract.PluginActive {
			t.Fatalf("plugin %s is %s, want active: %s", s.ID, s.State, s.Why)
		}
	}
	table, err := account.New(o.accounts)
	if err != nil {
		t.Fatal(err)
	}

	eo := o.eng
	eo.AllowMemoryOnlyState = true
	w.eng, err = engine.New(rt, table, persist.NewSaver(rt, table, w.g, log), w.g, log, eo, entries)
	return err //nolint:wrapcheck
}

func newWorld(t *testing.T, accts []account.Account) *world {
	t.Helper()
	return newWorldWith(t, options{accounts: accts})
}

func newWorldWith(t *testing.T, o options) *world {
	t.Helper()
	w := &world{t: t, logs: &logBuf{}, m: &meter{refuse: o.refuse}, obs: &observer{}, wrote: &tee{}}
	if err := w.plugins(o); err != nil {
		t.Fatalf("engine.New: %v", err)
	}
	w.wrote.next = w.eng
	w.srv = httptest.NewServer(w.wrote)
	t.Cleanup(w.finish)
	return w
}

func worldOn(t *testing.T, u *upstream) *world {
	t.Helper()
	return newWorld(t, []account.Account{account1("a1", u.base(), upKey)})
}

func worldOnWith(t *testing.T, u *upstream, o options) *world {
	t.Helper()
	if o.accounts == nil {
		o.accounts = []account.Account{account1("a1", u.base(), upKey)}
	}
	return newWorldWith(t, o)
}

func (w *world) finish() {
	w.once.Do(func() {
		w.srv.Close()
		if err := w.rt.Stop(context.Background()); err != nil {
			w.t.Errorf("stop the runtime: %v", err)
		}
	})
}

func (w *world) records() []contract.Record {
	w.finish()
	w.obs.mu.Lock()
	defer w.obs.mu.Unlock()
	return slices.Clone(w.obs.recs)
}

func (w *world) failures() []contract.Record {
	var out []contract.Record
	for _, r := range w.records() {
		if r.Kind == contract.RecordCallFailure {
			out = append(out, r)
		}
	}
	return out
}

func (w *world) wantFailures(want ...contract.OutcomeKind) []contract.Record {
	w.t.Helper()
	fs := w.failures()
	var got []contract.OutcomeKind
	for _, f := range fs {
		got = append(got, f.Outcome)
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("call failure outcomes %v, want %v\nlogs: %s", got, want, w.logs.String())
	}
	return fs
}

type req struct {
	body   []byte
	key    string
	header map[string]string
}

func (w *world) do(ctx context.Context, q req) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, w.srv.URL+typesafesystemone.Path, bytes.NewReader(q.body))
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	if q.key != "" {
		r.Header.Set("Authorization", "Bearer "+q.key)
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	return w.srv.Client().Do(r) //nolint:wrapcheck
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (w *world) send(q req) reply {
	w.t.Helper()
	res, err := w.do(context.Background(), q)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			w.t.Error(err)
		}
	}()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return reply{status: res.StatusCode, header: res.Header, body: b}
}

func (w *world) call(body []byte) reply {
	w.t.Helper()
	return w.send(req{body: body, key: callerKey})
}

type nativeError struct {
	Detail struct {
		ErrorType string `json:"error_type"`
		Code      string `json:"code,omitempty"`
		Message   string `json:"message"`
	} `json:"detail"`
}

func wantError(t *testing.T, r reply, status int, errorType string) string {
	t.Helper()
	if r.status != status {
		t.Fatalf("status %d, want %d; body %s", r.status, status, r.body)
	}
	dec := json.NewDecoder(bytes.NewReader(r.body))
	dec.DisallowUnknownFields()
	var e nativeError
	if err := dec.Decode(&e); err != nil {
		t.Fatalf("error body %s is not TypeSafe's native shape: %v", r.body, err)
	}
	if e.Detail.ErrorType != errorType {
		t.Fatalf("detail.error_type %q, want %q (body %s)", e.Detail.ErrorType, errorType, r.body)
	}
	return e.Detail.Message
}

type tee struct {
	next http.Handler
	mu   sync.Mutex
	buf  bytes.Buffer
}

func (t *tee) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.next.ServeHTTP(&teeWriter{ResponseWriter: w, t: t}, r)
}

func (t *tee) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

type teeWriter struct {
	http.ResponseWriter
	t *tee
}

func (w *teeWriter) Write(p []byte) (int, error) {
	w.t.mu.Lock()
	w.t.buf.Write(p)
	w.t.mu.Unlock()
	return w.ResponseWriter.Write(p) //nolint:wrapcheck
}

func (w *teeWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *teeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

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

type upstream struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies [][]byte
	keys   []string
}

func newUpstream(t *testing.T, h func(w http.ResponseWriter, r *http.Request, key string)) *upstream {
	t.Helper()
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("fake upstream: read the request: %v", err)
			return
		}
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		u.mu.Lock()
		u.bodies = append(u.bodies, b)
		u.keys = append(u.keys, key)
		u.mu.Unlock()

		if r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" {
			t.Errorf("fake upstream: %s %q", r.Method, r.URL.Path)
		}
		h(w, r, key)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func replying(t *testing.T, status int, body []byte) *upstream {
	t.Helper()
	return newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		jsonReply(w, status, body)
	})
}

func (u *upstream) base() string { return u.srv.URL + "/v1" }

func (u *upstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.bodies)
}

func (u *upstream) got(i int) ([]byte, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.bodies[i], u.keys[i]
}

func (u *upstream) countKey(key string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, k := range u.keys {
		if k == key {
			n++
		}
	}
	return n
}

func jsonReply(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		return
	}
}

func readSample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func okRequest(t *testing.T) []byte { t.Helper(); return readSample(t, "systemone_request.json") }
func okReply(t *testing.T) []byte   { t.Helper(); return readSample(t, "systemone_reply.json") }
func reply400(t *testing.T) []byte  { t.Helper(); return readSample(t, "systemone_400.json") }

const (
	twoQuestions = `{"model":"jev-latest","state":{"message":"今天天气很好，我很开心"},"questions":{` +
		`"positive":{"type":"noul","instructions":"Does message express a positive mood?"},` +
		`"negative":{"type":"noul","instructions":"Does message express a negative mood?"}}}`
	shortReply = `{"model":"jev-1.14.0","answers":{"positive":{"type":"noul","noul":0.98}},"usage":{"input_tokens":300,"output_tokens":20}}`
)

const usage429 = `{"model":"jev","usage":{"input_tokens":120,"output_tokens":2}}`

const body500 = `{"detail":"Internal Server Error"}`

type tokens struct{ in, out float64 }

func wantTokens(t *testing.T, u contract.Usage, want tokens) {
	t.Helper()
	got := tokens{u[systemone.InputTokens].Value, u[systemone.OutputTokens].Value}
	if got != want {
		t.Fatalf("usage %+v, want %+v (%v)", got, want, u)
	}
	for name, q := range u {
		if q.Value > 0 && q.Source != contract.SourceMeasured {
			t.Fatalf("usage %s source %s, want measured", name, q.Source)
		}
	}
}

func (w *world) settledOnce() contract.Usage {
	w.t.Helper()
	w.finish()
	m := w.m.snapshot()
	if !slices.Equal(m.journal, []string{"Reserve", "Record", "Settle"}) {
		w.t.Fatalf("meter journal %v, want Reserve, Record, Settle once each", m.journal)
	}
	return m.recorded[0]
}

func (w *world) refundedOnce() {
	w.t.Helper()
	w.finish()
	m := w.m.snapshot()
	if !slices.Equal(m.journal, []string{"Reserve", "Refund"}) {
		w.t.Fatalf("meter journal %v, want Reserve then Refund", m.journal)
	}
}

func waitFor(ch <-chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}
