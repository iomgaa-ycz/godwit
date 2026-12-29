package engine

import (
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const (
	EventFallbackAttempt = "fallback_attempt"

	EventFailureLimit = "failure_limit"

	EventRoundLimit = "round_limit"

	EventFullWait = "full_wait"

	EventPolicyFailed = "policy_failed"

	EventPolicyRejected = "policy_rejected"

	EventFallbackUnserved = "fallback_unserved"

	EventFallbackFiniteBudget = "fallback_finite_budget"
)

type PolicyDefinition struct {
	Base  string
	Table contract.PolicyTable
}

type callPolicy struct {
	RetryBudget     contract.Limit
	MaxRounds       contract.Limit
	BackoffBase     time.Duration
	BackoffMax      time.Duration
	RoundWaitMax    time.Duration
	StallWindow     time.Duration
	Deadline        time.Duration
	Fallback        bool
	OnFull          contract.FullAction
	Pushback        contract.FailureRule
	Unreached       contract.FailureRule
	Transient       contract.FailureRule
	SourceDead      contract.FailureRule
	RequestRejected contract.FailureRule
}

func policyValue[T any](p *T, inherited T) T {
	if p != nil {
		return *p
	}
	return inherited
}

func policyPointer[T any](over, base *T) *T {
	if over == nil {
		over = base
	}
	if over == nil {
		return nil
	}
	v := *over
	return &v
}

func overlayPolicy(base, over contract.PolicyTable) contract.PolicyTable {
	return contract.PolicyTable{
		RetryBudget: policyPointer(over.RetryBudget, base.RetryBudget), MaxRounds: policyPointer(over.MaxRounds, base.MaxRounds),
		BackoffBase: policyPointer(over.BackoffBase, base.BackoffBase), BackoffMax: policyPointer(over.BackoffMax, base.BackoffMax),
		RoundWaitMax: policyPointer(over.RoundWaitMax, base.RoundWaitMax), StallWindow: policyPointer(over.StallWindow, base.StallWindow),
		Deadline: policyPointer(over.Deadline, base.Deadline), Fallback: policyPointer(over.Fallback, base.Fallback), OnFull: policyPointer(over.OnFull, base.OnFull),
		Pushback: policyPointer(over.Pushback, base.Pushback), Unreached: policyPointer(over.Unreached, base.Unreached),
		Transient: policyPointer(over.Transient, base.Transient), SourceDead: policyPointer(over.SourceDead, base.SourceDead), RequestRejected: policyPointer(over.RequestRejected, base.RequestRejected),
	}
}

func mergePolicy(t contract.PolicyTable, d contract.GovernanceDefaults) callPolicy {
	retry := contract.FailureRule{Retry: true, Count: true, MaxFailures: contract.Unlimited}
	p := callPolicy{
		RetryBudget: policyValue(t.RetryBudget, contract.Limit(d.Retries)), MaxRounds: policyValue(t.MaxRounds, contract.Unlimited),
		BackoffBase: policyValue(t.BackoffBase, d.BackoffBase), BackoffMax: policyValue(t.BackoffMax, d.BackoffMax),
		StallWindow: policyValue(t.StallWindow, stallWindow), Deadline: policyValue(t.Deadline, d.Deadline),
		Fallback: policyValue(t.Fallback, false), OnFull: policyValue(t.OnFull, contract.FullEnd),
		Pushback:  policyValue(t.Pushback, contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited}),
		Unreached: policyValue(t.Unreached, retry), Transient: policyValue(t.Transient, retry), SourceDead: policyValue(t.SourceDead, retry),
		RequestRejected: policyValue(t.RequestRejected, contract.FailureRule{Count: true, MaxFailures: contract.Unlimited}),
	}
	wait := policyValue(t.RoundWaitMax, contract.WaitLimit(d.RoundWaitMax))
	if wait == contract.WaitForStall {
		p.RoundWaitMax = p.StallWindow
	} else {
		p.RoundWaitMax = time.Duration(wait)
	}
	return p
}

func directPolicy(p callPolicy, d contract.GovernanceDefaults) callPolicy {
	standard := mergePolicy(contract.PolicyTable{}, d)
	p.RetryBudget, p.MaxRounds, p.Fallback = standard.RetryBudget, standard.MaxRounds, false
	p.Pushback, p.Unreached, p.Transient = standard.Pushback, standard.Unreached, standard.Transient
	p.SourceDead, p.RequestRejected = standard.SourceDead, standard.RequestRejected
	p.Pushback.Count = true
	p.SourceDead.Retry = false
	return p
}

