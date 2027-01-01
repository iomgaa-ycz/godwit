package pricingapi

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const (
	ServiceOverrides = "pricing.overrides"

	EveryModel = "*"

	OriginConfig = "config"
	OriginStore  = "store"

	ProblemNotConvertible = "not_convertible"
)

type Override struct {
	Account       string    `json:"account,omitempty"`
	UpstreamModel string    `json:"upstream_model,omitempty"`
	Currency      string    `json:"currency,omitempty"`
	Price         *Price    `json:"price,omitempty"`
	PriceRate     string    `json:"price_rate,omitempty"`
	Revision      uint64    `json:"revision,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitzero"`
}

type OverrideKey struct {
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"`
}

func KeyOfOverride(account, upstreamModel string) OverrideKey {
	return OverrideKey{Account: account, Model: modelkey.Key(upstreamModel)}
}

func (o Override) Key() OverrideKey { return KeyOfOverride(o.Account, o.UpstreamModel) }

func (o Override) Clone() Override {
	if o.Price != nil {
		price := *o.Price
		price.Tiers = slices.Clone(price.Tiers)
		o.Price = &price
	}
	return o
}

type Overrides struct{ entries []Override }

func NewOverrides(entries ...Override) *Overrides {
	out := &Overrides{entries: cloneOverrides(entries)}
	slices.SortFunc(out.entries, func(a, b Override) int {
		x, y := a.Key(), b.Key()
		return cmp.Or(strings.Compare(x.Account, y.Account), strings.Compare(x.Model, y.Model))
	})
	return out
}

func (s *Overrides) All() []Override { return cloneOverrides(s.entries) }

func cloneOverrides(entries []Override) []Override {
	out := make([]Override, len(entries))
	for i, o := range entries {
		out[i] = o.Clone()
	}
	return out
}

type OverrideSource interface{ PriceOverrides() *Overrides }

type OverridableTable interface {
	Table
	AcceptOverride(o Override) error
	SyncOverrides() (priceVersion string, err error)
	OverrideState(now time.Time) OverrideState
}

type OverrideState struct {
	State        State
	Overrides    []OverrideStatus
	AccountRates []AccountRate
	Origins      PriceOrigins
}

type OverrideStatus struct {
	Override
	Problem string
}

type AccountRate struct {
	Account   string
	PriceRate string
	Origin    string
}

type PriceOrigins interface {
	PriceOrigin(account, upstreamModel string) string
	ListPriceOrigin(upstreamModel string) (source, origin string)
}

func OneHourCacheWrite(model string, r Rates) int64 {
	if r.CacheWrite > 0 && strings.Contains(strings.ToLower(model), "claude") {
		return 2 * r.Input
	}
	return r.CacheWrite
}
