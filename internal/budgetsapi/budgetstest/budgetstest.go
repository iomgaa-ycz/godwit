package budgetstest

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const pluginConfig = `{"memory_only": true}`

func Config() json.RawMessage { return json.RawMessage(pluginConfig) }

func Services() map[string]any {
	services := pricingtest.Services()
	services[budgetsapi.ServiceHost] = &FakeHost{}
	return services
}

type Owner struct{ ParentID, UserID string }

type Served struct{ Account, UpstreamModel string }

type FakeHost struct {
	Start    time.Time
	Stored   budgetsapi.StoredRules
	Keys     map[string]Owner
	Serving  map[string][]budgetsapi.Route
	Callers  map[Served]string
	Currency string
	Prices   budgetsapi.ListPrices
}

var _ budgetsapi.Host = (*FakeHost)(nil)

func (h *FakeHost) ProcessStart() time.Time { return h.Start }

func (h *FakeHost) StoredRules() *budgetsapi.StoredRules { return &h.Stored }

func (h *FakeHost) KeyLineage(keyID string) (parentID, userID string, ok bool) {
	owner, ok := h.Keys[keyID]
	return owner.ParentID, owner.UserID, ok
}

func (h *FakeHost) Routes(model string) []budgetsapi.Route { return slices.Clone(h.Serving[model]) }

func (h *FakeHost) ServedModel(account, upstreamModel string) (string, bool) {
	model, ok := h.Callers[Served{Account: account, UpstreamModel: upstreamModel}]
	return model, ok
}

func (h *FakeHost) ListPrices() (budgetsapi.ListPrices, string, bool) {
	return h.Prices, h.Currency, h.Prices != nil
}

type Prices map[string]pricingapi.Price

func (p Prices) ListPrice(upstreamModel string) (pricingapi.Price, bool) {
	price, ok := p[upstreamModel]
	return price, ok
}

type FakeState struct {
	Current   budgetsapi.View
	Config    []budgetsapi.Rule
	Directory string
	Locked    string
}

var _ budgetsapi.State = (*FakeState)(nil)

func (s *FakeState) View() budgetsapi.View {
	out := s.Current
	out.Rules = slices.Clone(out.Rules)
	return out
}

func (s *FakeState) ConfigRules() []budgetsapi.Rule { return slices.Clone(s.Config) }

func (s *FakeState) Dir() string { return s.Directory }

func (s *FakeState) DirCurrency() string { return s.Locked }
