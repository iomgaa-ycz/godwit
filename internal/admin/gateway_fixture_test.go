package admin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

var errFixtureRead = errors.New("fixture read failure")

type fakeCalls struct {
	mu    sync.Mutex
	calls []ledgerapi.AdminCall
	err   error
	start time.Time
	reads int
	hook  func(context.Context, time.Time) ([]ledgerapi.AdminCall, error)
	nows  []time.Time
}

func (f *fakeCalls) AdminCalls(ctx context.Context, now time.Time) ([]ledgerapi.AdminCall, error) {
	f.mu.Lock()
	f.reads++
	f.nows = append(f.nows, now)
	hook, calls, err := f.hook, f.calls, f.err
	f.mu.Unlock()
	if hook != nil {
		return hook(ctx, now)
	}
	return calls, err
}

func (f *fakeCalls) ProcessStart() time.Time { return f.start }

type fakeKeys struct {
	infos []authapi.KeyInfo
	err   error
	boom  any
	wait  chan struct{}
}

func (k fakeKeys) ListKeys(ctx context.Context) ([]authapi.KeyInfo, error) {
	if k.wait != nil {
		select {
		case <-k.wait:
		case <-ctx.Done():
		}
	}
	if k.boom != nil {
		panic(k.boom)
	}
	return k.infos, k.err
}

type fakeView struct {
	mu       sync.Mutex
	released int
	detail   int
	flags    engine.AdminFlags
	models   []engine.AdminModel
	policies []engine.AdminPolicy
	projects []engine.AdminProject
	auth     []string
	members  []string
	provider string
	service  any
	stored   any
	absent   bool
	without  []string
	nowSeen  []time.Time
}

func (v *fakeView) Release() {
	v.mu.Lock()
	v.released++
	v.mu.Unlock()
}
func (v *fakeView) DetailLimit() int                { return v.detail }
func (v *fakeView) Flags() engine.AdminFlags        { return v.flags }
func (v *fakeView) Models() []engine.AdminModel     { return v.models }
func (v *fakeView) Policies() []engine.AdminPolicy  { return v.policies }
func (v *fakeView) Projects() []engine.AdminProject { return v.projects }
func (v *fakeView) AuthPlugins() []string           { return v.auth }
func (v *fakeView) Members() []string               { return v.members }
func (v *fakeView) Service(name string) (string, any, bool) {
	if name == authapi.StoredKeysService {
		if owned, ok := v.stored.(interface{ pluginID() string }); ok {
			return owned.pluginID(), v.stored, true
		}
		return "store-keys", v.stored, v.stored != nil
	}
	return v.provider, v.service, !v.absent
}

func (v *fakeView) ModelsWithoutCallable(now time.Time) []string {
	v.mu.Lock()
	v.nowSeen = append(v.nowSeen, now)
	v.mu.Unlock()
	return v.without
}

type fakeManifests []pluginrt.ManifestInfo

func (m fakeManifests) Manifests() []pluginrt.ManifestInfo { return m }

type fakeReloads struct {
	mu   sync.Mutex
	last *watcher.LastReload
}

func (r *fakeReloads) LastReload() (watcher.LastReload, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil {
		return watcher.LastReload{}, false
	}
	return *r.last, true
}

type gatewayWorld struct {
	calls     *fakeCalls
	view      *fakeView
	manifests fakeManifests
	reloads   *fakeReloads
	events    ledgerapi.EventConfig
	views     int
}

func (w *gatewayWorld) config() ReadConfig {
	return ReadConfig{
		Version: "0.2.0", ConfigPath: "/etc/godwit/config.yaml", DataDir: "/var/lib/godwit", Listen: "127.0.0.1:8317",
		Calls: w.calls, Plugins: w.manifests, Reloads: w.reloads,
		Gateway: func() GatewayView { w.views++; return w.view },
		Events:  func() ledgerapi.EventConfig { return w.events },
	}
}

func fixtureCall(id, project string, stage contract.WaitStage) ledgerapi.AdminCall {
	return ledgerapi.AdminCall{ID: id, Start: stateFixtureNow.Add(-time.Minute), Project: project, Stage: stage, Phase: ledgerapi.PhaseOf(stage)}
}

