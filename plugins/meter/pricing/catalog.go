package pricing

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	versionDigits = 12
	contextTier   = "context"
)

var makers = []string{
	"alibaba", "anthropic", "cohere", "deepseek", "google", "meta", "minimax", "mistral",
	"moonshotai", "openai", "perplexity", "stepfun", "xai", "xiaomi", "zhipuai",
}

type Catalog struct {
	Entries []CatalogEntry
}

type CatalogEntry struct {
	Provider         string
	Model            string
	CanonicalModelID string
	CatalogRates
	Tiers []CatalogTier
}

type CatalogTier struct {
	Above int64
	CatalogRates
}

type CatalogRates struct {
	Input, Output         int64
	CacheRead, CacheWrite *int64
}

type sourceProvider struct {
	Models map[string]json.RawMessage `json:"models"`
}

type sourceModel struct {
	CanonicalModelID *string     `json:"canonical_model_id,omitempty"`
	Cost             *sourceCost `json:"cost"`
}

type sourceCost struct {
	sourceRates
	Tiers []sourceTier `json:"tiers,omitempty"`
}

type sourceTier struct {
	sourceRates
	Tier json.RawMessage `json:"tier"`
}

type sourceScope struct {
	Type string          `json:"type"`
	Size json.RawMessage `json:"size"`
}

