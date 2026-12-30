package ledger

import (
	"bytes"
	"cmp"
	"encoding/json"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const omittedOnly = "acct-omitted"

var costEdges = []int64{0, 1, 70, int64(costWide) - 1, int64(costWide), int64(costNull), int64(costNull) + 1, 1 << 40}

func micros(n int64) *int64 { return &n }

func diffAmount(r *rand.Rand) *int64 {
	switch r.IntN(8) {
	case 0:
		return nil
	case 1:
		return micros(pick(r, costEdges...))
	}
	return micros(int64(r.IntN(200)))
}

func diffCost(r *rand.Rand, rec contract.Record) *pricingapi.CallCost {
	c := &pricingapi.CallCost{Currency: pick(r, "USD", "USD", "USD", "EUR"), PriceVersion: pick(r, "v1", "v2", "v\xff")}
	if r.IntN(5) == 0 {
		return nil
	}
	lossy := r.IntN(8) == 0
	for _, a := range rec.Call.Attempts {
		if lossy && r.IntN(2) == 0 {
			continue
		}
		x := pricingapi.AttemptCost{Seq: a.Seq, Account: a.Account, Adapter: a.Adapter, CostMicros: diffAmount(r), ListCostMicros: diffAmount(r)}
		if x.CostMicros != nil {
			x.PriceSource = pick(r, pricingapi.PriceAccountModel, pricingapi.PriceCatalog, pricingapi.PriceHighestKnown)
		}
		c.Attempts = append(c.Attempts, x)
	}
	if r.IntN(4) == 0 {
		for _, adapter := range []string{"ad1", "ad3"}[:1+r.IntN(2)] {
			o := pricingapi.OmittedCost{Account: pick(r, "acct-a", "acct-b", omittedOnly), Adapter: adapter, Attempts: 1 + r.IntN(4)}
			o.Unpriced, o.ListUnpriced = r.IntN(o.Attempts+1), r.IntN(o.Attempts+1)
			if o.Unpriced < o.Attempts {
				o.CostMicros = pick(r, costEdges...)
			}
			if o.ListUnpriced < o.Attempts {
				o.ListCostMicros = pick(r, costEdges...)
			}
			c.Omitted = append(c.Omitted, o)
		}
	}
	if len(c.Attempts)+len(c.Omitted) == 0 {
		return nil
	}
	return c
}

func cleanCost(c *pricingapi.CallCost) string {
	b, err := json.Marshal(c)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func costOf(currency, version string, attempts ...pricingapi.AttemptCost) *pricingapi.CallCost {
	return &pricingapi.CallCost{Currency: currency, PriceVersion: version, Attempts: attempts}
}

func TestCostColumnsKeepEveryAmount(t *testing.T) {
	t.Parallel()
	amounts := []*int64{nil}
	for _, n := range append(slices.Clone(costEdges), pricingapi.MaxMicros) {
		amounts = append(amounts, micros(n))
	}
	at := diffBase
	var rows []ledgerapi.Summary
	add := func(id string, cost *pricingapi.CallCost) {
		rec := recordAt(id, at)
		if cost != nil {
			rec.Call.Attempts = nil
			for _, a := range cost.Attempts {
				rec.Call.Attempts = append(rec.Call.Attempts, contract.AttemptRecord{Seq: a.Seq, Account: a.Account, Adapter: a.Adapter, Usage: rec.Usage})
			}
		}
		rows = append(rows, summarize(rec, ledgerapi.Summary{Cost: cost}))
	}
	add("before", nil)
	for i, list := range amounts {
		cost := costOf("USD", "v"+strconv.Itoa(i%2))
		for k, n := range amounts {
			cost.Attempts = append(cost.Attempts, pricingapi.AttemptCost{Seq: 2*k + 1, Account: "a" + strconv.Itoa(k), Adapter: "x", CostMicros: n, ListCostMicros: list, PriceSource: "catalog"})
		}
		add("amounts", cost)
		add("between", nil)
	}
	b, err := pack(rows)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := projectCalls(rows, false)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := b.rows()
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows {
		for where, f := range map[string]*callFacts{"sealed": b.calls, "tail": tail} {
			if got, want := cleanCost(f.view(i, 0).callCost(row.Record.Call.Attempts)), cleanCost(row.Cost); got != want {
				t.Errorf("%s row %d keeps %s, want %s", where, i, got, want)
			}
		}
		if decoded[i].Cost != nil {
			t.Errorf("the summary JSON of row %d carries a cost", i)
		}
	}
	if n, wide := len(amounts), len(amounts)-5; len(b.calls.costs.wide) != 2*wide*n || len(b.calls.costs.tags) != 3 {
		t.Errorf("%d wide amounts and %d tags, want %d and 3", len(b.calls.costs.wide), len(b.calls.costs.tags), 2*wide*n)
	}
	plain, err := pack([]ledgerapi.Summary{rows[0], rows[2]})
	if err != nil {
		t.Fatal(err)
	}
	if plain.calls.costs != nil {
		t.Error("a block without costs has cost columns")
	}
	if try, shape, a := reflect.TypeFor[tryShape]().Size(), reflect.TypeFor[callShape]().Size(), reflect.TypeFor[callAttempt]().Size(); try != 32 || shape != 128 || a != 16 {
		t.Errorf("tryShape takes %d bytes, callShape %d and callAttempt %d; costs must fit in 32, 128 and 16", try, shape, a)
	}
}

func costStore(t *testing.T, dir string, maxLineMiB int, relay *pricingapi.Relay) *store {
	t.Helper()
	s, _, err := acquire(config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: maxLineMiB, costs: relay.Reader()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	scanned(t, s)
	return s
}

func plainLine(t *testing.T, r contract.Record) []byte {
	t.Helper()
	b, err := json.Marshal(struct {
		Version int             `json:"version"`
		Record  contract.Record `json:"record"`
	}{1, r})
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func withCost(line []byte, cost string) []byte {
	return append(append(bytes.TrimSuffix(slices.Clone(line), []byte("}\n")), `,"cost":`+cost...), "}\n"...)
}

func TestLedgerLinesCarryTheSealedCost(t *testing.T) {
	t.Parallel()
	relay, dir := pricingtest.Relay(), t.TempDir()
	at := time.Now().UTC().AddDate(0, 0, -1).Truncate(time.Second)
	day := at.Local().Format(dayLayout)
	path := filepath.Join(dir, day+".jsonl")
	put := func(id string, costs ...pricingapi.AttemptCost) {
		for _, c := range costs {
			relay.Put(id, "USD", "v1", c)
		}
		relay.Seal(id)
	}
	record := func(id string, change func(*contract.Record)) contract.Record {
		r := recordAt(id, at)
		r.Call.Attempts = append(r.Call.Attempts, r.Call.Attempts[0])
		r.Call.Attempts[0].Seq, r.Call.Attempts[1].Seq = 1, 4
		r.Call.Attempts[0].Category, r.Call.Attempts[1].Account = "transient", "b"
		if change != nil {
			change(&r)
		}
		return r
	}
	tries := []pricingapi.AttemptCost{
		{Seq: 1, Account: "a", Adapter: "fake", CostMicros: micros(5), ListCostMicros: micros(8), PriceSource: "catalog"},
		{Seq: 2, Account: "c", Adapter: "fake", CostMicros: micros(11)},
		{Seq: 3, Account: "c", Adapter: "fake", ListCostMicros: micros(13)},
		{Seq: 4, Account: "b", Adapter: "fake"},
	}
	for _, id := range []string{"folded", "direct", "cached"} {
		put(id, tries...)
	}
	put("only-omitted", tries[1])
	relay.Put("unsealed", "USD", "v1", tries[0])

	const attempts = `{"currency":"USD","price_version":"v1","attempts":[{"seq":1,"cost_micros":5,"list_cost_micros":8,"price_source":"catalog"},{"seq":4,"cost_micros":null,"list_cost_micros":null,"price_source":null}],"omitted":[{"account":"c","adapter":"fake","attempts":2,"cost_micros":11,"list_cost_micros":13,"unpriced":1,"list_unpriced":1}]}`
	const omitted = `{"currency":"USD","price_version":"v1","omitted":[{"account":"c","adapter":"fake","attempts":1,"cost_micros":11,"list_cost_micros":0,"unpriced":0,"list_unpriced":1}]}`
	calls := []struct {
		r    contract.Record
		cost string
	}{
		{record("old", nil), ""},
		{record("folded", nil), attempts},
		{record("only-omitted", nil), omitted},
		{record("plain", nil), ""},
		{record("unsealed", nil), ""},
		{record("direct", func(r *contract.Record) { r.DirectKey = true }), ""},
		{record("cached", func(r *contract.Record) { r.Call.CacheHit = true }), ""},
	}
	var want []byte
	for _, c := range calls {
		line := plainLine(t, c.r)
		if c.cost != "" {
			line = withCost(line, c.cost)
		}
		want = append(want, line...)
	}
	if err := os.WriteFile(path, plainLine(t, calls[0].r), 0o600); err != nil {
		t.Fatal(err)
	}
	folded := costOf("USD", "v1", tries[0], tries[3])
	folded.Omitted = []pricingapi.OmittedCost{{Account: "c", Adapter: "fake", Attempts: 2, CostMicros: 11, ListCostMicros: 13, Unpriced: 1, ListUnpriced: 1}}
	costs := map[string]*pricingapi.CallCost{"folded": folded, "only-omitted": {Currency: "USD", PriceVersion: "v1", Omitted: []pricingapi.OmittedCost{{Account: "c", Adapter: "fake", Attempts: 1, CostMicros: 11, ListUnpriced: 1}}}}

	check := func(where string, s *store) {
		t.Helper()
		list := query(t, s, ledgerapi.Request{Kind: "calls", Currency: "USD"})
		if list.Total != len(calls) || list.Status.SkippedLines != 0 || list.Status.WriteFailures != 0 {
			t.Fatalf("%s: %d calls, status %+v", where, list.Total, list.Status)
		}
		for _, row := range list.Calls {
			if got, want := cleanCost(row.Cost), cleanCost(costs[row.Record.CallID]); got != want {
				t.Errorf("%s: call %s lists %s, want %s", where, row.Record.CallID, got, want)
			}
		}
		for _, c := range calls {
			one := query(t, s, ledgerapi.Request{Kind: "call", CallID: c.r.CallID})
			if one.Record == nil || !reflect.DeepEqual(*one.Record, c.r) || cleanCost(one.Cost) != cleanCost(costs[c.r.CallID]) {
				t.Errorf("%s: call %s reads back as %+v with cost %s", where, c.r.CallID, one.Record, cleanCost(one.Cost))
			}
		}
		total := query(t, s, ledgerapi.Request{Kind: "stats", Currency: "USD"}).Overall.Cost
		if total == nil || total.Cost != pricingapi.Known(16) || total.ListCost != pricingapi.Known(21) || total.FailedCost != pricingapi.Known(16) || total.Missing != 4 || total.Unpriced != 1 || total.ListUnpriced != 1 {
			t.Errorf("%s: totals %+v", where, total)
		}
	}
	s := costStore(t, dir, 1, relay)
	for _, c := range calls[1:] {
		s.ObserveRecord(t.Context(), c.r)
	}
	check("written", s)
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) { //nolint:gosec
		t.Fatalf("the file holds %s\nwant %s\nerror %v", got, want, err)
	}
	reopen := func() *store {
		s.stop()
		again, err := openStore(s.cfg, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(again.stop)
		scanned(t, again)
		return again
	}
	s = reopen()
	check("reopened", s)
	if err := s.compressDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	check("packed", s)
	s = reopen()
	check("packed and reopened", s)
}

func TestACostThatPassesTheLineLimitIsLeftOut(t *testing.T) {
	relay := pricingtest.Relay()
	s := costStore(t, t.TempDir(), 1, relay)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	const cost = `{"currency":"USD","price_version":"v1","attempts":[{"seq":0,"cost_micros":7,"list_cost_micros":9,"price_source":"catalog"}]}`
	extra := len(`,"cost":` + cost)
	at := time.Now().UTC().Truncate(time.Second)
	var want []byte
	for _, tc := range []struct {
		size    int
		written bool
		cost    bool
	}{{1<<20 - extra, true, true}, {1<<20 - extra + 1, true, false}, {1 << 20, true, false}, {1<<20 + 1, false, false}} {
		r, line := sizedRecord(t, tc.size, at)
		relay.Put(r.CallID, "USD", "v1", pricingapi.AttemptCost{Seq: 0, Account: "a", Adapter: "fake", CostMicros: micros(7), ListCostMicros: micros(9), PriceSource: "catalog"})
		relay.Seal(r.CallID)
		s.ObserveRecord(t.Context(), r)
		switch {
		case tc.cost:
			want = append(want, withCost(line, cost)...)
		case tc.written:
			want = append(want, line...)
		}
		one := query(t, s, ledgerapi.Request{Kind: "call", CallID: r.CallID})
		if (one.Record != nil) != tc.written || (one.Cost != nil) != tc.cost || tc.written && (one.Calls[0].Cost != nil) != tc.cost {
			t.Errorf("a line of %d bytes without its cost: written %v with cost %v", tc.size, one.Record != nil, one.Cost != nil)
		}
	}
	got, err := os.ReadFile(filepath.Join(s.dir, at.Local().Format(dayLayout)+".jsonl"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("the file holds %d bytes, want %d; error %v", len(got), len(want), err)
	}
	if n := query(t, s, ledgerapi.Request{Kind: "status"}).Status.WriteFailures; n != 1 || s.costsLeftOut.total != 2 {
		t.Errorf("%d write failures and %d costs left out, want 1 and 2", n, s.costsLeftOut.total)
	}
	if n := strings.Count(logs.String(), "call kept without its cost"); n != 1 {
		t.Errorf("%d warnings in %s, want 1", n, logs.String())
	}
}

func TestACappedTotalIsMarkedAndCounted(t *testing.T) {
	t.Parallel()
	at := diffBase
	most := func(n int) *pricingapi.CallCost {
		c := costOf("USD", "v1")
		for k := range n {
			c.Attempts = append(c.Attempts, pricingapi.AttemptCost{Seq: k, Account: "a", CostMicros: micros(pricingapi.MaxMicros - 1), ListCostMicros: micros(1)})
		}
		return c
	}
	for _, tc := range []struct {
		name          string
		calls, tries  int
		capped        bool
		cost          int64
		warningsAfter uint64
	}{{"one attempt", 1, 1, false, pricingapi.MaxMicros - 1, 0}, {"two attempts of one call", 1, 2, true, pricingapi.MaxMicros, 2}, {"two calls", 2, 1, true, pricingapi.MaxMicros, 2}} {
		v := snapshot{days: map[string]dayState{at.Local().Format(dayLayout): {generation: 1, bases: map[int]int64{0: 0}}}, status: ledgerapi.Status{Ready: true}}
		for i := range tc.calls {
			rec := recordAt(strconv.Itoa(i), at)
			rec.Call.Attempts = nil
			for k := range tc.tries {
				rec.Call.Attempts = append(rec.Call.Attempts, contract.AttemptRecord{Seq: k, Account: "a", Usage: rec.Usage})
			}
			v.tail = append(v.tail, summarize(rec, ledgerapi.Summary{Day: at.Local().Format(dayLayout), DayGeneration: 1, Cost: most(tc.tries)}))
		}
		s := new(store)
		for range 2 {
			out, err := s.compute(ledgerapi.Request{Kind: "stats", Dimension: "account", Currency: "USD"}, v)
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range []ledgerapi.Group{out.Overall, out.Groups[0]} {
				if g.Cost.Capped != tc.capped || g.Cost.Cost != pricingapi.Known(tc.cost) || g.Buckets[0].Cost != pricingapi.Known(tc.cost) {
					t.Errorf("%s: totals %+v, bucket %+v", tc.name, g.Cost, g.Buckets[0].Cost)
				}
			}
		}
		if s.costTotalsCapped.total != tc.warningsAfter {
			t.Errorf("%s: %d capped totals counted, want %d", tc.name, s.costTotalsCapped.total, tc.warningsAfter)
		}
	}
}

type oracleRow struct {
	s     ledgerapi.Summary
	facts pricingapi.CallFacts
	whole pricingapi.Evaluation
}

func oracleRows(t *testing.T, v snapshot, seed uint64, n int, currency string) []oracleRow {
	t.Helper()
	rows, _ := diffRows(seed, n)
	var out []oracleRow
	for i, s := range rows {
		if i < len(v.blocks)*512 {
			b, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			s = ledgerapi.Summary{}
			if err := json.Unmarshal(b, &s); err != nil {
				t.Fatal(err)
			}
		}
		if !v.visible(s) {
			continue
		}
		facts := pricingapi.FactsOf(s.Record, s.Cost)
		out = append(out, oracleRow{s: s, facts: facts, whole: pricingapi.Evaluate(currency, facts, pricingapi.Subset{})})
	}
	return out
}

func (r oracleRow) keys(dimension, currency string) map[string]bool {
	keys, c := map[string]bool{}, r.s.Record.Call
	switch dimension {
	case "project":
		return map[string]bool{cmp.Or(c.Project, "none"): true}
	case "code":
		return map[string]bool{c.Code: true}
	}
	of := func(account, adapter, category string) {
		keys[map[string]string{pricingapi.ByAccount: account, pricingapi.ByAdapter: adapter, pricingapi.ByCategory: category}[dimension]] = true
	}
	for _, a := range c.Attempts {
		of(a.Account, a.Adapter, string(a.Category))
	}
	if r.s.Exact && c.Summaries != nil {
		for _, b := range c.Summaries.Attempts.Buckets {
			of(b.Account, b.Adapter, string(b.Category))
		}
	}
	if currency != "" && dimension != pricingapi.ByCategory && r.s.Cost != nil {
		for _, o := range r.s.Cost.Omitted {
			of(o.Account, o.Adapter, "")
		}
	}
	return keys
}

type oracleTotals struct {
	Calls   int
	Totals  *pricingapi.Totals
	Buckets map[string][2]pricingapi.Amount
}

func (o *oracleTotals) add(at string, e pricingapi.Evaluation) {
	o.Calls++
	b := o.Buckets[at]
	b[0], _ = b[0].Plus(e.Cost)
	b[1], _ = b[1].Plus(e.ListCost)
	o.Buckets[at] = b
	if o.Totals != nil {
		o.Totals.Add(e)
	}
}

func newOracleTotals(currency string) *oracleTotals {
	o := &oracleTotals{Buckets: map[string][2]pricingapi.Amount{}}
	if currency != "" {
		o.Totals = &pricingapi.Totals{}
	}
	return o
}

func answeredTotals(g ledgerapi.Group) *oracleTotals {
	o := &oracleTotals{Calls: g.Calls, Totals: g.Cost, Buckets: map[string][2]pricingapi.Amount{}}
	for _, b := range g.Buckets {
		o.Buckets[b.At.Format(time.RFC3339Nano)] = [2]pricingapi.Amount{b.Cost, b.ListCost}
	}
	return o
}

func eachOracle(t *testing.T, check func(name, currency string, v snapshot, rows []oracleRow)) {
	t.Helper()
	for i, v := range diffSnaps(t) {
		run := []struct {
			seed uint64
			n    int
		}{{1, 1197}, {2, 1294}}[i]
		for _, currency := range []string{"", "USD", "EUR"} {
			check("seed "+strconv.Itoa(i)+" currency "+strconv.Quote(currency), currency, v, oracleRows(t, v, run.seed, run.n, currency))
		}
	}
}

func amountsOf(c pricingapi.Totals) [4]int64 {
	return [4]int64{c.Cost.Micros, c.ListCost.Micros, c.FailedCost.Micros, c.BlockedCost.Micros}
}

func groupSums(groups []ledgerapi.Group) (out [4]int64) {
	for _, g := range groups {
		for i, n := range amountsOf(*g.Cost) {
			out[i] += n
		}
	}
	return out
}

func TestACallThatLostTheCostOfOneAttemptAddsToNoGroup(t *testing.T) {
	rows, days := costRows(2, costEnd)
	for i, recorded := range [][]int{{0, 1}, {0}} {
		c := rows[i].Record.Call
		first, last := c.Attempts[0], c.Attempts[0]
		first.Seq, first.Account, first.Category, first.Usage = 0, "acct-a", "rate_limited", rows[i].Record.Usage
		last.Seq, last.Account, last.Category, last.Usage = 1, "acct-b", "", rows[i].Record.Usage
		idle := contract.AttemptRecord{Seq: 2, Account: "acct-idle", Adapter: first.Adapter}
		c.Attempts, c.OmittedAttempts, c.Summaries = []contract.AttemptRecord{first, last, idle}, 0, nil
		cost := costOf("USD", "v1")
		for _, seq := range recorded {
			cost.Attempts = append(cost.Attempts, pricingapi.AttemptCost{Seq: seq, CostMicros: micros(30 + int64(seq)), ListCostMicros: micros(300 + int64(seq)), PriceSource: pricingapi.PriceCatalog})
		}
		rows[i].Record.Outcome, rows[i].Cost = contract.OutcomeSuccess, cost
	}
	for _, dimension := range []string{pricingapi.ByAccount, pricingapi.ByAdapter} {
		got, err := new(store).compute(ledgerapi.Request{Kind: "stats", Dimension: dimension, Currency: "USD"}, costSnap(t, rows, days))
		if err != nil {
			t.Fatal(err)
		}
		if total := *got.Overall.Cost; amountsOf(total) != [4]int64{61, 601, 30, 30} || total.Missing != 1 || groupSums(got.Groups) != amountsOf(total) {
			t.Errorf("by %s: the total is %+v, the groups add up to %v", dimension, total, groupSums(got.Groups))
		}
		for _, g := range got.Groups {
			if missing := map[bool]int{true: 0, false: 1}[g.Key == "acct-idle"]; g.Calls != 2 || g.Cost.Missing != missing || !g.Cost.Cost.Known {
				t.Errorf("by %s: %s has %d calls and %+v", dimension, g.Key, g.Calls, *g.Cost)
			}
		}
	}
}

func TestCostStatisticsAgreeWithAFullScan(t *testing.T) {
	t.Parallel()
	yes, no, seen := true, false, map[string]int{}
	eachOracle(t, func(name, currency string, v snapshot, rows []oracleRow) {
		for _, dimension := range []string{"", "project", "code", pricingapi.ByAccount, pricingapi.ByAdapter, pricingapi.ByCategory} {
			for _, f := range []ledgerapi.Filter{{}, {PricingStatus: pricingapi.StatusUnpriced}, {CostMissing: &yes}, {CostMissing: &no}} {
				got, err := new(store).compute(ledgerapi.Request{Kind: "stats", Dimension: dimension, Filter: f, Currency: currency}, v)
				if err != nil {
					t.Fatal(err)
				}
				overall, groups := newOracleTotals(currency), map[string]*oracleTotals{}
				for _, r := range rows {
					if !r.whole.Matches(f.PricingStatus, f.CostMissing, f.ListUnpriced) {
						continue
					}
					at := r.s.Record.At.Truncate(got.BucketWidth).UTC().Format(time.RFC3339Nano)
					overall.add(at, r.whole)
					if dimension == "" {
						continue
					}
					for key := range r.keys(dimension, currency) {
						if groups[key] == nil {
							groups[key] = newOracleTotals(currency)
						}
						in := pricingapi.Subset{}
						if slices.Contains([]string{pricingapi.ByAccount, pricingapi.ByAdapter, pricingapi.ByCategory}, dimension) {
							in = pricingapi.Subset{By: dimension, Key: key}
						}
						groups[key].add(at, pricingapi.Evaluate(currency, r.facts, in))
					}
				}
				where := name + " by " + strconv.Quote(dimension) + " " + f.PricingStatus
				if have := answeredTotals(got.Overall); !reflect.DeepEqual(have, overall) {
					t.Errorf("%s: overall %+v, want %+v", where, have.Totals, overall.Totals)
				}
				if len(got.Groups) != len(groups) {
					t.Errorf("%s: %d groups, want %d", where, len(got.Groups), len(groups))
				}
				for _, g := range got.Groups {
					if have, want := answeredTotals(g), groups[g.Key]; want == nil || !reflect.DeepEqual(have, want) {
						t.Errorf("%s: group %q is %+v, want %+v", where, g.Key, have, want)
					}
				}
				seen[dimension+currency+f.PricingStatus] += len(got.Groups)
				if currency == "" || dimension != pricingapi.ByAccount || f.CostMissing == &yes || f.PricingStatus != "" {
					continue
				}
				if g := groups[omittedOnly]; g == nil || g.Totals.FailedCost.Micros == 0 {
					t.Errorf("%s: no call has costs of %s, which only omitted attempts name", where, omittedOnly)
				}
				if accounts, total := groupSums(got.Groups), amountsOf(*got.Overall.Cost); accounts != total {
					t.Errorf("%s: the accounts add up to %v, the total is %v", where, accounts, total)
				}
			}
		}
	})
	for _, k := range []string{"account", "accountUSD", "accountUSDunpriced", "categoryUSD", "adapterEUR", "projectUSD"} {
		if seen[k] == 0 {
			t.Errorf("no group was compared for %s", k)
		}
	}
}

func TestCostFiltersAndSortsAgreeWithAFullScan(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	narrowed := 0
	eachOracle(t, func(name, currency string, v snapshot, rows []oracleRow) {
		for _, f := range []ledgerapi.Filter{
			{},
			{PricingStatus: "priced"},
			{PricingStatus: "unpriced"},
			{PricingStatus: "no_usage"},
			{PricingStatus: "exempt"},
			{CostMissing: &yes},
			{CostMissing: &no},
			{ListUnpriced: &yes},
			{ListUnpriced: &no},
			{PricingStatus: "priced", ListUnpriced: &yes},
			{Account: omittedOnly},
			{Account: omittedOnly, Adapter: "ad3"},
		} {
			for _, sort := range []string{ledgerapi.SortCost, ledgerapi.SortListCost} {
				for _, desc := range []bool{false, true} {
					var want []oracleRow
					for _, r := range rows {
						omitted := currency != "" && r.s.Cost != nil && slices.ContainsFunc(r.s.Cost.Omitted, func(o pricingapi.OmittedCost) bool {
							return o.Account == f.Account && (f.Adapter == "" || o.Adapter == f.Adapter)
						})
						if r.whole.Matches(f.PricingStatus, f.CostMissing, f.ListUnpriced) && (f.Account == "" || omitted) {
							want = append(want, r)
						}
					}
					amount := func(r oracleRow) pricingapi.Amount {
						if sort == ledgerapi.SortCost {
							return r.whole.Cost
						}
						return r.whole.ListCost
					}
					order := func(a, b oracleRow) int {
						x, y := amount(a), amount(b)
						if x.Known != y.Known {
							return map[bool]int{true: -1, false: 1}[x.Known]
						}
						c := cmp.Or(cmp.Compare(x.Micros, y.Micros), a.s.Record.ProcessStart.Compare(b.s.Record.ProcessStart), strings.Compare(a.s.Record.CallID, b.s.Record.CallID))
						if desc {
							return -c
						}
						return c
					}
					slices.SortStableFunc(want, order)
					where := name + " " + sort + " " + strconv.FormatBool(desc) + " " + f.PricingStatus + f.Account
					for _, offset := range []int{0, 450} {
						got, err := new(store).compute(ledgerapi.Request{Kind: "calls", Filter: f, Currency: currency, Sort: sort, Desc: desc, Limit: 500, Offset: offset}, v)
						if err != nil {
							t.Fatal(err)
						}
						page := want[min(offset, len(want)):min(offset+500, len(want))]
						if got.Total != len(want) || len(got.Calls) != len(page) {
							t.Errorf("%s: %d calls and a page of %d, want %d and %d", where, got.Total, len(got.Calls), len(want), len(page))
							continue
						}
						for k, s := range got.Calls {
							i := slices.IndexFunc(want, func(r oracleRow) bool { return r.s.Offset == s.Offset })
							if i < 0 || order(want[i], page[k]) != 0 || cleanCost(s.Cost) != cleanCost(want[i].s.Cost) {
								t.Errorf("%s: row %d is call %s with cost %s", where, offset+k, s.Record.CallID, cleanCost(s.Cost))
								break
							}
						}
					}
					if n := len(want); n > 0 && n < len(rows) {
						narrowed++
					}
				}
			}
		}
	})
	if narrowed < 100 {
		t.Errorf("only %d of the filtered lists hold some of the calls", narrowed)
	}
}

func listed(account, model string) (cost, list float64, source string) {
	price := float64(1+(len(account)*7+len(model)*3)%9) / 4
	return price, price * 1.5, []string{pricingapi.PriceCatalog, pricingapi.PriceAccountModel, pricingapi.PriceAccountDefault}[len(account)%3]
}

func pricedRows(rows []ledgerapi.Summary) (priced []ledgerapi.Summary, attempts int) {
	priced = slices.Clone(rows)
	for i := range priced {
		cost := costOf("USD", "2026-12-"+strconv.Itoa(20+i/9000))
		for _, a := range priced[i].Record.Call.Attempts {
			price, list, source := listed(a.Account, a.Model)
			tokens := a.Usage["input_tokens"].Value + 4*a.Usage["output_tokens"].Value
			cost.Attempts = append(cost.Attempts, pricingapi.AttemptCost{Seq: a.Seq, Account: a.Account, Adapter: a.Adapter, CostMicros: micros(int64(math.Round(tokens * price))), ListCostMicros: micros(int64(math.Round(tokens * list))), PriceSource: source})
		}
		priced[i].Cost = cost
		attempts += len(cost.Attempts)
	}
	return priced, attempts
}

func indexHeapPerCall(t *testing.T, rows []ledgerapi.Summary) float64 {
	t.Helper()
	before := liveBytes()
	blocks := make([]*block, len(rows)/512)
	for k := range blocks {
		var err error
		if blocks[k], err = pack(rows[k*512 : (k+1)*512]); err != nil {
			t.Fatal(err)
		}
	}
	after := liveBytes()
	for _, b := range blocks {
		if (b.calls.costs != nil) != (rows[0].Cost != nil) {
			t.Fatal("cost columns exist without costs, or costs without columns")
		}
	}
	return (float64(after) - float64(before)) / float64(len(blocks)*512)
}

func TestCostsAddAtMostSixteenBytesACall(t *testing.T) {
	rows, _ := costRows(64*512, costEnd)
	priced, attempts := pricedRows(rows)
	first, err := pack(priced[:512])
	if err != nil {
		t.Fatal(err)
	}
	for i := range 512 {
		if got, want := cleanCost(first.calls.view(i, 0).callCost(priced[i].Record.Call.Attempts)), cleanCost(priced[i].Cost); got != want {
			t.Fatalf("row %d keeps %s, want %s", i, got, want)
		}
	}
	plain, with := indexHeapPerCall(t, rows), indexHeapPerCall(t, priced)
	t.Logf("sealed index blocks keep %.2f bytes a call without costs and %.2f with costs: %.2f more, at %.4f attempts a call over %d calls", plain, with, with-plain, float64(attempts)/float64(len(rows)), len(rows))
	if with-plain > 16 {
		t.Errorf("costs add %.2f bytes a call, over 16", with-plain)
	}
}

func TestCostQueriesOverAMillionCalls(t *testing.T) {
	rows, days := costRows(48*512+64, costEnd)
	priced, _ := pricedRows(rows)
	base := costSnap(t, priced, days)
	v := base
	v.blocks = nil
	for k := range 1953 {
		v.blocks = append(v.blocks, base.blocks[k%len(base.blocks)])
	}
	calls := len(v.blocks)*512 + len(v.tail)
	limit := 3 * time.Second
	if raceBuild {
		limit = 20 * time.Second
	}
	yes := true
	for name, from := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "24h": 24 * time.Hour} {
		w := ledgerapi.Window{From: costEnd.Add(-from), Until: costEnd}
		for _, q := range []ledgerapi.Request{
			{Kind: "stats", Dimension: "project"}, {Kind: "stats", Dimension: "account"}, {Kind: "calls", Sort: "start"}, {Kind: "calls", Sort: ledgerapi.SortCost}, {Kind: "calls", Sort: "start", Filter: ledgerapi.Filter{CostMissing: &yes}},
		} {
			q.Window, q.UntilGiven, q.Currency = w, true, "USD"
			if q.Kind == "calls" {
				q.Limit, q.Desc = 100, true
			}
			var out ledgerapi.Result
			priced := measure(t, v.events.meter, func() (err error) { out, err = new(store).compute(q, v); return err })
			q.Currency = ""
			plain := measure(t, v.events.meter, func() (err error) { _, err = new(store).compute(q, v); return err })
			where, extra := name+" "+q.Kind+" "+q.Dimension+q.Sort, (float64(priced.mallocs)-float64(plain.mallocs))/float64(calls)
			t.Logf("%-20s missing=%v decoded=%d extra mallocs=%.3f/call took=%v, without a currency %v", where, q.Filter.CostMissing != nil, priced.rows, extra, priced.took, plain.took)
			if priced.rows > uint64(q.Limit) || priced.took > limit || extra > 0.02 { //nolint:gosec
				t.Errorf("%s decoded %d rows with %.3f more allocations a call in %v", where, priced.rows, extra, priced.took)
			}
			if q.Kind == "stats" && (out.Overall.Cost.Cost.Micros == 0 || out.Overall.Cost.Missing != 0) {
				t.Errorf("%s: totals %+v", where, out.Overall.Cost)
			}
		}
	}
}
