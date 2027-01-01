package pricing

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const catalogStaleAfter = 48 * time.Hour

type instance struct {
	env      *environment
	config   *config
	costs    pricingapi.CostsWriter
	source   pricingapi.OverrideSource
	builtin  Snapshot
	domain   *domain
	sequence uint64

	catalogFeed *feed[Catalog]
	ratesFeed   atomic.Pointer[feed[ExchangeRates]]
	updated     chan struct{}
	superseded  chan struct{}
	leading     atomic.Bool
	left        bool

	rebuilding sync.Mutex
	view       atomic.Pointer[view]

	mu    sync.Mutex
	bound map[string]*tableSnapshot

	unbound alarm
	capped  alarm
	refused alarm
}

type view struct {
	config  *config
	table   *tableSnapshot
	catalog catalogState
	rates   rateBook

	saved   *pricingapi.Overrides
	applied *pricingapi.Overrides
	stored  map[pricingapi.OverrideKey]bool
	failure error
}

var (
	_ contract.Meter              = (*instance)(nil)
	_ pricingapi.OverridableTable = (*instance)(nil)
	_ pricingapi.Prices           = (*tableSnapshot)(nil)
)

func newInstance(env *environment, c *config, costs pricingapi.CostsWriter, source pricingapi.OverrideSource, builtin Snapshot) *instance {
	return &instance{
		env: env, config: c, costs: costs, source: source, builtin: builtin,
		updated: make(chan struct{}, 1), superseded: make(chan struct{}), bound: map[string]*tableSnapshot{},
		unbound: alarm{message: "usage arrived for a call without a price table; it gets no cost"},
		capped:  alarm{message: "a cost went over the largest amount and was cut to it"},
		refused: alarm{message: "prices that cannot be converted within the limit count as unpriced"},
	}
}

func (p *instance) build(set *pricingapi.Overrides) (*view, error) {
	overrides := set.All()
	c, err := p.config.with(overrides)
	if err != nil {
		return nil, err
	}
	if c.ratesSync && p.ratesFeed.Load() == nil && c.needsAutomaticRates() {
		p.env.domains.joinRates(p)
	}
	next := &view{config: c, rates: p.rateBook(), saved: set, applied: set, stored: map[pricingapi.OverrideKey]bool{}}
	for _, o := range overrides {
		next.stored[o.Key()] = true
	}
	if next.catalog, err = p.catalogState(); err != nil {
		return nil, err
	}
	next.table, err = buildTable(c, next.catalog, next.rates)
	return next, err
}

func (p *instance) use(next *view) {
	if before := p.view.Load(); before != nil && before.table.version == next.table.version {
		next.table = before.table
	} else if next.table.refused > 0 {
		p.refused.raise(p.env.now(), "prices", next.table.refused)
	}
	p.view.Store(next)
}

func (p *instance) open() error {
	next, err := p.build(pricingapi.NewOverrides())
	if err != nil {
		return err
	}
	p.use(next)
	p.current()
	return nil
}

func (p *instance) rebuild() error {
	p.current()
	p.rebuilding.Lock()
	defer p.rebuilding.Unlock()
	before := p.view.Load()
	next, err := p.build(before.applied)
	if err != nil {
		return err
	}
	next.saved, next.failure = before.saved, before.failure
	p.use(next)
	return nil
}

func (p *instance) current() *view {
	if v := p.view.Load(); v.saved == p.source.PriceOverrides() {
		return v
	}
	p.rebuilding.Lock()
	defer p.rebuilding.Unlock()
	before, saved := p.view.Load(), p.source.PriceOverrides()
	if before.saved == saved {
		return before
	}
	next, err := p.build(saved)
	if err != nil {
		slog.Error(ID+": the price overrides are saved but not in force; the previous prices stay in use", "err", err)
		kept := *before
		kept.saved, kept.failure = saved, err
		next = &kept
	}
	p.use(next)
	return next
}

func (p *instance) catalogState() (catalogState, error) {
	out := catalogState{catalog: p.builtin.Catalog, source: pricingapi.CatalogBuiltin, fetchedAt: p.builtin.CatalogOrigin.FetchedAt}
	if p.catalogFeed != nil {
		if got := p.catalogFeed.current(); got != nil && !got.at.Before(out.fetchedAt) {
			out.catalog, out.source, out.fetchedAt = got.data, pricingapi.CatalogLive, got.at
		}
	}
	var err error
	out.version, err = out.catalog.Version()
	return out, err
}

