package admin

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

type costedCall struct{ id, project, outcome, tries string }

var costedCalls = []costedCall{
	{"69", "alpha", "success", "a1 transient 8 30 40 catalog; a3 - 12 - - -"},
	{"68", "beta", "success", "a2 - 10 0 0 model_default"},
	{"67", "alpha", "exhausted", "a1 transient 10 100 100 catalog; a1 source_dead - ? ? -"},
	{"66", "delta", "success", "a1 - 90 7000 7000 catalog"},
	{"65", "alpha", "success", "a1 transient 15 ? ? -; a2 - 35 350 350 catalog"},
	{"64", "delta", "success", "a1 - 70 ? ? -"},
	{"63", "beta", "success", "a2 - - ? ? -"},
	{"62", "beta", "exhausted", "a1 transient - ? ? -; a2 transient - ? ? -"},
	{"61", "beta", "success", "- - 80 ? ? -"},
	{"59", "beta", "success", "a2 - 50 500 - account_model"},
	{"58", "beta", "exhausted", "a1 transient 25 250 260 catalog; a3 source_dead 5 - - -"},
	{"57", "beta", "success", "a3 transient 20 - - -; a1 - 100 600 600 model_default"},
	{"56", "gamma", "success", "a3 - 60 - - -"},
	{"55", "alpha", "internal_error", "a1 - 30 90 90 highest_known"},
	{"54", "beta", "canceled", "a2 - 20 70 100 catalog"},
	{"53", "beta", "exhausted", "a1 source_dead 10 50 50 catalog; a2 source_dead - ? ? -"},
	{"52", "alpha", "success", "a1 transient 40 300 400 catalog; a2 - 100 900 1000 account_default"},
	{"51", "alpha", "success", "a1 - 1000 1200 1500 account_model"},
	{"60", "alpha", "success", ""},
}

var costedAdapters = map[string]string{"": "up", "a1": "up", "a2": "up", "a3": "up2"}

func costedStart(id string) time.Time {
	switch id {
	case "51":
		return time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC)
	case "60":
		return time.Date(2025, 12, 30, 23, 0, 0, 0, time.UTC)
	}
	n, _ := strconv.Atoi(id)
	return callsAt(time.Duration(n-50) * time.Minute)
}