func checkPolicy(p callPolicy) error {
	if p.RetryBudget < contract.Unlimited || p.MaxRounds < contract.Unlimited || p.MaxRounds == 0 {
		return fmt.Errorf("invalid retry budget or round limit")
	}
	if p.StallWindow <= 0 {
		return fmt.Errorf("stall window must be positive")
	}
	if p.OnFull != contract.FullEnd && p.OnFull != contract.FullWait {
		return fmt.Errorf("on_full must be end or wait")
	}
	retries := int(p.RetryBudget)
	if retries == int(contract.Unlimited) {
		retries = 0
	}
	if err := checkDefaults(contract.GovernanceDefaults{Retries: retries, BackoffBase: p.BackoffBase, BackoffMax: p.BackoffMax, RoundWaitMax: p.RoundWaitMax, Deadline: p.Deadline}); err != nil {
		return err
	}
	needsBackoff := p.RetryBudget == contract.Unlimited || p.OnFull == contract.FullWait
	for i, row := range []contract.FailureRule{p.Pushback, p.Unreached, p.Transient, p.SourceDead, p.RequestRejected} {
		if row.MaxFailures < contract.Unlimited || row.MaxFailures == 0 {
			return fmt.Errorf("failure row has invalid max_failures")
		}

		if i > 0 && row.Retry && !row.Count {
			needsBackoff = true
		}
	}
	if needsBackoff && p.BackoffBase == 0 {
		return fmt.Errorf("unlimited retries, uncounted retries or on_full wait require a nonzero backoff base")
	}
	return nil
}

func preparePolicies(set *pluginrt.Set, opts Options, g *hook.Guard, log *slog.Logger) (out Options, err error) {
	var policyName string
	defer func() {
		if err != nil {
			g.Count(hook.Key{Slot: SlotEngine, Event: EventPolicyFailed})
			log.Error("policy configuration refused", "policy", policyName, "error", err)
		}
	}()
	tables := map[string]contract.PolicyTable{contract.StandardPolicy: {}}
	plugins := set.Policies()
	for _, name := range slices.Sorted(maps.Keys(plugins)) {
		policyName = name
		table, readErr := g.PolicyTable(plugins[name])
		if readErr != nil {
			return opts, fmt.Errorf("policy %q: %w", name, readErr)
		}
		tables[name] = overlayPolicy(contract.PolicyTable{}, table)
	}
	for _, name := range slices.Sorted(maps.Keys(opts.Policies)) {
		policyName = name
		if name == "" {
			return opts, fmt.Errorf("policy name is empty")
		}
		if _, exists := tables[name]; exists {
			return opts, fmt.Errorf("policy %q duplicates an existing mode", name)
		}
		def := opts.Policies[name]
		if def.Base != contract.StandardPolicy {
			if _, ok := plugins[def.Base]; !ok {
				return opts, fmt.Errorf("policy %q: base %q must be standard or an enabled plugin mode", name, def.Base)
			}
		}
		tables[name] = overlayPolicy(tables[def.Base], def.Table)
	}
	keys := map[string]string{}
	for _, model := range slices.Sorted(maps.Keys(opts.Models)) {
		key := modelkey.Key(model)
		if key == "" {
			return opts, fmt.Errorf("model %q: the name is empty once its surrounding white space is removed", model)
		}
		if other, dup := keys[key]; dup {
			return opts, fmt.Errorf("models %q and %q are the same model", other, model)
		}
		keys[key] = model
	}
	for _, model := range slices.Sorted(maps.Keys(opts.Models)) {
		p := opts.Models[model]
		policyName = p.Policy
		if policyName == "" {
			policyName = contract.StandardPolicy
		}
		if p.Policy != "" {
			if _, ok := tables[p.Policy]; !ok {
				return opts, fmt.Errorf("model %q: unknown policy %q", model, p.Policy)
			}
		}
		if p.Policies != nil {
			if len(p.Policies) == 0 {
				return opts, fmt.Errorf("model %q: policies is empty", model)
			}
			for _, name := range p.Policies {
				policyName = name
				if _, ok := tables[name]; !ok {
					return opts, fmt.Errorf("model %q: unknown policy %q", model, name)
				}
			}
			name := p.Policy
			if name == "" {
				name = contract.StandardPolicy
			}
			policyName = name
			if !slices.Contains(p.Policies, name) {
				return opts, fmt.Errorf("model %q: default policy %q must be in policies; set policy explicitly when standard is excluded", model, name)
			}
		}
		if p.Fallback != nil && len(p.Fallback) == 0 {
			return opts, fmt.Errorf("model %q: fallback is empty", model)
		}
		seen := map[string]bool{modelkey.Key(model): true}
		for _, name := range p.Fallback {
			key := modelkey.Key(name)
			if key == "" || seen[key] {
				return opts, fmt.Errorf("model %q: empty, duplicate or self fallback %q", model, name)
			}
			seen[key] = true
		}
	}

	if len(tables) > 1 {
		kinds := set.Kinds()
		for _, kind := range slices.Sorted(maps.Keys(kinds)) {
			d, readErr := g.KindDefaults(kinds[kind])
			if readErr != nil {
				continue
			}
			if checkErr := checkDefaults(d); checkErr != nil {
				g.Read(hook.Site{Method: hook.KindCall, PluginID: kinds[kind].PluginID}, hook.Stop{}, &contract.InternalError{Message: "call kind defaults", Err: checkErr})
				continue
			}
			for _, name := range slices.Sorted(maps.Keys(tables)) {
				if name == contract.StandardPolicy {
					continue
				}
				policyName = name
				p := mergePolicy(tables[name], d)
				if checkErr := checkPolicy(p); checkErr != nil {
					return opts, fmt.Errorf("policy %q with kind %q: %w", name, kind, checkErr)
				}
				if p.Fallback && p.RetryBudget != contract.Unlimited {
					g.Count(hook.Key{Slot: SlotEngine, Event: EventFallbackFiniteBudget})
					log.Warn("finite retry budget may prevent reaching fallback models", "policy", name, "kind", kind)
				}
			}
		}
	}
	opts.Models = maps.Clone(opts.Models)
	for model, p := range opts.Models {
		p.Policies, p.Fallback = slices.Clone(p.Policies), slices.Clone(p.Fallback)
		opts.Models[model] = p
	}
	opts.modelKeys = keys
	opts.Policies = maps.Clone(opts.Policies)
	for name, def := range opts.Policies {
		def.Table = overlayPolicy(contract.PolicyTable{}, def.Table)
		opts.Policies[name] = def
	}
	opts.policyTables = tables
	return opts, nil
}

