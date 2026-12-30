package pricing

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	four     = `"input": 1, "output": 1, "cache_read": 1, "cache_write": 1`
	nextFour = `"above": 10, ` + four
)

func modelPrice(body string) string { return memory + `, "models": {"m": {` + body + `}}` }

func TestConfigurationRefusals(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for name, c := range map[string]struct{ config, want string }{
		"no storage":             {`"currency": "USD"`, "exactly one"},
		"both storages":          {memory + `, "dir": "/x"`, "exactly one"},
		"missing dir":            {`"dir": "` + missing + `"`, "pricing.dir"},
		"unknown key":            {memory + `, "price": 1`, "pricing.price is not a known key"},
		"unknown account key":    {memory + `, "accounts": {"a": {"rate": 1}}`, "pricing.accounts.a.rate"},
		"unknown price key":      {modelPrice(four + `, "reasoning": 1`), "models.m.reasoning"},
		"null":                   {memory + `, "fx_sync": null`, "pricing.fx_sync is null"},
		"null price":             {modelPrice(`"input": null, "output": 1, "cache_read": 1, "cache_write": 1`), "input is null"},
		"key twice":              {memory + `, "currency": "USD", "currency": "EUR"`, "written twice"},
		"flag as text":           {memory + `, "fx_sync": "no"`, "true or false"},
		"zero days":              {memory + `, "retention_days": 0`, "retention_days"},
		"lower-case currency":    {memory + `, "currency": "usd"`, "three capital letters"},
		"empty currency":         {memory + `, "currency": ""`, "three capital letters"},
		"currency, no rate":      {memory + `, "currency": "ZZZ"`, "ZZZ has no exchange rate"},
		"display, no rate":       {memory + `, "display_currency": "ZZZ"`, "ZZZ has no exchange rate"},
		"TWD, no rate":           {memory + `, "display_currency": "TWD"`, "TWD has no exchange rate"},
		"price, no rate":         {modelPrice(four + `, "currency": "ZZZ"`), "models.m: ZZZ has no exchange rate"},
		"empty price currency":   {modelPrice(four + `, "currency": ""`), "three capital letters"},
		"rate for USD":           {memory + `, "exchange_rates": {"USD": 1}`, "other than USD"},
		"rate zero":              {memory + `, "exchange_rates": {"EUR": 0}`, "from 0.000001 to 1000000"},
		"rate with 7 places":     {memory + `, "exchange_rates": {"EUR": 0.1234567}`, "more than 6 decimal places"},
		"rate as text":           {memory + `, "exchange_rates": {"EUR": "1"}`, "plain decimal"},
		"negative price":         {modelPrice(strings.Replace(four, "1", "-1", 1)), "plain decimal"},
		"exponent price":         {modelPrice(strings.Replace(four, "1", "1e-6", 1)), "plain decimal"},
		"price with 7 places":    {modelPrice(strings.Replace(four, "1", "0.0000001", 1)), "more than 6 decimal places"},
		"price too large":        {modelPrice(strings.Replace(four, "1", "1000000.000001", 1)), "from 0 to 1000000"},
		"converted price":        {modelPrice(strings.Replace(four, "1", "500000.5", 1) + `, "currency": "EUR"`), "after conversion"},
		"converted by own rate":  {memory + `, "exchange_rates": {"ZZZ": 0.1}, "models": {"m": {"currency": "ZZZ", "input": 100001, "output": 1, "cache_read": 1, "cache_write": 1}}`, "after conversion"},
		"converted tier":         {modelPrice(four + `, "currency": "EUR", "tiers": [{"above": 1, "input": 1, "output": 600000, "cache_read": 1, "cache_write": 1}]`), "after conversion"},
		"no input":               {modelPrice(`"output": 1, "cache_read": 1, "cache_write": 1`), "models.m.input is missing"},
		"no cache_write":         {modelPrice(`"input": 1, "output": 1, "cache_read": 1`), "models.m.cache_write is missing"},
		"no cache_write for *":   {memory + `, "accounts": {"a": {"models": {"*": {"input": 1, "output": 1, "cache_read": 1}}}}`, "cache_write is missing"},
		"tier without a price":   {modelPrice(four + `, "tiers": [{"above": 1, "input": 1, "output": 1, "cache_read": 1}]`), "tiers[0].cache_write is missing"},
		"tier without above":     {modelPrice(four + `, "tiers": [{` + four + `}]`), "tiers[0].above is missing"},
		"tier above zero":        {modelPrice(four + `, "tiers": [{"above": 0, ` + four + `}]`), "tiers[0].above"},
		"tier above a fraction":  {modelPrice(four + `, "tiers": [{"above": 1.5, ` + four + `}]`), "tiers[0].above"},
		"tiers not ascending":    {modelPrice(four + `, "tiers": [{` + nextFour + `}, {` + nextFour + `}]`), "ascending"},
		"* for every account":    {memory + `, "models": {"*": {` + four + `}}`, "only for the models of one account"},
		"* twice":                {memory + `, "accounts": {"a": {"models": {"*": {` + four + `}, " *": {` + four + `}}}}`, "written twice"},
		"empty model":            {memory + `, "models": {" ": {` + four + `}}`, "empty model name"},
		"empty account":          {memory + `, "accounts": {"": {}}`, "empty account name"},
		"same model key":         {memory + `, "models": {"M": {` + four + `}, "m ": {` + four + `}}`, "same model"},
		"same account model key": {memory + `, "accounts": {"a": {"models": {"M": {` + four + `}, "m": {` + four + `}}}}`, "same model"},
		"price_rate negative":    {memory + `, "accounts": {"a": {"price_rate": -1}}`, "price_rate"},
		"price_rate too large":   {memory + `, "accounts": {"a": {"price_rate": 1000.001}}`, "from 0 to 1000"},
		"price_rate, 4 places":   {memory + `, "accounts": {"a": {"price_rate": 0.1234}}`, "more than 3 decimal places"},
		"other scheme":           {memory + `, "catalog_url": "ftp://h/x"`, "pricing.catalog_url"},
		"no host":                {memory + `, "fx_url": "http://:80/x"`, "pricing.fx_url"},
		"user information":       {memory + `, "catalog_url": "https://somebody:hidden@h/x"`, "pricing.catalog_url"},
		"fragment":               {memory + `, "fx_url": "https://h/x#"`, "pricing.fx_url"},
	} {
		w := newWorld(t)
		err := w.load(c.config)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: the message shows the address: %v", name, err)
		}
	}
	for _, raw := range []string{``, `null`, `[]`, `1`, `{"memory_only": true} {}`, `{"memory_only": true`} {
		if _, err := parseConfig([]byte(raw), ExchangeRates{}); err == nil {
			t.Errorf("configuration %q is accepted", raw)
		}
	}
}

