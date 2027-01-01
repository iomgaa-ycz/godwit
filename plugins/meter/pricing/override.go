package pricing

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func (c *config) with(overrides []pricingapi.Override) (*config, error) {
	out := *c
	out.models, out.accounts = maps.Clone(c.models), make(map[string]*writtenAccount, len(c.accounts))
	for id, a := range c.accounts {
		out.accounts[id] = &writtenAccount{factor: a.factor, models: maps.Clone(a.models), fallback: a.fallback}
	}
	for _, o := range overrides {
		if err := out.override(o); err != nil {
			return nil, fmt.Errorf("the saved price rate of account %q %w", o.Account, err)
		}
	}
	return &out, nil
}

func (c *config) override(o pricingapi.Override) (err error) {
	model := o.Key().Model
	if o.Price != nil && o.Account == "" {
		c.models[model] = overridePrice(o)
		return nil
	}
	a := c.accounts[o.Account]
	if a == nil {
		a = &writtenAccount{factor: wholeFactor, models: map[string]*writtenPrice{}}
		c.accounts[o.Account] = a
	}
	switch {
	case o.Price == nil:
		a.factor, err = plainUnits(json.RawMessage(o.PriceRate), factorPlaces, 0, maxFactor)
	case model == everyModel:
		a.fallback = overridePrice(o)
	default:
		a.models[model] = overridePrice(o)
	}
	return err
}

func overridePrice(o pricingapi.Override) *writtenPrice {
	return &writtenPrice{model: o.UpstreamModel, currency: o.Currency, price: *o.Price}
}

func (p *instance) AcceptOverride(o pricingapi.Override) error {
	if o.Price == nil {
		return nil
	}
	alone := &config{currency: p.config.currency, rates: p.config.rates, models: map[string]*writtenPrice{o.Key().Model: overridePrice(o)}}
	return alone.convertible(p.current().rates.automatic)
}

func (p *instance) SyncOverrides() (priceVersion string, err error) {
	v := p.current()
	if v.failure != nil {
		return "", v.failure
	}
	return v.table.version, nil
}

func (p *instance) OverrideState(now time.Time) pricingapi.OverrideState {
	v := p.latest()
	out := pricingapi.OverrideState{State: p.state(v, now), Origins: origins{table: v.table, stored: v.stored}}
	for _, o := range v.saved.All() {
		status := pricingapi.OverrideStatus{Override: o}
		if e := v.table.entryAt(o.Key()); e != nil && !e.valid {
			status.Problem = pricingapi.ProblemNotConvertible
		}
		out.Overrides = append(out.Overrides, status)
	}
	for _, id := range slices.Sorted(maps.Keys(v.config.accounts)) {
		factor, key := v.config.accounts[id].factor, pricingapi.OverrideKey{Account: id}
		if factor != wholeFactor || v.stored[key] {
			out.AccountRates = append(out.AccountRates, pricingapi.AccountRate{Account: id, PriceRate: formatUnits(factor, factorPlaces), Origin: originOf(v.stored, key)})
		}
	}
	return out
}

func (t *tableSnapshot) entryAt(key pricingapi.OverrideKey) *entry {
	if key.Account == "" {
		return t.models[key.Model]
	}
	a := t.accounts[key.Account]
	if a == nil {
		return nil
	}
	if key.Model == everyModel {
		return a.fallback
	}
	return a.models[key.Model]
}

type origins struct {
	table  *tableSnapshot
	stored map[pricingapi.OverrideKey]bool
}

func originOf(stored map[pricingapi.OverrideKey]bool, key pricingapi.OverrideKey) string {
	if stored[key] {
		return pricingapi.OriginStore
	}
	return pricingapi.OriginConfig
}

func (o origins) PriceOrigin(account, upstreamModel string) string {
	l := o.table.resolve(account, upstreamModel)
	if !l.priced {
		return ""
	}
	switch l.source {
	case pricingapi.PriceAccountModel:
		return originOf(o.stored, pricingapi.KeyOfOverride(account, upstreamModel))
	case pricingapi.PriceAccountDefault:
		return originOf(o.stored, pricingapi.KeyOfOverride(account, everyModel))
	case pricingapi.PriceModelDefault:
		return originOf(o.stored, pricingapi.KeyOfOverride("", upstreamModel))
	}
	return ""
}

func (o origins) ListPriceOrigin(upstreamModel string) (source, origin string) {
	l := o.table.reference(upstreamModel)
	switch {
	case !l.priced:
		return "", ""
	case l.source == pricingapi.PriceModelDefault:
		origin = originOf(o.stored, pricingapi.KeyOfOverride("", upstreamModel))
	}
	return l.source, origin
}