func costedMicros(t *testing.T, text string) *int64 {
	t.Helper()
	if text == "-" {
		return nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return &n
}

func tokens(n float64) contract.Usage {
	return contract.Usage{"tokens": {Value: n, Source: contract.SourceMeasured}}
}

func (c costedCall) summary(t *testing.T, names map[string]string, key string) ledgerapi.Summary {
	t.Helper()
	named := func(s string) string {
		if s == "-" {
			return ""
		}
		if other, ok := names[s]; ok {
			return other
		}
		return s
	}
	start := costedStart(c.id)
	call := &contract.CallRecord{Start: start, Project: named(c.project), KeyID: key, Model: "m", CallKind: "chat", Protocol: "openai", Ingress: "chat", Stop: contract.CallStopAnswered, CacheHit: c.id == "60", Stats: &contract.CallStats{Version: 1}}
	rec := contract.Record{Kind: contract.RecordCallEnd, At: start.Add(28125 * time.Millisecond), CallID: c.id, ProcessStart: callsProcessStart, Outcome: contract.OutcomeKind(c.outcome), Status: 200, Call: call, DirectKey: c.id == "61"}
	last := contract.AttemptRecord{End: contract.AttemptSuccess, Next: contract.NextAnswered}
	switch c.outcome {
	case "exhausted":
		rec.Status, call.Reason, call.Code, call.Stop = 503, contract.ReasonRetryExhausted, "upstream_unavailable", contract.CallStopFailureLimit
		last = contract.AttemptRecord{Next: contract.NextEnded}
	case "canceled":
		rec.Status, call.Stop = 499, contract.CallStopCallerGone
		last = contract.AttemptRecord{End: contract.AttemptStopped, StopReason: contract.StopCallerGone, Next: contract.NextEnded}
	case "internal_error":
		rec.Status, call.Stop = 500, contract.CallStopInternal
		last = contract.AttemptRecord{End: contract.AttemptInternal, Next: contract.NextEnded}
	}
	cost := &pricingapi.CallCost{Currency: "USD", PriceVersion: "00000000000b"}
	var used float64
	tries := strings.Split(c.tries, "; ")
	if c.tries == "" {
		tries, used, call.Stop = nil, 42, contract.CallStopCacheHit
	}
	for i, text := range tries {
		f := strings.Fields(text)
		a := contract.AttemptRecord{Next: contract.NextCandidate}
		if i == len(tries)-1 {
			a = last
			rec.AccountID = map[bool]string{true: named(f[0])}[c.outcome == "success"]
		}
		a.Seq, a.Account, a.Adapter, a.Model, a.UpstreamModel, a.Sent, a.Admission = i+1, named(f[0]), costedAdapters[strings.Trim(f[0], "-")], "m", "m", true, contract.AdmissionImmediate
		if a.Category = contract.Category(strings.Trim(f[1], "-")); a.Category != "" {
			a.End = contract.AttemptFailure
			call.Stats.FailedAttempts++
		}
		if n := costedMicros(t, f[2]); n != nil {
			a.Usage, used = tokens(float64(*n)), used+float64(*n)
		} else if a.Category == contract.Transient {
			a.Status = 429
		}
		if a.Category == contract.SourceDead {
			a.Status = 503
		}
		if c.id == "67" && i == 1 {
			a.Seq = 6
		}
		a.Start = start.Add(time.Duration(a.Seq-1) * 4 * time.Second)
		if f[3] != "?" {
			cost.Attempts = append(cost.Attempts, pricingapi.AttemptCost{Seq: a.Seq, Account: a.Account, Adapter: a.Adapter, CostMicros: costedMicros(t, f[3]), ListCostMicros: costedMicros(t, f[4]), PriceSource: strings.Trim(f[5], "-")})
		}
		call.Attempts = append(call.Attempts, a)
	}
	switches := max(len(call.Attempts)-1, 0)
	switch c.id {
	case "51":
		cost.PriceVersion = "00000000000a"
	case "66":
		cost.Currency = "CNY"
	case "67":
		used, switches, call.Attempts[0].Status, call.OmittedAttempts, call.Stats.FailedAttempts = used+14, 2, 500, 4, 6
		bucket := func(account string, first int) contract.AttemptBucket {
			at := func(seq int) time.Time { return start.Add(time.Duration(seq-1) * 4 * time.Second) }
			return contract.AttemptBucket{Account: named(account), Adapter: costedAdapters[account], Model: "m", Category: contract.Transient, Admission: contract.AdmissionImmediate, End: contract.AttemptFailure, Status: 500, Count: 2, FirstSeq: first, LastSeq: first + 1, FirstAt: at(first), LastAt: at(first + 1)}
		}
		call.Summaries = &contract.CallSummaries{Version: 1, Attempts: contract.AttemptSummary{Buckets: []contract.AttemptBucket{bucket("a1", 2), bucket("a3", 4)}}}
		cost.Omitted = []pricingapi.OmittedCost{{Account: named("a1"), Adapter: "up", Attempts: 2, CostMicros: 40, ListCostMicros: 40}, {Account: named("a3"), Adapter: "up2", Attempts: 2, Unpriced: 2, ListUnpriced: 2}}
	}
	if used > 0 {
		rec.Usage = tokens(used)
	}
	if len(cost.Attempts) == 0 {
		cost = nil
	}
	call.Stats.Switches = switches
	out := ledgerapi.Summary{Record: rec, Attempts: len(call.Attempts) + call.OmittedAttempts, Exact: true, FailedAttempts: call.Stats.FailedAttempts, Switches: switches, Cost: cost}
	if c.outcome == "success" {
		out.BlockedFailures, call.Stats.BlockedFailures = out.FailedAttempts, out.FailedAttempts
	}
	return out
}

func costedSummaries(t *testing.T, names map[string]string, key string) []ledgerapi.Summary {
	t.Helper()
	out := make([]ledgerapi.Summary, len(costedCalls))
	for i, c := range costedCalls {
		out[i] = c.summary(t, names, key)
	}
	return out
}

func fixtureEvaluation(s ledgerapi.Summary, currency string, in pricingapi.Subset) pricingapi.Evaluation {
	return pricingapi.Evaluate(currency, pricingapi.FactsOf(s.Record, s.Cost), in)
}

func fixtureCostMatch(s ledgerapi.Summary, req ledgerapi.Request) bool {
	return fixtureEvaluation(s, req.Currency, pricingapi.Subset{}).Matches(req.Filter.PricingStatus, req.Filter.CostMissing, req.Filter.ListUnpriced)
}

func fixtureCostSort(rows []ledgerapi.Summary, req ledgerapi.Request) {
	if req.Sort != ledgerapi.SortCost && req.Sort != ledgerapi.SortListCost {
		return
	}
	amount := func(s ledgerapi.Summary) pricingapi.Amount {
		e := fixtureEvaluation(s, req.Currency, pricingapi.Subset{})
		if req.Sort == ledgerapi.SortCost {
			return e.Cost
		}
		return e.ListCost
	}
	slices.SortFunc(rows, func(a, b ledgerapi.Summary) int {
		x, y := amount(a), amount(b)
		if x.Known != y.Known {
			return map[bool]int{true: -1, false: 1}[x.Known]
		}
		c := int(x.Micros - y.Micros)
		if c == 0 {
			c = strings.Compare(a.Record.CallID, b.Record.CallID)
		}
		if req.Desc {
			return -c
		}
		return c
	})
}

var configDisplay = pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "7.1234", RateSource: pricingapi.RateConfig}

