package chat_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
	"github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	chatkind "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
)

const (
	model     = "glm-5.3-flash"
	callerKey = "sk-caller-e2e"

	upKey   = "sk-upstream-e2e"
	meterID = "e2e-meter"
	obsID   = "e2e-observer"
)

var authConfig = `{"keys":[{"id":"lab-a","key":"` + callerKey + `","tenant":"lab","group":"default"}]}`

const (
	byokKey  = "tok-byok-e2e"
	plainKey = "tok-plain-e2e"

	userKey = "tok-user-up-e2e"

	templateID = "tpl"
)

var byokAuthConfig = `{"keys":[` +
	`{"id":"user-a","key":"` + byokKey + `","tenant":"lab","group":"default","direct_key":true,"projects":["p1"],"tags":{"team":"red"}},` +
	`{"id":"user-b","key":"` + plainKey + `"}]}`

type meter struct {
	mu       sync.Mutex
	journal  []string
	reserves int

	calls    []*contract.Call
	recorded []contract.Usage
	settled  []contract.Settlement
	refunds  int

	refuse func(context.Context) error
}

func (m *meter) note(s string) {
	m.journal = append(m.journal, s)
}

func (m *meter) Reserve(ctx context.Context, call *contract.Call) error {
	m.mu.Lock()
	m.note("Reserve")
	m.reserves++
	m.calls = append(m.calls, call)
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
		journal: slices.Clone(m.journal), reserves: m.reserves, calls: slices.Clone(m.calls),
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

type quickBackoff struct{ contract.ContinuableKind }

func (q quickBackoff) Defaults() contract.GovernanceDefaults {
	d := q.ContinuableKind.Defaults()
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

	dropKey bool
}

var _ contract.StreamIngress = (*outcomes)(nil)

func (o *outcomes) Receive(ctx context.Context, r *http.Request) (contract.Envelope, error) {
	env, err := o.Ingress.Receive(ctx, r)
	if o.dropKey {
		env.UpstreamKey = contract.Credential{}
	}
	return env, err //nolint:wrapcheck
}

func (o *outcomes) add(oc contract.Outcome) {
	o.mu.Lock()
	o.seen = append(o.seen, oc)
	o.mu.Unlock()
}

func (o *outcomes) WriteOutcome(ctx context.Context, w http.ResponseWriter, oc contract.Outcome) error {
	o.add(oc)
	return o.Ingress.WriteOutcome(ctx, w, oc) //nolint:wrapcheck
}

func (o *outcomes) OpenStream(ctx context.Context, w http.ResponseWriter, call *contract.Call) (contract.StreamWriter, error) {
	si, ok := o.Ingress.(contract.StreamIngress)
	if !ok {
		return nil, errors.New("e2e: the real ingress cannot stream")
	}
	sw, err := si.OpenStream(ctx, w, call)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	return &outcomeWriter{StreamWriter: sw, o: o}, nil
}

type outcomeWriter struct {
	contract.StreamWriter
	o *outcomes
}

func (s *outcomeWriter) Fail(ctx context.Context, oc contract.Outcome) error {
	s.o.add(oc)
	return s.StreamWriter.Fail(ctx, oc) //nolint:wrapcheck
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
	admin    *config.Admin
	accounts []account.Account
	noAuth   bool
	authCfg  string
	wrapUp   func(contract.Upstream) contract.Upstream

	eng engine.Options

	extra []contract.Manifest

	enabled []string

	pluginConfig map[string]json.RawMessage

	ingressDropsUpstreamKey bool

	wantFail []string

	stored *store.Store

	refuse func(context.Context) error
}

type hostIdentities struct {
	w  *world
	st *store.Store
}

func (h hostIdentities) AuthSnapshot() *store.AuthSnapshot {
	return h.st.AuthSnapshot().WithConfigProjects(func(name string) bool { return h.w.eng.ConfiguresProject(name) })
}

type hostTags struct{ w *world }

func (h hostTags) AccountSourceTags() authapi.AccountSourceTagsSnapshot {
	return authapi.AccountSourceTagsSnapshot(h.w.acct.SourceTags())
}

type world struct {
	t     *testing.T
	logs  *logBuf
	g     *hook.Guard
	rt    *pluginrt.Runtime
	acct  *account.Table
	eng   *engine.Engine
	m     *meter
	obs   *observer
	outs  *outcomes
	spy   *authSpy
	srv   *httptest.Server
	wrote *tee

	adminToken string

	once sync.Once
}

var chatAdminHash = sync.OnceValues(func() (string, error) {
	return store.HashPassword("test-password-1")
})

func openAdmin(t *testing.T, dir string) (st *store.Store, token string) {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	hash, err := chatAdminHash()
	if err != nil {
		t.Fatal(err)
	}
	actor := store.AuditActor{AuthMethod: store.AuthCLIOffline}
	user, err := st.InitFirstAdminWithHash("admin", hash, actor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, _, err = st.CreateToken(user.ID, "e2e", nil, nil, actor, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return st, token
}

func account1(id, base, key string) account.Account {
	return account.Account{
		ID: id, Adapter: openaicompat.Name, Models: []string{model},
		Credential: contract.NewCredential([]byte(key)),
		Settings:   json.RawMessage(`{"base_url":"` + base + `"}`),
	}
}

func templateAccount(id, base string) account.Account {
	return account.Account{
		ID: id, Adapter: openaicompat.Name, Models: []string{model}, Template: true,
		Settings: json.RawMessage(`{"base_url":"` + base + `"}`),
	}
}

func (w *world) plugins(o options) error {
	t := w.t
	t.Helper()
	var ms []contract.Manifest
	for _, m := range contract.Registered() {
		switch m.ID {
		case openaicompat.ID:
			m = wrapManifest(m, wrapReg{up: o.wrapUp})
		case openaichat.ID:
			m = wrapManifest(m, wrapReg{in: func(in contract.Ingress) contract.Ingress {
				w.outs = &outcomes{Ingress: in, dropKey: o.ingressDropsUpstreamKey}
				return w.outs
			}})
		case statickeys.ID:
			m = wrapManifest(m, wrapReg{auth: func(a contract.Auth) contract.Auth {
				w.spy = &authSpy{Auth: a}
				return w.spy
			}})
		case chatkind.ID:
			m = wrapManifest(m, wrapReg{kind: func(k contract.Kind) contract.Kind { return quickBackoff{k.(contract.ContinuableKind)} }})
		}
		ms = append(ms, m)
	}
	ms = append(ms, o.extra...)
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
	entries := []pluginrt.Entry{{ID: openaichat.ID}}
	for _, id := range o.enabled {
		entries = append(entries, pluginrt.Entry{ID: id, Config: o.pluginConfig[id]})
	}
	if !o.noAuth {
		cfg := o.authCfg
		if cfg == "" {
			cfg = authConfig
		}
		entries = append(entries, pluginrt.Entry{ID: statickeys.ID, Config: json.RawMessage(cfg)})
	}
	for _, m := range o.extra {
		entries = append(entries, pluginrt.Entry{ID: m.ID})
	}
	entries = append(entries,
		pluginrt.Entry{ID: chatkind.ID},
		pluginrt.Entry{ID: openaicompat.ID},
		pluginrt.Entry{ID: meterID},
		pluginrt.Entry{ID: obsID},
	)
	log := slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w.g = hook.NewGuard(log)
	host := pluginrt.Host{Reads: []string{authapi.ServiceName, ledgerapi.ServiceName, authapi.StoredKeysService}, Provides: pricingtest.Services()}
	if o.stored != nil {
		host.Provides[authapi.AccountSourceTagsService], host.Provides[authapi.AdminAuthSnapshotService] = hostTags{w}, hostIdentities{w, o.stored}
	}
	rt, err := pluginrt.NewWithHost(ms, w.g, log, host)
	if err != nil {
		t.Fatal(err)
	}
	w.rt = rt
	if err := rt.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	for _, s := range rt.Statuses() {
		if !slices.ContainsFunc(entries, func(e pluginrt.Entry) bool { return e.ID == s.ID }) {
			continue
		}
		want := contract.PluginActive
		if slices.Contains(o.wantFail, s.ID) {
			want = contract.PluginFailed
		}
		if s.State != want {
			t.Fatalf("plugin %s is %s, want %s: %s", s.ID, s.State, want, s.Why)
		}
	}
	accts := o.accounts
	if w.acct, err = account.New(accts); err != nil {
		t.Fatal(err)
	}

	eo := o.eng
	eo.AllowMemoryOnlyState = true
	w.eng, err = engine.New(rt, w.acct, persist.NewSaver(rt, w.acct, w.g, log), w.g, log, eo, entries)
	return err //nolint:wrapcheck
}

func newWorld(t *testing.T, o options) *world {
	t.Helper()
	w := &world{t: t, logs: &logBuf{}, m: &meter{refuse: o.refuse}, obs: &observer{}, wrote: &tee{}}
	if err := w.plugins(o); err != nil {
		t.Fatalf("engine.New: %v", err)
	}
	w.wrote.next = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" || strings.HasPrefix(r.URL.Path, "/v1/models/") {
			w.eng.ServeModelList(rw, r)
			return
		}
		w.eng.ServeHTTP(rw, r)
	})
	if o.admin != nil {
		identities, token := openAdmin(t, o.admin.StateDir)
		w.adminToken = token
		log := slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		h := admin.New(identities, o.admin.AllowRemote, w.eng, nil, nil, w.g, log)
		t.Cleanup(h.Close)
		model := w.wrote.next
		w.wrote.next = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/") {
				h.ServeHTTP(rw, r)
			} else {
				model.ServeHTTP(rw, r)
			}
		})
	}
	w.srv = httptest.NewServer(w.wrote)
	t.Cleanup(w.finish)
	return w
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

