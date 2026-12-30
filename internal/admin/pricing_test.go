package admin

import (
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func TestPricingIsCheckedAfterTheQueryAndBeforeTheLedger(t *testing.T) {
	h := teamWorld(t)
	h.setCalls(CallsConfig{Location: time.UTC})
	people := map[string]teamPerson{"": signedIn(t, h, fixtureUsername), "my/": signedIn(t, h, "alice")}
	type row struct{ path, off, on string }
	both := []row{
		{"calls", "ledger_unavailable", "ledger_unavailable"},
		{"calls/stats", "ledger_unavailable", "ledger_unavailable"},
		{"calls?segment=running", "", ""},
		{"calls?sort_by=list_cost", "pricing_unavailable", "ledger_unavailable"},
		{"calls?sort_by=list_cost&segment=running", "bad_request", "bad_request"},
		{"calls?cost_missing=surprise", "bad_request", "bad_request"},
		{"calls/stats?list_unpriced=surprise", "bad_request", "bad_request"},
		{"calls?cost_missing=false", "pricing_unavailable", "ledger_unavailable"},
		{"calls/stats?cost_missing=true", "pricing_unavailable", "ledger_unavailable"},
		{"calls?list_unpriced=true", "pricing_unavailable", "ledger_unavailable"},
		{"calls/stats?list_unpriced=false", "pricing_unavailable", "ledger_unavailable"},
		{"calls?segment=running&cost_missing=true", "pricing_unavailable", ""},
		{"calls?segment=running&list_unpriced=false", "pricing_unavailable", ""},
	}
	rows := map[string][]row{"my/": both, "": append([]row{
		{"calls?sort_by=cost", "pricing_unavailable", "ledger_unavailable"},
		{"calls?sort_by=cost&segment=running", "bad_request", "bad_request"},
		{"calls?pricing_status=surprise", "bad_request", "bad_request"},
		{"calls?pricing_status=priced", "pricing_unavailable", "ledger_unavailable"},
		{"calls/stats?pricing_status=exempt", "pricing_unavailable", "ledger_unavailable"},
		{"calls?segment=running&pricing_status=unpriced", "pricing_unavailable", ""},
	}, both...)}
	status := map[string]int{"bad_request": 400, "pricing_unavailable": 503, "ledger_unavailable": 503}
	for _, on := range []bool{false, true} {
		if on {
			pricedBy(&pricingtest.FakeTable{Snapshot: pricingapi.State{Display: configDisplay}}).apply(h)
		}
		for area, cases := range rows {
			for _, c := range cases {
				want := map[bool]string{false: c.off, true: c.on}[on]
				w := people[area].send("GET", area+c.path, "")
				if want != "" {
					wantCode(t, w, status[want], want)
				} else if w.Code != 200 || strings.Contains(c.path, "&") && !strings.Contains(w.Body.String(), `"rows":[]`) {
					t.Errorf("%s with pricing %t: %d %s", area+c.path, on, w.Code, w.Body)
				}
			}
		}
	}
}
