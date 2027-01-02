package pricingapi

import "time"

const (
	RateConfig  = "config"
	RateLive    = "live"
	RateBuiltin = "builtin"

	CatalogLive    = "live"
	CatalogBuiltin = "builtin"

	CostLogFile   = "file"
	CostLogMemory = "memory"
)

type Table interface {
	Display(now time.Time) Display
	State(now time.Time) State
	CurrentPrices() (prices Prices, currency string)
}

type Display struct {
	Currency        string
	DisplayCurrency string
	Rate            string
	RateSource      string
	RateAt          time.Time
	RateStale       bool
}

type State struct {
	Display         Display
	PriceVersion    string
	Catalog         Catalog
	RateErrorAt     time.Time
	ConversionRates []ConversionRate
	CostLog         CostLog
	Configured      []string
	Prices          Prices
}

type Catalog struct {
	Version   string
	Source    string
	FetchedAt time.Time
	Stale     bool
	ErrorAt   time.Time
}

type ConversionRate struct {
	Currency string
	Rate     string
	Source   string
	At       time.Time
}

type CostLog struct {
	Storage     string
	WriteErrors uint64
	Dropped     uint64
	ErrorAt     time.Time
}

type Prices interface {
	Price(account, upstreamModel string) (price Price, source string, ok bool)
	ListPrice(upstreamModel string) (Price, bool)
}

type Rates struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
}

type Tier struct {
	Above int64 `json:"above"`
	Rates
}

type Price struct {
	Rates
	Tiers []Tier `json:"tiers,omitempty"`
}
