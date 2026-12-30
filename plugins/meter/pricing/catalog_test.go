package pricing

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func maker(provider string, models ...string) string {
	return fmt.Sprintf(`%q: {"id": "x", "models": {%s}}`, provider, strings.Join(models, ", "))
}

func cost(model, body string) string { return fmt.Sprintf(`%q: {"cost": {%s}}`, model, body) }

func parsed(t *testing.T, providers ...string) Catalog {
	t.Helper()
	c, err := ParseCatalog([]byte("{" + strings.Join(providers, ", ") + "}"))
	must(t, err)
	return c
}

func TestWhatTheCatalogTakes(t *testing.T) {
	const good = `"input": 1, "output": 2`
	tier := func(body string) string { return good + `, "tiers": [{"input": 3, "output": 4, ` + body + `}]` }
	context := func(size string) string { return tier(`"tier": {"type": "context", "size": ` + size + `}`) }
	twice := strings.Replace(context("5"), `}]`, `}, {"input": 5, "output": 6, "tier": {"type": "context", "size": 5}}]`, 1)
	owned := func(id string) string { return `"m": {"canonical_model_id": "` + id + `", "cost": {` + good + `}}` }
	for want, bodies := range map[bool][]string{
		true: {
			cost("m", good), cost("m", `"input": 0, "output": 2`), cost("m", `"input": 1000000, "output": 0`), owned("openai/m"), cost("m", context("5")),
			cost("m", good+`, "reasoning": -1, "context_over_200k": {"input": -1}, "input_audio": -1`),
		},
		false: {
			owned("anthropic/m"), owned(""), `"m": {"name": "no cost"}`, cost("m", `"input": 1`), cost("m", `"output": 1`), cost("m", `"input": null, "output": 1`),
			cost("m", `"input": "1", "output": 1`), cost("m", `"input": 0, "output": 0`), cost("m", `"input": -1, "output": 1`), cost("m", `"input": 1000001, "output": 1`),
			cost("m", good+`, "cache_read": -1`), cost("m", good+`, "cache_write": 1000000.1`), cost("m", context("0")), cost("m", context("-5")), cost("m", context("1.5")),
			cost("m", tier(`"tier": {"type": "context"}`)), cost("m", good+`, "tiers": [{"input": 3, "tier": {"type": "context", "size": 5}}]`),
			cost("m", good+`, "tiers": [{"input": 0, "output": 0, "tier": {"type": "context", "size": 5}}]`), cost("m", twice),
		},
	} {
		for _, body := range bodies {
			if got := len(parsed(t, maker("openai", body, cost("other", good))).Entries) == 2; got != want {
				t.Errorf("%s: taken = %v", body, got)
			}
		}
	}
	for _, body := range []string{tier(`"cache_read": 9`), tier(`"tier": null`), tier(`"tier": {"type": "speed", "size": -1}`), tier(`"type": "context", "size": 9`)} {
		if e := parsed(t, maker("openai", cost("m", body))).Entries[0]; len(e.Tiers) != 0 {
			t.Errorf("%s: tiers = %+v", body, e.Tiers)
		}
	}
	var all []string
	for _, provider := range append(slices.Clone(makers), "zai", "alibaba-cn", "openrouter", "amazon-bedrock") {
		all = append(all, maker(provider, cost(provider+"-model", good)))
	}
	if got := parsed(t, all...); len(got.Entries) != 15 {
		t.Errorf("%d providers are taken", len(got.Entries))
	}
	for _, bad := range []string{``, `[]`, `{}`, `{"openai": 1}`, `{"openai": {"models": {}}}`, "{" + maker("zai", cost("m", good)) + "}", "{" + maker("openai", cost("m", good))} {
		if _, err := ParseCatalog([]byte(bad)); err == nil {
			t.Errorf("%q is a valid catalog", bad)
		}
	}
}

