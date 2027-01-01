package admin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	maxPricedModelBytes = 256
	maxPriceTiers       = 16
	maxPriceUnits       = 1_000_000_000_000
)

var (
	priceCurrency = regexp.MustCompile(`^[A-Z]{3}$`)
	priceRate     = regexp.MustCompile(`^((0|[1-9][0-9]{0,2})(\.[0-9]{1,3})?|1000(\.0{1,3})?)$`)
)

type writtenRates struct {
	Input        *int64 `json:"input"`
	Output       *int64 `json:"output"`
	CacheRead    *int64 `json:"cache_read"`
	CacheWrite   *int64 `json:"cache_write"`
	CacheWrite1h *int64 `json:"cache_write_1h"`
}

type writtenTier struct {
	Above int64 `json:"above"`
	writtenRates
}

type writtenPrice struct {
	Currency string `json:"currency"`
	writtenRates
	Tiers []writtenTier `json:"tiers"`
}

func (w writtenRates) rates(model string) (pricingapi.Rates, error) {
	if slices.Contains([]*int64{w.Input, w.Output, w.CacheRead, w.CacheWrite}, nil) {
		return pricingapi.Rates{}, errBadRequest
	}
	out := pricingapi.Rates{Input: *w.Input, Output: *w.Output, CacheRead: *w.CacheRead, CacheWrite: *w.CacheWrite}
	if w.CacheWrite1h != nil {
		out.CacheWrite1h = *w.CacheWrite1h
	} else {
		out.CacheWrite1h = pricingapi.OneHourCacheWrite(model, out)
	}
	for _, units := range []int64{out.Input, out.Output, out.CacheRead, out.CacheWrite, out.CacheWrite1h} {
		if units < 0 || units > maxPriceUnits {
			return out, errBadRequest
		}
	}
	return out, nil
}

func (w writtenPrice) price(model string) (*pricingapi.Price, error) {
	rates, err := w.rates(model)
	if err != nil || !priceCurrency.MatchString(w.Currency) || len(w.Tiers) > maxPriceTiers {
		return nil, errBadRequest
	}
	out := &pricingapi.Price{Rates: rates}
	above := int64(0)
	for _, tier := range w.Tiers {
		rates, err := tier.rates(model)
		if err != nil || tier.Above <= above || tier.Above > pricingapi.MaxMicros {
			return nil, errBadRequest
		}
		above = tier.Above
		out.Tiers = append(out.Tiers, pricingapi.Tier{Above: above, Rates: rates})
	}
	return out, nil
}

func (c *teamCall) priceTarget() (target pricingapi.Override, expected *uint64, err error) {
	err = decodeNullable(c.fields, "expected_revision", &expected)
	if expected != nil && (*expected == 0 || *expected > pricingapi.MaxMicros) {
		err = errBadRequest
	}
	for name, into := range map[string]*string{"account": &target.Account, "upstream_model": &target.UpstreamModel} {
		if _, given := c.fields[name]; given {
			text, invalid := c.text(name)
			*into, err = text, errors.Join(err, invalid)
		}
	}
	if _, named := c.fields["upstream_model"]; named {
		target.UpstreamModel = strings.TrimSpace(target.UpstreamModel)
		if target.UpstreamModel == "" || len(target.UpstreamModel) > maxPricedModelBytes || strings.ContainsFunc(target.UpstreamModel, unicode.IsControl) {
			err = errBadRequest
		}
	}
	if target.Account == "" && (target.UpstreamModel == "" || target.UpstreamModel == pricingapi.EveryModel) {
		err = errBadRequest
	}
	return target, expected, err
}

func (c *teamCall) priceOverride() (o pricingapi.Override, expected *uint64, err error) {
	if o, expected, err = c.priceTarget(); err != nil {
		return o, nil, err
	}
	_, priced := c.fields["price"]
	_, rated := c.fields["price_rate"]
	named := o.UpstreamModel != ""
	switch {
	case priced && !rated && named:
		var w writtenPrice
		if err := decodeField(c.fields, "price", &w); err != nil {
			return o, nil, err
		}
		o.Currency = w.Currency
		o.Price, err = w.price(o.UpstreamModel)
	case rated && !priced && !named:
		if o.PriceRate, err = c.text("price_rate"); err == nil && !priceRate.MatchString(o.PriceRate) {
			err = errBadRequest
		}
		if strings.Contains(o.PriceRate, ".") {
			o.PriceRate = strings.TrimRight(strings.TrimRight(o.PriceRate, "0"), ".")
		}
	default:
		err = errBadRequest
	}
	return o, expected, err
}

func (c *teamCall) aimAt(target pricingapi.Override) {
	c.target = cmp.Or(target.Account, pricingapi.EveryModel) + " " + cmp.Or(target.UpstreamModel, "price_rate")
}

func (h *Handler) overridable(use func(pricingapi.OverridableTable) error) error {
	err := errPricingUnavailable
	h.pricing.read(func(t pricingapi.Table) {
		if table, ok := t.(pricingapi.OverridableTable); ok {
			err = use(table)
		}
	})
	return err
}

type priceOverrideAnswer struct {
	Revision     *uint64 `json:"revision"`
	PriceVersion string  `json:"price_version"`
}

func (h *Handler) priceOverrideSaved(revision *uint64) (any, error) {
	out := priceOverrideAnswer{Revision: revision}
	err := h.overridable(func(t pricingapi.OverridableTable) (err error) {
		if out.PriceVersion, err = t.SyncOverrides(); err != nil {
			return fmt.Errorf("rebuild the price table: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, errors.New("the price change is saved but not in force: " + err.Error())
	}
	return out, nil
}

func (h *Handler) setPriceOverride(_ context.Context, c *teamCall) (any, error) {
	o, expected, err := c.priceOverride()
	if err != nil {
		return nil, err
	}
	c.aimAt(o)
	known := o.Account == "" || slices.ContainsFunc(h.backend.AdminAccounts(c.now), func(a engine.AdminAccount) bool { return a.ID == o.Account })
	if err := h.overridable(func(t pricingapi.OverridableTable) error {
		if !known {
			return account.ErrUnknownAccount
		}
		if t.AcceptOverride(o) != nil {
			return errPriceNotConvertible
		}
		return nil
	}); err != nil {
		return nil, err
	}
	saved, err := h.store.SetPriceOverride(o, expected, c.actor, c.now)
	if err != nil {
		return nil, fmt.Errorf("set price override: %w", err)
	}
	return h.priceOverrideSaved(&saved.Revision)
}

func (h *Handler) deletePriceOverride(_ context.Context, c *teamCall) (any, error) {
	target, expected, err := c.priceTarget()
	if err != nil {
		return nil, err
	}
	c.aimAt(target)
	if err := h.overridable(func(pricingapi.OverridableTable) error { return nil }); err != nil {
		return nil, err
	}
	if err := h.store.DeletePriceOverride(target.Account, target.UpstreamModel, expected, c.actor, c.now); err != nil {
		return nil, fmt.Errorf("delete price override: %w", err)
	}
	return h.priceOverrideSaved(nil)
}
