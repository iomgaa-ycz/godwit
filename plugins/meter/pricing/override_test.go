package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func priced(account, model, currency string, units int64) pricingapi.Override {
	flat := pricingapi.Rates{Input: units, Output: units, CacheRead: units, CacheWrite: units, CacheWrite1h: units}
	return pricingapi.Override{Account: account, UpstreamModel: model, Currency: currency, Price: &pricingapi.Price{Rates: flat}}
}

func rated(account, rate string) pricingapi.Override {
	return pricingapi.Override{Account: account, PriceRate: rate}
}

func (w *world) overrides() pricingapi.OverrideState {
	return w.leader().OverrideState(w.clock.Now())
}

func (w *world) explain(account, model string) string {
	s := w.overrides()
	price, source, _ := s.State.Prices.Price(account, model)
	listed, _ := s.State.Prices.ListPrice(model)
	from, origin := s.Origins.ListPriceOrigin(model)
	return fmt.Sprintf("%d/%s/%s list %d/%s/%s", price.Input, source, s.Origins.PriceOrigin(account, model), listed.Input, from, origin)
}

func shownRates(s pricingapi.OverrideState) string {
	var out []string
	for _, r := range s.AccountRates {
		out = append(out, r.Account+" "+r.PriceRate+" "+r.Origin)
	}
	return strings.Join(out, ", ")
}

func TestTheTargetRanksBeforeTheSource(t *testing.T) {
	file := func(input string) string {
		return `{"input": ` + input + `, "output": 1, "cache_read": 1, "cache_write": 1}`
	}
	account := func(model, input string) string {
		return `"accounts": {"a": {"models": {"` + model + `": ` + file(input) + `}}}`
	}
	nothing := "0// list 0//"
	for name, c := range map[string]struct {
		file                 string
		web                  pricingapi.Override
		model                string
		onFile, onWeb, mixed string
	}{
		"a model of an account": {
			account("m", "2"), priced("a", "M ", "USD", 20), "m",
			"2000000/account_model/config list 0//", "20/account_model/store list 0//", "20/account_model/store list 0//",
		},
		"every model of an account": {
			account("*", "3"), priced("a", "*", "USD", 30), "gpt-listed",
			"3000000/account_default/config list 2000000/catalog/", "30/account_default/store list 2000000/catalog/", "30/account_default/store list 2000000/catalog/",
		},
		"a model of every account": {
			`"models": {"m": ` + file("4") + `}`, priced("", "m", "USD", 40), "m",
			"4000000/model_default/config list 4000000/model_default/config", "40/model_default/store list 40/model_default/store", "40/model_default/store list 40/model_default/store",
		},
		"the official price times the rate": {
			`"accounts": {"a": {"price_rate": 0.5}}`, rated("a", "0.8"), "gpt-listed",
			"1000000/catalog/ list 2000000/catalog/", "1600000/catalog/ list 2000000/catalog/", "1600000/catalog/ list 2000000/catalog/",
		},
		"the highest price of other accounts": {
			`"accounts": {"b": {"models": {"m": ` + file("5") + `}}}`, priced("c", "m", "USD", 50), "m",
			"5000000/highest_known/ list 0//", "50/highest_known/ list 0//", "5000000/highest_known/ list 0//",
		},
		"a model in the file and every model on the web": {
			account("m", "2"), priced("a", "*", "USD", 30), "m",
			"2000000/account_model/config list 0//", "30/account_default/store list 0//", "2000000/account_model/config list 0//",
		},
		"every model in the file and a model of every account on the web": {
			account("*", "3"), priced("", "m", "USD", 40), "m",
			"3000000/account_default/config list 0//", "40/model_default/store list 40/model_default/store", "3000000/account_default/config list 40/model_default/store",
		},
	} {
		w := newWorld(t)
		plain := memory + ", " + offline
		w.start(plain, c.file)
		got := []string{w.explain("a", c.model)}
		w.web.Set(c.web)
		mixed := w.explain("a", c.model)
		w.start(plain)
		got = append(got, w.explain("a", c.model), mixed)
		w.web.Set()
		if got = append(got, w.explain("a", "m")); !slices.Equal(got, []string{c.onFile, c.onWeb, c.mixed, nothing}) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, []string{c.onFile, c.onWeb, c.mixed, nothing})
		}
	}
}

