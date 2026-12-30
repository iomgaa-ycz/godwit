package admin

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type PricingTable func(read func(pricingapi.Table)) bool

type PricingConfig struct {
	Table    PricingTable
	Accounts func() []string
}

func (c PricingConfig) apply(h *Handler) { h.pricing = c }

func (c PricingConfig) read(use func(pricingapi.Table)) bool {
	return c.Table != nil && c.Table(use)
}

func (c PricingConfig) Unmatched(s pricingapi.State) []string {
	out := []string{}
	if len(s.Configured) == 0 {
		return out
	}
	existing := c.Accounts()
	for _, id := range s.Configured {
		if !slices.Contains(existing, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (h *Handler) display(now time.Time) pricingapi.Display {
	var out pricingapi.Display
	h.pricing.read(func(t pricingapi.Table) { out = t.Display(now) })
	return out
}

func needsPricing(f ledgerapi.Filter, sort string) bool {
	return f.PricingStatus != "" || f.CostMissing != nil || f.ListUnpriced != nil || sort == ledgerapi.SortCost || sort == ledgerapi.SortListCost
}

func (h *Handler) displayFor(w http.ResponseWriter, f ledgerapi.Filter, sort string, now time.Time) (pricingapi.Display, bool) {
	d := h.display(now)
	if d.Currency == "" && needsPricing(f, sort) {
		writeError(w, 503, "pricing_unavailable")
		return d, false
	}
	return d, true
}

type currencyJSON struct {
	Currency          *string `json:"currency"`
	DisplayCurrency   *string `json:"display_currency"`
	DisplayRate       *string `json:"display_rate"`
	DisplayRateSource *string `json:"display_rate_source"`
	DisplayRateAt     *string `json:"display_rate_at"`
	DisplayRateStale  *bool   `json:"display_rate_stale"`
}

func currencyOf(d pricingapi.Display) currencyJSON {
	out := currencyJSON{Currency: textOrNull(d.Currency)}
	if d.DisplayCurrency != "" {
		out.DisplayCurrency, out.DisplayRate, out.DisplayRateSource = &d.DisplayCurrency, &d.Rate, &d.RateSource
		out.DisplayRateAt, out.DisplayRateStale = recordTime(d.RateAt), &d.RateStale
	}
	return out
}

type ratesJSON struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
}

type priceTierJSON struct {
	Above int64 `json:"above"`
	ratesJSON
}

type priceJSON struct {
	ratesJSON
	Tiers []priceTierJSON `json:"tiers"`
}

func priceOf(p pricingapi.Price) *priceJSON {
	out := &priceJSON{ratesJSON: ratesJSON(p.Rates), Tiers: make([]priceTierJSON, len(p.Tiers))}
	for i, tier := range p.Tiers {
		out.Tiers[i] = priceTierJSON{Above: tier.Above, ratesJSON: ratesJSON(tier.Rates)}
	}
	return out
}

type pricingRateJSON struct {
	Currency   string  `json:"currency"`
	Rate       string  `json:"rate"`
	RateSource string  `json:"rate_source"`
	RateAt     *string `json:"rate_at"`
}

type costLogJSON struct {
	Storage     string  `json:"storage"`
	WriteErrors uint64  `json:"write_errors"`
	Dropped     uint64  `json:"dropped"`
	LastErrorAt *string `json:"last_error_at"`
}

type pricingAccountJSON struct {
	Account     string     `json:"account"`
	Price       *priceJSON `json:"price"`
	PriceSource *string    `json:"price_source"`
	Discovered  bool       `json:"discovered"`
}

type pricingModelJSON struct {
	UpstreamModel string               `json:"upstream_model"`
	ListPrice     *priceJSON           `json:"list_price"`
	Accounts      []pricingAccountJSON `json:"accounts"`
}

type pricingAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	PriceVersion       string             `json:"price_version"`
	CatalogVersion     string             `json:"catalog_version"`
	CatalogSource      string             `json:"catalog_source"`
	CatalogFetchedAt   *string            `json:"catalog_fetched_at"`
	CatalogStale       bool               `json:"catalog_stale"`
	CatalogLastErrorAt *string            `json:"catalog_last_error_at"`
	FXLastErrorAt      *string            `json:"fx_last_error_at"`
	ConversionRates    []pricingRateJSON  `json:"conversion_rates"`
	CostLog            costLogJSON        `json:"cost_log"`
	Models             []pricingModelJSON `json:"models"`
	UnmatchedAccounts  []string           `json:"unmatched_accounts"`
}

func pricedModels(prices pricingapi.Prices, accounts []engine.AdminAccount) []pricingModelJSON {
	served := map[string][]pricingAccountJSON{}
	for _, a := range accounts {
		for _, model := range a.Models {
			upstream := model
			if name, renamed := a.UpstreamNames[model]; renamed {
				upstream = name
			}
			view := pricingAccountJSON{Account: a.ID, Discovered: !slices.Contains(a.ConfiguredModels, model)}
			if price, source, ok := prices.Price(a.ID, upstream); ok {
				view.Price, view.PriceSource = priceOf(price), &source
			}
			served[upstream] = append(served[upstream], view)
		}
	}
	out := make([]pricingModelJSON, 0, len(served))
	for upstream, views := range served {
		slices.SortFunc(views, func(a, b pricingAccountJSON) int { return strings.Compare(a.Account, b.Account) })
		item := pricingModelJSON{UpstreamModel: upstream, Accounts: views}
		if price, ok := prices.ListPrice(upstream); ok {
			item.ListPrice = priceOf(price)
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b pricingModelJSON) int { return strings.Compare(a.UpstreamModel, b.UpstreamModel) })
	return out
}

func pricingOf(s pricingapi.State, accounts []engine.AdminAccount, unmatched []string, now time.Time) pricingAnswer {
	out := pricingAnswer{
		SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(s.Display), PriceVersion: s.PriceVersion,
		CatalogVersion: s.Catalog.Version, CatalogSource: s.Catalog.Source, CatalogFetchedAt: recordTime(s.Catalog.FetchedAt),
		CatalogStale: s.Catalog.Stale, CatalogLastErrorAt: recordTime(s.Catalog.ErrorAt), FXLastErrorAt: recordTime(s.RateErrorAt),
		ConversionRates:   make([]pricingRateJSON, len(s.ConversionRates)),
		CostLog:           costLogJSON{Storage: s.CostLog.Storage, WriteErrors: s.CostLog.WriteErrors, Dropped: s.CostLog.Dropped, LastErrorAt: recordTime(s.CostLog.ErrorAt)},
		Models:            pricedModels(s.Prices, accounts),
		UnmatchedAccounts: unmatched,
	}
	for i, r := range s.ConversionRates {
		out.ConversionRates[i] = pricingRateJSON{Currency: r.Currency, Rate: r.Rate, RateSource: r.Source, RateAt: recordTime(r.At)}
	}
	return out
}

func (h *Handler) readPricing(w http.ResponseWriter, r *http.Request, _ routeArgs) {
	now := h.now()
	accounts := h.backend.AdminAccounts(now)
	var answer pricingAnswer
	if !h.pricing.read(func(t pricingapi.Table) {
		state := t.State(now)
		answer = pricingOf(state, accounts, h.pricing.Unmatched(state), now)
	}) {
		writeError(w, 503, "pricing_unavailable")
		return
	}
	writeJSONUnlessCancelled(r.Context(), w, 200, answer)
}
