package engine

import (
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type AdminModel struct {
	Model    string
	Strategy string
	Fallback []string
	Policy   string
	Policies []string
}

type AdminPolicy struct {
	Name   string
	Base   string
	Plugin string
	Table  contract.PolicyTable
}

type AdminProject struct {
	Name                                   string
	Policy                                 string
	Deadline                               *time.Duration
	Models                                 []string
	MaxConcurrency, QueueLimit, QueueWaitS *int
	Accounts                               []string
	Stored                                 bool
}

type AdminFlags struct {
	ProxySet            bool
	AllowDirectKeys     bool
	ForwardAllHeaders   bool
	ExposeAccountHeader bool
}

type AdminView struct {
	e       *Engine
	set     *pluginrt.Set
	opts    Options
	release func()
}

func (e *Engine) AdminView() *AdminView {
	e.publishMu.RLock()
	set, release := e.rt.Acquire()
	opts := cloneOptions(*e.opts.Load())
	e.publishMu.RUnlock()
	return &AdminView{e: e, set: set, opts: opts, release: release}
}

func cloneOptions(o Options) Options {
	o.Models = maps.Clone(o.Models)
	for name, m := range o.Models {
		m.Policies, m.Fallback = slices.Clone(m.Policies), slices.Clone(m.Fallback)
		o.Models[name] = m
	}
	o.Policies = maps.Clone(o.Policies)
	o.Projects = maps.Clone(o.Projects)
	for name, project := range o.Projects {
		project.Deadline, project.Models, project.Accounts = copyOf(project.Deadline), slices.Clone(project.Models), slices.Clone(project.Accounts)
		o.Projects[name] = project
	}
	o.policyTables = maps.Clone(o.policyTables)
	o.modelKeys = maps.Clone(o.modelKeys)
	return o
}

func (v *AdminView) Release() { v.release() }

func (v *AdminView) DetailLimit() int { return v.opts.DetailLimit }

func (v *AdminView) Flags() AdminFlags {
	return AdminFlags{
		ProxySet: v.opts.Proxy != "", AllowDirectKeys: v.opts.AllowDirectKeys,
		ForwardAllHeaders: v.opts.ForwardAllHeaders, ExposeAccountHeader: v.opts.ExposeAccountHeader,
	}
}

func (v *AdminView) Models() []AdminModel {
	out := make([]AdminModel, 0, len(v.opts.Models))
	for _, name := range slices.Sorted(maps.Keys(v.opts.Models)) {
		p := v.opts.Models[name]
		m := AdminModel{Model: name, Strategy: p.Strategy, Fallback: slices.Clone(p.Fallback), Policy: p.Policy, Policies: slices.Clone(p.Policies)}
		if m.Policy == "" {
			m.Policy = contract.StandardPolicy
		}
		if m.Fallback == nil {
			m.Fallback = []string{}
		}
		out = append(out, m)
	}
	return out
}

func (v *AdminView) Policies() []AdminPolicy {
	plugins := v.set.Policies()
	out := make([]AdminPolicy, 0, len(v.opts.policyTables))
	for _, name := range slices.Sorted(maps.Keys(v.opts.policyTables)) {
		p := AdminPolicy{Name: name, Table: clonePolicyTable(v.opts.policyTables[name])}
		if part, ok := plugins[name]; ok {
			p.Plugin = part.PluginID
		} else if def, ok := v.opts.Policies[name]; ok {
			p.Base = def.Base
		}
		out = append(out, p)
	}
	return out
}

func (v *AdminView) Projects() []AdminProject {
	out := make([]AdminProject, 0, len(v.opts.Projects))
	for _, name := range slices.Sorted(maps.Keys(v.opts.Projects)) {
		project := v.opts.Projects[name]
		out = append(out, AdminProject{
			Name: name, Policy: project.Policy, Deadline: copyOf(project.Deadline), Models: slices.Clone(project.Models),
			MaxConcurrency: written(project.Written.MaxConcurrency, project.Limits.MaxConcurrency),
			QueueLimit:     written(project.Written.QueueLimit, project.Limits.QueueLimit),
			QueueWaitS:     written(project.Written.QueueWait, int(project.Limits.QueueWait/time.Second)),
			Accounts:       slices.Clone(project.Accounts),
			Stored:         project.Stored,
		})
	}
	return out
}

func written(set bool, n int) *int {
	if !set {
		return nil
	}
	return &n
}

func (v *AdminView) AuthPlugins() []string {
	parts := v.set.Auth()
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, p.PluginID)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (v *AdminView) Members() []string { return v.set.MemberIDs() }

func (v *AdminView) Service(name string) (provider string, service any, ok bool) {
	service, ok = v.set.Service(name)
	if !ok {
		return "", nil, false
	}
	provider, _ = v.set.ServiceProvider(name)
	return provider, service, true
}

func (v *AdminView) chatProtocol() string {
	in, ok := v.set.Ingress(contract.Route{Method: http.MethodPost, Path: chatCompletionsPath})
	if !ok {
		return ""
	}
	site := hook.Site{Method: hook.IngressOther, PluginID: in.PluginID}
	proto, err := hook.Do(v.e.g, site, func() (string, error) { return in.Impl.Protocol(), nil })
	if err != nil {
		return ""
	}
	return proto
}

func (v *AdminView) ModelsWithoutCallable(now time.Time) []string {
	accounts := v.e.accounts.ServedAccounts()
	proto := v.chatProtocol()
	reachable := make(map[string]bool, len(accounts))
	protos := v.set.UpstreamProtocols()
	for _, a := range accounts {
		reachable[a.ID] = chatReachable(v.set, protos, proto, a.Adapter)
	}
	spellings := [2]spellingPool{newSpellingPool(), newSpellingPool()}
	names := map[string]struct{}{}
	for key := range v.opts.modelKeys {
		names[key] = struct{}{}
	}
	for _, a := range accounts {
		if a.Template {
			continue
		}
		pool := &spellings[1]
		if reachable[a.ID] {
			pool = &spellings[0]
		}
		pool.add(a)
		for _, name := range append(slices.Clone(a.Configured), a.Auto...) {
			names[modelkey.Key(name)] = struct{}{}
		}
	}
	var out []string
	for key := range names {
		if v.callable(key, now, spellings) {
			continue
		}
		out = append(out, v.spelling(key, spellings))
	}
	slices.Sort(out)
	return out
}

func (v *AdminView) callable(key string, now time.Time, spellings [2]spellingPool) bool {
	cands, _ := v.e.accounts.Candidates(v.spelling(key, spellings), now, nil, nil)
	for _, c := range cands {
		if shut, _ := v.e.breakers.Look(c.Account.ID, c.Generation, now); !shut {
			return true
		}
	}
	return false
}

func (v *AdminView) spelling(key string, spellings [2]spellingPool) string {
	for _, pool := range spellings {
		if _, ok := pool.hand[key]; ok {
			return pickSpelling(v.opts, key, pool.hand, pool.auto)
		}
		if _, ok := pool.auto[key]; ok {
			return pickSpelling(v.opts, key, pool.hand, pool.auto)
		}
	}
	return pickSpelling(v.opts, key, nil, nil)
}

type spellingPool struct {
	hand, auto map[string]routableModel
}

func newSpellingPool() spellingPool {
	return spellingPool{hand: map[string]routableModel{}, auto: map[string]routableModel{}}
}

func (p *spellingPool) add(a account.ServedAccount) {
	for _, name := range a.Configured {
		key := modelkey.Key(name)
		if cur, ok := p.hand[key]; !ok || a.ID < cur.owner {
			p.hand[key] = routableModel{key: key, spelling: name, owner: a.ID}
		}
	}
	for _, name := range a.Auto {
		key := modelkey.Key(name)
		if cur, ok := p.auto[key]; !ok || a.ID < cur.owner {
			p.auto[key] = routableModel{key: key, spelling: name, owner: a.ID}
		}
	}
}

func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func clonePolicyTable(t contract.PolicyTable) contract.PolicyTable {
	return contract.PolicyTable{
		RetryBudget: copyOf(t.RetryBudget), MaxRounds: copyOf(t.MaxRounds),
		BackoffBase: copyOf(t.BackoffBase), BackoffMax: copyOf(t.BackoffMax),
		RoundWaitMax: copyOf(t.RoundWaitMax), StallWindow: copyOf(t.StallWindow),
		Deadline: copyOf(t.Deadline), Fallback: copyOf(t.Fallback), OnFull: copyOf(t.OnFull),
		Pushback: copyOf(t.Pushback), Unreached: copyOf(t.Unreached), Transient: copyOf(t.Transient),
		SourceDead: copyOf(t.SourceDead), RequestRejected: copyOf(t.RequestRejected),
	}
}