func TestAccountRatesNameTheirSourceAndAccountsStayConfigured(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline, `"accounts": {"file": {"price_rate": 0.5}, "both": {"price_rate": 0.5}, "plain": {}, "priced": {"models": {"m": {`+four+`}}}}`)
	w.web.Set(rated("both", "1"), rated("web", "0"), priced("new", "m", "USD", 1), priced("", "m", "USD", 1))
	s := w.overrides()
	if got := shownRates(s); got != "both 1 store, file 0.5 config, web 0 store" {
		t.Errorf("rates = %s", got)
	}
	if got := strings.Join(s.State.Configured, " "); got != "both file new plain priced web" {
		t.Errorf("accounts with settings = %s", got)
	}
	if got := w.explain("web", "gpt-listed") + ", " + w.explain("both", "gpt-listed"); got != "0/catalog/ list 2000000/catalog/, 2000000/catalog/ list 2000000/catalog/" {
		t.Errorf("prices = %s", got)
	}
}

func TestThePriceVersionFollowsTheContentAlone(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline, `"models": {"written": {`+four+`}}`, `"accounts": {"a": {"price_rate": 0.5}}`)
	version := func(entries ...pricingapi.Override) string {
		w.web.Set(entries...)
		got, err := w.leader().SyncOverrides()
		must(t, err)
		if read := w.state().PriceVersion; read != got {
			t.Errorf("the table has version %s after %s was promised", read, got)
		}
		return got
	}
	plain := version()
	some := []pricingapi.Override{priced("", "Vendor/Large-V2", "USD", 4), priced("a", "x", "CNY", 1), priced("a", "*", "USD", 2), rated("b", "0.8")}
	first := version(some...)
	changed := slices.Clone(some)
	changed[0] = priced("", "Vendor/Large-V2", "USD", 5)
	if other := version(changed...); first == plain || other == first || other == plain {
		t.Errorf("versions of different prices: %s, %s, %s", plain, first, other)
	}
	later := slices.Clone(some)
	later[0].Revision, later[0].UpdatedAt = 9, epoch
	slices.Reverse(later)
	for what, entries := range map[string][]pricingapi.Override{"set back": some, "the same content": slices.Clone(some), "another order and revision": later} {
		if got := version(entries...); got != first {
			t.Errorf("%s: version %s, want %s", what, got, first)
		}
	}
	w.start(memory, offline, `"retention_days": 7`, `"models": {"written": {`+four+`}}`, `"accounts": {"a": {"price_rate": 0.5}}`)
	if got := w.state().PriceVersion; got != first {
		t.Errorf("a reload turned version %s into %s", first, got)
	}
	again := newWorld(t)
	again.web.Set(some...)
	again.start(memory, offline, `"models": {"written": {`+four+`}}`, `"accounts": {"a": {"price_rate": 0.5}}`)
	if got := again.state().PriceVersion; got != first {
		t.Errorf("a restart turned version %s into %s", first, got)
	}
	const inFile, onWeb = "1000000/model_default/config list 1000000/model_default/config", "1000000/model_default/store list 1000000/model_default/store"
	if got := version(); got != plain || w.explain("z", "written") != inFile {
		t.Errorf("cleared: version %s, %s", got, w.explain("z", "written"))
	}
	if got := version(priced("", "written", "USD", 1_000_000), rated("a", "0.5")); got != plain || w.explain("z", "written") != onWeb || shownRates(w.overrides()) != "a 0.5 store" {
		t.Errorf("the prices of the file, set on the web: version %s, %s, rates %s", got, w.explain("z", "written"), shownRates(w.overrides()))
	}
}

func TestFreeIsNotTheSameAsUnpriced(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline)
	before := shown(w.call(nil, million("a", "Vendor/Large-V2")))
	w.web.Set(priced("", "vendor/large-v2", "USD", 0))
	free := shown(w.call(nil, million("a", "Vendor/Large-V2")))
	w.web.Set(priced("a", "vendor/large-v2", "USD", 0))
	prices, currency := w.leader().CurrentPrices()
	_, listed := prices.ListPrice("vendor/LARGE-v2")
	hidden := shown(w.call(nil, million("a", "Vendor/Large-V2")))
	if before != "null/null/" || free != "0/0/model_default" || hidden != "0/null/account_model" || listed || currency != "USD" {
		t.Errorf("unpriced %s, free %s, free for one account %s, listed %t in %s", before, free, hidden, listed, currency)
	}
}

