package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	pricedChildConfig = "GODWIT_PRICED_CHILD_CONFIG"
	pricedPeriod      = "period=last:1h"
	million           = 1_000_000
	pricedFacts       = "{pricing_status,cost_micros,list_cost_micros,failed_cost_micros,price_version,attempt_records}"

	claudeStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"m\",\"usage\":{\"input_tokens\":%d,\"output_tokens\":0}}}\n\n"
	claudeText  = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n"
	claudeEnd   = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	pricedModel = "{input: %d, output: 2000, cache_read: 100, cache_write: 3000}"
)

type pricedReply struct {
	status  int
	body    string
	stream  bool
	cut     bool
	arrived chan struct{}
	release chan struct{}
}

func answered(prompt, cached int) pricedReply {
	return pricedReply{body: fmt.Sprintf(`{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"ok","role":"assistant"}}],"created":1,"id":"x","model":"m","object":"chat.completion",`+
		`"usage":{"completion_tokens":1,"prompt_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"cached_tokens":%d}}}`, prompt, prompt+1, cached)}
}

func claude(prompt int, text, end string) pricedReply {
	return pricedReply{stream: true, body: fmt.Sprintf(claudeStart+claudeText, prompt, text) + end, cut: end == ""}
}

func (r pricedReply) gated() pricedReply {
	r.arrived, r.release = make(chan struct{}), make(chan struct{})
	return r
}

type pricedUpstream struct {
	*httptest.Server
	mu      sync.Mutex
	scripts map[string][]pricedReply
}

