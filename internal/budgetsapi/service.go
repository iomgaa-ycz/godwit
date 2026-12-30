package budgetsapi

import (
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	ServiceHost  = "budgets.host"
	ServiceState = "budgets.state"
)

const (
	StorageFile   = "file"
	StorageMemory = "memory"

	UnpricedDeny  = "deny"
	UnpricedAllow = "allow"

	ProblemPricingUnavailable = "pricing_unavailable"
	ProblemCurrencyChanged    = "currency_changed"
)

type Host interface {
	ProcessStart() time.Time
	StoredRules() *StoredRules
	KeyLineage(keyID string) (parentID, userID string, ok bool)
	Routes(model string) []Route
	ServedModel(account, upstreamModel string) (model string, ok bool)
	ListPrices() (prices ListPrices, currency string, ok bool)
}

type ListPrices interface {
	ListPrice(upstreamModel string) (pricingapi.Price, bool)
}

type State interface {
	View() View
	ConfigRules() []Rule
	Dir() string
	DirCurrency() string
}

type Route struct {
	Account       string
	UpstreamModel string
}

type StoredRules struct {
	Rules  []Rule
	Resets map[string]time.Time
}

type View struct {
	Timezone string
	Unpriced string
	Weights  TokenWeights
	CountLog CountLog
	Rules    []RuleState
}

type CountLog struct {
	Storage      string
	WriteErrors  uint64
	LastErrorAt  time.Time
	FailingSince time.Time
}

type RuleState struct {
	Rule
	CycleStart       time.Time
	CycleEnd         time.Time
	CountedSince     time.Time
	Used             int64
	Reserved         int64
	Estimated        int64
	UnpricedAttempts int64
	WouldRejectCalls int64
	CapReached       bool
	Backfilling      bool
	Problem          string
}
