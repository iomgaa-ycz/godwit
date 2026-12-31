package pricingapi

import (
	"slices"
	"time"
)

const (
	ServiceCosts       = "pricing.costs"
	ServiceCostsWriter = "pricing.costs_writer"
	ServiceTable       = "pricing.table"
)

const (
	PriceAccountModel   = "account_model"
	PriceAccountDefault = "account_default"
	PriceModelDefault   = "model_default"
	PriceCatalog        = "catalog"
	PriceHighestKnown   = "highest_known"
)

type AttemptCost struct {
	Seq            int
	Account        string
	Adapter        string
	CostMicros     *int64
	ListCostMicros *int64
	PriceSource    string
}

type OmittedCost struct {
	Account        string
	Adapter        string
	Attempts       int
	CostMicros     int64
	ListCostMicros int64
	Unpriced       int
	ListUnpriced   int
}

type CallCost struct {
	Currency     string
	PriceVersion string
	Attempts     []AttemptCost
	Omitted      []OmittedCost
}

type Costs interface {
	Lookup(callID string) (CallCost, bool)
	Attempt(callID string, seq int) (cost AttemptCost, currency string, ok bool)
}

type CostsWriter interface {
	ProcessStart() time.Time
	Put(callID, currency, priceVersion string, cost AttemptCost)
	Seal(callID string)
}

func cloneMicros(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneAttempt(a AttemptCost) AttemptCost {
	a.CostMicros = cloneMicros(a.CostMicros)
	a.ListCostMicros = cloneMicros(a.ListCostMicros)
	return a
}

func cloneAttempts(in []AttemptCost) []AttemptCost {
	if in == nil {
		return nil
	}
	out := make([]AttemptCost, len(in))
	for i, a := range in {
		out[i] = cloneAttempt(a)
	}
	return out
}

func (c CallCost) Fold(kept func(seq int) bool) CallCost {
	out := CallCost{Currency: c.Currency, PriceVersion: c.PriceVersion, Omitted: slices.Clone(c.Omitted)}
	for _, a := range c.Attempts {
		if kept(a.Seq) {
			out.Attempts = append(out.Attempts, cloneAttempt(a))
		} else {
			out.omit(a)
		}
	}
	return out
}

func (c *CallCost) omit(a AttemptCost) {
	i := slices.IndexFunc(c.Omitted, func(o OmittedCost) bool { return o.Account == a.Account && o.Adapter == a.Adapter })
	if i < 0 {
		i = len(c.Omitted)
		c.Omitted = append(c.Omitted, OmittedCost{Account: a.Account, Adapter: a.Adapter})
	}
	o := &c.Omitted[i]
	o.Attempts++
	if a.CostMicros == nil {
		o.Unpriced++
	} else {
		o.CostMicros, _ = AddMicros(o.CostMicros, *a.CostMicros)
	}
	if a.ListCostMicros == nil {
		o.ListUnpriced++
	} else {
		o.ListCostMicros, _ = AddMicros(o.ListCostMicros, *a.ListCostMicros)
	}
}