func (w *world) do(ctx context.Context, body string) (*http.Response, error) {
	return w.doHeaders(ctx, body, map[string]string{"Authorization": "Bearer " + callerKey})
}

func (w *world) doHeaders(ctx context.Context, body string, hdr map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.srv.URL+openaichat.Path, strings.NewReader(body))
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return w.srv.Client().Do(req) //nolint:wrapcheck
}

func (w *world) post(ctx context.Context, body string) *http.Response {
	w.t.Helper()
	res, err := w.do(ctx, body)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (w *world) call(body string) reply {
	w.t.Helper()
	res := w.post(context.Background(), body)
	defer func() {
		if err := res.Body.Close(); err != nil {
			w.t.Error(err)
		}
	}()
	return w.readAll(res)
}

func (w *world) callHeaders(body string, hdr map[string]string) reply {
	w.t.Helper()
	res, err := w.doHeaders(context.Background(), body, hdr)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			w.t.Error(err)
		}
	}()
	return w.readAll(res)
}

func (w *world) readAll(res *http.Response) reply {
	w.t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return reply{status: res.StatusCode, header: res.Header, body: b}
}

func (w *world) logLines() []map[string]any {
	w.t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(w.logs.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			w.t.Fatalf("a log line is not JSON: %v", err)
		}
		out = append(out, m)
	}
	return out
}