func (p *instance) rateBook() rateBook {
	out := rateBook{written: p.config.rates, automatic: p.builtin.Rates, source: pricingapi.RateBuiltin, fetchedAt: p.builtin.RatesOrigin.FetchedAt}
	if f := p.ratesFeed.Load(); f != nil {
		if got := f.current(); got != nil && !got.at.Before(out.fetchedAt) {
			out.automatic, out.source, out.fetchedAt = got.data, pricingapi.RateLive, got.at
		}
	}
	return out
}

func (p *instance) run(ctx context.Context) error {
	if p.domain.log == nil {
		slog.Warn(ID + ": memory_only is set; no cost log is kept")
	}
	if !p.env.domains.lead(p) {
		return nil
	}
	if err := p.rebuild(); err != nil {
		return err
	}
	for {
		now := p.env.now()
		if p.catalogFeed != nil {
			p.catalogFeed.refreshStale(now)
		}
		p.refreshRates(now)
		for tick := p.env.after(refreshEvery); tick != nil; {
			select {
			case <-ctx.Done():
				return nil
			case <-p.superseded:
				return nil
			case <-p.updated:
				if err := p.rebuild(); err != nil {
					return err
				}
			case <-tick:
				tick = nil
			}
		}
	}
}

func (p *instance) refreshRates(now time.Time) {
	if f := p.ratesFeed.Load(); f != nil && p.leading.Load() {
		f.refreshStale(now)
	}
}

func (p *instance) reportMissing(now time.Time) {
	if p.catalogFeed != nil && p.leading.Load() {
		p.catalogFeed.refreshMissing(now)
	}
}

func (p *instance) Reserve(_ context.Context, call *contract.Call) error {
	table := p.current().table
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bound[call.ID] = table
	return nil
}

func (p *instance) Record(_ context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) error {
	now := p.env.now()
	p.mu.Lock()
	table := p.bound[call.ID]
	p.mu.Unlock()
	if table == nil {
		p.unbound.raise(now)
		return nil
	}
	cost := pricingapi.AttemptCost{Seq: try.Seq, Account: try.Target.AccountID, Adapter: try.Target.Adapter}
	if !call.DirectKey {
		p.charge(&cost, table, try.Target, u, now)
		p.costs.Put(call.ID, table.currency, table.version, cost)
	}
	if p.domain.log != nil {
		p.domain.log.enqueue(costRecord{line: p.line(call, try, u, cost, now, table.version), table: table})
	}
	return nil
}

func (p *instance) charge(cost *pricingapi.AttemptCost, table *tableSnapshot, to contract.Target, u contract.Usage, now time.Time) {
	actual, reference := table.resolve(to.AccountID, to.Model), table.reference(to.Model)
	if !actual.found {
		p.reportMissing(now)
	}
	n, known := quantitiesOf(u)
	if !known {
		return
	}
	of := func(l lookup) *int64 {
		if !l.priced {
			return nil
		}
		micros, capped := amount(l.price, n)
		if capped {
			p.capped.raise(now)
		}
		return &micros
	}
	cost.CostMicros, cost.ListCostMicros = of(actual), of(reference)
	if cost.CostMicros != nil {
		cost.PriceSource = actual.source
	}
}

func (p *instance) line(call *contract.Call, try *contract.Attempt, u contract.Usage, cost pricingapi.AttemptCost, now time.Time, version string) costLine {
	out := costLine{
		Version: storedVersion, Type: costLineType, ProcessStart: p.costs.ProcessStart().UTC(), CallID: call.ID, Seq: try.Seq, At: now,
		Project: call.Caller.Tags[contract.TagProject], KeyID: call.Caller.KeyID, DirectKey: call.DirectKey,
		Model: call.Model, UpstreamModel: try.Target.Model, Account: cost.Account, Adapter: cost.Adapter,
		Usage: make(map[string]float64, len(u)), CostMicros: cost.CostMicros, ListCostMicros: cost.ListCostMicros, PriceVersion: version,
	}
	for name, q := range u {
		if q.Source != contract.SourceUnavailable {
			out.Usage[name] = q.Value
		}
		out.Estimated = out.Estimated || q.Source == contract.SourceEstimated
	}
	if cost.PriceSource != "" {
		out.PriceSource = &cost.PriceSource
	}
	return out
}

func (p *instance) Settle(_ context.Context, call *contract.Call, _ contract.Settlement) error {
	p.finish(call.ID)
	return nil
}