func newPricedUpstream(t *testing.T) *pricedUpstream {
	t.Helper()
	u := &pricedUpstream{scripts: map[string][]pricedReply{}}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			_, _ = io.WriteString(w, emptyModelList)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		model := gjson.GetBytes(body, "model").Str
		u.mu.Lock()
		script := u.scripts[model]
		if len(script) > 0 {
			u.scripts[model] = script[1:]
		}
		u.mu.Unlock()
		if len(script) == 0 {
			t.Errorf("an unexpected request for %s", model)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		script[0].write(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func (r pricedReply) write(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.stream {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	if r.status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", limitFor)
	}
	if r.cut {
		w.Header().Set("Content-Length", strconv.Itoa(len(r.body)+100))
	}
	body := r.body
	if r.arrived != nil {
		if head, rest, found := strings.Cut(body, "event: message_delta"); found {
			_, _ = io.WriteString(w, head)
			w.(http.Flusher).Flush()
			body = "event: message_delta" + rest
		}
		close(r.arrived)
		select {
		case <-r.release:
		case <-req.Context().Done():
			return
		}
	}
	if r.status != 0 {
		w.WriteHeader(r.status)
	}
	_, _ = io.WriteString(w, body)
}

func (u *pricedUpstream) on(model string, replies ...pricedReply) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.scripts[model] = append(u.scripts[model], replies...)
}

type pricedWorld struct {
	adminServer
	d     deployment
	up    *pricedUpstream
	costs string
}

func pricedDeployment(t *testing.T, u *pricedUpstream, adapters map[string]string, options, prices string) (pricedWorld, string) {
	t.Helper()
	files := map[string]string{}
	for account, adapter := range adapters {
		adapter, model, _ := strings.Cut(adapter, " ")
		files[account] = fmt.Sprintf(`{"adapter":%q,"models":[%q],"credential":%q,"settings":{"base_url":%q}}`, adapter, model, upstreamKey, u.URL)
	}
	d := deploy(t, "127.0.0.1:0", "", files)
	costs, history := filepath.Join(d.dir, "pricing"), filepath.Join(d.dir, "ledger")
	for _, dir := range []string{costs, history} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	adminYAML, key := adminConfig(t)
	write(t, d.config, readFile(t, d.config)+pluginIngress+strings.TrimSuffix(pluginAuth, "\n")+"\n          direct_key: true\n"+pluginKind+pluginAdapter+
		"  - id: anthropic\n  - id: chat-anthropic\n  - id: online\n  - id: ledger\n    config: {dir: "+strconv.Quote(history)+"}\n"+
		"  - id: pricing\n    config:\n      dir: "+strconv.Quote(costs)+"\n      display_currency: \"\"\n"+prices+adminYAML+options)
	return pricedWorld{adminServer: adminServer{key: key}, d: d, up: u, costs: costs}, d.config
}

func (w *pricedWorld) serve(t *testing.T, r *running) {
	t.Helper()
	w.run, w.addr = r, r.started(t)
}

func (w *pricedWorld) read(t *testing.T, path string) gjson.Result {
	t.Helper()
	a := w.fetch(t, "GET", "/admin/v1/"+path, w.bearer)
	if a.status != http.StatusOK {
		t.Fatalf("%s: %d %s", path, a.status, a.body)
	}
	return gjson.Parse(a.body)
}

func (w *pricedWorld) prices(t *testing.T) (version, catalog string) {
	t.Helper()
	got := w.read(t, "pricing")
	return got.Get("price_version").Str, got.Get("catalog_version").Str
}

func (w *pricedWorld) send(ctx context.Context, model string, headers map[string]string, stream bool) (int, io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+w.addr+"/v1/chat/completions",
		strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"stream":%t}`, model, stream)))
	if err != nil {
		return 0, nil, err //nolint:wrapcheck
	}
	req.Header.Set("Authorization", "Bearer "+callerKey)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err //nolint:wrapcheck
	}
	return resp.StatusCode, resp.Body, nil
}

func (w *pricedWorld) whole(ctx context.Context, model string, headers map[string]string, stream bool) error {
	status, body, err := w.send(ctx, model, headers, stream)
	if err != nil {
		return err
	}
	text, err := io.ReadAll(body)
	if err := errors.Join(err, body.Close()); err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	if status != http.StatusOK || stream && !strings.HasSuffix(string(text), streamDone) {
		return fmt.Errorf("the call for %s got %d %s", model, status, text)
	}
	return nil
}

func (w *pricedWorld) detail(t *testing.T, model string, calls int) gjson.Result {
	t.Helper()
	var page gjson.Result
	eventually(t, w.run, "the call for "+model+" in the ledger", func() bool {
		page = w.read(t, "calls?"+pricedPeriod+"&model="+model)
		return page.Get("total").Int() == int64(calls)
	})
	return w.read(t, "calls/"+page.Get("rows.0.id").Str)
}

func costLines(t *testing.T, dir string) (lines []gjson.Result, broken int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "cost-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		priced := map[string]bool{}
		for text := range strings.Lines(readFile(t, name)) {
			line := gjson.Parse(text)
			switch {
			case !gjson.Valid(text):
				broken++
			case line.Get("type").Str == "prices":
				priced[line.Get("price_version").Str] = true
			case !priced[line.Get("price_version").Str]:
				t.Errorf("a cost line comes before the price table it was made with: %s", line.Raw)
			default:
				lines = append(lines, line)
			}
		}
	}
	return lines, broken
}

func (w *pricedWorld) requireSameCosts(t *testing.T, details ...gjson.Result) {
	t.Helper()
	recorded, _ := costLines(t, w.costs)
	for _, d := range details {
		for _, try := range d.Get("attempt_records").Array() {
			at := slices.IndexFunc(recorded, func(line gjson.Result) bool {
				return line.Get("call_id").Str == d.Get("id").Str && line.Get("seq").Int() == try.Get("seq").Int()
			})
			if metered := try.Get("usage.@values.#(value>0)").Exists(); metered != (at >= 0) {
				t.Errorf("attempt %s of %s: metered %t, in the cost log %t", try.Get("seq"), d.Get("model"), metered, at >= 0)
			} else if metered {
				line, fields := recorded[at], "[cost_micros,list_cost_micros,price_source,account]"
				if line.Get(fields).Raw != try.Get(fields).Raw || !d.Get("direct_key").Bool() && line.Get("price_version").Str != d.Get("price_version").Str {
					t.Errorf("the cost log has %s, the call shows %s", line.Raw, try.Raw)
				}
			}
		}
	}
}

func TestPricedCallsThroughTheWholeGateway(t *testing.T) {
	u := newPricedUpstream(t)
	w, config := pricedDeployment(t, u, map[string]string{
		"flaky": "openai-compat m-retry", "a-limited": "openai-compat m-switch", "b-spare": "openai-compat m-switch", "down": "openai-compat m-main",
		"backup": "openai-compat m-backup", "cached": "openai-compat m-cached", "talker": "anthropic m-continued", "leaver": "anthropic m-left", "drained": "anthropic m-drained",
	}, "allow_direct_keys: true\nmodels:\n  m-main: {policy: online, fallback: [m-backup]}\n",
		"      catalog_sync: false\n      models:\n"+
			pricedModels(1000, "m-retry", "m-switch", "m-cached", "m-continued", "m-left", "m-drained", "m-own")+pricedModels(7000, "m-backup")+
			"      accounts:\n        b-spare: {models: {m-switch: {input: 3000, output: 6000, cache_read: 0, cache_write: 0}}}\n")
	write(t, filepath.Join(w.d.accounts, "tpl.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m-own"],"template":true,"settings":{"base_url":%q}}`, u.URL))
	w.serve(t, start(t, config))
	version, _ := w.prices(t)
	unavailable, limited := pricedReply{status: 503, body: `{"error":{"message":"unavailable"}}`}, pricedReply{status: 429, body: limitedReply}
	left := claude(7, "hel", claudeEnd).gated()

	for _, tc := range []struct {
		model    string
		headers  map[string]string
		stream   bool
		scripts  map[string][]pricedReply
		accounts string
		costs    string
		lists    string
		totals   string
	}{
		{"m-retry", nil, false, map[string][]pricedReply{"m-retry": {unavailable, answered(2, 0)}}, `["flaky","flaky"]`, `[0,4000]`, `[0,4000]`, `["priced",4000,4000,0]`},
		{"m-switch", nil, false, map[string][]pricedReply{"m-switch": {limited, answered(2, 0)}}, `["a-limited","b-spare"]`, `[0,12000]`, `[0,4000]`, `["priced",12000,4000,0]`},
		{"m-main", nil, false, map[string][]pricedReply{"m-main": {unavailable}, "m-backup": {answered(2, 0)}}, `["down","backup"]`, `[0,16000]`, `[0,16000]`, `["priced",16000,16000,0]`},
		{"m-cached", nil, false, map[string][]pricedReply{"m-cached": {answered(10, 4)}}, `["cached"]`, `[8400]`, `[8400]`, `["priced",8400,8400,0]`},
		{"m-continued", nil, true, map[string][]pricedReply{"m-continued": {claude(7, "hel", ""), claude(11, "lo", claudeEnd)}}, `["talker","talker"]`, `[7000,19000]`, `[7000,19000]`, `["priced",26000,26000,7000]`},
		{"m-left", nil, true, map[string][]pricedReply{"m-left": {left}}, `["leaver"]`, `[7000]`, `[7000]`, `["priced",7000,7000,0]`},
		{"m-own", map[string]string{contract.HeaderKey: callerKey, contract.HeaderDirectKey: "true", "Authorization": "Bearer sk-test-own"}, false, map[string][]pricedReply{"m-own": {answered(2, 0)}}, `["tpl"]`, `[null]`, `[null]`, `["exempt",null,null,null]`},
	} {
		for model, replies := range tc.scripts {
			u.on(model, replies...)
		}
		if tc.model == "m-left" {
			w.leave(t, tc.model, left)
		} else if err := w.whole(t.Context(), tc.model, tc.headers, tc.stream); err != nil {
			t.Fatal(err)
		}
		d := w.detail(t, tc.model, 1)
		for field, want := range map[string]string{
			"attempt_records.#.account": tc.accounts, "attempt_records.#.cost_micros": tc.costs, "attempt_records.#.list_cost_micros": tc.lists,
			"[pricing_status,cost_micros,list_cost_micros,failed_cost_micros]": tc.totals,
		} {
			if got := d.Get(field).Raw; got != want {
				t.Errorf("%s: %s is %s, want %s", tc.model, field, got, want)
			}
		}
		if got := d.Get("price_version").Str; got != version && tc.model != "m-own" {
			t.Errorf("%s: price version %q, want %q", tc.model, got, version)
		}
	}

	drained := claude(5, "o", claudeEnd).gated()
	u.on("m-drained", drained)
	done := make(chan error, 1)
	go func() { done <- w.whole(context.Background(), "m-drained", nil, true) }()
	<-drained.arrived
	w.run.cancel()
	eventually(t, w.run, "the drain", func() bool { return !dials(w.addr) })
	close(drained.release)
	if err := errors.Join(<-done, w.run.wait(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}

	w.serve(t, start(t, config))
	details := []gjson.Result{w.detail(t, "m-drained", 1)}
	if got := details[0].Get("[cost_micros,price_version]").Raw; got != fmt.Sprintf(`[13000,%q]`, version) {
		t.Errorf("the call that was drained: %s", got)
	}
	for _, model := range []string{"m-retry", "m-switch", "m-main", "m-cached", "m-continued", "m-left", "m-own"} {
		details = append(details, w.detail(t, model, 1))
	}
	w.requireSameCosts(t, details...)
	stats := w.read(t, "calls/stats?dimension=account&"+pricedPeriod)
	var sum, groups int64
	for _, d := range details {
		sum += d.Get("cost_micros").Int()
	}
	for _, g := range stats.Get("groups").Array() {
		groups += g.Get("cost_micros").Int()
	}
	if total := stats.Get("total.cost_micros").Int(); total != 86400 || sum != total || groups != total || stats.Get("total.cost_missing_calls").Int() != 0 {
		t.Errorf("the calls cost %d, the accounts %d, the total says %s", sum, groups, stats.Get("total"))
	}
}

