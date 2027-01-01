package main

import (
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type noPriceOverrides struct{ empty *pricingapi.Overrides }

func (n noPriceOverrides) PriceOverrides() *pricingapi.Overrides { return n.empty }

func priceOverrides(identities *store.Store) pricingapi.OverrideSource {
	if identities == nil {
		return noPriceOverrides{empty: pricingapi.NewOverrides()}
	}
	return identities
}