type projectRef struct {
	name string
	Project
	allow map[string]struct{}
}

func (o Options) project(caller *contract.Caller) *projectRef {
	if caller == nil {
		return nil
	}
	name := caller.Tags[contract.TagProject]
	project, ok := o.Projects[name]
	if name == "" || !ok {
		return nil
	}
	ref := &projectRef{name: name, Project: project}
	if project.Accounts != nil {
		ref.allow = make(map[string]struct{}, len(project.Accounts))
		for _, id := range project.Accounts {
			ref.allow[id] = struct{}{}
		}
	}
	return ref
}

func (p *projectRef) allows(model string) bool {
	if p == nil || p.Models == nil {
		return true
	}
	key := modelkey.Key(model)
	return slices.ContainsFunc(p.Models, func(listed string) bool { return modelkey.Key(listed) == key })
}

func (o Options) fallbacks(allowed access, model string) []string {
	var out []string
	for _, name := range o.modelPolicy(model).Fallback {
		if allowed.allowsModel(name) {
			out = append(out, name)
		}
	}
	return out
}

func (p Project) label(name string) string {
	if p.Stored {
		return "stored project " + strconv.Quote(name)
	}
	return "projects." + name
}

func prepareProjects(opts Options, log *slog.Logger) error {
	for _, name := range slices.Sorted(maps.Keys(opts.Projects)) {
		project := opts.Projects[name]
		policy, listed := project.Policy, project.Models
		if policy == "" {
			continue
		}
		if _, ok := opts.policyTables[policy]; !ok {
			return fmt.Errorf("%s: policy %q is not defined", project.label(name), policy)
		}
		if listed != nil {
			for _, model := range listed {
				if allowed := opts.modelPolicy(model).Policies; allowed != nil && !slices.Contains(allowed, policy) {
					return fmt.Errorf("%s: policy %q is not allowed for model %q", project.label(name), policy, model)
				}
			}
			continue
		}
		var refused []string
		for _, model := range slices.Sorted(maps.Keys(opts.Models)) {
			if allowed := opts.Models[model].Policies; allowed != nil && !slices.Contains(allowed, policy) {
				refused = append(refused, model)
			}
		}
		if len(refused) > 0 {
			log.Warn("project default policy is not allowed for some models", "project", name, "policy", policy, "models", refused)
		}
	}
	return nil
}

func selectPolicy(opts Options, proj *projectRef, model, requested string) (string, contract.PolicyTable, contract.PolicySource, *contract.Reject) {
	p := opts.modelPolicy(model)
	name, source := requested, contract.PolicyFromHeader
	if name == "" && proj != nil && proj.Policy != "" {
		name, source = proj.Policy, contract.PolicyFromProject
	}
	if name == "" && p.Policy != "" {
		name, source = p.Policy, contract.PolicyFromModel
	}
	if name == "" {
		name, source = contract.StandardPolicy, contract.PolicyFromStandard
	}
	allowed := slices.Clone(p.Policies)
	if allowed == nil {
		allowed = slices.Sorted(maps.Keys(opts.policyTables))
	}
	table, exists := opts.policyTables[name]
	if !exists || !slices.Contains(allowed, name) {
		message := "policy is unknown or not allowed; allowed policies: " + strings.Join(allowed, ", ")
		if source == contract.PolicyFromProject {
			message = `policy "` + name + `" (project "` + proj.name + `" default) is not allowed for model "` + redact.Text(model, 256) + `"; allowed policies: ` + strings.Join(allowed, ", ")
		}
		return name, contract.PolicyTable{}, source, &contract.Reject{Status: http.StatusBadRequest, Code: "policy_not_allowed", Message: message}
	}
	return name, table, source, nil
}
