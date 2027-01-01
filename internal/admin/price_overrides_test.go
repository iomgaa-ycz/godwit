package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const (
	setPath    = "pricing/overrides/set"
	deletePath = "pricing/overrides/delete"
	flatOne    = `"currency":"USD","input":1,"output":1,"cache_read":1,"cache_write":1`
)

type watchedTable struct {
	*pricingtest.FakeTable
	accepting func()
	syncing   error
	states    int
	reads     int
}

func (w *watchedTable) State(now time.Time) pricingapi.State {
	w.states++
	return w.FakeTable.State(now)
}

func (w *watchedTable) OverrideState(now time.Time) pricingapi.OverrideState {
	w.reads++
	return w.FakeTable.OverrideState(now)
}

func (w *watchedTable) AcceptOverride(pricingapi.Override) error {
	if w.accepting != nil {
		w.accepting()
	}
	return w.NotConvertible
}

func (w *watchedTable) SyncOverrides() (string, error) {
	return w.Snapshot.PriceVersion, w.syncing
}

func pricedWorld(t *testing.T) (*Handler, *watchedTable, teamPerson) {
	t.Helper()
	h, table := teamWorld(t), &watchedTable{FakeTable: pricedTable()}
	pricedBy(table, "vip-1", "std-1", "own-1").apply(h)
	return h, table, signedIn(t, h, fixtureUsername)
}

func TestPriceOverridesAreSavedInOneSpelling(t *testing.T) {
	h, _, admin := pricedWorld(t)
	long := strings.Repeat("模", 85) + "x"
	tier := func(above string) string { return `{"above":` + above + `,` + flatOne[len(`"currency":"USD",`):] + `}` }
	for name, c := range map[string]struct{ target, value, want string }{
		"one hour of a claude":              {`"upstream_model":" Vendor/CLAUDE-x\t"`, `"price":{"currency":"CNY","input":500000000000,"output":1,"cache_read":0,"cache_write":3}`, "|Vendor/CLAUDE-x|CNY {500000000000 1 0 3 1000000000000} []|"},
		"a claude without cache writes":     {`"upstream_model":"claude-x"`, `"price":{"currency":"CNY","input":1000000000000,"output":1,"cache_read":0,"cache_write":0}`, "|claude-x|CNY {1000000000000 1 0 0 0} []|"},
		"one hour written for a claude":     {`"upstream_model":"claude-x"`, `"price":{"currency":"JPY","input":1000000000000,"output":1,"cache_read":0,"cache_write":5,"cache_write_1h":0}`, "|claude-x|JPY {1000000000000 1 0 5 0} []|"},
		"one hour of a tier of a claude":    {`"upstream_model":"claude-x"`, `"price":{` + flatOne + `,"tiers":[{"above":9007199254740991,"input":7,"output":1,"cache_read":0,"cache_write":3}]}`, "|claude-x|USD {1 1 1 1 2} [{9007199254740991 {7 1 0 3 14}}]|"},
		"every model of an account":         {`"account":"vip-1","upstream_model":" * "`, `"price":{"currency":"USD","input":1000000000000,"output":1,"cache_read":0,"cache_write":3}`, "vip-1|*|USD {1000000000000 1 0 3 3} []|"},
		"no tiers":                          {`"upstream_model":"m"`, `"price":{` + flatOne + `,"tiers":[]}`, "|m|USD {1 1 1 1 1} []|"},
		"sixteen tiers":                     {`"account":"own-1","upstream_model":"m"`, `"price":{` + flatOne + `,"tiers":[` + tier("1") + "," + tier("2") + "," + tier("3") + "," + tier("4") + "," + tier("5") + "," + tier("6") + "," + tier("7") + "," + tier("8") + "," + tier("9") + "," + tier("10") + "," + tier("11") + "," + tier("12") + "," + tier("13") + "," + tier("14") + "," + tier("15") + "," + tier("16") + `]}`, ""},
		"the longest name":                  {`"upstream_model":"  ` + long + `  "`, `"price":{` + flatOne + `}`, "|" + long + "|USD {1 1 1 1 1} []|"},
		"a rate with zeros at the end":      {`"account":"std-1"`, `"price_rate":"0.80"`, "std-1|||0.8"},
		"a rate of nothing":                 {`"account":"std-1"`, `"price_rate":"0.000"`, "std-1|||0"},
		"a whole rate that ends in a zero":  {`"account":"std-1"`, `"price_rate":"100"`, "std-1|||100"},
		"the largest rate":                  {`"account":"std-1"`, `"price_rate":"1000.000"`, "std-1|||1000"},
		"a rate with three places":          {`"account":"std-1"`, `"price_rate":"10.005"`, "std-1|||10.005"},
		"an account whose name looks plain": {`"account":"own-1","upstream_model":"~"`, `"price":{` + flatOne + `}`, "own-1|~|USD {1 1 1 1 1} []|"},
	} {
		revision := admin.write(setPath, `{`+c.target+`,`+c.value+`,"expected_revision":null}`)["revision"]
		saved := h.store.PriceOverrides().All()
		if len(saved) != 1 || float64(saved[0].Revision) != revision {
			t.Fatalf("%s: saved %+v as %v", name, saved, revision)
		}
		got := saved[0].Account + "|" + saved[0].UpstreamModel + "|"
		if p := saved[0].Price; p != nil {
			got += fmt.Sprintf("%s %v %v", saved[0].Currency, p.Rates, p.Tiers)
		}
		if got += "|" + saved[0].PriceRate; c.want != "" && got != c.want || c.want == "" && len(saved[0].Price.Tiers) != 16 {
			t.Errorf("%s: saved %s, want %s", name, got, c.want)
		}
		if answer := admin.write(deletePath, fmt.Sprintf(`{%s,"expected_revision":%.0f}`, c.target, revision)); answer["revision"] != nil || len(h.store.PriceOverrides().All()) != 0 {
			t.Errorf("%s: cleared with %v", name, answer)
		}
	}
}

