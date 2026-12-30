package budgets

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type instance struct {
	env      *environment
	config   *config
	host     budgetsapi.Host
	costs    pricingapi.Costs
	domain   *domain
	sequence uint64
}

var (
	_ contract.Meter   = (*instance)(nil)
	_ budgetsapi.State = (*instance)(nil)
)

func apply(env *environment, ctx contract.Ctx) error {
	c, err := parseConfig(ctx.Config())
	if err != nil {
		return err
	}
	p := &instance{env: env, config: c}
	service, _ := ctx.Service(budgetsapi.ServiceHost)
	var ok bool
	if p.host, ok = service.(budgetsapi.Host); !ok {
		return fmt.Errorf("%s: the host service %s does not describe the gateway", ID, budgetsapi.ServiceHost)
	}
	service, _ = ctx.Service(pricingapi.ServiceCosts)
	if p.costs, ok = service.(pricingapi.Costs); !ok {
		return fmt.Errorf("%s: the host service %s gives no costs", ID, pricingapi.ServiceCosts)
	}
	if err := env.domains.join(p); err != nil {
		return fmt.Errorf("%s: %w", ID, err)
	}
	ctx.OnDispose(func() { env.domains.leave(p) })
	if err := ctx.Go("count", p.run); err != nil {
		return fmt.Errorf("%s: register the counting task: %w", ID, err)
	}
	if err := ctx.Provide(budgetsapi.ServiceState, p); err != nil {
		return fmt.Errorf("%s: provide the state: %w", ID, err)
	}
	if _, err := ctx.Registry().Meter(ID, p); err != nil {
		return fmt.Errorf("%s: register the meter: %w", ID, err)
	}
	return nil
}

func (p *instance) run(context.Context) error {
	if p.config.dir == "" {
		slog.Warn(ID + ": memory_only is set; the counts are lost when the gateway stops")
	}
	p.domain.start(p)
	return nil
}

func (p *instance) ledger() string {
	if _, currency, ok := p.host.ListPrices(); ok {
		return currency
	}
	return ""
}

func (p *instance) currencyToLock(seen string) string {
	if ledger := p.ledger(); ledger != "" {
		return ledger
	}
	return seen
}

func (p *instance) Reserve(_ context.Context, call *contract.Call) error {
	who := p.ownerOf(call)
	for {
		set := p.domain.align(p, true)
		hits := set.match(set.scopes, who, call.Model, call.DirectKey)
		if len(hits) == 0 {
			return nil
		}
		want := p.demand(call, slices.ContainsFunc(hits, func(r *rule) bool { return r.Metric == budgetsapi.MetricListCost }))
		refused, admitted := p.domain.admit(set, call.ID, hits, want)
		switch {
		case refused != nil:
			p.reportUnpriced(refused.cause, want.missing)
			return refused.reject(call.Model)
		case admitted:
			return nil
		}
	}
}

func (p *instance) demand(call *contract.Call, priced bool) *demand {
	out := &demand{input: budgetsapi.TokensOf(call.Estimate).Input}
	if !priced {
		return out
	}
	list, currency, ok := p.host.ListPrices()
	if !ok || currency == "" {
		return out
	}
	out.ledger = currency
	seen := map[string]bool{}
	for _, route := range p.host.Routes(call.Model) {
		if seen[route.UpstreamModel] {
			continue
		}
		seen[route.UpstreamModel] = true
		if price, ok := list.ListPrice(route.UpstreamModel); ok {
			out.prices = append(out.prices, ratesFor(price, out.input))
		} else {
			out.missing = append(out.missing, route.UpstreamModel)
		}
	}
	return out
}

func (p *instance) reportUnpriced(why cause, upstreamModels []string) {
	if why != causeModelUnpriced {
		return
	}
	for _, model := range upstreamModels {
		p.domain.unpriced.raise(p.env.now(), model, "upstream_model", model, "set", "pricing.models."+model)
	}
}

func (p *instance) line(call *contract.Call, kind, model string, who owner) *countLine {
	return &countLine{
		Version: storedVersion, Type: kind, ProcessStart: p.host.ProcessStart().UTC(), CallID: call.ID,
		Project: who.project, KeyID: who.key, ParentKeyID: who.parent, UserID: who.user, Model: model, DirectKey: call.DirectKey,
	}
}

