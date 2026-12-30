package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"math/bits"
	"regexp"
	"strconv"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	unitPlaces   = 6
	factorPlaces = 3

	unitsPerOne  = 1_000_000
	maxUnits     = 1_000_000 * unitsPerOne
	wholeFactor  = 1_000
	maxFactor    = 1_000 * wholeFactor
	maxNumberLen = 64
)

var (
	plainNumber  = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	sourceNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]{1,2})?$`)
)

func plainUnits(raw json.RawMessage, places int, least, most int64) (int64, error) {
	text := string(raw)
	if !plainNumber.MatchString(text) {
		return 0, errors.New("must be a plain decimal number without a sign or an exponent")
	}
	whole, fraction, _ := strings.Cut(text, ".")
	if len(fraction) > places {
		return 0, fmt.Errorf("has more than %d decimal places", places)
	}
	v, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", places-len(fraction)), 10, 64)
	if err != nil || v < least || v > most {
		return 0, fmt.Errorf("must be from %s to %s", formatUnits(least, places), formatUnits(most, places))
	}
	return v, nil
}

func formatUnits(v int64, places int) string {
	digits := strconv.FormatInt(v, 10)
	if missing := places + 1 - len(digits); missing > 0 {
		digits = strings.Repeat("0", missing) + digits
	}
	at := len(digits) - places
	return strings.TrimRight(strings.TrimRight(digits[:at]+"."+digits[at:], "0"), ".")
}

func sourceValue(raw json.RawMessage) (*big.Rat, bool) {
	if len(raw) > maxNumberLen || !sourceNumber.Match(raw) {
		return nil, false
	}
	return new(big.Rat).SetString(string(raw))
}

func sourceUnits(raw json.RawMessage) (int64, bool) {
	v, ok := sourceValue(raw)
	if !ok || v.Sign() < 0 || v.Cmp(big.NewRat(maxUnits, unitsPerOne)) > 0 {
		return 0, false
	}
	return roundUnits(v), true
}

func roundUnits(v *big.Rat) int64 {
	double := new(big.Int).Mul(v.Num(), big.NewInt(2*unitsPerOne))
	double.Add(double, v.Denom())
	return double.Quo(double, new(big.Int).Lsh(v.Denom(), 1)).Int64()
}

func sourceCount(raw json.RawMessage) (int64, bool) {
	v, ok := sourceValue(raw)
	if !ok || !v.IsInt() || v.Sign() <= 0 || v.Cmp(big.NewRat(pricingapi.MaxMicros, 1)) > 0 {
		return 0, false
	}
	return v.Num().Int64(), true
}

func unsigned(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

func scaled(v, by, over int64) (int64, bool) {
	hi, lo := bits.Mul64(unsigned(v), unsigned(by))
	out, capped := pricingapi.RoundDiv(hi, lo, unsigned(over))
	return out, !capped && out <= maxUnits
}

func scalePrice(p pricingapi.Price, by, over int64) (pricingapi.Price, bool) {
	valid := true
	rates := func(r pricingapi.Rates) pricingapi.Rates {
		for _, v := range []*int64{&r.Input, &r.Output, &r.CacheRead, &r.CacheWrite, &r.CacheWrite1h} {
			out, ok := scaled(*v, by, over)
			*v, valid = out, valid && ok
		}
		return r
	}
	out := pricingapi.Price{Rates: rates(p.Rates)}
	for _, t := range p.Tiers {
		out.Tiers = append(out.Tiers, pricingapi.Tier{Above: t.Above, Rates: rates(t.Rates)})
	}
	return out, valid
}
