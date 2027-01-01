package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	defaultDisplayCurrency = "CNY"
	defaultRetentionDays   = 90
	CatalogURL             = "https://models.dev/api.json"
	RatesURL               = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"

	everyModel = pricingapi.EveryModel
)

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

type config struct {
	dir             string
	retentionDays   int
	currency        string
	displayCurrency string
	catalogSync     bool
	ratesSync       bool
	catalogURL      string
	ratesURL        string
	rates           map[string]int64
	models          map[string]*writtenPrice
	accounts        map[string]*writtenAccount
}

type writtenPrice struct {
	model    string
	currency string
	price    pricingapi.Price
}

type writtenAccount struct {
	factor   int64
	models   map[string]*writtenPrice
	fallback *writtenPrice
}

func parseConfig(raw json.RawMessage, builtin ExchangeRates) (*config, error) {
	c := &config{
		retentionDays: defaultRetentionDays, currency: baseCurrency, displayCurrency: defaultDisplayCurrency,
		catalogSync: true, ratesSync: true, catalogURL: CatalogURL, ratesURL: RatesURL,
		rates: map[string]int64{}, models: map[string]*writtenPrice{}, accounts: map[string]*writtenAccount{},
	}
	var dir *string
	var memoryOnly bool
	err := fields{
		"dir": decoded(&dir, "a string"), "memory_only": flag(&memoryOnly), "retention_days": days(&c.retentionDays),
		"currency": text(&c.currency), "display_currency": text(&c.displayCurrency),
		"catalog_sync": flag(&c.catalogSync), "fx_sync": flag(&c.ratesSync),
		"catalog_url": address(&c.catalogURL), "fx_url": address(&c.ratesURL),
		"exchange_rates": c.readRates, "models": c.readModels, "accounts": c.readAccounts,
	}.read(ID, raw)
	if err != nil {
		return nil, err
	}
	if (dir != nil) == memoryOnly {
		return nil, fmt.Errorf("%s: write exactly one of dir and memory_only: true", ID)
	}
	if !currencyCode.MatchString(c.currency) || c.displayCurrency != "" && !currencyCode.MatchString(c.displayCurrency) {
		return nil, fmt.Errorf("%s: currency and display_currency must be three capital letters; only display_currency may be empty", ID)
	}
	if err := c.convertible(builtin); err != nil {
		return nil, err
	}
	if dir != nil {
		if c.dir, err = filekit.ResolveDir(*dir); err == nil {
			c.dir, err = filekit.CanonicalDir(c.dir)
		}
		if err != nil {
			return nil, fmt.Errorf("%s.dir: %w", ID, err)
		}
	}
	return c, nil
}

func address(to *string) setter {
	return func(path string, value json.RawMessage) error {
		var given string
		if err := json.Unmarshal(value, &given); err != nil {
			return fmt.Errorf("%s must be a string", path)
		}
		u, err := url.Parse(given)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Contains(given, "#") {
			return fmt.Errorf("%s must be an http:// or https:// address with a host and without user information or a fragment", path)
		}
		*to = given
		return nil
	}
}

func (c *config) readRates(path string, raw json.RawMessage) error {
	return eachKey(path, raw, func(currency, at string, value json.RawMessage) error {
		if !currencyCode.MatchString(currency) || currency == baseCurrency {
			return fmt.Errorf("%s must be named by three capital letters other than %s", at, baseCurrency)
		}
		var units int64
		if err := decimal(&units, unitPlaces, 1, maxUnits)(at, value); err != nil {
			return err
		}
		c.rates[currency] = units
		return nil
	})
}

func (c *config) readModels(path string, raw json.RawMessage) error {
	return eachKey(path, raw, func(name, at string, value json.RawMessage) error {
		if strings.TrimSpace(name) == everyModel {
			return fmt.Errorf("%s: %q is only for the models of one account", path, everyModel)
		}
		return readModel(c.models, name, at, value)
	})
}

func readModel(into map[string]*writtenPrice, name, path string, raw json.RawMessage) error {
	key := modelkey.Key(name)
	if key == "" {
		return fmt.Errorf("%s has an empty model name", path)
	}
	if into[key] != nil {
		return fmt.Errorf("%s names the same model as %q", path, into[key].model)
	}
	p, err := readPrice(path, raw, name)
	if err != nil {
		return err
	}
	p.model = strings.TrimSpace(name)
	into[key] = p
	return nil
}

func (c *config) readAccounts(path string, raw json.RawMessage) error {
	return eachKey(path, raw, func(id, at string, value json.RawMessage) error {
		if id == "" {
			return fmt.Errorf("%s has an empty account name", path)
		}
		a := &writtenAccount{factor: wholeFactor, models: map[string]*writtenPrice{}}
		c.accounts[id] = a
		return fields{
			"price_rate": decimal(&a.factor, factorPlaces, 0, maxFactor),
			"models": func(path string, raw json.RawMessage) error {
				return eachKey(path, raw, func(name, at string, value json.RawMessage) error {
					if strings.TrimSpace(name) != everyModel {
						return readModel(a.models, name, at, value)
					}
					if a.fallback != nil {
						return fmt.Errorf("%s is written twice", at)
					}
					var err error
					a.fallback, err = readPrice(at, value, everyModel)
					return err
				})
			},
		}.read(at, value)
	})
}