const cachedChatID = "cached-chat"

type cachedChat struct {
	contract.Kind
	stored *sync.Map
}

func (cachedChat) CacheKey(_ context.Context, call *contract.Call) (string, error) {
	return call.Model, nil
}

func (cachedChat) Storable(context.Context, *contract.Call, contract.Answer) (bool, error) {
	return true, nil
}

func (cachedChat) Summarize(context.Context, *contract.Call, []contract.Event) (*contract.Result, error) {
	return nil, errors.New("the fixture caches whole answers only")
}

func (cachedChat) Replay(_ context.Context, _ *contract.Call, cached *contract.Result) (contract.Reply, error) {
	return contract.Reply{Result: cached}, nil
}

func (c cachedChat) Lookup(_ context.Context, _ *contract.Call, key string) (*contract.Result, error) {
	if got, ok := c.stored.Load(key); ok {
		return got.(*contract.Result), nil
	}
	return nil, nil //nolint:nilnil
}

func (c cachedChat) Store(_ context.Context, _ *contract.Call, key string, answer *contract.Result) error {
	c.stored.Store(key, answer)
	return nil
}

type cachingCtx struct{ contract.Ctx }

type cachingRegistry struct{ contract.Registry }

func (c cachingCtx) Registry() contract.Registry { return cachingRegistry{c.Ctx.Registry()} }