func TestACallKeepsItsPricesThroughChangesAndReloads(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline)
	one := million("a", "gpt-listed")
	w.web.Set(priced("", "gpt-listed", "USD", 1_000_000))
	old := w.begin(nil)
	old.record(one)
	w.web.Set(priced("", "gpt-listed", "USD", 5_000_000))
	next := w.call(nil, one)
	old.record(one)
	w.start(memory, offline, `"models": {"gpt-listed": {`+strings.ReplaceAll(four, ": 1", ": 3")+`}}`)
	reloaded := w.call(nil, one)
	w.web.Set()
	old.record(one)
	cleared := w.call(nil, one)
	first := old.end()
	got := []string{shown(first), shown(next), shown(reloaded), shown(cleared)}
	const was = "1000000/1000000/model_default"
	if want := []string{was + " " + was + " " + was, "5000000/5000000/model_default", "5000000/5000000/model_default", "3000000/3000000/model_default"}; !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if first.PriceVersion == next.PriceVersion || next.PriceVersion != reloaded.PriceVersion || reloaded.PriceVersion == cleared.PriceVersion {
		t.Errorf("versions %s, %s, %s, %s", first.PriceVersion, next.PriceVersion, reloaded.PriceVersion, cleared.PriceVersion)
	}
}

func TestEveryCallSeesOnePriceAndNoneOlderThanAnAnsweredChange(t *testing.T) {
	const changes, workers = 200, 24
	w := newWorld(t)
	w.start(memory, offline)
	var answered, crossed atomic.Int64
	change := func(units int64) {
		w.web.Set(priced("", "m", "USD", units))
		set, release := w.rt.Acquire()
		defer release()
		service, _ := set.Service(pricingapi.ServiceTable)
		if _, err := service.(pricingapi.OverridableTable).SyncOverrides(); err != nil {
			t.Error(err)
		}
		answered.Store(units)
	}
	change(1)
	var stop atomic.Bool
	var costs sync.Map
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			for !stop.Load() {
				least := answered.Load()
				call := w.begin(nil)
				call.record(million("a", "m"))
				runtime.Gosched()
				call.record(million("b", "m"))
				if answered.Load() != least {
					crossed.Add(1)
				}
				got := call.end()
				first, second := *got.Attempts[0].CostMicros, *got.Attempts[1].ListCostMicros
				known, _ := costs.LoadOrStore(got.PriceVersion, first)
				if first != second || first < least || known != first {
					t.Errorf("a call begun after price %d cost %d and %d; its version stands for %v", least, first, second, known)
				}
			}
		})
	}
	for units := int64(2); units <= changes; units++ {
		change(units)
		if units%20 == 0 {
			must(t, w.load(memory, offline, `"retention_days": `+fmt.Sprint(units)))
		}
		runtime.Gosched()
	}
	stop.Store(true)
	group.Wait()
	eventually(t, "the last instance leads", func() bool { return w.leader() != nil && w.leader().config.retentionDays == changes })
	if left := w.held(); left != 0 || crossed.Load() == 0 {
		t.Errorf("%d calls stay bound; %d calls crossed a change", left, crossed.Load())
	}
}

