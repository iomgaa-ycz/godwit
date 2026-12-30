package pricing

import (
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func TestTheWorkedExampleCostsWhatTheHandCalculationSays(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline, `"accounts": {"cheap": {"price_rate": 0.8}}`)
	usage := tokens(1_000, 500, 20_000, 4_000, 1_000)
	got := w.call(nil, use{"cheap", "claude-worked", usage}, use{"other", "claude-worked", usage})
	if s := shown(got); s != "27000/33750/catalog 33750/33750/catalog" {
		t.Errorf("costs = %s", s)
	}
	if got.Currency != "USD" || len(got.PriceVersion) != versionDigits || got.PriceVersion != w.state().PriceVersion {
		t.Errorf("call cost = %+v", got)
	}
	if a := got.Attempts[1]; a.Seq != 2 || a.Account != "other" || a.Adapter != "fake" {
		t.Errorf("attempt = %+v", a)
	}
}

func TestAmounts(t *testing.T) {
	flat := func(v int64) pricingapi.Rates {
		return pricingapi.Rates{Input: v, Output: v, CacheRead: v, CacheWrite: v, CacheWrite1h: v}
	}
	tiered := pricingapi.Price{Rates: flat(1_000_000), Tiers: []pricingapi.Tier{{Above: 100, Rates: flat(2_000_000)}, {Above: 200, Rates: flat(3_000_000)}}}
	each := pricingapi.Price{Rates: pricingapi.Rates{Input: 1_000_000, Output: 10_000_000, CacheRead: 100_000_000, CacheWrite: 1_000_000_000, CacheWrite1h: 10_000_000_000}}
	most := pricingapi.Price{Rates: flat(maxUnits)}
	for name, c := range map[string]struct {
		price  pricingapi.Price
		usage  contract.Usage
		want   int64
		capped bool
	}{
		"each measure has its price":      {each, tokens(1, 2, 3, 9, 4), 1 + 20 + 300 + 5_000 + 40_000, false},
		"1h part above the whole":         {each, tokens(0, 0, 0, 2, 5), 20_000, false},
		"at the first tier border":        {tiered, tokens(100, 7, 0, 0, 0), 107, false},
		"one token over it":               {tiered, tokens(101, 7, 0, 0, 0), 216, false},
		"cache counts for the size":       {tiered, tokens(50, 0, 26, 25, 25), 202, false},
		"output does not":                 {tiered, tokens(50, 900, 0, 0, 0), 950, false},
		"at the second border":            {tiered, tokens(200, 0, 0, 0, 0), 400, false},
		"over it":                         {tiered, tokens(201, 0, 0, 0, 0), 603, false},
		"quantities round half away":      {tiered, tokens(1.5, 2.4, 0, 0, 0), 4, false},
		"a rounded size decides the tier": {tiered, tokens(100.5, 0, 0, 0, 0), 202, false},
		"negative counts as zero":         {tiered, tokens(-5, 3, 0, 0, 0), 3, false},
		"below half a micro":              {pricingapi.Price{Rates: flat(499_999)}, tokens(1, 0, 0, 0, 0), 0, false},
		"half a micro":                    {pricingapi.Price{Rates: flat(500_000)}, tokens(1, 0, 0, 0, 0), 1, false},
		"one rounding at the end":         {pricingapi.Price{Rates: flat(400_000)}, tokens(1, 1, 0, 0, 0), 1, false},
		"free":                            {pricingapi.Price{}, tokens(5, 5, 5, 5, 5), 0, false},
		"over 64 bits in between":         {most, tokens(9_007_199_254, 0, 0, 0, 0), 9_007_199_254_000_000, false},
		"over the largest amount":         {most, tokens(9_007_199_255, 0, 0, 0, 0), pricingapi.MaxMicros, true},
		"over 128 bits":                   {most, tokens(1e300, 1e300, 1e300, 1e300, 1e300), pricingapi.MaxMicros, true},
	} {
		n, known := quantitiesOf(c.usage)
		got, capped := amount(c.price, n)
		if !known || got != c.want || capped != c.capped {
			t.Errorf("%s: %d, %v, %v; want %d, %v", name, got, capped, known, c.want, c.capped)
		}
	}
}

func TestAnUnknownMeasureLeavesTheAttemptUnpriced(t *testing.T) {
	log := captureLog(t)
	w := newWorld(t)
	w.start(memory, offline, `"models": {"dear": {"input": 1000000, "output": 0, "cache_read": 0, "cache_write": 0}}`)
	usage := tokens(1_000_000, 0, 0, 0, 0)
	usage["images"] = contract.Quantity{Value: 0, Source: contract.SourceUnavailable}
	zero := w.call(nil, use{"a", "gpt-listed", usage})
	usage["images"] = contract.Quantity{Value: 1, Source: contract.SourceMeasured}
	if got := shown(zero) + " " + shown(w.call(nil, use{"a", "gpt-listed", usage})); got != "2000000/2000000/catalog null/null/" {
		t.Errorf("costs = %s", got)
	}
	if got := shown(w.call(nil, use{"a", "dear", tokens(1e12, 0, 0, 0, 0)})); got != "9007199254740991/9007199254740991/model_default" {
		t.Errorf("capped cost = %s", got)
	}
	if !strings.Contains(log.String(), "largest amount") {
		t.Errorf("log = %s", log)
	}
}

