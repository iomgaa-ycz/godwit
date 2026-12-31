package pricingtest

import (
	"encoding/json"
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
	return map[string]any{pricingapi.ServiceCosts: relay.Reader(), pricingapi.ServiceCostsWriter: relay.Writer()}
}

type Quote struct {
	Account, Model string
	Source         string
	Price          pricingapi.Price
}

type FakeTable struct {
	Snapshot   pricingapi.State
	Quotes     []Quote
	ListPrices map[string]pricingapi.Price
}

var (
	_ pricingapi.Table  = (*FakeTable)(nil)
	_ pricingapi.Prices = (*FakeTable)(nil)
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