func TestPricesOutsideTheContractAreRefusedBeforeAnythingElse(t *testing.T) {
	h, _, admin := pricedWorld(t)
	PricingConfig{}.apply(h)
	before := h.store.PriceOverrides()
	model, rate := `"upstream_model":"m",`, `"account":"nobody","price_rate":`
	price := func(fields string) string { return `"price":{` + fields + `}` }
	for name, body := range map[string]string{
		"one hour of a claude over the limit":      `"upstream_model":"my-Claude",` + price(`"currency":"JPY","input":500000000001,"output":1,"cache_read":0,"cache_write":1`),
		"one hour of a claude tier over the limit": `"upstream_model":"claude",` + price(flatOne+`,"tiers":[{"above":1,"input":500000000001,"output":1,"cache_read":0,"cache_write":1}]`),
		"an input that overflows when doubled":     `"upstream_model":"claude",` + price(`"currency":"USD","input":9223372036854775807,"output":1,"cache_read":0,"cache_write":1`),
		"a written one hour over the limit":        model + price(flatOne+`,"cache_write_1h":1000000000001`),
		"a negative one hour":                      model + price(flatOne+`,"cache_write_1h":-1`),
		"a whole number written as a fraction":     model + price(strings.Replace(flatOne, `"input":1`, `"input":1.0`, 1)),
		"a tier above the largest count":           model + price(flatOne+`,"tiers":[{"above":9007199254740992,"input":1,"output":1,"cache_read":1,"cache_write":1}]`),
		"the same tier twice":                      model + price(flatOne+`,"tiers":[{"above":5,"input":1,"output":1,"cache_read":1,"cache_write":1},{"above":5,"input":1,"output":1,"cache_read":1,"cache_write":1}]`),
		"a tier over the limit":                    model + price(flatOne+`,"tiers":[{"above":5,"input":1,"output":1000000000001,"cache_read":1,"cache_write":1}]`),
		"a tier that is null":                      model + price(flatOne+`,"tiers":[null]`),
		"tiers that are null":                      model + price(flatOne+`,"tiers":null`),
		"a currency with a line break":             model + price(strings.Replace(flatOne, "USD", `USD\n`, 1)),
		"a field of the price twice":               model + price(flatOne+`,"input":2`),
		"a name one byte too long after trimming":  `"upstream_model":" ` + strings.Repeat("模", 85) + `xy ",` + price(flatOne),
		"a name with a delete character":           `"upstream_model":"a\u007fb",` + price(flatOne),
		"a name with a control character of C1":    `"upstream_model":"a\u0085b",` + price(flatOne),
		"a name that is only spaces and a price":   `"account":"nobody","upstream_model":"\u3000",` + price(flatOne),
		"every model after trimming, no account":   `"upstream_model":" * ",` + price(flatOne),
		"a rate with a leading zero":               rate + `"01"`,
		"a rate without a whole part":              rate + `".5"`,
		"a rate that ends in a point":              rate + `"1."`,
		"a rate with a sign":                       rate + `"+1"`,
		"a rate with a line break":                 rate + `"1\n"`,
		"a rate just over the limit":               rate + `"1000.001"`,
		"a rate for no model":                      `"account":"nobody","upstream_model":"","price_rate":"1"`,
	} {
		w := admin.send("POST", setPath, `{"expected_revision":null,`+body+`}`)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"bad_request"`) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	for _, revision := range []string{"-1", "1.5", "1e3", "9007199254740992", "18446744073709551616", "true"} {
		admin.refused(setPath, `{`+model+price(flatOne)+`,"expected_revision":`+revision+`}`, 400, "bad_request")
		admin.refused(deletePath, `{"upstream_model":"m","expected_revision":`+revision+`}`, 400, "bad_request")
	}
	admin.refused(setPath, `{`+model+price(flatOne)+`,"expected_revision":9007199254740991}`, 503, "pricing_unavailable")
	if h.store.PriceOverrides() != before {
		t.Error("a refused price was saved")
	}
}

func TestAPriceChangeIsLoggedWithoutAmountsAndReadInOnePiece(t *testing.T) {
	h, table, admin := pricedWorld(t)
	logs := captureLogs(h)
	admin.write(setPath, `{"account":"vip-1","upstream_model":"Vendor/M","price":{"currency":"USD","input":7654321,"output":1,"cache_read":1,"cache_write":1},"expected_revision":null}`)
	admin.write(setPath, `{"account":"vip-1","price_rate":"0.765","expected_revision":null}`)
	admin.write(setPath, `{"upstream_model":"m","price":{`+flatOne+`},"expected_revision":null}`)
	admin.refused(setPath, `{"upstream_model":"m","price":{`+strings.Replace(flatOne, "1", "7654321", 1)+`},"expected_revision":null}`, 409, "revision_conflict")
	for _, want := range []string{`"target":"vip-1 Vendor/M"`, `"target":"vip-1 price_rate"`, `"target":"* m"`, `"operation":"set_price_override"`, `"result":"revision_conflict"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log does not say %s", want)
		}
	}
	if strings.Contains(logs.String(), "7654321") || strings.Contains(logs.String(), "0.765") {
		t.Errorf("the log tells a price: %s", logs)
	}
	if admin.read("pricing"); table.reads != 1 || table.states != 0 {
		t.Errorf("one answer was built from %d and %d reads", table.reads, table.states)
	}
}

