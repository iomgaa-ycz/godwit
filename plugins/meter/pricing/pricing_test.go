package pricing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const (
	memory    = `"memory_only": true`
	offline   = `"catalog_sync": false, "fx_sync": false`
	noDisplay = `"display_currency": ""`

	builtinDay = "2031-01-01"
	liveDay    = "2031-02-28"
)

var (
	epoch     = time.Date(2031, 3, 5, 12, 0, 0, 0, time.Local)
	builtinAt = time.Date(2031, 3, 4, 12, 0, 0, 0, time.UTC)

	shippedCatalog = Response{URL: "https://prices.example", FetchedAt: builtinAt, Body: []byte(listing("2"))}
	shippedRates   = Response{URL: "https://rates.example", FetchedAt: builtinAt, Body: []byte(exchange(7, builtinDay))}
)

func listing(input string) string {
	return `{"anthropic": {"models": {"claude-worked": {"cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}}}},
		"openai": {"models": {"gpt-listed": {"cost": {"input": ` + input + `, "output": 10}}}}}`
}

func exchange(cny float64, day string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
<gesmes:subject>Reference rates</gesmes:subject><Cube><Cube time='%s'><Cube currency='USD' rate='2'/><Cube currency='AUD' rate='3'/>
<Cube currency='CAD' rate='2.8'/><Cube currency='CHF' rate='1.8'/><Cube currency='CNY' rate='%v'/><Cube currency='GBP' rate='1.6'/>
<Cube currency='HKD' rate='15.6'/><Cube currency='INR' rate='180'/><Cube currency='JPY' rate='300'/><Cube currency='KRW' rate='2800'/>
<Cube currency='SGD' rate='2.6'/><Cube currency='ZZZ' rate='10'/></Cube></Cube></gesmes:Envelope>`, day, 2*cny)
}

func day(t *testing.T, date string) time.Time {
	t.Helper()
	out, err := time.Parse(time.DateOnly, date)
	must(t, err)
	return out
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long: %s", what)
		}
	}
}

type clock struct {
	calls atomic.Int64

	mu     sync.Mutex
	now    time.Time
	timers map[chan time.Time]time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	fire := make(chan time.Time, 1)
	c.timers[fire] = c.now.Add(d)
	c.calls.Add(1)
	return fire
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for fire, at := range c.timers {
		if !at.After(c.now) {
			fire <- c.now
			delete(c.timers, fire)
		}
	}
}

type source struct {
	*httptest.Server

	mu     sync.Mutex
	status int
	bodies map[string]string
	hits   map[string]int
	hold   chan struct{}
	header http.Header
}

func newSource(t *testing.T) *source {
	s := &source{status: http.StatusOK, hits: map[string]int{}, bodies: map[string]string{
		"/catalog": listing("4"), "/other": listing("5"), "/fx": exchange(6.5, liveDay),
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		status, body, hold := s.status, s.bodies[r.URL.Path], s.hold
		s.header = r.Header.Clone()
		s.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *source) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *source) asked(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func (s *source) catalogOnly() string {
	return `"fx_sync": false, "catalog_url": "` + s.URL + `/catalog"`
}

func (s *source) ratesOnly() string { return `"catalog_sync": false, "fx_url": "` + s.URL + `/fx"` }

type world struct {
	t     *testing.T
	env   *environment
	clock *clock
	relay *pricingapi.Relay
	web   *pricingtest.Overrides
	guard *hook.Guard
	rt    *pluginrt.Runtime
	ids   hook.CallIDs
}

func newWorld(t *testing.T) *world {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	w := &world{t: t, env: newEnvironment(), clock: &clock{now: epoch, timers: map[chan time.Time]time.Time{}}, relay: pricingtest.Relay(), web: pricingtest.NewOverrides(), guard: hook.NewGuard(log)}
	w.env.now, w.env.after = w.clock.Now, w.clock.After
	w.env.client.Transport = &http.Transport{DisableKeepAlives: true, Proxy: func(r *http.Request) (*url.URL, error) {
		if r.URL.Hostname() != "127.0.0.1" {
			t.Errorf("a test asked %s", r.URL.Host)
			return nil, http.ErrAbortHandler
		}
		return nil, nil
	}}
	w.env.builtin = func() (Snapshot, error) {
		raw, err := BuildSnapshot(shippedCatalog, shippedRates)
		if err != nil {
			return Snapshot{}, err
		}
		return ParseSnapshot(raw)
	}
	host := pluginrt.Host{Reads: []string{pricingapi.ServiceTable}, Provides: map[string]any{pricingapi.ServiceCostsWriter: w.relay.Writer(), pricingapi.ServiceOverrides: w.web}}
	var err error
	w.rt, err = pluginrt.NewWithHost([]contract.Manifest{w.env.manifest()}, w.guard, log, host)
	must(t, err)
	t.Cleanup(w.stop)
	return w
}

func (w *world) stop() { must(w.t, w.rt.Stop(context.Background())) }

func (w *world) load(parts ...string) error {
	entries := []pluginrt.Entry{{ID: ID, Config: json.RawMessage("{" + strings.Join(parts, ", ") + "}")}}
	next, err := w.rt.Prepare(entries)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	if err := next.CheckActive(entries); err != nil {
		must(w.t, next.Discard())
		return fmt.Errorf("check: %w", err)
	}
	if err := next.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (w *world) step(act func()) {
	w.t.Helper()
	before := w.clock.calls.Load()
	act()
	eventually(w.t, "the background tasks set their timers", func() bool { return w.clock.calls.Load() > before })
	eventually(w.t, "the background tasks are idle", w.idle)
}

func (w *world) start(parts ...string) {
	w.t.Helper()
	w.step(func() { must(w.t, w.load(parts...)) })
}

func (w *world) pass(hours int) {
	w.t.Helper()
	for range hours {
		w.step(func() { w.clock.advance(time.Hour) })
	}
}

func (w *world) idle() bool {
	r := w.env.domains
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.leaders {
		v := p.view.Load()
		if !settled(p.catalogFeed, v.catalog.fetchedAt) || !settled(p.ratesFeed.Load(), v.rates.fetchedAt) {
			return false
		}
	}
	return len(r.leaders) > 0
}

func settled[T json.Marshaler](f *feed[T], used time.Time) bool {
	if f == nil {
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.flight == nil && (f.latest == nil && f.failed || f.latest != nil && f.latest.at.Equal(used))
}

func (f *feed[T]) triedAt() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attemptAt
}

func (w *world) leader() *instance {
	w.env.domains.mu.Lock()
	defer w.env.domains.mu.Unlock()
	return w.env.domains.leaders[w.relay.Writer()]
}

func (w *world) state() pricingapi.State {
	w.t.Helper()
	set, release := w.rt.Acquire()
	defer release()
	service, _ := set.Service(pricingapi.ServiceTable)
	table, ok := service.(pricingapi.Table)
	if !ok {
		w.t.Fatalf("the price table is %T", service)
	}
	return table.State(w.clock.Now())
}

func (w *world) input(account, model string) int64 {
	p, _, ok := w.state().Prices.Price(account, model)
	if !ok {
		return -1
	}
	return p.Input
}

type use struct {
	account, model string
	usage          contract.Usage
}

func tokens(input, output, cacheRead, cacheWrite, cacheWrite1h float64) contract.Usage {
	out := contract.Usage{}
	for name, v := range map[string]float64{
		measureInput: input, measureOutput: output, measureCacheRead: cacheRead, measureCacheWrite: cacheWrite, measureCacheWrite1h: cacheWrite1h,
	} {
		out[name] = contract.Quantity{Value: v, Source: contract.SourceMeasured}
	}
	return out
}

func million(account, model string) use {
	return use{account: account, model: model, usage: tokens(1_000_000, 0, 0, 0, 0)}
}

type running struct {
	w       *world
	call    *contract.Call
	session *hook.MeterSession
	scope   *hook.CallScope
	meters  []hook.Part[contract.Meter]
	release func()
	seq     int
}

func (w *world) begin(change func(*contract.Call)) *running {
	set, release := w.rt.Acquire()
	call := &contract.Call{ID: w.ids.Next(epoch), Model: "asked"}
	if change != nil {
		change(call)
	}
	r := &running{w: w, call: call, scope: hook.NewCallScope(w.t.Context(), time.Time{}), meters: set.Meter(), release: release}
	r.session = w.guard.NewMeterSession(r.scope, r.meters, call)
	if v := r.session.Reserve(); v.Kind != hook.VerdictOK {
		w.t.Errorf("Reserve = %+v", v)
	}
	return r
}

func (r *running) record(u use) {
	r.seq++
	try := &contract.Attempt{CallID: r.call.ID, Seq: r.seq, Target: contract.Target{AccountID: u.account, Adapter: "fake", Model: u.model}}
	r.session.Record(try, u.usage)
}

func (r *running) end() pricingapi.CallCost {
	r.session.End(contract.OutcomeSuccess)
	r.release()
	cost, _ := r.w.relay.Lookup(r.call.ID)
	return cost
}

func (w *world) call(change func(*contract.Call), uses ...use) pricingapi.CallCost {
	r := w.begin(change)
	for _, u := range uses {
		r.record(u)
	}
	return r.end()
}

func shown(c pricingapi.CallCost) string {
	money := func(v *int64) string {
		if v == nil {
			return "null"
		}
		return fmt.Sprint(*v)
	}
	var out []string
	for _, a := range c.Attempts {
		out = append(out, money(a.CostMicros)+"/"+money(a.ListCostMicros)+"/"+a.PriceSource)
	}
	return strings.Join(out, " ")
}

type logged struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.Write(p)
	return len(p), nil
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func captureLog(t *testing.T) *logged {
	before, out := slog.Default(), &logged{}
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return out
}

func TestTheShippedPluginIsRegisteredWithItsServicesAndReadsItsSnapshot(t *testing.T) {
	log, entries := slog.New(slog.DiscardHandler), []pluginrt.Entry{{ID: ID, Config: pricingtest.Config()}}
	wrongOverrides := pricingtest.Services()
	wrongOverrides[pricingapi.ServiceOverrides] = 1
	for name, services := range map[string]map[string]any{
		"nothing": nil, "another type": {pricingapi.ServiceCostsWriter: 1}, "the writer": pricingtest.Services(),
		"only the writer": {pricingapi.ServiceCostsWriter: pricingtest.Relay().Writer()}, "overrides of another type": wrongOverrides,
	} {
		rt, err := pluginrt.NewWithHost(contract.Registered(), hook.NewGuard(log), log, pluginrt.Host{Reads: []string{pricingapi.ServiceTable}, Provides: services})
		must(t, err)
		err = errors.Join(rt.Reconcile(entries), rt.CheckActive(entries))
		if active := name == "the writer"; active != (err == nil) {
			t.Errorf("host service %s: %v", name, err)
		}
		must(t, rt.Stop(context.Background()))
	}
	if s, err := Builtin(); err != nil || len(s.Catalog.Entries) == 0 || len(s.Rates.PerUSD) != len(automaticCurrencies) {
		t.Errorf("shipped snapshot = %+v, %v", s, err)
	}
}

func TestCurrentPricesReadTheTableWithoutRefreshingTheRates(t *testing.T) {
	src, w := newSource(t), newWorld(t)
	w.start(memory, src.ratesOnly(), `"currency": "EUR"`, `"accounts": {"cheap": {"price_rate": 0.5}, "only": {"models": {"rumor": {`+four+`}}}}`)
	p := w.leader()
	tried := p.ratesFeed.Load().triedAt()
	w.clock.mu.Lock()
	w.clock.now = w.clock.now.Add(72 * time.Hour)
	w.clock.mu.Unlock()
	prices, currency := p.CurrentPrices()
	if !p.ratesFeed.Load().triedAt().Equal(tried) {
		t.Error("reading the current prices asked for the exchange rates again")
	}
	listed, ok := prices.ListPrice("gpt-listed")
	if currency != "EUR" || !ok || listed.Input != w.input("other", "gpt-listed") || listed.Input == w.input("cheap", "gpt-listed") {
		t.Errorf("list price = %+v, %v in %q", listed, ok, currency)
	}
	if got, ok := prices.ListPrice("rumor"); ok {
		t.Errorf("a price of one account is a list price: %+v", got)
	}
}

func TestTheSnapshotFileIsReproducibleAndChecked(t *testing.T) {
	first, err := BuildSnapshot(shippedCatalog, shippedRates)
	must(t, err)
	if second, err := BuildSnapshot(shippedCatalog, shippedRates); err != nil || !bytes.Equal(first, second) {
		t.Errorf("the same input gave another file, %v", err)
	}
	if strings.Contains(string(first), "ZZZ") {
		t.Error("the file keeps a currency outside the list")
	}
	for name, change := range map[string][2]string{
		"version": {`"version": 1`, `"version": 2`}, "unknown key": {`"version": 1`, `"version": 1, "extra": 1`},
		"no address": {`"https://prices.example"`, `""`}, "short hash": {`"sha256": "`, `"sha256": "00`},
		"no rate": {`"JPY": 150`, `"JPY": 0`}, "no price": {`"cost"`, `"cots"`},
	} {
		if _, err := ParseSnapshot([]byte(strings.ReplaceAll(string(first), change[0], change[1]))); err == nil {
			t.Errorf("%s: the snapshot is accepted", name)
		}
	}
	if _, err := ParseSnapshot(append(first, '1')); err == nil {
		t.Error("data after the snapshot is accepted")
	}
	_, noCatalog := BuildSnapshot(Response{Body: []byte(`{}`)}, shippedRates)
	_, noRates := BuildSnapshot(shippedCatalog, Response{Body: []byte(`{}`)})
	if noCatalog == nil || noRates == nil {
		t.Errorf("empty answers are built: %v, %v", noCatalog, noRates)
	}
}
