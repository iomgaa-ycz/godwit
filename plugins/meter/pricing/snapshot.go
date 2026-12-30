package pricing

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type catalogState struct {
	catalog   Catalog
	version   string
	source    string
	fetchedAt time.Time
}

type entry struct {
	provider    string
	model       string
	canonicalID string
	currency    string
	quoted      pricingapi.Price
	price       pricingapi.Price
	valid       bool
}

type accountPrices struct {
	factor   int64
	models   map[string]*entry
	fallback *entry
}

type tableSnapshot struct {
	currency string
	version  string
	rates    []quote
	catalog  catalogState
	models   map[string]*entry
	accounts map[string]*accountPrices
	listed   []*entry
	index    catalogIndex
	highest  map[string]pricingapi.Price
	refused  int
}

func buildTable(c *config, catalog catalogState, book rateBook) (*tableSnapshot, error) {
	conv := &converter{to: c.currency, book: book, used: map[string]quote{}}
	t := &tableSnapshot{
		currency: c.currency, catalog: catalog, models: map[string]*entry{},
		accounts: map[string]*accountPrices{}, highest: map[string]pricingapi.Price{},
	}
	for key, p := range c.models {
		t.models[key] = t.written(conv, p)
	}
	for _, id := range slices.Sorted(maps.Keys(c.accounts)) {
		from := c.accounts[id]
		a := &accountPrices{factor: from.factor, models: map[string]*entry{}}
		for key, p := range from.models {
			e := t.written(conv, p)
			a.models[key] = e
			if best, known := t.highest[key]; e.valid && (!known || e.price.Input+e.price.Output > best.Input+best.Output) {
				t.highest[key] = e.price
			}
		}
		if from.fallback != nil {
			a.fallback = t.written(conv, from.fallback)
			a.fallback.model = everyModel
		}
		t.accounts[id] = a
	}
	for _, listed := range catalog.catalog.Entries {
		e := t.entry(conv, listed.Model, baseCurrency, listed.Price())
		e.provider, e.canonicalID = listed.Provider, listed.CanonicalModelID
		t.listed = append(t.listed, e)
		t.index.add(entryKeys(listed), e)
	}
	t.countScaledRefusals()
	for _, currency := range slices.Sorted(maps.Keys(conv.used)) {
		t.rates = append(t.rates, conv.used[currency])
	}
	var err error
	t.version, err = contentVersion(t.wire(false))
	return t, err
}

func (t *tableSnapshot) written(conv *converter, p *writtenPrice) *entry {
	return t.entry(conv, p.model, p.currency, p.price)
}

func (t *tableSnapshot) entry(conv *converter, model, currency string, quoted pricingapi.Price) *entry {
	e := &entry{model: model, currency: currency, quoted: quoted}
	e.price, e.valid = conv.price(quoted, currency)
	if !e.valid {
		t.refused++
	}
	return e
}

func (t *tableSnapshot) countScaledRefusals() {
	for _, a := range t.accounts {
		if a.factor <= wholeFactor {
			continue
		}
		for _, e := range t.listed {
			if _, ok := scalePrice(e.price, a.factor, wholeFactor); e.valid && !ok {
				t.refused++
			}
		}
	}
}

func (e *entry) answer(source string) lookup {
	return lookup{found: true, priced: e.valid, price: e.price, source: source}
}

type lookup struct {
	found  bool
	priced bool
	price  pricingapi.Price
	source string
}

func (t *tableSnapshot) resolve(account, model string) lookup {
	key := modelkey.Key(model)
	factor := int64(wholeFactor)
	if a := t.accounts[account]; a != nil {
		if e := a.models[key]; e != nil {
			return e.answer(pricingapi.PriceAccountModel)
		}
		if a.fallback != nil {
			return a.fallback.answer(pricingapi.PriceAccountDefault)
		}
		factor = a.factor
	}
	if out := t.reference(model); out.found {
		if out.priced && out.source == pricingapi.PriceCatalog && factor != wholeFactor {
			out.price, out.priced = scalePrice(out.price, factor, wholeFactor)
		}
		return out
	}
	p, known := t.highest[key]
	return lookup{found: known, priced: known, price: p, source: pricingapi.PriceHighestKnown}
}

func (t *tableSnapshot) reference(model string) lookup {
	if e := t.models[modelkey.Key(model)]; e != nil {
		return e.answer(pricingapi.PriceModelDefault)
	}
	if e := t.index.find(model); e != nil {
		return e.answer(pricingapi.PriceCatalog)
	}
	return lookup{}
}

