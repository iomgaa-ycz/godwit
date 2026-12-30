package pricing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	ID = "pricing"

	defaultCurrency = "USD"
)

type config struct {
	MemoryOnly  bool `json:"memory_only"`
	CatalogSync bool `json:"catalog_sync"`
	FXSync      bool `json:"fx_sync"`
}

func init() {
	contract.Register(contract.Manifest{
		ID: ID, Slots: []string{"meter"}, Builtin: true,
		Requires: []string{pricingapi.ServiceCostsWriter}, Provides: []string{pricingapi.ServiceTable},
		Apply: apply,
	})
}

func parse(raw json.RawMessage) (config, error) {
	c := config{CatalogSync: true, FXSync: true}
	var given map[string]json.RawMessage
	if err := json.Unmarshal(raw, &given); err != nil {
		return c, fmt.Errorf("%s: configuration: %w", ID, err)
	}
	for key, value := range given {
		if bytes.Equal(value, []byte("null")) {
			return c, fmt.Errorf("%s: %s is null; write a value or leave the key out", ID, key)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: configuration: %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return c, fmt.Errorf("%s: trailing configuration data", ID)
	}
	if !c.MemoryOnly {
		return c, fmt.Errorf("%s: memory_only must be true", ID)
	}
	return c, nil
}

func apply(ctx contract.Ctx) error {
	if _, err := parse(ctx.Config()); err != nil {
		return err
	}
	service, _ := ctx.Service(pricingapi.ServiceCostsWriter)
	if _, ok := service.(pricingapi.CostsWriter); !ok {
		return fmt.Errorf("%s: the host service %s takes no costs", ID, pricingapi.ServiceCostsWriter)
	}
	if err := ctx.Provide(pricingapi.ServiceTable, table{}); err != nil {
		return fmt.Errorf("%s: provide the price table: %w", ID, err)
	}
	undo, err := ctx.Registry().Meter(ID, meter{})
	if err != nil {
		return fmt.Errorf("%s: register meter: %w", ID, err)
	}
	ctx.OnDispose(undo)
	return nil
}

type meter struct{}

var _ contract.Meter = meter{}

func (meter) Reserve(context.Context, *contract.Call) error { return nil }

func (meter) Record(context.Context, *contract.Call, *contract.Attempt, contract.Usage) error {
	return nil
}

func (meter) Settle(context.Context, *contract.Call, contract.Settlement) error { return nil }

func (meter) Refund(context.Context, *contract.Call) error { return nil }

type table struct{}

var (
	_ pricingapi.Table  = table{}
	_ pricingapi.Prices = table{}
)

func (table) Display(time.Time) pricingapi.Display {
	return pricingapi.Display{Currency: defaultCurrency}
}

func (t table) State(now time.Time) pricingapi.State {
	return pricingapi.State{
		Display: t.Display(now),
		Catalog: pricingapi.Catalog{Source: pricingapi.CatalogBuiltin, Stale: true},
		CostLog: pricingapi.CostLog{Storage: pricingapi.CostLogMemory},
		Prices:  t,
	}
}

func (table) Price(string, string) (pricingapi.Price, string, bool) {
	return pricingapi.Price{}, "", false
}

func (table) ListPrice(string) (pricingapi.Price, bool) { return pricingapi.Price{}, false }