func TestCatalogNumbersAreExactAndRoundHalfAway(t *testing.T) {
	for text, want := range map[string]int64{
		"0.1": 100_000, "0.0000005": 1, "0.00000049999999999999": 0, "1.0000015": 1_000_002, "0.29": 290_000,
		"1e-6": 1, "2.5E+1": 25_000_000, "999999.9999999": 1_000_000_000_000,
	} {
		if got, ok := sourceUnits([]byte(text)); !ok || got != want {
			t.Errorf("%s = %d, %v; want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"-0.0000001", "1000000.0000001", "1e999", "1e7", "null", `"1"`, "", strings.Repeat("1", 65)} {
		if got, ok := sourceUnits([]byte(text)); ok {
			t.Errorf("%s = %d", text, got)
		}
	}
}

func TestMissingCatalogPricesAreFilledPerTier(t *testing.T) {
	const tier = `, "tiers": [{"input": 30, "output": 1, "tier": {"type": "context", "size": 9}}, {"input": 20, "output": 1, "cache_read": 2, "cache_write": 5, "tier": {"type": "context", "size": 7}}]`
	c := parsed(t, maker("anthropic",
		cost("a-claude-full", `"input": 10, "output": 1, "cache_read": 1, "cache_write": 4`+tier),
		cost("b-CLAUDE-zero", `"input": 10, "output": 1, "cache_read": 0, "cache_write": 0`),
		cost("c-claude-none", `"input": 10, "output": 1`),
		cost("d-other", `"input": 10, "output": 1, "cache_write": 4`)))
	rates := func(input, read, write, hour int64) pricingapi.Rates {
		return pricingapi.Rates{Input: input * unitsPerOne, Output: unitsPerOne, CacheRead: read * unitsPerOne, CacheWrite: write * unitsPerOne, CacheWrite1h: hour * unitsPerOne}
	}
	for i, want := range []pricingapi.Price{
		{Rates: rates(10, 1, 4, 20), Tiers: []pricingapi.Tier{{Above: 7, Rates: rates(20, 2, 5, 40)}, {Above: 9, Rates: rates(30, 30, 30, 30)}}},
		{Rates: rates(10, 0, 0, 0)},
		{Rates: rates(10, 10, 10, 10)},
		{Rates: rates(10, 10, 4, 4)},
	} {
		if got := c.Entries[i].Price(); !samePrice(got, want) {
			t.Errorf("%s = %+v, want %+v", c.Entries[i].Model, got, want)
		}
	}
}

func TestTheFourStepsOfCatalogMatching(t *testing.T) {
	flat := func(input string) string { return `"input": ` + input + `, "output": 1` }
	c := parsed(t,
		maker("openai", cost("Exact-1.5", flat("1")), cost("exact-1-5", flat("2")), cost("vendor/tail", flat("3")), cost("dot-4.6", flat("4")),
			`"dated-20310101": {"canonical_model_id": "openai/family-2.0", "cost": {`+flat("5")+`}}`,
			cost("family-one", flat("6")), cost("x/clash", flat("7")), cost("same", flat("9"))),
		maker("google", cost("y/clash", flat("8")), cost("z/same", flat("9")),
			`"clash-id": {"canonical_model_id": "google/clash", "cost": {`+flat("7")+`}}`),
		maker("xai", cost("w/twin", flat("9")), cost("v/twin", flat("9"))))
	table, err := buildTable(&config{currency: baseCurrency}, catalogState{catalog: c}, rateBook{})
	must(t, err)
	for model, want := range map[string]int64{
		"exact-1.5": 1, " EXACT-1-5 ": 2, "relay/exact-1.5": 1, "tail": 3, "a/b/tail": 3, "vendor/tail": 3, "dot-4-6": 4, "relay/Dot-4.6": 4,
		"family-2.0": 5, "relay/family-2-0": 5, "family-one": 6, "same": 9, "twin": 9,
		"clash": -1, "x/clash": 7, "tail:free": -1, "tail(high)": -1, "us.tail": -1, "": -1, "relay/": -1,
	} {
		got := int64(-1)
		if p, ok := table.ListPrice(model); ok {
			got = p.Input / unitsPerOne
		}
		if got != want {
			t.Errorf("%q = %d, want %d", model, got, want)
		}
	}
}

func TestOnlineCachedAndShippedCatalogsAreTheSame(t *testing.T) {
	raw := "{" + maker("anthropic", `"claude-t": {"canonical_model_id": "anthropic/claude-t", "extra": 1, "cost": {"input": 1.23456789, "output": 2, "cache_read": 0,
		"reasoning": 3, "tiers": [{"input": 2, "output": 4, "cache_write": 1, "tier": {"type": "context", "size": 200000}}, {"input": 9, "output": 9}]}}`) + "}"
	online, err := ParseCatalog([]byte(raw))
	must(t, err)
	trimmed, err := online.MarshalJSON()
	must(t, err)
	want := `{"anthropic":{"models":{"claude-t":{"canonical_model_id":"anthropic/claude-t","cost":{"input":1.234568,"output":2,"cache_read":0,` +
		`"tiers":[{"input":2,"output":4,"cache_write":1,"tier":{"type":"context","size":200000}}]}}}}}`
	if string(trimmed) != want {
		t.Errorf("trimmed = %s\nwant      %s", trimmed, want)
	}
	stored, err := ParseCatalog(trimmed)
	must(t, err)
	first, _ := online.Version()
	second, _ := stored.Version()
	if first != second || len(first) != versionDigits || !samePrice(online.Entries[0].Price(), stored.Entries[0].Price()) {
		t.Errorf("online %s, stored %s", first, second)
	}
}