type wirePrices struct {
	Version      int         `json:"version"`
	Type         string      `json:"type"`
	PriceVersion string      `json:"price_version"`
	Rates        []wireRate  `json:"rates"`
	Catalog      wireCatalog `json:"catalog"`
	Table        wireTable   `json:"table"`
}

type wireRate struct {
	Currency string     `json:"currency"`
	Rate     string     `json:"rate"`
	Source   string     `json:"rate_source,omitempty"`
	At       *time.Time `json:"rate_at,omitempty"`
}

type wireCatalog struct {
	Version   string    `json:"version"`
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
}

type wireTable struct {
	Currency string        `json:"currency"`
	Rates    []wireRate    `json:"rates"`
	Models   []wireEntry   `json:"models"`
	Accounts []wireAccount `json:"accounts"`
	Catalog  []wireEntry   `json:"catalog"`
}

type wireAccount struct {
	Account   string      `json:"account"`
	PriceRate string      `json:"price_rate"`
	Models    []wireEntry `json:"models"`
}

type wireEntry struct {
	Provider         string     `json:"provider,omitempty"`
	Model            string     `json:"model"`
	CanonicalModelID string     `json:"canonical_model_id,omitempty"`
	Price            *wirePrice `json:"price"`
	Quoted           *wirePrice `json:"quoted,omitempty"`
}

type wirePrice struct {
	Currency string `json:"currency,omitempty"`
	wireAmounts
	Tiers []wireTier `json:"tiers,omitempty"`
}

type wireTier struct {
	Above int64 `json:"above"`
	wireAmounts
}

type wireAmounts struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
}

func wirePriceOf(p pricingapi.Price, currency string) *wirePrice {
	out := &wirePrice{Currency: currency, wireAmounts: wireAmounts(p.Rates)}
	for _, t := range p.Tiers {
		out.Tiers = append(out.Tiers, wireTier{Above: t.Above, wireAmounts: wireAmounts(t.Rates)})
	}
	return out
}

func (t *tableSnapshot) wire(quoted bool) wireTable {
	one := func(e *entry) wireEntry {
		out := wireEntry{Provider: e.provider, Model: e.model, CanonicalModelID: e.canonicalID}
		if e.valid {
			out.Price = wirePriceOf(e.price, "")
		}
		if quoted && e.currency != t.currency {
			out.Quoted = wirePriceOf(e.quoted, e.currency)
		}
		return out
	}
	sorted := func(models map[string]*entry) []wireEntry {
		out := []wireEntry{}
		for _, key := range slices.Sorted(maps.Keys(models)) {
			out = append(out, one(models[key]))
		}
		return out
	}
	out := wireTable{Currency: t.currency, Rates: []wireRate{}, Models: sorted(t.models), Accounts: []wireAccount{}, Catalog: []wireEntry{}}
	for _, q := range t.rates {
		out.Rates = append(out.Rates, wireRate{Currency: q.currency, Rate: formatUnits(q.units, unitPlaces)})
	}
	for _, id := range slices.Sorted(maps.Keys(t.accounts)) {
		a := t.accounts[id]
		if a.factor == wholeFactor && a.fallback == nil && len(a.models) == 0 {
			continue
		}
		models := sorted(a.models)
		if a.fallback != nil {
			models = append(models, one(a.fallback))
		}
		out.Accounts = append(out.Accounts, wireAccount{Account: id, PriceRate: formatUnits(a.factor, factorPlaces), Models: models})
	}
	for _, e := range t.listed {
		out.Catalog = append(out.Catalog, one(e))
	}
	return out
}

func (t *tableSnapshot) pricesLine() ([]byte, error) {
	out := wirePrices{
		Version: storedVersion, Type: "prices", PriceVersion: t.version, Rates: []wireRate{},
		Catalog: wireCatalog{Version: t.catalog.version, Source: t.catalog.source, FetchedAt: t.catalog.fetchedAt.UTC()},
		Table:   t.wire(true),
	}
	for _, q := range t.rates {
		r := wireRate{Currency: q.currency, Rate: formatUnits(q.units, unitPlaces), Source: q.source}
		if !q.at.IsZero() {
			r.At = &q.at
		}
		out.Rates = append(out.Rates, r)
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode the price table: %w", err)
	}
	return data, nil
}

func clonePrice(p pricingapi.Price) pricingapi.Price {
	p.Tiers = slices.Clone(p.Tiers)
	return p
}
