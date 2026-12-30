package pricing

import (
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func TestTheShippedSnapshot(t *testing.T) {
	s, err := Builtin()
	must(t, err)
	if s.CatalogOrigin.URL != CatalogURL || s.RatesOrigin.URL != RatesURL {
		t.Errorf("the snapshot is made from %s and %s", s.CatalogOrigin.URL, s.RatesOrigin.URL)
	}
	if n := len(s.Catalog.Entries); n < 150 {
		t.Errorf("%d models", n)
	}
	for _, e := range s.Catalog.Entries {
		if !slices.Contains(makers, e.Provider) {
			t.Errorf("%s comes from %s", e.Model, e.Provider)
		}
	}
	for _, maker := range makers {
		if !slices.ContainsFunc(s.Catalog.Entries, func(e CatalogEntry) bool { return e.Provider == maker }) {
			t.Errorf("%s has no model", maker)
		}
	}
	want := []string{"AUD", "CAD", "CHF", "CNY", "EUR", "GBP", "HKD", "INR", "JPY", "KRW", "SGD"}
	for _, currency := range want {
		if units := s.Rates.PerUSD[currency]; units < 1 || units > maxUnits {
			t.Errorf("a dollar in %s is %d", currency, units)
		}
	}
	if day := s.Rates.Date; len(s.Rates.PerUSD) != len(want) || !day.Equal(day.Truncate(24*time.Hour)) || day.After(s.RatesOrigin.FetchedAt) {
		t.Errorf("rates = %+v, fetched at %v", s.Rates, s.RatesOrigin.FetchedAt)
	}
}

func TestShippedPricesOfWellKnownModels(t *testing.T) {
	w := newWorld(t)
	w.env.builtin = Builtin
	w.start(memory, offline, noDisplay)
	price := func(model string) pricingapi.Price {
		p, source, ok := w.state().Prices.Price("a", model)
		if !ok || source != pricingapi.PriceCatalog || p.Input <= 0 || p.Output <= 0 {
			t.Errorf("%s = %+v, %s, %v", model, p, source, ok)
		}
		return p
	}
	for _, model := range []string{"deepseek-v4-pro", "glm-5.3", "MiniMax-M3", "kimi-k3.1-pro"} {
		price(model)
	}
	for model, above := range map[string]int64{"MiniMax-M3": 512_000, "claude-haiku-5-5": 100_000} {
		tiers := price(model).Tiers
		if len(tiers) != 1 || tiers[0].Above != above || tiers[0].Input <= 0 {
			t.Fatalf("tiers of %s = %+v", model, tiers)
		}
		if tier := tiers[0]; model == "claude-haiku-5-5" && tier.CacheWrite1h != 2*tier.Input {
			t.Errorf("a one-hour cache write of %s costs %+v", model, tier)
		}
	}
}