func TestAFullConfigurationKeepsEveryDigit(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline, `"retention_days": 7, "currency": "USD", "display_currency": "USD", "exchange_rates": {"ZZZ": 0.000001, "EUR": 1000000}`,
		`"models": {"Edge": {"input": 0.000001, "output": 1000000, "cache_read": 0, "cache_write": 0.1},
			"My-Claude": {"input": 3.141592, "output": 1, "cache_read": 1, "cache_write": 1, "tiers": [{"above": 5, "input": 7, "output": 1, "cache_read": 1, "cache_write": 0}]}}`,
		`"accounts": {"b": {}, "a": {"price_rate": 0.001, "models": {"*": {"input": 3, "output": 1, "cache_read": 1, "cache_write": 2}}}}`)
	s := w.state()
	for model, want := range map[string]pricingapi.Price{
		"edge": {Rates: pricingapi.Rates{Input: 1, Output: 1_000_000_000_000, CacheWrite: 100_000, CacheWrite1h: 100_000}},
		"my-claude": {
			Rates: pricingapi.Rates{Input: 3_141_592, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite: 1_000_000, CacheWrite1h: 6_283_184},
			Tiers: []pricingapi.Tier{{Above: 5, Rates: pricingapi.Rates{Input: 7_000_000, Output: 1_000_000, CacheRead: 1_000_000}}},
		},
	} {
		got, source, ok := s.Prices.Price("b", model)
		if !ok || source != pricingapi.PriceModelDefault || !samePrice(got, want) {
			t.Errorf("%s = %+v, %s, %v; want %+v", model, got, source, ok, want)
		}
	}
	if got, _, _ := s.Prices.Price("a", "claude-x"); got.CacheWrite1h != 2_000_000 {
		t.Errorf("the * price of an account fills cache_write_1h with %d", got.CacheWrite1h)
	}
	if len(s.Configured) != 2 || s.Configured[0] != "a" || s.CostLog.Storage != pricingapi.CostLogMemory || !s.Catalog.Stale || s.Display != (pricingapi.Display{Currency: "USD"}) {
		t.Errorf("state = %+v", s)
	}
}

func TestARefusedReloadKeepsTheOldPricesAndAsksNobody(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, offline, `"models": {"m": {`+four+`}}`)
	inFlight := w.begin(nil)
	inFlight.record(million("a", "m"))
	urls := `"catalog_url": "` + src.URL + `/catalog", "fx_url": "` + src.URL + `/fx"`
	for _, bad := range []string{`"models": {"m": {"input": 2}}`, `"currency": "ZZZ"`, `"retention_days": -1`} {
		if err := w.load(memory, urls, bad); err == nil {
			t.Errorf("%s is accepted", bad)
		}
	}
	inFlight.record(million("a", "m"))
	if got := shown(inFlight.end()); got != "1000000/1000000/model_default 1000000/1000000/model_default" {
		t.Errorf("the call in flight costs %s", got)
	}
	if got := w.input("a", "m"); got != 1_000_000 {
		t.Errorf("input = %d after the refused reloads", got)
	}
	if n := src.asked("/catalog") + src.asked("/fx"); n != 0 {
		t.Errorf("refused configurations sent %d requests", n)
	}
}