func TestASetThatCannotBeBuiltLeavesThePreviousPricesInForce(t *testing.T) {
	log, w, src := captureLog(t), newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	w.web.Set(priced("", "m", "USD", 7_000_000))
	before := w.state().PriceVersion
	w.web.Set(priced("", "m", "USD", 9_000_000), rated("a", "no-number"))
	if got := shown(w.call(nil, million("a", "m"))); got != "7000000/7000000/model_default" {
		t.Errorf("a call costs %s", got)
	}
	_, first := w.leader().SyncOverrides()
	_, second := w.leader().SyncOverrides()
	prices, _ := w.leader().CurrentPrices()
	if listed, ok := prices.ListPrice("m"); first == nil || !errors.Is(second, first) || !ok || listed.Input != 7_000_000 || w.state().PriceVersion != before {
		t.Errorf("errors %v and %v, list price %+v, version %s after %s", first, second, listed, w.state().PriceVersion, before)
	}
	s := w.overrides()
	if got := w.explain("a", "m"); got != "7000000/model_default/store list 7000000/model_default/store" || len(s.Overrides) != 2 || s.Overrides[0].Price.Input != 9_000_000 {
		t.Errorf("in force %s, saved %+v", got, s.Overrides)
	}
	src.set(func() { src.bodies["/catalog"] = listing("8") })
	w.pass(25)
	if _, err := w.leader().SyncOverrides(); !errors.Is(err, first) || w.input("a", "gpt-listed") != 8_000_000 || w.input("a", "m") != 7_000_000 {
		t.Errorf("after a new catalog: %v, listed %d, m %d", err, w.input("a", "gpt-listed"), w.input("a", "m"))
	}
	if n := strings.Count(log.String(), "saved but not in force"); n != 1 || strings.Contains(log.String(), "no-number") || strings.Contains(log.String(), "9000000") {
		t.Errorf("%d reports: %s", n, log)
	}
	w.start(memory, offline, `"models": {"m": {`+four+`}}`)
	if _, err := w.leader().SyncOverrides(); err == nil || w.input("a", "m") != 1_000_000 {
		t.Errorf("after a reload: %v, m %d", err, w.input("a", "m"))
	}
	w.web.Set(priced("", "m", "USD", 9_000_000))
	if _, err := w.leader().SyncOverrides(); err != nil || w.input("a", "m") != 9_000_000 {
		t.Errorf("after the next change: %v, m %d", err, w.input("a", "m"))
	}
}

func TestAPriceThatCannotBeConvertedHurtsNothingElse(t *testing.T) {
	log, w, src := captureLog(t), newWorld(t), newSource(t)
	most := priced("a", "*", "JPY", maxUnits)
	w.web.Set(priced("", "gpt-listed", "XAU", 5), priced("", "m", "USD", 7), priced("b", "x", "XAU", 5), rated("c", "0.5"), most)
	w.start(memory, src.ratesOnly(), noDisplay, `"exchange_rates": {"JPY": 0.5}`, `"models": {"gpt-listed": {`+four+`}}`)
	if got := []int64{w.input("z", "gpt-listed"), w.input("z", "m"), w.input("a", "m"), w.input("b", "x"), w.input("c", "claude-worked")}; !slices.Equal(got, []int64{-1, 7, -1, -1, 1_500_000}) {
		t.Errorf("prices = %v", got)
	}
	var problems []string
	for _, o := range w.overrides().Overrides {
		problems = append(problems, o.Account+"/"+o.UpstreamModel+"/"+o.Currency+"/"+o.Problem)
	}
	if got := strings.Join(problems, " "); got != "/gpt-listed/XAU/not_convertible /m/USD/ a/*/JPY/not_convertible b/x/XAU/not_convertible c///" {
		t.Errorf("problems = %s", got)
	}
	if got := w.explain("z", "gpt-listed"); got != "0// list 0//" {
		t.Errorf("the origin of no price: %s", got)
	}
	if _, err := w.leader().SyncOverrides(); err != nil || w.leader().ratesFeed.Load() != nil || !strings.Contains(log.String(), "count as unpriced\" prices=3") {
		t.Errorf("sync: %v; log = %s", err, log)
	}
}

func TestAnOverrideIsAcceptedLikeAPriceOfTheFile(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.ratesOnly(), noDisplay, `"exchange_rates": {"ZZZ": 0.5}`)
	version := w.state().PriceVersion
	tiered := priced("", "m", "ZZZ", 1)
	tiered.Price.Tiers = []pricingapi.Tier{{Above: 5, Rates: pricingapi.Rates{Output: maxUnits/2 + 1}}}
	for name, c := range map[string]struct {
		o    pricingapi.Override
		want string
	}{
		"the same currency":         {priced("", "m", "USD", maxUnits), ""},
		"an automatic currency":     {priced("a", "*", "CNY", maxUnits), ""},
		"a rate of the file":        {priced("a", "m", "ZZZ", maxUnits/2), ""},
		"over the limit converted":  {priced("a", "m", "ZZZ", maxUnits/2+1), "after conversion"},
		"a tier over the limit":     {tiered, "after conversion"},
		"no rate":                   {priced("", "m", "XAU", 1), "no exchange rate"},
		"an account rate":           {rated("a", "0.5"), ""},
		"one hour writes too large": {pricingapi.Override{UpstreamModel: "m", Currency: "USD", Price: &pricingapi.Price{Rates: pricingapi.Rates{CacheWrite1h: maxUnits + 1}}}, "after conversion"},
	} {
		err := w.leader().AcceptOverride(c.o)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if w.state().PriceVersion != version || w.leader().ratesFeed.Load() != nil || src.asked("/fx") != 0 {
		t.Errorf("a check changed the table or asked for rates %d times", src.asked("/fx"))
	}
}