func pricedBy(table pricingapi.Table, accounts ...string) PricingConfig {
	return PricingConfig{
		Table:    func(read func(pricingapi.Table)) bool { read(table); return true },
		Accounts: func() []string { return accounts },
	}
}

type brokenTable struct{ pricingapi.Table }

func (brokenTable) State(time.Time) pricingapi.State { panic("fixture price table failure") }

type plainTable struct{ pricingapi.Table }

func scaled(input, output int64) pricingapi.Rates {
	return pricingapi.Rates{Input: input, Output: output, CacheRead: input / 10, CacheWrite: input * 5 / 4, CacheWrite1h: input * 2}
}

func tiered(input int64) pricingapi.Price {
	return pricingapi.Price{Rates: scaled(input, 2*input), Tiers: []pricingapi.Tier{{Above: 200000, Rates: scaled(2*input, 3*input)}}}
}

var savedAt = time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)

func savedPrice(account, model, currency string, price pricingapi.Price, revision uint64, problem string) pricingapi.OverrideStatus {
	return pricingapi.OverrideStatus{Problem: problem, Override: pricingapi.Override{Account: account, UpstreamModel: model, Currency: currency, Price: &price, Revision: revision, UpdatedAt: savedAt}}
}

func overridesFixture(t *testing.T, h *Handler, b *backend, name string) {
	t.Helper()
	h.backend = pricedBackend{backend: b, accounts: []engine.AdminAccount{pricedAccount("a1", map[string]string{"m": "up-m"}), pricedAccount("a2", nil)}}
	flat := &pricingapi.Price{Rates: scaled(1000000, 2000000)}
	saved := []pricingapi.Override{
		{Account: "a1", UpstreamModel: "Vendor/Up-M", Currency: "USD", Price: flat},
		{Account: "a2", PriceRate: "0.8"},
		{UpstreamModel: "up-n", Currency: "USD", Price: flat},
		{Account: "gone", UpstreamModel: pricingapi.EveryModel, Currency: "USD", Price: flat},
	}
	table := &pricingtest.FakeTable{Snapshot: pricedTable().Snapshot}
	var service pricingapi.Table = table
	switch name {
	case "pricing_overrides", "pricing_overrides_off":
	case "pricing_overrides_full":
		for i := len(saved); i < store.MaxPriceOverrides; i++ {
			saved = append(saved, pricingapi.Override{UpstreamModel: "filler-" + strconv.Itoa(i), Currency: "USD", Price: flat})
		}
	case "pricing_overrides_not_convertible":
		table.NotConvertible = errors.New("no exchange rate")
	case "pricing_overrides_rebuild_failure":
		table.RebuildFailure = errors.New("fixture rebuild failure")
	case "pricing_overrides_unsupported":
		service = plainTable{table}
	default:
		t.Fatalf("unknown pricing fixture %q", name)
	}
	for _, o := range saved {
		if _, err := h.store.SetPriceOverride(o, nil, store.AuditActor{}, h.now()); err != nil {
			t.Fatal(err)
		}
	}
	if name != "pricing_overrides_off" {
		pricedBy(service, "a1", "a2", "tpl").apply(h)
	}
}