func (w *world) count(slot, plugin, event string) uint64 {
	return w.g.Counts()[hook.Key{Slot: slot, PluginID: plugin, Event: event}]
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

	heads []http.Header
}

func newUpstream(t *testing.T, h func(w http.ResponseWriter, r *http.Request, body []byte)) *upstream {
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
		u.heads = append(u.heads, r.Header.Clone())
		u.mu.Unlock()
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("fake upstream: path %q", r.URL.Path)
		}
		h(w, r, b)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func neverCalled(t *testing.T, name string) *upstream {
	t.Helper()
	return newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		t.Errorf("the upstream of %s got a request, which it must not", name)
		jsonReply(w, http.StatusInternalServerError, body500)
	})
}

func (u *upstream) base() string { return u.srv.URL + "/v1" }

func (u *upstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.bodies)
}

func (u *upstream) body(i int) []byte {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.bodies[i]
}

func (u *upstream) head(i int) http.Header {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.heads[i]
}

func (u *upstream) key(i int) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.keys[i]
}

func worldOn(t *testing.T, u *upstream, o options) *world {
	t.Helper()
	if o.accounts == nil {
		o.accounts = []account.Account{account1("a1", u.base(), upKey)}
	}
	return newWorld(t, o)
}

func sse(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	writeFrames(w, frames...)
}

