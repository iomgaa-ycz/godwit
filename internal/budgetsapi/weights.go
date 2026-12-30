package budgetsapi

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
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

	weightPlaces = 3
	wholeWeight  = 1000
	maxWeight    = 1000 * wholeWeight
)

type TokenWeights struct{ Input, Output, CacheRead, CacheWrite, CacheWrite1h int64 }

type TokenUsage struct{ Input, Output, CacheRead, CacheWrite, CacheWrite1h int64 }

func DefaultTokenWeights() TokenWeights {
	return TokenWeights{Input: 1000, Output: 5000, CacheRead: 100, CacheWrite: 1250, CacheWrite1h: 2000}
}

func ParseTokenWeights(raw jsontext.Value) (TokenWeights, error) {
	var written struct {
		Input        jsontext.Value `json:"input"`
		Output       jsontext.Value `json:"output"`
		CacheRead    jsontext.Value `json:"cache_read"`
		CacheWrite   jsontext.Value `json:"cache_write"`
		CacheWrite1h jsontext.Value `json:"cache_write_1h"`
	}
	if raw.Kind() != '{' {
		return TokenWeights{}, errors.New("token_weights must be a map")
	}
	if err := jsonv2.Unmarshal(raw, &written, jsonv2.RejectUnknownMembers(true)); err != nil {
		return TokenWeights{}, fmt.Errorf("token_weights: %w", err)
	}
	w := DefaultTokenWeights()
	for _, k := range []struct {
		name  string
		value jsontext.Value
		into  *int64
	}{
		{"input", written.Input, &w.Input},
		{"output", written.Output, &w.Output},
		{"cache_read", written.CacheRead, &w.CacheRead},
		{"cache_write", written.CacheWrite, &w.CacheWrite},
		{"cache_write_1h", written.CacheWrite1h, &w.CacheWrite1h},
	} {
		if k.value == nil {
			continue
		}
		v, err := parseUnits(string(k.value), weightPlaces, maxWeight)
		if err != nil {
			return TokenWeights{}, fmt.Errorf("token_weights.%s %w", k.name, err)
		}
		*k.into = v
	}
	if w == (TokenWeights{}) {
		return TokenWeights{}, errors.New("token_weights must not all be zero")
	}
	return w, nil
}

func FormatWeight(thousandths int64) string { return formatUnits(thousandths, weightPlaces) }

func TokensOf(u contract.Usage) TokenUsage {
	return TokenUsage{
		Input:        pricingapi.RoundQuantity(u[measureInput].Value),
		Output:       pricingapi.RoundQuantity(u[measureOutput].Value),
		CacheRead:    pricingapi.RoundQuantity(u[measureCacheRead].Value),
		CacheWrite:   pricingapi.RoundQuantity(u[measureCacheWrite].Value),
		CacheWrite1h: pricingapi.RoundQuantity(u[measureCacheWrite1h].Value),
	}
}

func (w TokenWeights) StandardTokens(n TokenUsage) (tokens int64, capped bool) {
	write := max(n.CacheWrite, 0)
	longWrite := min(max(n.CacheWrite1h, 0), write)
	var hi, lo uint64
	for _, part := range [...][2]int64{
		{n.Input, w.Input},
		{n.Output, w.Output},
		{n.CacheRead, w.CacheRead},
		{write - longWrite, w.CacheWrite},
		{longWrite, w.CacheWrite1h},
	} {
		h, l := bits.Mul64(unsigned(part[0]), unsigned(part[1]))
		var carry uint64
		lo, carry = bits.Add64(lo, l, 0)
		hi, _ = bits.Add64(hi, h, carry)
	}
	return pricingapi.RoundDiv(hi, lo, wholeWeight)
}

func unsigned(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}
