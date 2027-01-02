package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const SlotEngine = "engine"

const (
	EventSafetyRefusal  = "safety_refusal"
	EventWatchdog       = "stream_watchdog"
	EventHoldLimit      = "stream_hold_limit"
	EventHeldIncomplete = "stream_held_incomplete"
	EventKeepalive      = "stream_keepalive"
	EventKeepalivePanic = "stream_keepalive_panic"

	EventKindMissing = "kind_missing"

	EventAdapterMissing = "skip_adapter_missing"

	EventAdapterProtocolFailed = "skip_adapter_protocol_failed"

	EventRetry = "retry"

	EventRoundWait = "round_wait"

	EventRoundWaitTooLong = "round_wait_too_long"

	EventAdmissionRejected = "admission_rejected"

	EventAdmissionExhausted = "admission_exhausted"

	EventAdmittedUnusable = "admitted_unusable"

	EventStrategyMissing = "strategy_missing"

	EventAffinityKept = "affinity_kept"

	EventAffinitySkipped = "affinity_skipped"

	EventAffinityRecorded = "affinity_recorded"

	EventAffinityDropped = "affinity_dropped"

	EventSessionTooLong = "session_too_long"

	EventStalled = "stalled"

	EventTranslatorUnsupported = "skip_translator_unsupported"

	EventTranslatorMissing = "skip_translator_missing"

	EventAccountFail = "account_fail_error"

	EventAccountQuota = "account_quota_error"

	EventAccountGone = "account_gone"

	EventAccountStale = "account_stale"

	EventDirectKeyTranslationFailed = "direct_key_translation_failed"

	EventDirectKeyModelRefused = "direct_key_model_refused"

	EventDirectKeyFlagWithoutKey = "direct_key_flag_without_key"

	EventEnginePanic = "engine_panic"

	EventModelNotFound = "model_not_found"

	EventModelDiscoverySucceeded   = "model_discovery_succeeded"
	EventModelDiscoveryFailed      = "model_discovery_failed"
	EventModelDiscoveryDiscarded   = "model_discovery_discarded"
	EventModelDiscoveryAbandoned   = "model_discovery_abandoned"
	EventModelDiscoveryStopTimeout = "model_discovery_stop_timeout"
	EventModelDiscoveryFileFailed  = "model_discovery_file_failed"
	EventModelDiscoveryInvalid     = "model_discovery_invalid"

	EventModelLeftServed = "model_left_served"

	EventModelListServed  = "model_list_served"
	EventModelListRefused = "model_list_refused"
)

type Engine struct {
	rt       *pluginrt.Runtime
	accounts *account.Table

	breakers *breaker.Table

	admit *admission.Table
	gov   *admission.Table

	progress progress
	g        *hook.Guard
	log      *slog.Logger

	opts atomic.Pointer[Options]

	publishMu sync.RWMutex

	saver *persist.Saver

	reloadMu sync.Mutex

	entries []pluginrt.Entry

	pluginCheck func(*pluginrt.Set) error

	flight       flightTable
	watch        atomic.Pointer[liveWatch]
	ids          hook.CallIDs
	quotaUses    quotaUses
	processStart time.Time
	recordOrder  atomic.Uint64
}

type Options struct {
	Proxy string

	AllowDirectKeys bool

	ForwardAllHeaders bool

	ExposeAccountHeader bool

	AllowMemoryOnlyState bool

	DetailLimit int

	Models map[string]ModelPolicy

	Policies     map[string]PolicyDefinition
	Projects     map[string]Project
	ProjectNames []string
	policyTables map[string]contract.PolicyTable
	modelKeys    map[string]string
}

func (o Options) modelPolicy(name string) ModelPolicy {
	if own, ok := o.modelKeys[modelkey.Key(name)]; ok {
		return o.Models[own]
	}
	return ModelPolicy{}
}

type Project struct {
	Policy   string
	Deadline *time.Duration
	Models   []string
	Limits   admission.Limits
	Written  LimitFields
	Accounts []string
	Stored   bool
}

type LimitFields struct{ MaxConcurrency, QueueLimit, QueueWait bool }

type ModelPolicy struct {
	Policy   string
	Policies []string
	Fallback []string

	Strategy string

	Affinity Affinity
}

type Affinity uint8

const (
	AffinityAuto Affinity = iota

	AffinitySession

	AffinityTurn

	AffinityOff
)

var errNoAuth = errors.New("engine: no auth plugin is enabled, Godwit does not start: " +
	"with none every call would be refused with 401")

var errNoIngress = errors.New("engine: no ingress plugin is enabled, Godwit does not start: " +
	"with none every request would be answered 404")

func checkSet(set *pluginrt.Set, opts Options) (persist.Choice, error) {
	if len(set.Auth()) == 0 {
		return persist.Choice{}, errNoAuth
	}
	if !set.HasIngress() {
		return persist.Choice{}, errNoIngress
	}
	for _, model := range slices.Sorted(maps.Keys(opts.Models)) {
		name := opts.Models[model].Strategy
		if _, ok := set.Strategy(name); name != "" && !ok {
			return persist.Choice{}, fmt.Errorf("engine: model %q has the strategy %q, which no enabled plugin registers", model, name)
		}
	}
	choice, err := persist.Select(set, opts.AllowMemoryOnlyState)
	if err != nil {
		return persist.Choice{}, fmt.Errorf("engine: %w", err)
	}
	return choice, nil
}

