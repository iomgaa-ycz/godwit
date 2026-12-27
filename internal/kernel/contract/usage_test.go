package contract_test

import (
	"maps"
	"math"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var tokenMeasures = []contract.Measure{
	{Name: "input_tokens", Unit: contract.UnitToken},
	{Name: "output_tokens", Unit: contract.UnitToken},
}

func TestValidateUsageAccepts(t *testing.T) {
	t.Parallel()
	for _, u := range []contract.Usage{
		nil,
		{"input_tokens": {Value: 0, Source: contract.SourceMeasured}},
		{"input_tokens": {Value: 12, Source: contract.SourceMeasured}, "output_tokens": {Value: 3.5, Source: contract.SourceEstimated}},
		{"output_tokens": {Value: 0, Source: contract.SourceUnavailable}},
	} {
		if err := contract.ValidateUsage(tokenMeasures, u); err != nil {
			t.Errorf("ValidateUsage(%v) = %v", u, err)
		}
	}
}

func TestValidateUsageRejects(t *testing.T) {
	t.Parallel()
	for name, u := range map[string]contract.Usage{
		"undeclared name":          {"pages": {Value: 1, Source: contract.SourceMeasured}},
		"negative":                 {"input_tokens": {Value: -1, Source: contract.SourceMeasured}},
		"NaN":                      {"input_tokens": {Value: math.NaN(), Source: contract.SourceMeasured}},
		"+Inf":                     {"input_tokens": {Value: math.Inf(1), Source: contract.SourceMeasured}},
		"-Inf":                     {"input_tokens": {Value: math.Inf(-1), Source: contract.SourceMeasured}},
		"unknown source":           {"input_tokens": {Value: 1, Source: "guessed"}},
		"unavailable with a value": {"input_tokens": {Value: 3, Source: contract.SourceUnavailable}},
	} {
		if err := contract.ValidateUsage(tokenMeasures, u); err == nil {
			t.Errorf("%s: ValidateUsage(%v) accepted it", name, u)
		}
	}
	for name, decl := range map[string][]contract.Measure{
		"unknown unit": {{Name: "x", Unit: "byte"}},
		"empty name":   {{Name: "", Unit: contract.UnitCount}},
		"twice":        {{Name: "x", Unit: contract.UnitCount}, {Name: "x", Unit: contract.UnitCount}},
	} {
		if err := contract.ValidateUsage(decl, nil); err == nil {
			t.Errorf("%s: ValidateUsage accepted the declaration %v", name, decl)
		}
	}
}

func TestMergeUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		earlier, later contract.Usage
		want           contract.Usage
	}{
		{
			name:    "a later unavailable 0 does not erase an earlier value",
			earlier: contract.Usage{"input_tokens": {Value: 1200, Source: contract.SourceMeasured}},
			later: contract.Usage{
				"input_tokens":  {Value: 0, Source: contract.SourceUnavailable},
				"output_tokens": {Value: 300, Source: contract.SourceMeasured},
			},
			want: contract.Usage{
				"input_tokens":  {Value: 1200, Source: contract.SourceMeasured},
				"output_tokens": {Value: 300, Source: contract.SourceMeasured},
			},
		},
		{
			name: "a later measured 0 does not replace an earlier estimate",
			earlier: contract.Usage{
				"input_tokens":  {Value: 100, Source: contract.SourceEstimated},
				"output_tokens": {Value: 7, Source: contract.SourceMeasured},
			},
			later: contract.Usage{"input_tokens": {Value: 0, Source: contract.SourceMeasured}},
			want: contract.Usage{
				"input_tokens":  {Value: 100, Source: contract.SourceEstimated},
				"output_tokens": {Value: 7, Source: contract.SourceMeasured},
			},
		},
		{
			name:    "a later positive value replaces, source and all",
			earlier: contract.Usage{"input_tokens": {Value: 1200, Source: contract.SourceMeasured}},
			later:   contract.Usage{"input_tokens": {Value: 1500, Source: contract.SourceEstimated}},
			want:    contract.Usage{"input_tokens": {Value: 1500, Source: contract.SourceEstimated}},
		},
		{
			name:    "a later 0 the earlier lacks is added",
			earlier: contract.Usage{"input_tokens": {Value: 1200, Source: contract.SourceMeasured}},
			later:   contract.Usage{"cache_read": {Value: 0, Source: contract.SourceMeasured}},
			want: contract.Usage{
				"input_tokens": {Value: 1200, Source: contract.SourceMeasured},
				"cache_read":   {Value: 0, Source: contract.SourceMeasured},
			},
		},
		{
			name:    "an earlier 0 is replaced by a later positive value",
			earlier: contract.Usage{"input_tokens": {Value: 0, Source: contract.SourceUnavailable}},
			later:   contract.Usage{"input_tokens": {Value: 40, Source: contract.SourceMeasured}},
			want:    contract.Usage{"input_tokens": {Value: 40, Source: contract.SourceMeasured}},
		},
		{
			name:    "a measure the later lacks is kept",
			earlier: contract.Usage{"output_tokens": {Value: 7, Source: contract.SourceMeasured}},
			later:   nil,
			want:    contract.Usage{"output_tokens": {Value: 7, Source: contract.SourceMeasured}},
		},
		{name: "nil and nil", earlier: nil, later: nil, want: contract.Usage{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			earlierBefore, laterBefore := maps.Clone(tc.earlier), maps.Clone(tc.later)
			got := contract.MergeUsage(tc.earlier, tc.later)
			if !maps.Equal(got, tc.want) {
				t.Errorf("MergeUsage = %v, want %v", got, tc.want)
			}
			if !maps.Equal(tc.earlier, earlierBefore) || !maps.Equal(tc.later, laterBefore) {
				t.Errorf("MergeUsage changed an argument: %v, %v", tc.earlier, tc.later)
			}
		})
	}
}

func TestCounted(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		u    contract.Usage
		want bool
	}{
		{"nil", nil, false},
		{"empty", contract.Usage{}, false},
		{"input 0 measured", contract.Usage{"input_tokens": {Value: 0, Source: contract.SourceMeasured}}, false},
		{"input 0 unavailable, output 0 measured", contract.Usage{
			"input_tokens":  {Value: 0, Source: contract.SourceUnavailable},
			"output_tokens": {Value: 0, Source: contract.SourceMeasured},
		}, false},
		{"input 0, output 3", contract.Usage{
			"input_tokens":  {Value: 0, Source: contract.SourceMeasured},
			"output_tokens": {Value: 3, Source: contract.SourceMeasured},
		}, true},
		{"estimated above 0", contract.Usage{"output_tokens": {Value: 0.5, Source: contract.SourceEstimated}}, true},
	} {
		if got := contract.Counted(tc.u); got != tc.want {
			t.Errorf("%s: Counted(%v) = %v, want %v", tc.name, tc.u, got, tc.want)
		}
	}
}
