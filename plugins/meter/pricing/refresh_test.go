package pricing

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func TestTheCatalogIsAskedAtStartAfterADayAndHourlyAfterAFailure(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	s := w.state()
	if got := w.input("a", "gpt-listed"); got != 4_000_000 || s.Catalog.Source != pricingapi.CatalogLive || s.Catalog.Stale || !s.Catalog.FetchedAt.Equal(epoch) {
		t.Errorf("after the start: input %d, %+v", got, s.Catalog)
	}
	if src.header.Get("User-Agent") != "godwit" || src.header.Get("Authorization") != "" || src.header.Get("Cookie") != "" {
		t.Errorf("request header = %v", src.header)
	}
	src.set(func() { src.bodies["/catalog"] = listing("4.5") })
	w.pass(24)
	if n := src.asked("/catalog"); n != 1 {
		t.Errorf("%d requests within a day", n)
	}
	w.pass(1)
	if n, got := src.asked("/catalog"), w.input("a", "gpt-listed"); n != 2 || got != 4_500_000 {
		t.Errorf("after a day: %d requests, input %d", n, got)
	}
	src.set(func() { src.status = http.StatusBadGateway })
	w.pass(27)
	failed := w.state().Catalog
	if n, got := src.asked("/catalog"), w.input("a", "gpt-listed"); n != 5 || got != 4_500_000 || !failed.ErrorAt.Equal(w.clock.Now()) || failed.Stale {
		t.Errorf("after three failures: %d requests, input %d, %+v", n, got, failed)
	}
	w.pass(22)
	if s := w.state().Catalog; !s.Stale || s.Source != pricingapi.CatalogLive {
		t.Errorf("after 49 hours without an answer: %+v", s)
	}
}

func TestAMissingPriceAsksAgainOnlyAfterSixHours(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	missing := func(after int) int {
		w.pass(after)
		for range 3 {
			w.call(nil, million("a", "never-heard-of"))
		}
		eventually(t, "the feeds are idle", w.idle)
		return src.asked("/catalog")
	}
	if first, early, due := missing(0), missing(5), missing(1); first != 1 || early != 1 || due != 2 {
		t.Errorf("requests = %d, %d, %d", first, early, due)
	}
	src.set(func() { src.status = http.StatusNotFound })
	if failed, early := missing(6), missing(5); failed != 3 || early != 3 {
		t.Errorf("requests around a failure = %d, %d", failed, early)
	}
}

func TestExchangeRatesAreAskedAfterTwelveHoursAndByReaders(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.ratesOnly())
	w.pass(12)
	if n := src.asked("/fx"); n != 1 {
		t.Errorf("%d requests within 12 hours", n)
	}
	src.set(func() { src.status = http.StatusTooManyRequests })
	read := func(after time.Duration) int {
		w.clock.advance(after)
		for range 3 {
			w.state()
		}
		eventually(t, "the feeds are idle", w.idle)
		return src.asked("/fx")
	}
	if due, early, again := read(time.Minute), read(9*time.Minute), read(time.Minute); due != 2 || early != 2 || again != 3 {
		t.Errorf("requests by readers = %d, %d, %d", due, early, again)
	}
	if s := w.state(); s.Display.Rate != "6.5" || s.Display.RateStale || s.RateErrorAt.IsZero() {
		t.Errorf("state = %+v", s)
	}
}

func TestOnlyOneRequestRunsAndCallsDoNotWaitForIt(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	hold := make(chan struct{})
	src.hold = hold
	must(t, w.load(memory, src.catalogOnly()))
	eventually(t, "the first request arrives", func() bool { return src.asked("/catalog") == 1 })
	for range 20 {
		if got := shown(w.call(nil, million("a", "never-heard-of"), million("a", "gpt-listed"))); got != "null/null/ 2000000/2000000/catalog" {
			t.Fatalf("a call during the request costs %s", got)
		}
		w.clock.advance(time.Hour)
	}
	close(hold)
	eventually(t, "the answer is used", func() bool { return w.input("a", "gpt-listed") == 4_000_000 })
	if n := src.asked("/catalog"); n != 1 {
		t.Errorf("%d requests at the same time", n)
	}
}