func standardGateway() *gatewayWorld {
	retry := contract.Limit(3)
	unlimited := contract.Unlimited
	stall := contract.WaitForStall
	backoff, backoffMax, stallWindow := 2*time.Second, 90*time.Second, 5*time.Minute
	noDeadline, sixHours := time.Duration(0), 6*time.Hour
	zero, two, five, eight, thirty := 0, 2, 5, 8, 30
	fallback, onFull := true, contract.FullWait
	rule := contract.FailureRule{Retry: true, Count: false, MaxFailures: unlimited}
	return &gatewayWorld{
		calls: &fakeCalls{start: time.Date(2026, 1, 1, 0, 0, 0, 123456789, time.UTC), calls: []ledgerapi.AdminCall{
			fixtureCall("c1", "alpha", ""), fixtureCall("c2", "alpha", contract.WaitRound),
			fixtureCall("c3", "beta", contract.WaitAdmission), fixtureCall("c4", "", contract.WaitContinuation),
		}},
		view: &fakeView{
			detail: 64, flags: engine.AdminFlags{ProxySet: true, AllowDirectKeys: true, ExposeAccountHeader: true},
			models: []engine.AdminModel{
				{Model: "alpha-pro", Strategy: "smart", Fallback: []string{"beta-lite"}, Policy: "patient", Policies: []string{"patient", "standard"}},
				{Model: "beta-lite", Fallback: []string{}, Policy: "standard"},
			},
			policies: []engine.AdminPolicy{
				{Name: "patient", Base: "steady", Table: contract.PolicyTable{RetryBudget: &unlimited, BackoffBase: &backoff, Fallback: &fallback, OnFull: &onFull, Pushback: &rule}},
				{Name: "standard"},
				{Name: "steady", Plugin: "steady-policy", Table: contract.PolicyTable{RetryBudget: &retry, MaxRounds: &retry, BackoffMax: &backoffMax, RoundWaitMax: &stall, StallWindow: &stallWindow, Deadline: &noDeadline}},
			},
			projects: []engine.AdminProject{
				{Name: "eval", Policy: "patient", Deadline: &sixHours, Models: []string{"alpha-pro", "Beta-Lite"}, MaxConcurrency: &eight, QueueLimit: &zero, Accounts: []string{"b-2", "A-1"}},
				{Name: "night", Deadline: &noDeadline},
				{Name: "ops", Policy: "standard", MaxConcurrency: &two, QueueLimit: &five, QueueWaitS: &thirty},
			},
			auth: []string{"static-keys"}, members: []string{"chat", "openai-chat", "openai-compat", "smart", "static-keys", "steady-policy"},
			provider: "static-keys", without: []string{"beta-lite"},
			service: fakeKeys{infos: []authapi.KeyInfo{
				{ID: "team-b", Projects: []string{"web", "api"}, DirectKey: true, NoProject: "reject"},
				{ID: "team-a"},
			}},
		},
		manifests: fakeManifests{
			{ID: "acme-sink", Slots: []string{"sink"}},
			{ID: "chat", Slots: []string{"kind"}, Builtin: true},
			{ID: "openai-chat", Slots: []string{"ingress"}, Builtin: true},
			{ID: "openai-compat", Slots: []string{"upstream"}, Builtin: true},
			{ID: "smart", Slots: []string{"strategy"}, Builtin: true},
			{ID: "static-keys", Slots: []string{"auth"}, Builtin: true},
			{ID: "steady-policy", Slots: []string{"policy"}, Builtin: true},
		},
		reloads: &fakeReloads{},
		events:  ledgerapi.DefaultEventConfig(),
	}
}

type gatewayBackend struct {
	contractBackend
}