func readPrice(path string, raw json.RawMessage, model string) (*writtenPrice, error) {
	out := &writtenPrice{}
	rates, err := readPriceRates(path, raw, model, fields{
		"currency": func(at string, value json.RawMessage) error {
			if err := text(&out.currency)(at, value); err != nil {
				return err
			}
			if !currencyCode.MatchString(out.currency) {
				return fmt.Errorf("%s must be three capital letters", at)
			}
			return nil
		},
		"tiers": func(at string, value json.RawMessage) error {
			var tiers []json.RawMessage
			if err := decoded(&tiers, "a list")(at, value); err != nil {
				return err
			}
			for i, tier := range tiers {
				t, err := readTier(at+"["+strconv.Itoa(i)+"]", tier, model)
				if err != nil {
					return err
				}
				if i > 0 && t.Above <= out.price.Tiers[i-1].Above {
					return fmt.Errorf("%s must be in strictly ascending order of above", at)
				}
				out.price.Tiers = append(out.price.Tiers, t)
			}
			return nil
		},
	})
	out.price.Rates = rates
	return out, err
}

func readTier(path string, raw json.RawMessage, model string) (pricingapi.Tier, error) {
	var out pricingapi.Tier
	rates, err := readPriceRates(path, raw, model, fields{"above": decimal(&out.Above, 0, 1, pricingapi.MaxMicros)})
	if err == nil && out.Above == 0 {
		err = fmt.Errorf("%s.above is missing", path)
	}
	out.Rates = rates
	return out, err
}

func readPriceRates(path string, raw json.RawMessage, model string, more fields) (pricingapi.Rates, error) {
	const missing = -1
	out := pricingapi.Rates{Input: missing, Output: missing, CacheRead: missing, CacheWrite: missing, CacheWrite1h: missing}
	required := map[string]*int64{"input": &out.Input, "output": &out.Output, "cache_read": &out.CacheRead, "cache_write": &out.CacheWrite}
	known := maps.Clone(more)
	known["cache_write_1h"] = decimal(&out.CacheWrite1h, unitPlaces, 0, maxUnits)
	for name, to := range required {
		known[name] = decimal(to, unitPlaces, 0, maxUnits)
	}
	if err := known.read(path, raw); err != nil {
		return out, err
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if *required[name] == missing {
			return out, fmt.Errorf("%s.%s is missing; write 0 for a free one", path, name)
		}
	}
	if out.CacheWrite1h == missing {
		out.CacheWrite1h = pricingapi.OneHourCacheWrite(model, out)
	}
	return out, nil
}

func (c *config) prices() iter.Seq2[string, *writtenPrice] {
	return func(yield func(string, *writtenPrice) bool) {
		for _, key := range slices.Sorted(maps.Keys(c.models)) {
			if !yield("models."+c.models[key].model, c.models[key]) {
				return
			}
		}
		for _, id := range slices.Sorted(maps.Keys(c.accounts)) {
			a, at := c.accounts[id], "accounts."+id+".models."
			for _, key := range slices.Sorted(maps.Keys(a.models)) {
				if !yield(at+a.models[key].model, a.models[key]) {
					return
				}
			}
			if a.fallback != nil && !yield(at+everyModel, a.fallback) {
				return
			}
		}
	}
}

var errNoRate = errors.New("has no exchange rate: write it in exchange_rates")

func (c *config) convertible(builtin ExchangeRates) error {
	hasRate := func(currency string) bool {
		return currency == "" || currency == baseCurrency || c.rates[currency] != 0 || slices.Contains(automaticCurrencies, currency)
	}
	for _, currency := range []string{c.currency, c.displayCurrency} {
		if !hasRate(currency) {
			return fmt.Errorf("%s: %s %w", ID, currency, errNoRate)
		}
	}
	conv := converter{to: c.currency, book: rateBook{written: c.rates, automatic: builtin}, used: map[string]quote{}}
	for path, p := range c.prices() {
		if p.currency == "" {
			p.currency = c.currency
		}
		if !hasRate(p.currency) {
			return fmt.Errorf("%s: %s: %s %w", ID, path, p.currency, errNoRate)
		}
		if _, ok := conv.price(p.price, p.currency); !ok {
			return fmt.Errorf("%s: %s: a price is above 1000000 %s per million tokens after conversion", ID, path, c.currency)
		}
	}
	return nil
}

func (c *config) needsAutomaticRates() bool {
	automatic := func(currency string) bool {
		return c.rates[currency] == 0 && slices.Contains(automaticCurrencies, currency)
	}
	if automatic(c.currency) || c.converts() && automatic(c.displayCurrency) {
		return true
	}
	for _, p := range c.prices() {
		if automatic(p.currency) {
			return true
		}
	}
	return false
}

func (c *config) converts() bool {
	return c.displayCurrency != "" && c.displayCurrency != c.currency
}