func pricedTable() *pricingtest.FakeTable {
	flat := func(input int64) pricingapi.Price { return pricingapi.Price{Rates: scaled(input, 2*input)} }
	return &pricingtest.FakeTable{
		Snapshot: pricingapi.State{
			Display:      pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "7.1234", RateSource: pricingapi.RateLive, RateAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
			PriceVersion: "00000000000b",
			Catalog:      pricingapi.Catalog{Version: "0123456789ab", Source: pricingapi.CatalogLive, FetchedAt: time.Date(2026, 1, 1, 18, 0, 0, 0, time.UTC)},
			CostLog:      pricingapi.CostLog{Storage: pricingapi.CostLogFile},
		},
		Quotes: []pricingtest.Quote{
			{Account: "a1", Model: "up-m", Source: pricingapi.PriceCatalog, Price: tiered(500000)},
			{Account: "a2", Model: "up-m", Source: pricingapi.PriceAccountModel, Origin: pricingapi.OriginStore, Price: flat(700000)},
			{Account: "a3", Model: "up-m", Source: pricingapi.PriceAccountDefault, Origin: pricingapi.OriginConfig, Price: pricingapi.Price{Rates: pricingapi.Rates{Input: 300000, Output: 300000, CacheRead: 300000, CacheWrite: 300000, CacheWrite1h: 300000}}},
			{Account: "a1", Model: "up-n", Source: pricingapi.PriceAccountModel, Origin: pricingapi.OriginConfig, Price: flat(4000000)},
			{Account: "a2", Model: "up-n", Source: pricingapi.PriceHighestKnown, Price: flat(4000000)},
			{Account: "a2", Model: "up-free", Source: pricingapi.PriceModelDefault, Origin: pricingapi.OriginStore},
			{Account: "tpl", Model: "up-m", Source: pricingapi.PriceCatalog, Price: flat(1)},
		},
		ListPrices:   map[string]pricingapi.Price{"up-m": tiered(1000000), "up-free": {}, "up-unserved": flat(9)},
		ListOrigins:  map[string]string{"up-free": pricingapi.OriginStore},
		AccountRates: []pricingapi.AccountRate{{Account: "a1", PriceRate: "0.5", Origin: pricingapi.OriginConfig}, {Account: "a3", PriceRate: "0.8", Origin: pricingapi.OriginStore}},
		Overrides: []pricingapi.OverrideStatus{
			savedPrice("", "up-free", "USD", pricingapi.Price{}, 41, ""),
			savedPrice("a2", "up-m", "USD", flat(700000), 43, ""),
			{Override: pricingapi.Override{Account: "a3", PriceRate: "0.8", Revision: 42, UpdatedAt: savedAt}},
			savedPrice("gone-2", pricingapi.EveryModel, "XAU", tiered(3000000), 44, pricingapi.ProblemNotConvertible),
		},
	}
}

type pricedBackend struct {
	*backend
	accounts []engine.AdminAccount
}

func (b pricedBackend) AdminAccounts(time.Time) []engine.AdminAccount { return b.accounts }