type sourceRates struct {
	Input      json.RawMessage `json:"input,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
	CacheRead  json.RawMessage `json:"cache_read,omitempty"`
	CacheWrite json.RawMessage `json:"cache_write,omitempty"`
}

func ParseCatalog(raw []byte) (Catalog, error) {
	var providers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &providers); err != nil {
		return Catalog{}, fmt.Errorf("read the providers of the catalog: %w", err)
	}
	var out Catalog
	for _, maker := range makers {
		given, ok := providers[maker]
		if !ok {
			continue
		}
		var provider sourceProvider
		if err := json.Unmarshal(given, &provider); err != nil {
			return Catalog{}, fmt.Errorf("read the models of %s: %w", maker, err)
		}
		for _, name := range slices.Sorted(maps.Keys(provider.Models)) {
			if e, ok := readEntry(maker, name, provider.Models[name]); ok {
				out.Entries = append(out.Entries, e)
			}
		}
	}
	if len(out.Entries) == 0 {
		return Catalog{}, errors.New("the catalog has no usable price")
	}
	return out, nil
}

func readEntry(maker, name string, raw json.RawMessage) (CatalogEntry, bool) {
	out := CatalogEntry{Provider: maker, Model: name}
	var m sourceModel
	if strings.TrimSpace(name) == "" || json.Unmarshal(raw, &m) != nil || m.Cost == nil {
		return out, false
	}
	if m.CanonicalModelID != nil {
		if owner, _, _ := strings.Cut(*m.CanonicalModelID, "/"); owner != maker {
			return out, false
		}
		out.CanonicalModelID = *m.CanonicalModelID
	}
	rates, ok := m.Cost.read()
	if !ok || rates.Input == 0 && rates.Output == 0 {
		return out, false
	}
	out.CatalogRates = rates
	for _, t := range m.Cost.Tiers {
		var scope sourceScope
		if json.Unmarshal(t.Tier, &scope) != nil || scope.Type != contextTier {
			continue
		}
		above, sized := sourceCount(scope.Size)
		rates, ok := t.read()
		if !sized || !ok || rates.Input == 0 && rates.Output == 0 {
			return out, false
		}
		out.Tiers = append(out.Tiers, CatalogTier{Above: above, CatalogRates: rates})
	}
	slices.SortFunc(out.Tiers, func(a, b CatalogTier) int { return cmp.Compare(a.Above, b.Above) })
	for i := 1; i < len(out.Tiers); i++ {
		if out.Tiers[i].Above == out.Tiers[i-1].Above {
			return out, false
		}
	}
	return out, true
}

func (r sourceRates) read() (CatalogRates, bool) {
	var out CatalogRates
	for _, f := range []struct {
		raw json.RawMessage
		to  *int64
	}{{r.Input, &out.Input}, {r.Output, &out.Output}} {
		v, ok := sourceUnits(f.raw)
		if !ok {
			return out, false
		}
		*f.to = v
	}
	for _, f := range []struct {
		raw json.RawMessage
		to  **int64
	}{{r.CacheRead, &out.CacheRead}, {r.CacheWrite, &out.CacheWrite}} {
		if len(f.raw) == 0 || bytes.Equal(f.raw, []byte("null")) {
			continue
		}
		v, ok := sourceUnits(f.raw)
		if !ok {
			return out, false
		}
		*f.to = &v
	}
	return out, true
}

func (c Catalog) MarshalJSON() ([]byte, error) {
	providers := map[string]map[string]map[string]sourceModel{}
	for _, e := range c.Entries {
		m := sourceModel{Cost: &sourceCost{sourceRates: e.source()}}
		if e.CanonicalModelID != "" {
			m.CanonicalModelID = &e.CanonicalModelID
		}
		for _, t := range e.Tiers {
			scope, err := json.Marshal(sourceScope{Type: contextTier, Size: json.RawMessage(formatUnits(t.Above, 0))})
			if err != nil {
				return nil, fmt.Errorf("encode a tier of %s: %w", e.Model, err)
			}
			m.Cost.Tiers = append(m.Cost.Tiers, sourceTier{sourceRates: t.source(), Tier: scope})
		}
		if providers[e.Provider] == nil {
			providers[e.Provider] = map[string]map[string]sourceModel{"models": {}}
		}
		providers[e.Provider]["models"][e.Model] = m
	}
	out, err := json.Marshal(providers)
	if err != nil {
		return nil, fmt.Errorf("encode the catalog: %w", err)
	}
	return out, nil
}

func (r CatalogRates) source() sourceRates {
	text := func(v *int64) json.RawMessage {
		if v == nil {
			return nil
		}
		return json.RawMessage(formatUnits(*v, unitPlaces))
	}
	return sourceRates{Input: text(&r.Input), Output: text(&r.Output), CacheRead: text(r.CacheRead), CacheWrite: text(r.CacheWrite)}
}

func (c Catalog) Version() (string, error) {
	return contentVersion(c)
}

func contentVersion(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode the versioned content: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:versionDigits], nil
}

func (e CatalogEntry) Price() pricingapi.Price {
	doubled := doublesOneHour(e.Model)
	out := pricingapi.Price{Rates: e.filled(doubled)}
	for _, t := range e.Tiers {
		out.Tiers = append(out.Tiers, pricingapi.Tier{Above: t.Above, Rates: t.filled(doubled)})
	}
	return out
}

func (r CatalogRates) filled(doubled bool) pricingapi.Rates {
	out := pricingapi.Rates{Input: r.Input, Output: r.Output, CacheRead: r.Input, CacheWrite: r.Input}
	if r.CacheRead != nil {
		out.CacheRead = *r.CacheRead
	}
	if r.CacheWrite != nil {
		out.CacheWrite = *r.CacheWrite
	}
	out.CacheWrite1h = oneHourRate(doubled && r.CacheWrite != nil, out)
	return out
}

func doublesOneHour(model string) bool {
	return strings.Contains(strings.ToLower(model), "claude")
}

func oneHourRate(doubled bool, r pricingapi.Rates) int64 {
	if doubled && r.CacheWrite > 0 {
		return 2 * r.Input
	}
	return r.CacheWrite
}

type matchKeys [5]string

func bareKeys(name string) (bare, dashed string) {
	bare = modelkey.Key(name[strings.LastIndexByte(name, '/')+1:])
	return bare, strings.ReplaceAll(bare, ".", "-")
}

func entryKeys(e CatalogEntry) matchKeys {
	bare, dashed := bareKeys(e.Model)
	canonical, canonicalDashed := bareKeys(e.CanonicalModelID)
	return matchKeys{modelkey.Key(e.Model), bare, dashed, canonical, canonicalDashed}
}

func lookupKeys(model string) matchKeys {
	bare, dashed := bareKeys(model)
	return matchKeys{modelkey.Key(model), bare, dashed, bare, dashed}
}

type catalogIndex [len(matchKeys{})]map[string]*entry

func (x *catalogIndex) add(keys matchKeys, e *entry) {
	for step, key := range keys {
		if key == "" {
			continue
		}
		if x[step] == nil {
			x[step] = map[string]*entry{}
		}
		if first, taken := x[step][key]; taken && (first == nil || !samePrice(first.quoted, e.quoted)) {
			x[step][key] = nil
		} else if !taken {
			x[step][key] = e
		}
	}
}

func (x *catalogIndex) find(model string) *entry {
	for step, key := range lookupKeys(model) {
		if e, hit := x[step][key]; hit {
			return e
		}
	}
	return nil
}

func samePrice(a, b pricingapi.Price) bool {
	return a.Rates == b.Rates && slices.Equal(a.Tiers, b.Tiers)
}