func TestPriceChangesAreForBrowserSessionsOfAdministrators(t *testing.T) {
	h, _, admin := pricedWorld(t)
	before := h.store.PriceOverrides()
	body := `{"upstream_model":"m","price":{` + flatOne + `},"expected_revision":null}`
	every := admin.token()
	for _, path := range []string{setPath, deletePath} {
		for _, key := range []string{every, admin.token("pricing.manage"), admin.token("gateway.read")} {
			spy := &spyBody{}
			wantCode(t, request(t, h, key, "POST", routePrefix+path, "", func(r *http.Request) { r.Body = spy }), 403, "browser_session_required")
			if spy.reads != 0 {
				t.Errorf("%s: the body was read before the channel check", path)
			}
		}
		wantCode(t, admin.send("POST", path, body, func(r *http.Request) { r.Header.Set("Origin", "https://elsewhere.example") }), 403, "cross_origin")
		signedIn(t, h, "alice").refused(path, `{`, 403, "forbidden")
	}
	wantCode(t, signedIn(t, h, "alice").send("GET", "pricing", ""), 403, "forbidden")
	if h.store.PriceOverrides() != before {
		t.Error("a refused change was saved")
	}
}

func TestAPriceChangeIsCheckedAgainWhenItIsCommitted(t *testing.T) {
	for _, demoted := range []bool{false, true} {
		h, table, _ := pricedWorld(t)
		second, by := secondAdmin(t, h)
		before := h.store.PriceOverrides()
		table.accepting = func() {
			var err error
			if demoted {
				_, err = h.store.SetUserRole(second.user.ID, store.RoleMember, by, h.now())
			} else {
				_, err = h.store.DisableUser(second.user.ID, by, h.now())
			}
			if err != nil {
				t.Error(err)
			}
		}
		second.refused(setPath, `{"upstream_model":"m","price":{`+flatOne+`},"expected_revision":null}`, 401, "unauthorized")
		if h.store.PriceOverrides() != before {
			t.Errorf("demoted %t: the price was saved", demoted)
		}
	}
}

