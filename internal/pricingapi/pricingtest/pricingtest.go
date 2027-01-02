package pricingtest

import (
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const pluginConfig = `{"memory_only": true, "catalog_sync": false, "fx_sync": false}`

func Config() json.RawMessage { return json.RawMessage(pluginConfig) }

func Relay() *pricingapi.Relay {
	return pricingapi.NewRelay(pricingapi.RelayAttempts, pricingapi.RelayCalls)
}

func Services() map[string]any {
	relay := Relay()
	return map[string]any{pricingapi.ServiceCosts: relay.Reader(), pricingapi.ServiceCostsWriter: relay.Writer(), pricingapi.ServiceOverrides: NewOverrides()}
}

type Overrides struct {
	current atomic.Pointer[pricingapi.Overrides]
}

func NewOverrides(entries ...pricingapi.Override) *Overrides {
	out := &Overrides{}
	out.Set(entries...)
	return out
}

func (o *Overrides) Set(entries ...pricingapi.Override) {
	o.current.Store(pricingapi.NewOverrides(entries...))
}

func (o *Overrides) PriceOverrides() *pricingapi.Overrides { return o.current.Load() }

type Quote struct {
	Account, Model string
	Source         string
	Origin         string
	Price          pricingapi.Price
}

type FakeTable struct {
	Snapshot   pricingapi.State
	Quotes     []Quote
	ListPrices map[string]pricingapi.Price

	ListOrigins    map[string]string
	Overrides      []pricingapi.OverrideStatus
	AccountRates   []pricingapi.AccountRate
	NotConvertible error
	RebuildFailure error
}

var (
	_ pricingapi.OverridableTable = (*FakeTable)(nil)
	_ pricingapi.Prices           = (*FakeTable)(nil)
	_ pricingapi.PriceOrigins     = (*FakeTable)(nil)
	_ pricingapi.OverrideSource   = (*Overrides)(nil)
)

func (t *FakeTable) Display(time.Time) pricingapi.Display { return t.Snapshot.Display }

func (t *FakeTable) State(time.Time) pricingapi.State {
	out := t.Snapshot
	out.Prices = t
	return out
}

func (t *FakeTable) CurrentPrices() (pricingapi.Prices, string) {
	return t, t.Snapshot.Display.Currency
}

func (t *FakeTable) Price(account, upstreamModel string) (pricingapi.Price, string, bool) {
	for _, q := range t.Quotes {
		if q.Account == account && q.Model == upstreamModel {
			return q.Price, q.Source, true
		}
	}
	return pricingapi.Price{}, "", false
}

func (t *FakeTable) ListPrice(upstreamModel string) (pricingapi.Price, bool) {
	p, ok := t.ListPrices[upstreamModel]
	return p, ok
}

func (t *FakeTable) AcceptOverride(pricingapi.Override) error { return t.NotConvertible }

func (t *FakeTable) SyncOverrides() (string, error) {
	if t.RebuildFailure != nil {
		return "", t.RebuildFailure
	}
	return t.Snapshot.PriceVersion, nil
}

func (t *FakeTable) OverrideState(now time.Time) pricingapi.OverrideState {
	return pricingapi.OverrideState{State: t.State(now), Overrides: t.Overrides, AccountRates: t.AccountRates, Origins: t}
}

func (t *FakeTable) PriceOrigin(account, upstreamModel string) string {
	for _, q := range t.Quotes {
		if q.Account == account && q.Model == upstreamModel {
			return q.Origin
		}
	}
	return ""
}

func (t *FakeTable) ListPriceOrigin(upstreamModel string) (source, origin string) {
	if _, priced := t.ListPrices[upstreamModel]; !priced {
		return "", ""
	}
	if origin = t.ListOrigins[upstreamModel]; origin != "" {
		return pricingapi.PriceModelDefault, origin
	}
	return pricingapi.PriceCatalog, ""
}
