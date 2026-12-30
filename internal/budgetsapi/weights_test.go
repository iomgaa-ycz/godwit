package budgetsapi

import (
	"encoding/json/jsontext"
	"math"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func usage(input, output, cacheRead, cacheWrite, cacheWrite1h float64) contract.Usage {
	out := contract.Usage{}
	for name, v := range map[string]float64{
		"input_tokens": input, "output_tokens": output, "cache_read_tokens": cacheRead, "cache_write_tokens": cacheWrite, "cache_write_1h_tokens": cacheWrite1h,
	} {
		out[name] = contract.Quantity{Value: v, Source: contract.SourceMeasured}
	}
	return out
}

func TestStandardTokens(t *testing.T) {
	ones := TokenWeights{Input: 1000, Output: 1000, CacheRead: 1000, CacheWrite: 1000, CacheWrite1h: 1000}
	noRead := DefaultTokenWeights()
	noRead.CacheRead = 0
	most := TokenWeights{Input: maxWeight, Output: maxWeight, CacheRead: maxWeight, CacheWrite: maxWeight, CacheWrite1h: maxWeight}
	for name, tc := range map[string]struct {
		weights TokenWeights
		usage   contract.Usage
		want    int64
		capped  bool
	}{
		"the worked example":               {DefaultTokenWeights(), usage(1_000, 500, 20_000, 4_000, 1_000), 11_250, false},
		"weights of one add the four":      {ones, usage(1_000, 500, 20_000, 4_000, 1_000), 25_500, false},
		"cache reads may cost nothing":     {noRead, usage(1_000, 500, 20_000, 4_000, 1_000), 9_250, false},
		"the 1h part is at most the whole": {DefaultTokenWeights(), usage(0, 0, 0, 100, 900), 200, false},
		"each quantity rounds first":       {DefaultTokenWeights(), usage(1.5, 0.4, -7, 0, 0), 2, false},
		"half goes away from zero":         {DefaultTokenWeights(), usage(0, 0, 5, 0, 0), 1, false},
		"less than half goes down":         {DefaultTokenWeights(), usage(0, 0, 4, 0, 0), 0, false},
		"one rounding at the end":          {DefaultTokenWeights(), usage(0, 0, 4, 2, 0), 3, false},
		"missing measures count as zero":   {DefaultTokenWeights(), contract.Usage{"output_tokens": {Value: 3}, "images": {Value: 9}}, 15, false},
		"no usage":                         {DefaultTokenWeights(), nil, 0, false},
		"the largest result":               {ones, usage(MaxCap, 0, 0, 0, 0), MaxCap, false},
		"one over the largest":             {ones, usage(MaxCap, 1, 0, 0, 0), MaxCap, true},
		"over 64 bits in between":          {most, usage(9_000_000_000_000, 0, 0, 0, 0), 9_000_000_000_000_000, false},
		"single product over 64 bits":      {most, usage(18_446_744_073_710, 0, 0, 0, 0), MaxCap, true},
		"sum carries past 64 bits":         {most, usage(9_223_372_036_855, 9_223_372_036_855, 0, 0, 0), MaxCap, true},
		"every measure over the limit":     {most, usage(1e300, 1e300, 1e300, 1e300, 1e300), MaxCap, true},
	} {
		if got, capped := tc.weights.StandardTokens(TokensOf(tc.usage)); got != tc.want || capped != tc.capped {
			t.Errorf("%s: %d, %v; want %d, %v", name, got, capped, tc.want, tc.capped)
		}
	}
	for name, tc := range map[string]struct {
		raw    TokenUsage
		want   int64
		capped bool
	}{
		"negative 1h cache write":               {TokenUsage{CacheWrite: 100, CacheWrite1h: -50}, 125, false},
		"negative cache write and 1h":           {TokenUsage{CacheWrite: -10, CacheWrite1h: -50}, 0, false},
		"negative input and output":             {TokenUsage{Input: -5, Output: -3, CacheRead: -9}, 0, false},
		"max cache write with negative 1h part": {TokenUsage{CacheWrite: math.MaxInt64, CacheWrite1h: -1}, MaxCap, true},
	} {
		if got, capped := DefaultTokenWeights().StandardTokens(tc.raw); got != tc.want || capped != tc.capped {
			t.Errorf("%s: %d, %v; want %d, %v", name, got, capped, tc.want, tc.capped)
		}
	}
	if got := TokensOf(usage(1, 2, 3, 4, 9)); got != (TokenUsage{1, 2, 3, 4, 9}) {
		t.Errorf("raw tokens = %+v", got)
	}
}

func TestParseTokenWeights(t *testing.T) {
	for raw, want := range map[string]TokenWeights{
		`{}`: {1000, 5000, 100, 1250, 2000},
		`{"input": 0, "output": 4.125, "cache_read": 0.001}`:                                  {0, 4125, 1, 1250, 2000},
		`{"input": 1000, "output": 1000.000, "cache_write": 01.5}`:                            {},
		`{"input": 1000, "output": 1000.000, "cache_write": 1.50}`:                            {1_000_000, 1_000_000, 100, 1500, 2000},
		`{"input": 0, "output": 0, "cache_read": 0, "cache_write": 0, "cache_write_1h": 0.1}`: {0, 0, 0, 0, 100},
	} {
		got, err := ParseTokenWeights(jsontext.Value(raw))
		if got != want || (err != nil) != (want == TokenWeights{}) {
			t.Errorf("%s = %+v, %v; want %+v", raw, got, err, want)
		}
	}
	for raw, want := range map[string]string{
		`{"input": -1}`:                         "plain decimal",
		`{"input": 1e2}`:                        "plain decimal",
		`{"input": "1"}`:                        "plain decimal",
		`{"input": null}`:                       "plain decimal",
		`{"output": 0.1234}`:                    "token_weights.output must have at most 3 decimal places",
		`{"output": 1.0000}`:                    "3 decimal places",
		`{"cache_read": 1000.001}`:              "token_weights.cache_read must be from 0 to 1000",
		`{"cache_write": 99999999999999999999}`: "from 0 to 1000",
		`{"reasoning": 1}`:                      "reasoning",
		`{"Input": 1}`:                          "Input",
		`{"input": 1, "input": 2}`:              "duplicate",
		`[1]`:                                   "a map",
		`{"input": 0, "output": 0, "cache_read": 0.000, "cache_write": 0, "cache_write_1h": 0}`: "all be zero",
	} {
		if _, err := ParseTokenWeights(jsontext.Value(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %q", raw, err, want)
		}
	}
	for thousandths, want := range map[int64]string{0: "0", 1: "0.001", 100: "0.1", 1000: "1", 1250: "1.25", 1_000_000: "1000"} {
		if got := FormatWeight(thousandths); got != want {
			t.Errorf("FormatWeight(%d) = %q, want %q", thousandths, got, want)
		}
	}
}