func TestASavedPriceThatIsNotInForceIsAnInternalError(t *testing.T) {
	body := `{"upstream_model":"m","price":{` + flatOne + `},"expected_revision":null}`
	for name, change := range map[string]func(*Handler, *watchedTable){
		"the table cannot be built":         func(_ *Handler, w *watchedTable) { w.syncing = fmt.Errorf("fixture: %w", errBadRequest) },
		"the plugin takes none any more":    func(h *Handler, w *watchedTable) { w.accepting = func() { pricedBy(plainTable{w}).apply(h) } },
		"the plugin was disabled meanwhile": func(h *Handler, w *watchedTable) { w.accepting = func() { PricingConfig{}.apply(h) } },
	} {
		h, table, admin := pricedWorld(t)
		logs := captureLogs(h)
		change(h, table)
		admin.refused(setPath, body, 500, "internal_error")
		if len(h.store.PriceOverrides().All()) != 1 || !strings.Contains(logs.String(), "saved but not in force") {
			t.Errorf("%s: saved %+v; log %s", name, h.store.PriceOverrides().All(), logs)
		}
	}
	h, table, admin := pricedWorld(t)
	table.NotConvertible = errors.New("fixture")
	admin.refused(setPath, body, 400, "price_not_convertible")
	pricedBy(plainTable{table}).apply(h)
	admin.refused(setPath, body, 503, "pricing_unavailable")
	if read := admin.read("pricing"); read["overrides"] != nil || len(read["account_rates"].([]any)) != 0 || len(h.store.PriceOverrides().All()) != 0 {
		t.Errorf("with a plugin that takes no overrides: %v, %v", read["overrides"], read["account_rates"])
	}
}

func TestOneOfManyChangesToOnePriceWins(t *testing.T) {
	const people = 24
	h, _, admin := pricedWorld(t)
	change := func(expected any, model func(int) string) (succeeded, refused int) {
		var won, lost atomic.Int64
		var group sync.WaitGroup
		for i := range people {
			group.Go(func() {
				body := fmt.Sprintf(`{"upstream_model":%q,"price":{%s},"expected_revision":%v}`, model(i), strings.Replace(flatOne, "1", fmt.Sprint(i), 1), expected)
				switch w := admin.send("POST", setPath, body); {
				case w.Code == 200:
					won.Add(1)
				case w.Code == 409 && strings.Contains(w.Body.String(), "revision_conflict"):
					lost.Add(1)
				default:
					t.Errorf("%d %s", w.Code, w.Body)
				}
			})
		}
		group.Wait()
		return int(won.Load()), int(lost.Load())
	}
	same := func(i int) string { return []string{"m", "M", " m "}[i%3] }
	if won, lost := change("null", same); won != 1 || lost != people-1 {
		t.Errorf("the first price: %d succeeded, %d were refused", won, lost)
	}
	old := h.store.PriceOverrides().All()[0].Revision
	if won, lost := change(old, same); won != 1 || lost != people-1 {
		t.Errorf("the next price: %d succeeded, %d were refused", won, lost)
	}
	admin.refused(deletePath, fmt.Sprintf(`{"upstream_model":"m","expected_revision":%d}`, old), 409, "revision_conflict")
	admin.write(deletePath, fmt.Sprintf(`{"upstream_model":"m","expected_revision":%d}`, h.store.PriceOverrides().All()[0].Revision))
	again := admin.write(setPath, `{"upstream_model":"m","price":{`+flatOne+`},"expected_revision":null}`)["revision"].(float64)
	admin.refused(setPath, fmt.Sprintf(`{"upstream_model":"m","price":{%s},"expected_revision":%d}`, flatOne, old), 409, "revision_conflict")
	if won, lost := change("null", func(i int) string { return fmt.Sprint("model-", i) }); won != people || lost != 0 || again <= float64(old) {
		t.Errorf("different models: %d succeeded, %d were refused; revision %v after %d", won, lost, again, old)
	}
	revisions := map[uint64]bool{}
	for _, o := range h.store.PriceOverrides().All() {
		revisions[o.Revision] = true
	}
	if len(revisions) != people+1 {
		t.Errorf("revisions %v", revisions)
	}
}