func writeFrames(w http.ResponseWriter, frames ...string) {
	for _, f := range frames {
		if _, err := io.WriteString(w, f); err != nil {
			return
		}
		w.(http.Flusher).Flush()
	}
}

func jsonReply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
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

func frames(b []byte) []string {
	var out []string
	for _, f := range strings.SplitAfter(string(b), "\n\n") {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func glmFrames(t *testing.T) []string {
	t.Helper()
	fs := frames(readSample(t, "glm_stream.sse"))
	if len(fs) < 4 || fs[len(fs)-1] != "data: [DONE]\n\n" || !strings.Contains(fs[len(fs)-2], `"usage"`) {
		t.Fatalf("glm_stream.sse is not as recorded: %d frames", len(fs))
	}
	return fs
}

func openAIFrames(t *testing.T) (all []string, usageFrame string) {
	t.Helper()
	fs := glmFrames(t)
	body := fs[:len(fs)-2]
	finish := `data: {"id":"202610252001413da9d9e14e4d4044","created":1792929702,"object":"chat.completion.chunk","model":"glm-5.3-flash","choices":[{"index":0,"finish_reason":"stop","delta":{"role":"assistant","content":""}}]}` + "\n\n"
	usageFrame = `data: {"id":"202610252001413da9d9e14e4d4044","created":1792929702,"object":"chat.completion.chunk","model":"glm-5.3-flash","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150,"prompt_tokens_details":{"cached_tokens":100}}}` + "\n\n"
	all = append(slices.Clone(body), finish, usageFrame, "data: [DONE]\n\n")
	return all, usageFrame
}

func request(stream bool, extra string) string {
	b := `{"model":"` + model + `","messages":[{"role":"user","content":"回答一个字：好"}],"max_tokens":1024`
	if stream {
		b += `,"stream":true`
	}
	return b + extra + `}`
}

func val(u contract.Usage, name string) float64 { return u[name].Value }

type tokens struct{ in, out, cacheRead, cacheWrite, cacheWrite1h float64 }

func wantTokens(t *testing.T, u contract.Usage, want tokens) {
	t.Helper()
	got := tokens{
		val(u, chatkind.InputTokens), val(u, chatkind.OutputTokens),
		val(u, chatkind.CacheReadTokens), val(u, chatkind.CacheWriteTokens), val(u, chatkind.CacheWrite1hTokens),
	}
	if got != want {
		t.Fatalf("usage %+v, want %+v (%v)", got, want, u)
	}
	if q, given := u[chatkind.CacheWrite1hTokens]; given && q.Value == 0 {
		t.Fatalf("usage gives a zero 1-hour cache write: %v", u)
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
	if m.reserves != 1 || len(m.settled) != 1 || m.refunds != 0 || len(m.recorded) == 0 {
		w.t.Fatalf("meter journal %v, want one Reserve, Records and one Settle", m.journal)
	}
	if m.journal[0] != "Reserve" || m.journal[len(m.journal)-1] != "Settle" {
		w.t.Fatalf("meter journal %v", m.journal)
	}
	return m.recorded[len(m.recorded)-1]
}

func (w *world) refundedOnce() {
	w.t.Helper()
	w.finish()
	m := w.m.snapshot()
	if !slices.Equal(m.journal, []string{"Reserve", "Refund"}) {
		w.t.Fatalf("meter journal %v, want Reserve then Refund", m.journal)
	}
}

func readUntil(t *testing.T, r *bufio.Reader, s string) string {
	t.Helper()
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		b.WriteString(line)
		if strings.Contains(line, s) {
			return b.String()
		}
		if err != nil {
			t.Fatalf("read the reply before %q: %v; read %q", s, err, b.String())
		}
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
