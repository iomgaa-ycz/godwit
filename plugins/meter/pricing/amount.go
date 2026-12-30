package pricing

import (
	"math/bits"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	measureInput        = "input_tokens"
	measureOutput       = "output_tokens"
	measureCacheRead    = "cache_read_tokens"
	measureCacheWrite   = "cache_write_tokens"
	measureCacheWrite1h = "cache_write_1h_tokens"
)

type quantities struct {
	input, output, cacheRead, cacheWrite, cacheWrite1h int64
}

func quantitiesOf(u contract.Usage) (out quantities, known bool) {
	known = true
	for name, q := range u {
		n := pricingapi.RoundQuantity(q.Value)
		switch name {
		case measureInput:
			out.input = n
		case measureOutput:
			out.output = n
		case measureCacheRead:
			out.cacheRead = n
		case measureCacheWrite:
			out.cacheWrite = n
		case measureCacheWrite1h:
			out.cacheWrite1h = n
		default:
			known = known && q.Value <= 0
		}
	}
	out.cacheWrite1h = min(out.cacheWrite1h, out.cacheWrite)
	return out, known
}

func amount(p pricingapi.Price, n quantities) (micros int64, capped bool) {
	rates, size := p.Rates, n.input+n.cacheRead+n.cacheWrite
	for _, t := range p.Tiers {
		if size > t.Above {
			rates = t.Rates
		}
	}
	var hi, lo uint64
	for _, part := range [...][2]int64{
		{n.input, rates.Input},
		{n.output, rates.Output},
		{n.cacheRead, rates.CacheRead},
		{n.cacheWrite - n.cacheWrite1h, rates.CacheWrite},
		{n.cacheWrite1h, rates.CacheWrite1h},
	} {
		h, l := bits.Mul64(unsigned(part[0]), unsigned(part[1]))
		var carry uint64
		lo, carry = bits.Add64(lo, l, 0)
		hi, _ = bits.Add64(hi, h, carry)
	}
	return pricingapi.RoundDiv(hi, lo, unitsPerOne)
}