func TestTheFirstOfFivePlacesGivesThePrice(t *testing.T) {
	flat := func(input string) string {
		return `{"input": ` + input + `, "output": 0, "cache_read": 0, "cache_write": 0}`
	}
	w := newWorld(t)
	w.start(memory, offline, `"models": {"everywhere": `+flat("30")+`, "gpt-listed": `+flat("31")+`, "no-account": `+flat("32")+`, "free": `+flat("0")+`}`,
		`"accounts": {
			"full": {"price_rate": 2, "models": {"*": `+flat("20")+`, "everywhere": `+flat("10")+`}},
			"star": {"price_rate": 2, "models": {"*": `+flat("21")+`}},
			"rate": {"price_rate": 2},
			"zero": {"price_rate": 0},
			"gone-b": {"models": {"rumor": {"input": 40, "output": 5, "cache_read": 1, "cache_write": 0}}},
			"gone-a": {"models": {"rumor": {"input": 5, "output": 40, "cache_read": 2, "cache_write": 0}}},
			"gone-c": {"models": {"rumor": `+flat("44")+`}}}`)
	for _, c := range []struct{ account, model, want string }{
		{"full", "everywhere", "10000000/30000000/account_model"},
		{"full", " EVERYWHERE ", "10000000/30000000/account_model"},
		{"full", "claude-worked", "20000000/3000000/account_default"},
		{"full", "rumor", "20000000/null/account_default"},
		{"star", "everywhere", "21000000/30000000/account_default"},
		{"rate", "everywhere", "30000000/30000000/model_default"},
		{"rate", "gpt-listed", "31000000/31000000/model_default"},
		{"rate", "claude-worked", "6000000/3000000/catalog"},
		{"zero", "claude-worked", "0/3000000/catalog"},
		{"zero", "everywhere", "30000000/30000000/model_default"},
		{"rate", "rumor", "5000000/null/highest_known"},
		{"gone-b", "rumor", "40000000/null/account_model"},
		{"rate", "free", "0/0/model_default"},
		{"rate", "never-heard-of", "null/null/"},
	} {
		if got := shown(w.call(nil, million(c.account, c.model))); got != c.want {
			t.Errorf("%s/%s = %s, want %s", c.account, c.model, got, c.want)
		}
		_, source, ok := w.state().Prices.Price(c.account, c.model)
		if want := c.want[strings.LastIndexByte(c.want, '/')+1:]; source != want || ok != (want != "") {
			t.Errorf("the table gives %s/%s the source %q, %v", c.account, c.model, source, ok)
		}
	}
}

func TestAPriceOverTheLimitAfterTheRateIsUnpricedAndStopsTheSearch(t *testing.T) {
	for _, c := range []struct{ rate, a, b, c, log string }{
		{"1000000", "null/null/", "null/null/", "1000000/null/account_model", "count as unpriced\" prices=2"},
		{"50000", "null/150000000000/", "75000000000/150000000000/catalog", "1000000/150000000000/account_model", "count as unpriced\" prices=1"},
	} {
		log, w := captureLog(t), newWorld(t)
		w.start(memory, noDisplay, offline, `"exchange_rates": {"ZZZ": `+c.rate+`}, "currency": "ZZZ"`,
			`"accounts": {"a": {"price_rate": 2}, "b": {"price_rate": 0.5}, "c": {"models": {"claude-worked": {`+four+`}}}}`)
		for account, want := range map[string]string{"a": c.a, "b": c.b, "c": c.c} {
			if got := shown(w.call(nil, million(account, "claude-worked"))); got != want {
				t.Errorf("rate %s, %s = %s, want %s", c.rate, account, got, want)
			}
		}
		if !strings.Contains(log.String(), c.log) {
			t.Errorf("rate %s: log = %s", c.rate, log)
		}
	}
}

func TestReturnedPricesAreCopies(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline, `"models": {"m": {`+four+`, "tiers": [{`+nextFour+`}]}}`)
	first, _, _ := w.state().Prices.Price("a", "m")
	second, _ := w.state().Prices.ListPrice("m")
	first.Tiers[0].Input, second.Tiers[0].Input = 7, 7
	if got, _, _ := w.state().Prices.Price("a", "m"); got.Tiers[0].Input != 1_000_000 {
		t.Error("a reader changed the price table")
	}
}