func (p *instance) Refund(_ context.Context, call *contract.Call) error {
	p.finish(call.ID)
	return nil
}

func (p *instance) finish(id string) {
	p.mu.Lock()
	_, reserved := p.bound[id]
	delete(p.bound, id)
	p.mu.Unlock()
	if reserved {
		p.costs.Seal(id)
	}
}

func (p *instance) latest() *view {
	p.refreshRates(p.env.now())
	return p.current()
}

func (p *instance) display(v *view, now time.Time) pricingapi.Display {
	return v.rates.display(p.config.currency, p.config.displayCurrency, now)
}

func (p *instance) Display(now time.Time) pricingapi.Display { return p.display(p.latest(), now) }

func (p *instance) State(now time.Time) pricingapi.State { return p.state(p.latest(), now) }

func (p *instance) state(v *view, now time.Time) pricingapi.State {
	out := pricingapi.State{
		Display: p.display(v, now), PriceVersion: v.table.version,
		Catalog: pricingapi.Catalog{
			Version: v.catalog.version, Source: v.catalog.source, FetchedAt: v.catalog.fetchedAt,
			Stale: v.catalog.source == pricingapi.CatalogBuiltin || now.Sub(v.catalog.fetchedAt) > catalogStaleAfter,
		},
		CostLog:    pricingapi.CostLog{Storage: pricingapi.CostLogMemory},
		Configured: slices.Sorted(maps.Keys(v.config.accounts)),
		Prices:     v.table,
	}
	if p.catalogFeed != nil {
		_, out.Catalog.ErrorAt = p.catalogFeed.problems.read()
	}
	if f := p.ratesFeed.Load(); f != nil {
		_, out.RateErrorAt = f.problems.read()
	}
	for _, q := range v.table.rates {
		out.ConversionRates = append(out.ConversionRates, pricingapi.ConversionRate{
			Currency: q.currency, Rate: formatUnits(q.units, unitPlaces), Source: q.source, At: q.at,
		})
	}
	if p.domain.log != nil {
		out.CostLog = p.domain.log.state()
	}
	return out
}

func (p *instance) CurrentPrices() (pricingapi.Prices, string) {
	table := p.current().table
	return table, table.currency
}

func (t *tableSnapshot) Price(account, upstreamModel string) (pricingapi.Price, string, bool) {
	l := t.resolve(account, upstreamModel)
	if !l.priced {
		return pricingapi.Price{}, "", false
	}
	return clonePrice(l.price), l.source, true
}

func (t *tableSnapshot) ListPrice(upstreamModel string) (pricingapi.Price, bool) {
	l := t.reference(upstreamModel)
	if !l.priced {
		return pricingapi.Price{}, false
	}
	return clonePrice(l.price), true
}

func (p *instance) close() { p.env.domains.leave(p) }

func apply(env *environment, ctx contract.Ctx) error {
	builtin, err := env.builtin()
	if err != nil {
		return fmt.Errorf("%s: the shipped prices: %w", ID, err)
	}
	c, err := parseConfig(ctx.Config(), builtin.Rates)
	if err != nil {
		return err
	}
	service, _ := ctx.Service(pricingapi.ServiceCostsWriter)
	costs, ok := service.(pricingapi.CostsWriter)
	if !ok {
		return fmt.Errorf("%s: the host service %s takes no costs", ID, pricingapi.ServiceCostsWriter)
	}
	service, _ = ctx.Service(pricingapi.ServiceOverrides)
	source, ok := service.(pricingapi.OverrideSource)
	if !ok {
		return fmt.Errorf("%s: the host service %s gives no price overrides", ID, pricingapi.ServiceOverrides)
	}
	p := newInstance(env, c, costs, source, builtin)
	if err := env.domains.join(p); err != nil {
		return fmt.Errorf("%s: %w", ID, err)
	}
	ctx.OnDispose(p.close)
	if err := p.open(); err != nil {
		return fmt.Errorf("%s: build the price table: %w", ID, err)
	}
	if err := ctx.Go("refresh", p.run); err != nil {
		return fmt.Errorf("%s: register the refresh task: %w", ID, err)
	}
	if err := ctx.Provide(pricingapi.ServiceTable, p); err != nil {
		return fmt.Errorf("%s: provide the price table: %w", ID, err)
	}
	if _, err := ctx.Registry().Meter(ID, p); err != nil {
		return fmt.Errorf("%s: register the meter: %w", ID, err)
	}
	return nil
}