func TestBadAnswersKeepTheDataInUse(t *testing.T) {
	good, rates := listing("4"), exchange(6, liveDay)
	with := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(rates) }
	for name, c := range map[string]struct {
		catalog, rates string
		change         func(*world, *source)
	}{
		"status":                  {good, rates, func(_ *world, s *source) { s.status = http.StatusPartialContent }},
		"too large":               {good, rates, func(w *world, _ *source) { w.env.catalog.limit, w.env.rates.limit = 10, 10 }},
		"timeout":                 {good, rates, func(w *world, _ *source) { w.env.catalog.timeout, w.env.rates.timeout = 0, 0 }},
		"torn":                    {good[:80], strings.TrimSuffix(rates, "</gesmes:Envelope>"), nil},
		"nothing in it":           {`{}`, ``, nil},
		"the former format":       {`[]`, `{"result": "success", "base_code": "USD", "time_last_update_unix": 1930000000, "rates": {"CNY": 6}}`, nil},
		"no date":                 {`null`, with("time=", "day="), nil},
		"not a date":              {`1`, with(liveDay, "2031-02-29"), nil},
		"two days":                {``, with("</Cube></Cube>", "</Cube><Cube time='2031-02-27'/></Cube>"), nil},
		"no dollar":               {`""`, with("USD", "USX"), nil},
		"a rate is missing":       {`{}`, with("SGD", "SGX"), nil},
		"a rate is there twice":   {`{}`, with("ZZZ", "SGD"), nil},
		"a rate is zero":          {`{}`, exchange(0, liveDay), nil},
		"a negative rate":         {`{}`, with("'12'", "'-12'"), nil},
		"a rate with an exponent": {`{}`, with("'12'", "'1.2e1'"), nil},
		"a rate below the range":  {`{}`, with("'12'", "'0.0000009'"), nil},
		"a rate above the range":  {`{}`, with("'12'", "'1000000.1'"), nil},
		"too small converted":     {`{}`, with("'12'", "'0.0000019'", "'2'", "'4'"), nil},
		"too large converted":     {`{}`, with("'12'", "'600000'", "'2'", "'0.5'"), nil},
	} {
		w, src := newWorld(t), newSource(t)
		src.bodies["/catalog"], src.bodies["/fx"] = c.catalog, c.rates
		if c.change != nil {
			c.change(w, src)
		}
		w.start(memory, `"catalog_url": "`+src.URL+`/catalog", "fx_url": "`+src.URL+`/fx"`)
		s := w.state()
		if w.input("a", "gpt-listed") != 2_000_000 || s.Display.Rate != "7" || s.Catalog.ErrorAt.IsZero() || s.RateErrorAt.IsZero() {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestReferenceRatesAreConvertedExactlyAndAlikeOnEveryPath(t *testing.T) {
	for _, c := range []struct{ dollar, yuan, yen, wantEuro, wantYuan, wantYen string }{
		{"1.0662", "7.1143", "173.57", "0.93791", "6.672576", "162.793097"},
		{"2", "13.000001", "0.000001", "0.5", "6.500001", "0.000001"},
		{"1000000", "1000000", "1000000", "0.000001", "1", "1"},
	} {
		raw := []byte(strings.NewReplacer("'2'", "'"+c.dollar+"'", "'14'", "'"+c.yuan+"'", "'300'", "'"+c.yen+"'").Replace(exchange(7, "2026-12-29")))
		online, err := ParseReferenceRates(raw)
		must(t, err)
		got := [3]string{formatUnits(online.PerUSD["EUR"], unitPlaces), formatUnits(online.PerUSD["CNY"], unitPlaces), formatUnits(online.PerUSD["JPY"], unitPlaces)}
		if got != [3]string{c.wantEuro, c.wantYuan, c.wantYen} || !online.Date.Equal(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("a dollar at %s = %v on %v", c.dollar, got, online.Date)
		}
		written, err := json.Marshal(online)
		must(t, err)
		cached, err := parseStoredRates(written)
		must(t, err)
		file, err := BuildSnapshot(shippedCatalog, Response{URL: "https://rates.example", FetchedAt: builtinAt, Body: raw})
		must(t, err)
		shipped, err := ParseSnapshot(file)
		must(t, err)
		if !reflect.DeepEqual(cached, online) || !reflect.DeepEqual(shipped.Rates, online) || len(online.PerUSD) != 11 {
			t.Errorf("online %v, cached %v, shipped %v", online, cached, shipped.Rates)
		}
	}
}

func TestRatesOfAFridayAreNotStaleOnSunday(t *testing.T) {
	w, src, friday := newWorld(t), newSource(t), "2031-03-07"
	w.clock.now, src.bodies["/fx"] = day(t, friday).Add(36*time.Hour), exchange(6.5, friday)
	w.start(memory, src.ratesOnly())
	src.set(func() { src.status = http.StatusBadGateway })
	w.pass(24)
	sunday := w.state().Display
	w.pass(1)
	if w.clock.Now().Weekday() != time.Sunday || sunday.RateStale || !sunday.RateAt.Equal(day(t, friday)) || !w.state().Display.RateStale {
		t.Errorf("on Sunday %+v, an hour later %+v", sunday, w.state().Display)
	}
}

func TestAReloadKeepsTheDataOfAnAddressAndDropsItWithTheAddress(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	old, replaced := w.begin(nil), w.leader()
	defer old.end()
	w.start(memory, src.catalogOnly(), `"accounts": {"a": {"price_rate": 2}}`)
	if n, got := src.asked("/catalog"), w.input("a", "gpt-listed"); n != 1 || got != 8_000_000 {
		t.Errorf("after a reload: %d requests, input %d", n, got)
	}
	w.pass(25)
	old.record(million("a", "never-heard-of"))
	if n := src.asked("/catalog"); n != 2 {
		t.Errorf("two live instances sent %d requests", n)
	}
	hold := make(chan struct{})
	src.set(func() { src.hold = hold })
	must(t, w.load(memory, `"fx_sync": false, "catalog_url": "`+src.URL+`/other"`))
	eventually(t, "the new address is asked at once", func() bool { return src.asked("/other") == 1 })
	if got := w.input("a", "gpt-listed"); got != 2_000_000 {
		t.Errorf("the new address starts with input %d", got)
	}
	close(hold)
	eventually(t, "the new address is used", func() bool { return w.input("a", "gpt-listed") == 5_000_000 })
	w.pass(25)
	old.record(million("a", "never-heard-of"))
	if at := replaced.catalogFeed.triedAt(); at.After(w.clock.Now().Add(-25*time.Hour)) || w.env.domains.lead(replaced) {
		t.Errorf("a replaced instance goes on refreshing: %v", at)
	}
}

func TestALateAnswerOfTheOldAddressIsNotCached(t *testing.T) {
	w, src, dir := newWorld(t), newSource(t), t.TempDir()
	hold := make(chan struct{})
	src.hold = hold
	must(t, w.load(`"dir": "`+dir+`"`, src.catalogOnly()))
	old := w.begin(nil)
	defer old.end()
	eventually(t, "the old address is asked", func() bool { return src.asked("/catalog") == 1 })
	src.set(func() { src.hold = nil })
	late := w.leader().catalogFeed
	w.start(`"dir": "`+dir+`"`, `"fx_sync": false, "catalog_url": "`+src.URL+`/other"`)
	close(hold)
	eventually(t, "the late answer arrives", func() bool { return late.current() != nil && settled(late, w.clock.Now()) })
	if raw, err := fs.ReadFile(os.DirFS(dir), "models.json"); err != nil || !strings.Contains(string(raw), "/other") {
		t.Errorf("cache = %s, %v", raw, err)
	}
}

func TestCachesSurviveARestartAndBadOnesAreNotUsed(t *testing.T) {
	src, dir := newSource(t), t.TempDir()
	config := `"dir": "` + dir + `", "catalog_url": "` + src.URL + `/catalog", "fx_url": "` + src.URL + `/fx"`
	first := newWorld(t)
	first.start(config)
	first.stop()
	src.set(func() { src.status = http.StatusBadGateway })
	good := map[string]string{}
	for _, name := range []string{"models.json", "fxrate.json"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v, %v", name, info, err)
		}
		raw, _ := fs.ReadFile(os.DirFS(dir), name)
		good[name] = string(raw)
	}
	if strings.Contains(good["fxrate.json"], "ZZZ") {
		t.Error("the cache keeps a currency outside the list")
	}
	hour := epoch.UTC().Format(time.RFC3339)
	for name, c := range map[string]struct {
		change func(string) string
		config string
		used   bool
	}{
		"as written":      {func(s string) string { return s }, config, true},
		"sync off":        {func(s string) string { return s }, `"dir": "` + dir + `", ` + offline, false},
		"another address": {func(s string) string { return strings.Replace(s, src.URL, "http://127.0.0.1:1", 1) }, config, false},
		"another version": {func(s string) string { return strings.Replace(s, `"version":1`, `"version":2`, 1) }, config, false},
		"future": {func(s string) string {
			return strings.Replace(s, hour, epoch.Add(time.Second).UTC().Format(time.RFC3339), 1)
		}, config, false},
		"older":   {func(s string) string { return strings.Replace(s, hour, "2030-12-31T00:00:00Z", 1) }, config, false},
		"torn":    {func(s string) string { return s[:len(s)/2] }, config, false},
		"no data": {func(s string) string { return s[:strings.Index(s, `"data":`)] + `"data":{}}` }, config, false},
	} {
		log := captureLog(t)
		for file, text := range good {
			must(t, os.WriteFile(filepath.Join(dir, file), []byte(c.change(text)), 0o600))
		}
		w := newWorld(t)
		must(t, w.load(c.config))
		s, input := w.state(), w.input("a", "gpt-listed")
		eventually(t, "the tasks run", func() bool { p := w.leader(); return p != nil && p.leading.Load() })
		w.call(nil, million("a", "never-heard-of"))
		if c.used && !w.leader().catalogFeed.triedAt().IsZero() {
			t.Errorf("%s: a missing price asked for newer data at once", name)
		}
		w.stop()
		if live := input == 4_000_000 && s.Catalog.Source == pricingapi.CatalogLive && s.Display.Rate == "6.5"; live != c.used || !live && (input != 2_000_000 || s.Display.Rate != "7") {
			t.Errorf("%s: input %d, %+v", name, input, s)
		}
		quiet := c.used || name == "sync off" || name == "older"
		if warned := strings.Count(log.String(), "is not used"); warned != map[bool]int{true: 0, false: 2}[quiet] {
			t.Errorf("%s: %d warnings in %s", name, warned, log)
		}
	}
}

func TestMemoryOnlyWritesNoFileAndWarns(t *testing.T) {
	log := captureLog(t)
	t.Chdir(t.TempDir())
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	w.call(nil, million("a", "gpt-listed"))
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 || !strings.Contains(log.String(), "memory_only") {
		t.Errorf("files = %v, %v; log = %s", files, err, log)
	}
}

func TestTheSixFieldsOfTheDisplayRate(t *testing.T) {
	src := newSource(t)
	live := `"catalog_sync": false, "fx_url": "` + src.URL + `/fx"`
	builtin, updated := day(t, builtinDay), day(t, liveDay)
	for name, c := range map[string]struct {
		config string
		hours  int
		want   pricingapi.Display
	}{
		"builtin":            {offline, 0, pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "7", RateSource: "builtin", RateAt: builtin, RateStale: true}},
		"live":               {live, 0, pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "6.5", RateSource: "live", RateAt: updated}},
		"live for a day":     {live, 24, pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "6.5", RateSource: "live", RateAt: updated}},
		"live for longer":    {live, 25, pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "6.5", RateSource: "live", RateAt: updated, RateStale: true}},
		"written":            {offline + `, "exchange_rates": {"CNY": 6.123456}`, 0, pricingapi.Display{Currency: "USD", DisplayCurrency: "CNY", Rate: "6.123456", RateSource: "config"}},
		"off":                {live + `, "display_currency": ""`, 0, pricingapi.Display{Currency: "USD"}},
		"same currency":      {offline + `, "currency": "CNY"`, 0, pricingapi.Display{Currency: "CNY"}},
		"to USD":             {offline + `, "currency": "CNY", "display_currency": "USD"`, 0, pricingapi.Display{Currency: "CNY", DisplayCurrency: "USD", Rate: "0.142857142857", RateSource: "builtin", RateAt: builtin, RateStale: true}},
		"written, off list":  {offline + `, "display_currency": "TWD", "exchange_rates": {"TWD": 32.5}`, 0, pricingapi.Display{Currency: "USD", DisplayCurrency: "TWD", Rate: "32.5", RateSource: "config"}},
		"written and live":   {live + `, "currency": "EUR", "exchange_rates": {"EUR": 0.8}`, 0, pricingapi.Display{Currency: "EUR", DisplayCurrency: "CNY", Rate: "8.125", RateSource: "live", RateAt: updated}},
		"both from built-in": {offline + `, "currency": "EUR"`, 0, pricingapi.Display{Currency: "EUR", DisplayCurrency: "CNY", Rate: "14", RateSource: "builtin", RateAt: builtin, RateStale: true}},
		"both written":       {live + `, "currency": "EUR", "exchange_rates": {"EUR": 3, "CNY": 1}`, 0, pricingapi.Display{Currency: "EUR", DisplayCurrency: "CNY", Rate: "0.333333333333", RateSource: "config"}},
	} {
		w := newWorld(t)
		src.set(func() { src.status = http.StatusOK })
		before := src.asked("/fx")
		w.start(memory, c.config)
		src.set(func() { src.status = http.StatusBadGateway })
		if asks := c.want.RateSource == "live"; asks != (src.asked("/fx") == before+1) {
			t.Errorf("%s: %d requests", name, src.asked("/fx")-before)
		}
		w.pass(c.hours)
		if got := w.state().Display; got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestOnlyRatesOfPricesChangeThePriceVersion(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.ratesOnly())
	before, table := w.state(), w.leader().view.Load().table
	src.set(func() { src.bodies["/fx"] = exchange(5, liveDay) })
	w.pass(13)
	after := w.state()
	if w.leader().view.Load().table != table || after.Display.Rate != "5" || after.PriceVersion != before.PriceVersion || len(after.ConversionRates) != 0 {
		t.Errorf("a display rate gave %+v after %s", after, before.PriceVersion)
	}
	w.start(memory, src.ratesOnly(), noDisplay, `"exchange_rates": {"EUR": 0.8}`, `"models": {"yuan": {"currency": "CNY", `+four+`}, "euro": {"currency": "EUR", `+four+`}}`)
	used := w.state()
	rates, _ := json.Marshal(used.ConversionRates)
	if want := `[{"Currency":"CNY","Rate":"5","Source":"live","At":"2031-02-28T00:00:00Z"},{"Currency":"EUR","Rate":"0.8","Source":"config","At":"0001-01-01T00:00:00Z"}]`; string(rates) != want {
		t.Errorf("rates = %s, want %s", rates, want)
	}
	src.set(func() { src.bodies["/fx"] = exchange(8, liveDay) })
	w.pass(13)
	if s := w.state(); w.input("a", "yuan") != 125_000 || w.input("a", "euro") != 1_250_000 || s.PriceVersion == used.PriceVersion {
		t.Errorf("yuan %d, euro %d, version %s after %s", w.input("a", "yuan"), w.input("a", "euro"), s.PriceVersion, used.PriceVersion)
	}
}