func New(rt *pluginrt.Runtime, accounts *account.Table, saver *persist.Saver, g *hook.Guard, log *slog.Logger, opts Options, entries []pluginrt.Entry) (*Engine, error) {
	if rt == nil || accounts == nil || saver == nil || g == nil || log == nil {
		return nil, errors.New("engine: New needs a plugin runtime, an account table, a saver, a guard and a logger")
	}
	log = slog.New(redact.WrapHandler(log.Handler()))
	set, release := rt.Acquire()
	defer release()
	if _, err := checkSet(set, opts); err != nil {
		return nil, err
	}
	var err error
	if opts.DetailLimit, err = normalizeDetailLimit(opts.DetailLimit); err != nil {
		return nil, err
	}
	opts, err = preparePolicies(set, opts, g, log)
	if err != nil {
		return nil, err
	}
	if err := prepareProjects(opts, log); err != nil {
		return nil, err
	}
	plan, err := account.NewPlan(accounts.Accounts(), parseAccount(set, g), lister(set))
	if err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	accounts.Apply(plan)
	warnUnservedModels(log, opts, accounts.ServedKeys(), func(event string) { g.Count(hook.Key{Slot: SlotEngine, Event: event}) })
	warnUnknownAccounts(log, opts, accountIDs(accounts.Accounts()))
	e := &Engine{rt: rt, accounts: accounts, saver: saver, g: g, log: log, entries: slices.Clone(entries), processStart: time.Now()}

	if e.breakers, err = breaker.New(log, e.count); err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	e.breakers.SetOrder(func() uint64 { return e.recordOrder.Add(1) })
	accounts.SetReporter(func() uint64 { return e.recordOrder.Add(1) }, nil, func() account.ReportTarget { return e.changeTarget(nil, contract.CauseReload, "", 0) })
	e.admit = admission.New()
	e.gov = admission.New()
	e.gov.Configure(projectLimits(opts.Projects))
	e.opts.Store(&opts)
	return e, nil
}

func (e *Engine) setOptions(opts Options) { e.opts.Store(&opts) }

func projectLimits(projects map[string]Project) map[string]admission.Limits {
	out := make(map[string]admission.Limits, len(projects))
	for name, p := range projects {
		out[name] = p.Limits
	}
	return out
}

func warnUnservedModels(log *slog.Logger, opts Options, served map[string]struct{}, count func(string)) {
	for _, model := range slices.Sorted(maps.Keys(opts.Models)) {
		for _, fallback := range opts.Models[model].Fallback {
			if _, ok := served[modelkey.Key(fallback)]; !ok {
				count(EventFallbackUnserved)
				log.Warn("fallback model has no serving account", "model", redact.ManagementSecrets(model), "fallback", redact.ManagementSecrets(fallback))
			}
		}
		if _, ok := served[modelkey.Key(model)]; !ok {
			log.Warn("models configuration names a model no account serves", "model", redact.ManagementSecrets(model))
		}
	}
	warnProjectModels(log, opts, served)
}

func warnProjectModels(log *slog.Logger, opts Options, served map[string]struct{}) {
	for _, name := range slices.Sorted(maps.Keys(opts.Projects)) {
		proj := &projectRef{name: name, Project: opts.Projects[name]}
		for _, model := range proj.Models {
			if _, ok := served[modelkey.Key(model)]; !ok {
				log.Warn("project model list names a model no account serves", "project", redact.ManagementSecrets(name), "model", redact.ManagementSecrets(model))
			}
			for _, fallback := range opts.modelPolicy(model).Fallback {
				if !proj.allows(fallback) {
					log.Warn("project model list leaves out a fallback model", "project", redact.ManagementSecrets(name), "model", redact.ManagementSecrets(model), "fallback", redact.ManagementSecrets(fallback))
				}
			}
		}
	}
}

func warnUnknownAccounts(log *slog.Logger, opts Options, ids []string) {
	for _, name := range slices.Sorted(maps.Keys(opts.Projects)) {
		for _, id := range opts.Projects[name].Accounts {
			if !slices.Contains(ids, id) {
				log.Warn("project account list names an account that does not exist", "project", redact.ManagementSecrets(name), "account", redact.ManagementSecrets(id))
			}
		}
	}
}

func parseAccount(set *pluginrt.Set, g *hook.Guard) func(adapter string, settings json.RawMessage) (any, error) {
	return func(adapter string, settings json.RawMessage) (any, error) {
		up, ok := set.Upstream(adapter)
		if !ok {
			return nil, fmt.Errorf("adapter %q is not in the plugin set", adapter)
		}
		site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}
		parsed, err := hook.Do(g, site, func() (any, error) { return up.Impl.ParseAccount(settings) })
		if err != nil {
			return nil, fmt.Errorf("ParseAccount of adapter %q: %w", adapter, err)
		}

		if parsed == nil {
			return nil, fmt.Errorf("ParseAccount of adapter %q gave no result and no error", adapter)
		}
		return parsed, nil
	}
}

func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.publishMu.RLock()
	set, release := e.rt.Acquire()
	opts := *e.opts.Load()
	e.publishMu.RUnlock()
	defer release()
	route := contract.Route{Method: r.Method, Path: r.URL.Path}
	if in, ok := set.Ingress(route); ok {

		c := newRun(e, set, in, w, r)
		c.opts = opts
		c.serve() //nolint:contextcheck
		return
	}
	if h, ok := set.API(route); ok {
		e.g.Handler(h.PluginID, h.Impl).ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func (e *Engine) AccountState(now time.Time) contract.State {
	return e.accounts.Snapshot(now)
}

func (e *Engine) count(event string) {
	e.g.Count(hook.Key{Slot: SlotEngine, Event: event})
}