func (r cachingRegistry) Kind(name string, k contract.Kind) (contract.Undo, error) {
	c := cachedChat{Kind: k, stored: &sync.Map{}}
	undoCache, err := r.Cache(c)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", cachedChatID, err)
	}
	undoKind, err := r.Registry.Kind(name, c)
	if err != nil {
		undoCache()
		return nil, fmt.Errorf("%s: %w", cachedChatID, err)
	}
	return func() { undoKind(); undoCache() }, nil
}

func init() {
	all := contract.Registered()
	m := all[slices.IndexFunc(all, func(m contract.Manifest) bool { return m.ID == "chat" })]
	apply := m.Apply
	m.ID, m.Slots, m.Builtin = cachedChatID, append(slices.Clone(m.Slots), "cache"), false
	m.Apply = func(ctx contract.Ctx) error { return apply(cachingCtx{ctx}) }
	contract.Register(m)
}

func TestACacheHitCostsNothing(t *testing.T) {
	w, config := pricedDeployment(t, newPricedUpstream(t), map[string]string{"cached": "openai-compat m-cached"}, "", "      catalog_sync: false\n      models:\n"+pricedModels(1000, "m-cached"))
	write(t, config, strings.Replace(readFile(t, config), pluginKind, "  - id: "+cachedChatID+"\n", 1))
	w.serve(t, start(t, config))
	w.up.on("m-cached", answered(2, 0))
	for i, want := range []string{`["priced",4000,4000,false]`, `["exempt",null,null,true]`} {
		if err := w.whole(t.Context(), "m-cached", nil, false); err != nil {
			t.Fatal(err)
		}
		if got := w.detail(t, "m-cached", i+1).Get("[pricing_status,cost_micros,list_cost_micros,cache_hit]").Raw; got != want {
			t.Errorf("call %d: %s, want %s", i+1, got, want)
		}
	}
	if got := w.read(t, "calls/stats?"+pricedPeriod).Get("total.[calls,cost_micros,cost_missing_calls,unpriced_calls]").Raw; got != "[2,4000,0,0]" {
		t.Errorf("the total is %s", got)
	}
	if err := w.run.stop(t, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if lines, _ := costLines(t, w.costs); len(lines) != 1 {
		t.Errorf("the cost log holds %d lines, want the first call only", len(lines))
	}
}

func pricedModels(input int, names ...string) string {
	var out strings.Builder
	for _, name := range names {
		fmt.Fprintf(&out, "        %s: "+pricedModel+"\n", name, input)
	}
	return out.String()
}

func (w *pricedWorld) leave(t *testing.T, model string, reply pricedReply) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, body, err := w.send(ctx, model, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	<-reply.arrived
	for text := bufio.NewScanner(body); text.Scan(); {
		if strings.Contains(text.Text(), `"content":"hel"`) {
			break
		}
	}
	cancel()
	_ = body.Close()
}

func (w *pricedWorld) across(t *testing.T, model string, calls int, change func()) gjson.Result {
	t.Helper()
	second := claude(90000, "lo", claudeEnd).gated()
	w.up.on(model, claude(70000, "hel", ""), second)
	done := make(chan error, 1)
	go func() { done <- w.whole(context.Background(), model, nil, true) }()
	select {
	case <-second.arrived:
	case err := <-done:
		t.Fatalf("the call ended before its second attempt: %v", err)
	}
	change()
	close(second.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return w.detail(t, model, calls)
}

func requireCost(t *testing.T, what string, d gjson.Result, version string, input, output int64) {
	t.Helper()
	want := fmt.Sprintf(`[%q,[%d,%d]]`, version, 70000*input/million, (90000*input+4*output)/million)
	if got := d.Get("[price_version,attempt_records.#.cost_micros]").Raw; got != want {
		t.Errorf("%s: %s, want %s", what, got, want)
	}
}

func TestAPriceChangeLeavesTheCallInProgressAlone(t *testing.T) {
	w, config := pricedDeployment(t, newPricedUpstream(t), map[string]string{"talker": "anthropic m-continued"}, "", "      catalog_sync: false\n      models:\n"+pricedModels(1000, "m-continued"))
	w.serve(t, start(t, config))
	before, _ := w.prices(t)
	text := readFile(t, config)
	reload := func(input string) func() {
		return func() { atomicWrite(t, config, strings.Replace(text, "{input: 1000,", "{input: "+input+",", 1)) }
	}
	var after string
	d := w.across(t, "m-continued", 1, func() {
		reload("5000")()
		eventually(t, w.run, "the new prices", func() bool { after, _ = w.prices(t); return after != before })
	})
	requireCost(t, "the call that began before the change", d, before, 1000*million, 2000*million)
	requireCost(t, "the next call", w.across(t, "m-continued", 2, func() {}), after, 5000*million, 2000*million)
	d = w.across(t, "m-continued", 3, func() {
		reload("-1")()
		eventually(t, w.run, "the refusal", func() bool {
			return len(w.run.records("ERROR", "configuration file refused; the configuration in force stays")) > 0
		})
	})
	if got, _ := w.prices(t); got != after {
		t.Errorf("a refused configuration changed the prices from %s to %s", after, got)
	}
	requireCost(t, "the call during a refused change", d, after, 5000*million, 2000*million)
	requireCost(t, "the call after a refused change", w.across(t, "m-continued", 4, func() {}), after, 5000*million, 2000*million)
}

func TestACatalogRefreshLeavesTheCallInProgressAlone(t *testing.T) {
	const model = "claude-haiku-5-5"
	release := make(chan struct{})
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			_, _ = io.WriteString(w, `{"anthropic":{"models":{"`+model+`":{"cost":{"input":7000,"output":9000}}}}}`)
		case <-r.Context().Done():
		}
	}))
	defer site.Close()
	w, config := pricedDeployment(t, newPricedUpstream(t), map[string]string{"talker": "anthropic " + model}, "", "      catalog_url: "+site.URL+"\n")
	w.serve(t, start(t, config))
	before, builtin := w.prices(t)
	old := w.read(t, "pricing").Get("models.0.list_price")
	var after, live string
	d := w.across(t, model, 1, func() {
		close(release)
		eventually(t, w.run, "the new catalog", func() bool { after, live = w.prices(t); return after != before })
	})
	if live == builtin || old.Get("input").Int() == 0 {
		t.Fatalf("catalog %s, then %s; the first price is %s", builtin, live, old)
	}
	requireCost(t, "the call that began before the refresh", d, before, old.Get("input").Int(), old.Get("output").Int())
	requireCost(t, "the next call", w.across(t, model, 2, func() {}), after, 7000*million, 9000*million)
}