func (b *gatewayBackend) AdminAccounts(now time.Time) []engine.AdminAccount {
	a := b.account("a")
	locked := b.account("b")
	locked.CredentialLocked, locked.Callable = true, false
	cooling := b.account("c")
	cooling.CooldownUntil, cooling.CooldownReason, cooling.Callable = now.Add(time.Hour), "rate_limit", false
	if b.fixture == "gateway_status_empty" {
		return []engine.AdminAccount{}
	}
	return []engine.AdminAccount{a, locked, cooling}
}

func gatewayFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	h, key, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	w := standardGateway()
	switch name {
	case "gateway_status_reloaded":
		reason := "account file is invalid"
		w.reloads.last = &watcher.LastReload{At: time.Date(2026, 1, 1, 23, 59, 58, 987654321, time.UTC), Result: watcher.ReloadResult{
			Results:     []watcher.SourceResult{{Source: "config.yaml", Result: "applied"}, {Source: "b.json", Result: "invalid", Reason: &reason}},
			WatchErrors: []string{"accounts"},
		}}
	case "gateway_status_empty":
		w.calls.calls, w.view.without = nil, nil
	case "gateway_failure":
		w.calls.err = errFixtureRead
		w.view = nil
	case "gateway_config_no_service":
		w.view.absent = true
	case "gateway_config_mismatch":
		w.view.service = struct{}{}
	case "gateway_config_failed":
		w.view.service = fakeKeys{boom: "test-only-panic-marker"}
	case "gateway_config_error":
		w.view.service = fakeKeys{err: errors.New("test-only-error-marker")}
	case "gateway_config_partial":
		w.view.auth = []string{"static-keys", "token-auth"}
	case "gateway_config_empty":
		w.view.service = fakeKeys{}
		w.view.models, w.view.policies, w.view.projects = nil, []engine.AdminPolicy{{Name: "standard"}}, nil
		w.view.flags = engine.AdminFlags{}
	case "gateway_config_events":
		w.events = ledgerapi.EventConfig{
			SlowFirstToken: ledgerapi.SlowFirstTokenConfig{Threshold: 90 * time.Second}, MergeGap: 0,
			Budget: ledgerapi.EventBudget{Records: 11, Fragments: 12, Associations: 13, Summaries: 14, Inflight: 15, DetailItems: 16, Edges: 17, Hits: 18, Groups: 19, OutputBytes: 20},
		}
		w.view.detail = 8
	case "gateway_config_stored":
		w.view.auth = []string{"static-keys", "store-keys"}
		w.view.stored = fakeKeys{infos: []authapi.KeyInfo{{ID: "key_1", Projects: []string{"shared"}, NoProject: "personal"}}}
		w.view.projects = append(w.view.projects, engine.AdminProject{Name: "shared", Policy: "standard", Stored: true})
	case "gateway_plugins", "gateway_capabilities":
	case "gateway_capabilities_team":
		w.manifests = append(w.manifests, pluginrt.ManifestInfo{ID: "store-keys", Slots: []string{"auth"}, Builtin: true})
		w.view.members = append(w.view.members, "store-keys")
	case "gateway_capabilities_pricing":
		w.manifests = append(w.manifests, pluginrt.ManifestInfo{ID: "pricing", Slots: []string{"meter"}, Builtin: true})
		w.view.members = append(w.view.members, "pricing")
	case "gateway_capabilities_budgets":
		w.manifests = append(w.manifests, pluginrt.ManifestInfo{ID: "budgets", Slots: []string{"meter"}, Builtin: true})
		w.view.members = append(w.view.members, "budgets")
	case "gateway_capabilities_ledger":
		w.manifests = append(w.manifests, pluginrt.ManifestInfo{ID: "ledger", Slots: []string{"observer"}, Builtin: true})
		w.view.members = append(w.view.members, "ledger")
	case "gateway_status", "gateway_config":
	default:
		t.Fatalf("unknown gateway fixture %q", name)
	}
	var gateway func() GatewayView
	if w.view == nil {
		gateway = func() GatewayView { panic("fixture gateway failure") }
	}
	h.backend = &gatewayBackend{contractBackend{backend: *b, fixture: name}}
	w.config().apply(h)
	if gateway != nil {
		h.reads.Gateway = gateway
	}
	return h, key
}
