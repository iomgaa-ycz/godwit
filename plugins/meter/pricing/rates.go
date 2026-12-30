package pricing

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	baseCurrency      = "USD"
	referenceCurrency = "EUR"

	displayStaleAfter = 24 * time.Hour
)

var automaticCurrencies = []string{"AUD", "CAD", "CHF", "CNY", "EUR", "GBP", "HKD", "INR", "JPY", "KRW", "SGD"}

type ExchangeRates struct {
	Date   time.Time
	PerUSD map[string]int64
}

type storedRates struct {
	Date  string                     `json:"date"`
	Rates map[string]json.RawMessage `json:"rates"`
}

func ParseReferenceRates(raw []byte) (ExchangeRates, error) {
	dates, perEUR, err := readReferenceFile(raw)
	if err != nil {
		return ExchangeRates{}, err
	}
	if len(dates) != 1 {
		return ExchangeRates{}, fmt.Errorf("the reference rates have %d publication dates, not one", len(dates))
	}
	dollar, err := referenceRate(perEUR, baseCurrency)
	if err != nil {
		return ExchangeRates{}, err
	}
	perUSD := map[string]int64{}
	for _, currency := range automaticCurrencies {
		rate := big.NewRat(1, 1)
		if currency != referenceCurrency {
			if rate, err = referenceRate(perEUR, currency); err != nil {
				return ExchangeRates{}, err
			}
		}
		perUSD[currency] = roundUnits(rate.Quo(rate, dollar))
	}
	return newExchangeRates(dates[0], perUSD)
}

func readReferenceFile(raw []byte) (dates []string, perEUR map[string][]string, err error) {
	perEUR = map[string][]string{}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var inDay []bool
	for {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return dates, perEUR, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read the reference rates: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			given := map[string]string{}
			if element.Name.Local == "Cube" {
				for _, a := range element.Attr {
					given[a.Name.Local] = a.Value
				}
			}
			date, isDay := given["time"]
			if isDay {
				dates = append(dates, date)
			}
			if currency, isRate := given["currency"]; isRate && len(inDay) > 0 && inDay[len(inDay)-1] {
				perEUR[currency] = append(perEUR[currency], given["rate"])
			}
			inDay = append(inDay, isDay)
		case xml.EndElement:
			inDay = inDay[:len(inDay)-1]
		}
	}
}

func referenceRate(perEUR map[string][]string, currency string) (*big.Rat, error) {
	given := perEUR[currency]
	if len(given) != 1 {
		return nil, fmt.Errorf("the reference rates name %s %d times, not once", currency, len(given))
	}
	if len(given[0]) > maxNumberLen || !plainNumber.MatchString(given[0]) {
		return nil, fmt.Errorf("the reference rate of %s is not a plain decimal number", currency)
	}
	rate, ok := new(big.Rat).SetString(given[0])
	if !ok || rate.Cmp(big.NewRat(1, unitsPerOne)) < 0 || rate.Cmp(big.NewRat(maxUnits, unitsPerOne)) > 0 {
		return nil, fmt.Errorf("the reference rate of %s is out of range", currency)
	}
	return rate, nil
}

func parseStoredRates(raw []byte) (ExchangeRates, error) {
	var in storedRates
	if err := decodeStrict(raw, &in); err != nil {
		return ExchangeRates{}, fmt.Errorf("read the exchange rates: %w", err)
	}
	perUSD := map[string]int64{}
	for currency, rate := range in.Rates {
		units, err := plainUnits(rate, unitPlaces, 1, maxUnits)
		if err != nil {
			return ExchangeRates{}, fmt.Errorf("the exchange rate of %s %w", currency, err)
		}
		perUSD[currency] = units
	}
	return newExchangeRates(in.Date, perUSD)
}

func newExchangeRates(date string, perUSD map[string]int64) (ExchangeRates, error) {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ExchangeRates{}, errors.New("the exchange rates have no valid publication date")
	}
	if len(perUSD) != len(automaticCurrencies) {
		return ExchangeRates{}, fmt.Errorf("there are %d exchange rates, not %d", len(perUSD), len(automaticCurrencies))
	}
	for _, currency := range automaticCurrencies {
		if units := perUSD[currency]; units < 1 || units > maxUnits {
			return ExchangeRates{}, fmt.Errorf("the exchange rate of %s is missing or out of range", currency)
		}
	}
	return ExchangeRates{Date: day, PerUSD: perUSD}, nil
}

func (r ExchangeRates) MarshalJSON() ([]byte, error) {
	out := storedRates{Date: r.Date.Format(time.DateOnly), Rates: map[string]json.RawMessage{}}
	for currency, units := range r.PerUSD {
		out.Rates[currency] = json.RawMessage(formatUnits(units, unitPlaces))
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode the exchange rates: %w", err)
	}
	return data, nil
}

type quote struct {
	currency string
	units    int64
	source   string
	at       time.Time
}

type rateBook struct {
	written   map[string]int64
	automatic ExchangeRates
	source    string
	fetchedAt time.Time
}

func (b rateBook) quote(currency string) (quote, bool) {
	if units, ok := b.written[currency]; ok {
		return quote{currency: currency, units: units, source: pricingapi.RateConfig}, true
	}
	units, ok := b.automatic.PerUSD[currency]
	return quote{currency: currency, units: units, source: b.source, at: b.automatic.Date}, ok
}

func (b rateBook) stale(source string, now time.Time) bool {
	return source == pricingapi.RateBuiltin || source == pricingapi.RateLive && now.Sub(b.fetchedAt) > displayStaleAfter
}

func (b rateBook) display(currency, shown string, now time.Time) pricingapi.Display {
	out := pricingapi.Display{Currency: currency}
	if shown == "" || shown == currency {
		return out
	}
	units := map[string]int64{baseCurrency: unitsPerOne}
	caution := []string{pricingapi.RateBuiltin, pricingapi.RateLive, pricingapi.RateConfig}
	first := len(caution)
	for _, c := range []string{shown, currency} {
		if c == baseCurrency {
			continue
		}
		q, ok := b.quote(c)
		if !ok {
			return out
		}
		units[c] = q.units
		first = min(first, slices.Index(caution, q.source))
		if !q.at.IsZero() && (out.RateAt.IsZero() || q.at.Before(out.RateAt)) {
			out.RateAt = q.at
		}
		out.RateStale = out.RateStale || b.stale(q.source, now)
	}
	out.DisplayCurrency, out.RateSource = shown, caution[first]
	out.Rate = pricingapi.FormatRate(big.NewRat(units[shown], units[currency]))
	return out
}

type converter struct {
	to   string
	book rateBook
	used map[string]quote
}

func (c *converter) units(currency string) int64 {
	if currency == baseCurrency {
		return unitsPerOne
	}
	q, ok := c.book.quote(currency)
	if !ok {
		return 0
	}
	c.used[currency] = q
	return q.units
}

func (c *converter) price(p pricingapi.Price, from string) (pricingapi.Price, bool) {
	if from == c.to {
		return scalePrice(p, 1, 1)
	}
	by, over := c.units(c.to), c.units(from)
	if by == 0 || over == 0 {
		return pricingapi.Price{}, false
	}
	return scalePrice(p, by, over)
}
