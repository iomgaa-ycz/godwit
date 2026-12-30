package pricingapi

import (
	"math"
	"math/big"
	"math/bits"
	"strings"
)

const MaxMicros = 1<<53 - 1

const rateDigits = 12

func AddMicros(a, b int64) (sum int64, capped bool) {
	if a > MaxMicros-b {
		return MaxMicros, true
	}
	return a + b, false
}

func RoundQuantity(v float64) int64 {
	switch r := math.Round(v); {
	case r >= MaxMicros:
		return MaxMicros
	case r > 0:
		return int64(r)
	}
	return 0
}

func RoundDiv(hi, lo, divisor uint64) (micros int64, capped bool) {
	if hi >= divisor {
		return MaxMicros, true
	}
	q, rest := bits.Div64(hi, lo, divisor)
	if q >= MaxMicros {
		return MaxMicros, q > MaxMicros || rest >= divisor-rest
	}
	if rest >= divisor-rest {
		q++
	}
	return int64(q), false
}

func FormatRate(rate *big.Rat) string {
	whole, fraction, _ := strings.Cut(rate.FloatString(2*rateDigits), ".")
	places := rateDigits - len(whole)
	if whole == "0" {
		places = rateDigits + len(fraction) - len(strings.TrimLeft(fraction, "0"))
	}
	s := rate.FloatString(max(places, 0))
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