func (p *instance) Record(_ context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) error {
	model, ok := p.host.ServedModel(try.Target.AccountID, try.Target.Model)
	if !ok {
		model = call.Model
	}
	line := p.line(call, attemptLine, model, p.ownerOf(call))
	line.Seq = try.Seq
	usage := budgetsapi.TokensOf(u)
	counts := tokenCounts(usage)
	line.Usage = &counts
	if !call.DirectKey {
		if cost, currency, ok := p.costs.Attempt(call.ID, try.Seq); ok && cost.ListCostMicros != nil && currency != "" {
			line.ListCostMicros, line.Currency = cost.ListCostMicros, currency
		}
	}
	hits := p.post(line, usage)
	if line.ListCostMicros == nil && slices.ContainsFunc(hits, func(r *rule) bool { return r.Metric == budgetsapi.MetricListCost }) {
		if list, _, ok := p.host.ListPrices(); ok {
			if _, priced := list.ListPrice(try.Target.Model); !priced {
				p.reportUnpriced(causeModelUnpriced, []string{try.Target.Model})
			}
		}
	}
	return nil
}

func (p *instance) post(line *countLine, usage budgetsapi.TokenUsage) []*rule {
	d := p.domain
	for {
		set := d.align(p, true)
		capped := false
		if line.Type == attemptLine || line.Estimated {
			line.StandardTokens, capped = set.owner.config.weights.StandardTokens(usage)
		}
		hits := set.match(set.scopes, line.owner(), line.Model, line.DirectKey)
		posted, dropped := d.post(set, line, hits)
		if !posted {
			continue
		}
		if d.root == nil && line.moneyCurrency() != "" && d.currency() == "" {
			d.lockCurrency(p.currencyToLock(line.moneyCurrency()))
		}
		if capped {
			d.capped.raise(p.env.now(), "")
		}
		if dropped {
			d.dropped.raise(p.env.now(), "")
		}
		return hits
	}
}

func (p *instance) Settle(_ context.Context, call *contract.Call, s contract.Settlement) error {
	defer p.forget(call.ID)
	line := p.line(call, requestLine, call.Model, p.ownerOf(call))
	var usage budgetsapi.TokenUsage
	state := p.domain.stateOf(call.ID)
	switch {
	case s.CacheHit:
		line.CacheHit = true
	case state.recorded:
		line.Model = state.served
	case s.Outcome != contract.OutcomeSuccess:
		return nil
	default:
		want := p.demand(call, !call.DirectKey)
		line.Estimated, line.Charges = true, state.charges()
		usage = budgetsapi.TokenUsage{Input: want.input, Output: assumedOutput}
		if len(want.prices) > 0 {
			cost := highestCost(want.prices, want.input, assumedOutput)
			line.ListCostMicros, line.Currency = &cost, want.ledger
		}
	}
	p.post(line, usage)
	return nil
}

func (p *instance) Refund(_ context.Context, call *contract.Call) error {
	p.forget(call.ID)
	return nil
}

func (p *instance) forget(callID string) {
	p.domain.mu.Lock()
	defer p.domain.mu.Unlock()
	p.domain.release(callID)
}

func (d *domain) stateOf(callID string) callState {
	d.mu.Lock()
	defer d.mu.Unlock()
	if state := d.calls[callID]; state != nil {
		return *state
	}
	return callState{}
}

func (p *instance) ConfigRules() []budgetsapi.Rule { return slices.Clone(p.config.rules) }

func (p *instance) Dir() string { return p.config.dir }

func (p *instance) DirCurrency() string { return p.domain.currency() }

func (p *instance) View() budgetsapi.View {
	d := p.domain
	want := p.demand(&contract.Call{}, true)
	for {
		set := d.set.Load()
		if set != nil && set.owner.sequence >= p.sequence {
			set = d.align(p, true)
		} else {
			set = newRuleSet(p, p.host.StoredRules(), d.capCurrency(p, true), set)
		}
		if view, ok := d.view(set, want); ok {
			return view
		}
	}
}

func (d *domain) view(set *ruleSet, want *demand) (budgetsapi.View, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	active := d.set.Load()
	if active != set && active != nil && active.owner.sequence >= set.owner.sequence {
		return budgetsapi.View{}, false
	}
	now := d.tick()
	c := set.owner.config
	out := budgetsapi.View{
		Timezone: c.zone, Unpriced: c.unpriced, Weights: c.weights, Rules: make([]budgetsapi.RuleState, 0, len(set.rules)),
		CountLog: budgetsapi.CountLog{Storage: budgetsapi.StorageMemory, WriteErrors: d.writeErrors, LastErrorAt: d.lastErrorAt, FailingSince: d.failingSince},
	}
	if d.root != nil {
		out.CountLog.Storage = budgetsapi.StorageFile
	}
	for _, r := range set.rules {
		out.Rules = append(out.Rules, d.ruleState(set, r, want, now))
	}
	return out, true
}