func pricedAccount(id string, configured map[string]string, discovered ...string) engine.AdminAccount {
	status := account.AdminStatus{ID: id, UpstreamNames: configured, ConfiguredModels: slices.Sorted(maps.Keys(configured))}
	status.Models = append(slices.Clone(status.ConfiguredModels), discovered...)
	return engine.AdminAccount{AdminStatus: status}
}

func pricingFixture(t *testing.T, name string) (*Handler, string) {
	t.Helper()
	h, key, b := adminFixture(t, false)
	h.now = func() time.Time { return stateFixtureNow }
	if strings.HasPrefix(name, "pricing_overrides") {
		overridesFixture(t, h, b, strings.TrimSuffix(name, "_cookie"))
		return h, key
	}
	table := pricedTable()
	s := &table.Snapshot
	yesterday := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	switch name {
	case "pricing":
		s.CostLog = pricingapi.CostLog{Storage: pricingapi.CostLogFile, WriteErrors: 2, Dropped: 1, ErrorAt: time.Date(2026, 1, 1, 21, 30, 0, 0, time.UTC)}
		s.Configured = []string{"gone-2", "a1", "tpl", "gone-1", "a2", "gone-2"}
		h.backend = pricedBackend{backend: b, accounts: []engine.AdminAccount{
			pricedAccount("a3", map[string]string{"m": "up-m"}),
			pricedAccount("a2", map[string]string{"m": "up-m", "other-n": "up-n"}, "up-x", "up-free"),
			pricedAccount("a1", map[string]string{"n": "up-n", "m": "up-m"}),
		}}
		pricedBy(table, "a1", "a2", "a3", "tpl").apply(h)
		return h, key
	case "pricing_unsupported":
		h.backend = pricedBackend{backend: b, accounts: []engine.AdminAccount{pricedAccount("a1", map[string]string{"m": "up-m"})}}
		pricedBy(plainTable{table}, "a1").apply(h)
		return h, key
	case "pricing_stale":
		s.Display.RateAt, s.Display.RateStale, s.RateErrorAt = yesterday, true, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		s.Catalog.FetchedAt, s.Catalog.Stale, s.Catalog.ErrorAt = yesterday.Add(-6*time.Hour), true, time.Date(2026, 1, 1, 18, 0, 0, 0, time.UTC)
	case "pricing_builtin":
		s.Display.Rate, s.Display.RateSource, s.Display.RateAt, s.Display.RateStale = "7", pricingapi.RateBuiltin, time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC), true
		s.Catalog.Source, s.Catalog.FetchedAt, s.Catalog.Stale = pricingapi.CatalogBuiltin, time.Date(2025, 12, 1, 6, 0, 0, 0, time.UTC), true
		s.CostLog.Storage = pricingapi.CostLogMemory
	case "pricing_config_rate":
		s.Display = pricingapi.Display{Currency: "CNY", DisplayCurrency: "USD", Rate: "0.125", RateSource: pricingapi.RateConfig}
		s.ConversionRates = []pricingapi.ConversionRate{{Currency: "CNY", Rate: "8", Source: pricingapi.RateConfig}}
	case "pricing_display_off":
		s.Display = pricingapi.Display{Currency: "USD"}
	case "pricing_cross_rate":
		s.ConversionRates = []pricingapi.ConversionRate{{Currency: "CNY", Rate: "7.1234", Source: pricingapi.RateLive, At: s.Display.RateAt}, {Currency: "EUR", Rate: "0.9", Source: pricingapi.RateConfig}}
		s.Display.Currency, s.Display.DisplayCurrency, s.Display.Rate = "EUR", "JPY", "177.777777778"
	case "pricing_failure":
		pricedBy(brokenTable{table}).apply(h)
		return h, key
	default:
		t.Fatalf("unknown pricing fixture %q", name)
	}
	table.Overrides, table.AccountRates = nil, nil
	h.backend = pricedBackend{backend: b}
	pricedBy(table).apply(h)
	return h, key
}
