package pricingapi_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func tieredOverride(account, model string) pricingapi.Override {
	return pricingapi.Override{
		Account: account, UpstreamModel: model, Currency: "CNY", Revision: 7, UpdatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		Price: &pricingapi.Price{Rates: pricingapi.Rates{Input: 4, Output: 8}, Tiers: []pricingapi.Tier{{Above: 200000, Rates: pricingapi.Rates{Input: 6}}}},
	}
}

func TestOverridesAreSortedAndCannotBeChanged(t *testing.T) {
	t.Parallel()
	given := []pricingapi.Override{
		tieredOverride("b", "m"), tieredOverride("b", ""), tieredOverride("a", "Z"), tieredOverride("a", "y"), tieredOverride("", "z"),
	}
	set := pricingapi.NewOverrides(given...)
	given[4].Price.Input, given[4].Price.Tiers[0].Above = 9, 9
	first := set.All()
	first[0].Price.Output, first[0].Price.Tiers[0].Input, first[1] = 9, 9, pricingapi.Override{}
	var order []string
	for _, o := range set.All() {
		order = append(order, o.Account+"/"+o.UpstreamModel)
		if want := tieredOverride(o.Account, o.UpstreamModel); !reflect.DeepEqual(o, want) {
			t.Errorf("the set holds %+v, want %+v", o, want)
		}
	}
	if want := []string{"/z", "a/y", "a/Z", "b/", "b/m"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order %q, want %q", order, want)
	}
	if all := pricingapi.NewOverrides().All(); all == nil || len(all) != 0 {
		t.Errorf("an empty set gives %#v", all)
	}
}

func TestOneTargetHasOneKeyInAnyLetterCase(t *testing.T) {
	t.Parallel()
	key := tieredOverride("glm-3", " Vendor/Model-A ").Key()
	if key != pricingapi.KeyOfOverride("glm-3", "vendor/model-a") {
		t.Errorf("key %+v", key)
	}
	for _, other := range []pricingapi.OverrideKey{
		pricingapi.KeyOfOverride("GLM-3", "vendor/model-a"), pricingapi.KeyOfOverride("", "vendor/model-a"),
		pricingapi.KeyOfOverride("glm-3", "model-a"), pricingapi.KeyOfOverride("glm-3", pricingapi.EveryModel), pricingapi.KeyOfOverride("glm-3", ""),
	} {
		if other == key {
			t.Errorf("another target has the key %+v", other)
		}
	}
}

func TestSavedOverridesReadBackTheSame(t *testing.T) {
	t.Parallel()
	free := pricingapi.Override{UpstreamModel: "m", Currency: "USD", Price: &pricingapi.Price{}}
	for _, o := range []pricingapi.Override{tieredOverride("a", "m"), {Account: "a", PriceRate: "0.8", Revision: 3}, {Account: "a", PriceRate: "0"}, free} {
		raw, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		var back pricingapi.Override
		if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, o) {
			t.Errorf("%s reads back as %+v: %v", raw, back, err)
		}
	}
}

func TestOneHourCacheWriteIsFilledFromTheOtherPrices(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		model string
		rates pricingapi.Rates
		want  int64
	}{
		"claude":                     {"anthropic/Claude-Sonnet", pricingapi.Rates{Input: 300, CacheWrite: 375}, 600},
		"claude without cache write": {"claude-x", pricingapi.Rates{Input: 300}, 0},
		"another model":              {"glm-5.4", pricingapi.Rates{Input: 300, CacheWrite: 375}, 375},
		"every model":                {pricingapi.EveryModel, pricingapi.Rates{Input: 300, CacheWrite: 375}, 375},
	} {
		if got := pricingapi.OneHourCacheWrite(tc.model, tc.rates); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

func TestOnlyTheExtendedTableTakesOverrides(t *testing.T) {
	t.Parallel()
	var table pricingapi.Table = &pricingtest.FakeTable{}
	if _, ok := table.(pricingapi.OverridableTable); !ok {
		t.Error("the fake table takes no overrides")
	}
	if _, ok := any(struct{ pricingapi.Table }{table}).(pricingapi.OverridableTable); ok {
		t.Error("a table without the extension takes overrides")
	}
	source := pricingtest.NewOverrides()
	before := source.PriceOverrides()
	if source.PriceOverrides() != before {
		t.Error("the same content has two sets")
	}
	if source.Set(tieredOverride("a", "m")); source.PriceOverrides() == before || len(before.All()) != 0 {
		t.Error("a change did not publish a new set")
	}
}