func TestTheFirstForeignPriceAsksForTheRatesOnce(t *testing.T) {
	w, src, dir := newWorld(t), newSource(t), t.TempDir()
	hold := make(chan struct{})
	src.hold = hold
	w.start(`"dir": "`+dir+`"`, src.ratesOnly(), noDisplay, `"exchange_rates": {"EUR": 0.5}`)
	w.web.Set(priced("", "euro", "EUR", 1_000_000))
	if w.input("a", "euro") != 2_000_000 || w.leader().ratesFeed.Load() != nil || src.asked("/fx") != 0 {
		t.Fatal("a currency with a written rate asks for the automatic rates")
	}
	yuan := priced("", "yuan", "CNY", 6_500_000)
	w.web.Set(yuan)
	_, err := w.leader().SyncOverrides()
	eventually(t, "the rates are asked for", func() bool { return src.asked("/fx") == 1 })
	if got := w.input("a", "yuan"); err != nil || got != 928_571 {
		t.Errorf("before the answer: %v, %d", err, got)
	}
	feed := w.leader().ratesFeed.Load()
	close(hold)
	eventually(t, "the live rate is in use", func() bool { return w.input("a", "yuan") == 1_000_000 })
	s := w.state()
	if len(s.ConversionRates) != 1 || s.ConversionRates[0].Source != pricingapi.RateLive {
		t.Errorf("rates = %+v", s.ConversionRates)
	}
	eventually(t, "the rates are cached", func() bool { _, err := os.Stat(filepath.Join(dir, "fxrate.json")); return err == nil })
	w.web.Set()
	cleared := w.state()
	w.web.Set(yuan)
	if got := w.input("a", "yuan"); got != 1_000_000 || len(cleared.ConversionRates) != 0 || w.leader().ratesFeed.Load() != feed || feed.refs != 1 || src.asked("/fx") != 1 {
		t.Errorf("set again: %d, %d users of the feed, %d requests", got, feed.refs, src.asked("/fx"))
	}
	off, asked := newWorld(t), src.asked("/fx")
	off.start(memory, `"catalog_sync": false, "fx_sync": false, "fx_url": "`+src.URL+`/fx"`, noDisplay)
	off.web.Set(yuan)
	if got := off.input("a", "yuan"); got != 928_571 || off.leader().ratesFeed.Load() != nil || src.asked("/fx") != asked {
		t.Errorf("with fx_sync off: %d, %d requests", got, src.asked("/fx")-asked)
	}
}

func TestOnlyTheInstanceInChargeAsksForTheRates(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.ratesOnly(), noDisplay)
	gone := w.leader()
	w.start(memory, src.ratesOnly(), noDisplay, `"retention_days": 1`)
	left := func(p *instance) func() bool {
		return func() bool {
			w.env.domains.mu.Lock()
			defer w.env.domains.mu.Unlock()
			return p.left
		}
	}
	eventually(t, "the first instance left", left(gone))
	serving, old := w.begin(nil), w.leader()
	w.start(memory, src.ratesOnly(), noDisplay, `"retention_days": 2`)
	w.web.Set(priced("", "yuan", "CNY", 6_500_000))
	for _, p := range []*instance{gone, old} {
		if version, err := p.SyncOverrides(); err != nil || p.current().table.resolve("a", "yuan").price.Input != 928_571 {
			t.Errorf("a former instance: %s, %v", version, err)
		}
	}
	if joined := old.ratesFeed.Load(); gone.ratesFeed.Load() != nil || joined == nil || !joined.triedAt().IsZero() || joined.set.holder != nil {
		t.Errorf("former instances use the feeds %v and %v", gone.ratesFeed.Load(), joined)
	}
	if _, err := w.leader().SyncOverrides(); err != nil {
		t.Error(err)
	}
	eventually(t, "the live rate is in use", func() bool { return w.input("a", "yuan") == 1_000_000 })
	feed := w.leader().ratesFeed.Load()
	shared := feed == old.ratesFeed.Load() && feed.refs == 2
	serving.end()
	eventually(t, "the last call's instance left", left(old))
	if !shared || feed.refs != 1 || src.asked("/fx") != 1 {
		t.Errorf("shared %v, then %d users, %d requests", shared, feed.refs, src.asked("/fx"))
	}
}