func TestPricedGatewayProcess(t *testing.T) {
	config := os.Getenv(pricedChildConfig)
	if config == "" {
		t.Skip("runs only as the child of the test below")
	}
	if code := cli(t.Context(), []string{"serve", "-config", config}, io.Discard, os.Stderr); code != 0 {
		t.Fatal(code)
	}
}

func TestCostsSurviveAKilledGateway(t *testing.T) {
	u := newPricedUpstream(t)
	w, config := pricedDeployment(t, u, map[string]string{"talker": "anthropic m-continued"}, "", "      catalog_sync: false\n      models:\n"+pricedModels(1000, "m-continued"))
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPricedGatewayProcess$") //nolint:gosec
	child.Env = append(os.Environ(), pricedChildConfig+"="+config)
	r := &running{logs: &logBuf{}, done: make(chan error, 1)}
	child.Stderr = r.logs
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { r.done <- child.Wait() }()
	w.serve(t, r)
	version, _ := w.prices(t)
	first := w.across(t, "m-continued", 1, func() {})
	eventually(t, r, "the cost lines on disk", func() bool { lines, _ := costLines(t, w.costs); return len(lines) == 2 })
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = r.wait(t, 10*time.Second)
	torn, err := filepath.Glob(filepath.Join(w.costs, "cost-*.jsonl"))
	if err != nil || len(torn) != 1 {
		t.Fatalf("cost logs %v, %v", torn, err)
	}
	write(t, torn[0], readFile(t, torn[0])+`{"version":1,"type":"cost","call_id":"torn`)

	w.serve(t, start(t, config))
	if again := w.detail(t, "m-continued", 1); again.Get(pricedFacts).Raw != first.Get(pricedFacts).Raw || !json.Valid([]byte(first.Get(pricedFacts).Raw)) {
		t.Errorf("before the kill %s\nafter it %s", first.Get(pricedFacts).Raw, again.Get(pricedFacts).Raw)
	}
	second := w.across(t, "m-continued", 2, func() {})
	requireCost(t, "the call after the kill", second, version, 1000*million, 2000*million)
	if err := w.run.stop(t, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if lines, broken := costLines(t, w.costs); len(lines) != 4 || broken != 1 {
		t.Errorf("the cost log holds %d lines and %d broken ones, want 4 and 1", len(lines), broken)
	}
	w.requireSameCosts(t, first, second)
}