func TestTheFirstForeignPriceMeetsEveryStepOfAnInstance(t *testing.T) {
	for round := range 30 {
		w, src := newWorld(t), newSource(t)
		config := []string{`"dir": "` + t.TempDir() + `"`, src.ratesOnly(), noDisplay}
		must(t, w.load(config...))
		var group sync.WaitGroup
		group.Go(func() {
			for range round % 7 {
				runtime.Gosched()
			}
			w.web.Set(priced("", "yuan", "CNY", 6_500_000))
			w.state()
		})
		group.Go(func() {
			for days := range 2 + round%3 {
				if err := w.load(append(slices.Clone(config), fmt.Sprintf(`"retention_days": %d`, days+1))...); err != nil {
					t.Error(err)
				}
			}
		})
		for range 4 {
			group.Go(func() {
				for range 10 {
					w.call(nil, million("a", "yuan"), million("a", "gpt-listed"))
				}
			})
		}
		group.Wait()
		eventually(t, "the live rate is in use", func() bool { return w.input("a", "yuan") == 1_000_000 })
		eventually(t, "one instance is left", func() bool {
			r := w.env.domains
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(r.domains) != 1 || len(r.leaders) != 1 {
				return false
			}
			p := r.leaders[w.relay.Writer()]
			f := p.ratesFeed.Load()
			p.domain.rates.mu.Lock()
			defer p.domain.rates.mu.Unlock()
			return p.domain.refs == 1 && f != nil && f.refs == 1 && len(p.domain.rates.feeds) == 1 && p.domain.rates.holder == f
		})
		w.stop()
		asked := src.asked("/fx")
		w.web.Set(priced("", "yuan", "CNY", 1))
		if p := w.leader(); p != nil || src.asked("/fx") != asked || asked == 0 || asked > 5 {
			t.Errorf("round %d: %d requests, then %d", round, asked, src.asked("/fx"))
		}
	}
}

func bound(t testing.TB, overrides int) (*instance, *pricingtest.Overrides) {
	t.Helper()
	builtin, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseConfig(json.RawMessage(pricingtest.Config()), builtin.Rates)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]pricingapi.Override, overrides)
	for i := range entries {
		entries[i] = priced(fmt.Sprintf("account-%d", i%50), fmt.Sprintf("vendor/model-%d", i), "CNY", int64(i+1))
	}
	source := pricingtest.NewOverrides(entries...)
	p := newInstance(newEnvironment(), c, nil, source, builtin)
	if err := p.open(); err != nil {
		t.Fatal(err)
	}
	return p, source
}

func TestReserveAllocatesNothing(t *testing.T) {
	p, source := bound(t, 500)
	call := &contract.Call{ID: "one"}
	reserve := func() {
		if p.Reserve(t.Context(), call) != nil {
			t.Error("Reserve failed")
		}
	}
	first := p.current().table.version
	if n := testing.AllocsPerRun(1000, reserve); n != 0 {
		t.Errorf("Reserve allocates %v times", n)
	}
	source.Set()
	reserve()
	if n := testing.AllocsPerRun(1000, reserve); n != 0 || p.bound["one"].version == first {
		t.Errorf("after a change Reserve allocates %v times and binds version %s", n, p.bound["one"].version)
	}
}

func BenchmarkReserve(b *testing.B) {
	p, _ := bound(b, 500)
	call := &contract.Call{ID: "one"}
	b.ReportAllocs()
	for b.Loop() {
		_ = p.Reserve(b.Context(), call)
	}
}

func BenchmarkRebuild(b *testing.B) {
	for _, n := range []int{0, 50, 500, 1000} {
		p, _ := bound(b, n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := p.rebuild(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
