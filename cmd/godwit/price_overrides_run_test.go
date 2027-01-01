package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
)

const (
	webOverrides = "overrides.#.[account,upstream_model,price.input,price_rate,problem]"
	webPrice     = `"price":{"currency":%q,"input":%d,"output":2000000000,"cache_read":0,"cache_write":0}`
)

type webPrices struct {
	*budgetWorld
	signed func(string) func(*http.Request)
}

func serveWebPrices(t *testing.T, adapters map[string]string, options, prices, budgets string) *webPrices {
	t.Helper()
	w := &webPrices{budgetWorld: budgetGateway(t, adapters, options, prices, budgets)}
	w.again(t)
	w.signed = w.signIn(t)
	return w
}

func (w *webPrices) post(t *testing.T, action, target, value string) adminAnswer {
	t.Helper()
	revision := "null"
	for _, o := range w.read(t, "pricing").Get("overrides").Array() {
		if in := gjson.Parse("{" + target + "}"); o.Get("account").Str == in.Get("account").Str && o.Get("upstream_model").Str == in.Get("upstream_model").Str {
			revision = o.Get("revision").Raw
		}
	}
	if value != "" {
		value += ","
	}
	return w.fetch(t, "POST", "/admin/v1/pricing/overrides/"+action, w.signed("{"+target+","+value+`"expected_revision":`+revision+"}"))
}

func (w *webPrices) change(t *testing.T, action, target, value string) string {
	t.Helper()
	a := w.post(t, action, target, value)
	version := gjson.Get(a.body, "price_version").Str
	if now, _ := w.prices(t); a.status != http.StatusOK || version != now {
		t.Fatalf("%s %s: %d %s with version %s in force", action, target, a.status, a.body, now)
	}
	return version
}

func dollars(input int) string { return fmt.Sprintf(webPrice, "USD", input*million) }

func TestAPriceSetInTheConsoleCountsFromTheNextCallOn(t *testing.T) {
	w := serveWebPrices(t, map[string]string{"a": "openai-compat Vendor/Large-V2", "b": "openai-compat m-known"}, "", "      models:\n"+pricedModels(1000, "m-known"),
		"      rules: [{id: money, metric: list_cost, cap: 1000, cycle: total}]\n")
	const model, every = "Vendor/Large-V2", `"upstream_model":"vendor/large-v2"`
	plain, _ := w.prices(t)
	check := func(what string, allowed bool, used string) {
		t.Helper()
		if allowed {
			w.up.on(model, answered(2, 0))
		}
		err := w.whole(t.Context(), model, nil, false)
		if allowed && err != nil || !allowed && (err == nil || !strings.Contains(err.Error(), "got 403") || !strings.Contains(err.Error(), "model_unpriced")) {
			t.Errorf("%s: the next call gives %v", what, err)
		}
		if missing := strings.Contains(w.read(t, "budgets").Get("unpriced_models").Raw, model); missing == allowed {
			t.Errorf("%s: listed without a price %t", what, missing)
		}
		w.expect(t, what, map[string]string{"money": "[" + used + ",0,0,0]"})
	}
	check("no price", false, "0")
	w.change(t, "set", `"account":"a",`+every, dollars(3000))
	check("a price of one account", false, "0")
	w.change(t, "set", `"account":"a"`, `"price_rate":"0.50"`)
	priced := w.change(t, "set", every, dollars(1000))
	check("a price of every account", true, "4000")
	if d := w.detail(t, model, 3); d.Get("[price_version,attempt_records.#.[cost_micros,list_cost_micros,price_source]]").Raw != `["`+priced+`",[[8000,4000,"account_model"]]]` {
		t.Errorf("the call costs %s", d.Get(pricedFacts).Raw)
	}
	w.change(t, "set", every, `"price":{"currency":"USD","input":0,"output":0,"cache_read":0,"cache_write":0}`)
	check("free", true, "4000")
	if got := w.change(t, "set", every, dollars(1000)); got != priced {
		t.Errorf("the price set back has version %s, not %s", got, priced)
	}
	const saved = `[[null,"vendor/large-v2",1000000000,null,null],["a",null,"0.5",null],["a","vendor/large-v2",3000000000,null,null]]`
	for _, again := range []string{"a restart", "a reload"} {
		if again == "a restart" {
			w.stop(t)
			w.again(t)
			w.signed = w.signIn(t)
		} else {
			atomicWrite(t, w.config, strings.Replace(readFile(t, w.config), "display_currency:", "retention_days: 7\n      display_currency:", 1))
			eventually(t, w.run, "the reload", func() bool { return w.run.reloads() > 0 })
		}
		got := w.read(t, "pricing")
		if got.Get("price_version").Str != priced || got.Get(webOverrides).Raw != saved || got.Get("account_rates").Raw != `[{"account":"a","price_rate":"0.5","origin":"store"}]` {
			t.Errorf("after %s: version %s, want %s; %s", again, got.Get("price_version").Str, priced, got.Get(webOverrides).Raw)
		}
	}
	check("after a restart and a reload", true, "8000")
	w.change(t, "delete", every, "")
	check("cleared", false, "8000")
	w.change(t, "delete", `"account":"a",`+every, "")
	if got := w.change(t, "delete", `"account":"a"`, ""); got != plain {
		t.Errorf("without settings the version is %s, not %s", got, plain)
	}
}

func TestAWebPriceLeavesTheCallInProgressAlone(t *testing.T) {
	w := serveWebPrices(t, map[string]string{"talker": "anthropic m-continued"}, "", "      models:\n"+pricedModels(1000, "m-continued"), "      rules: []\n")
	before, _ := w.prices(t)
	var after string
	d := w.across(t, "m-continued", 1, func() { after = w.change(t, "set", `"upstream_model":"m-continued"`, dollars(5000)) })
	requireCost(t, "the call that began before the change", d, before, 1000*million, 2000*million)
	requireCost(t, "the next call", w.across(t, "m-continued", 2, func() { w.change(t, "delete", `"upstream_model":"m-continued"`, "") }), after, 5000*million, 2000*million)
	requireCost(t, "the call after clearing", w.across(t, "m-continued", 3, func() {}), before, 1000*million, 2000*million)
}

func TestPricesAreSetForAccountsThatServeAndClearedForAny(t *testing.T) {
	w := serveWebPrices(t, map[string]string{"a": "openai-compat m-known", "spare": "openai-compat m-known"}, "",
		"      accounts: {gone: {price_rate: 0.5}, tpl: {price_rate: 0.5}}\n      models:\n"+pricedModels(1000, "m-known"), "      rules: []\n")
	write(t, filepath.Join(w.d.accounts, "tpl.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m-known"],"template":true,"settings":{"base_url":%q}}`, w.up.URL))
	unmatched := func(what, want string) {
		t.Helper()
		eventually(t, w.run, what, func() bool { return w.read(t, "pricing").Get("unmatched_accounts").Raw == want })
	}
	unmatched("the template account", `["gone"]`)
	for _, account := range []string{"gone", "tpl", "never"} {
		if a := w.post(t, "set", `"account":"`+account+`"`, `"price_rate":"2"`); a.status != http.StatusNotFound || !strings.Contains(a.body, `"account_not_found"`) {
			t.Errorf("a rate for %s: %d %s", account, a.status, a.body)
		}
	}
	w.change(t, "set", `"account":"spare"`, `"price_rate":"2"`)
	if err := os.Remove(filepath.Join(w.d.accounts, "spare.json")); err != nil {
		t.Fatal(err)
	}
	unmatched("the removed account", `["gone","spare"]`)
	w.change(t, "delete", `"account":"spare"`, "")
	unmatched("the cleared setting", `["gone"]`)
}

func TestMembersSeeNothingOfAccountPrices(t *testing.T) {
	w := serveTeamBudgets(t, "opus")
	prices := &webPrices{budgetWorld: w.budgetWorld, signed: w.signIn(t)}
	w.send("budgets/create", `{"user_id":"`+w.userID+`","metric":"list_cost","cap":20000,"cycle":"week"}`)
	w.call(t, "opus")
	id := w.detail(t, "opus-chat", 1).Get("id").Str
	clock := regexp.MustCompile(`"(snapshot_at|requested_from|to)":"[^"]*"`)
	views := func() map[string]string {
		out := map[string]string{}
		for _, path := range []string{"my/calls?period=last:1h", "my/calls/stats?period=last:1h", "my/calls/" + id, "my/budgets", "my/keys", "my/sources", "capabilities"} {
			a := w.fetch(t, "GET", "/admin/v1/"+path, prices.signed(""))
			if a.status != http.StatusOK {
				t.Fatalf("%s: %d %s", path, a.status, a.body)
			}
			out[path] = clock.ReplaceAllString(a.body, "")
		}
		return out
	}
	before := views()
	prices.change(t, "set", `"account":"opus-c","upstream_model":"opus-chat"`, dollars(7654))
	prices.change(t, "set", `"account":"opus-c","upstream_model":"*"`, dollars(7654))
	prices.change(t, "set", `"account":"opus-c"`, `"price_rate":"0.765"`)
	for path, after := range views() {
		if after != before[path] {
			t.Errorf("%s changed with the prices of an account:\n%s\n%s", path, before[path], after)
		}
	}
	w.call(t, "opus")
	w.detail(t, "opus-chat", 2)
	rows := gjson.Get(w.fetch(t, "GET", "/admin/v1/my/calls?period=last:1h", prices.signed("")).body, "rows")
	if rows.Get("#").Int() != 2 || rows.Get("0.list_cost_micros").Raw != rows.Get("1.list_cost_micros").Raw || strings.Contains(rows.Raw, "7654") {
		t.Errorf("the next call as its owner sees it: %s", rows.Raw)
	}
}

func TestACallAmongPriceChangesAndReloadsHasOnePrice(t *testing.T) {
	const model, callers, changes, reloadEvery = "m-continued", 64, 60, 6
	up := &pricedUpstream{Server: httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		switch {
		case err != nil:
			t.Error(err)
		case r.Method != http.MethodPost:
			_, _ = io.WriteString(rw, emptyModelList)
		case gjson.GetBytes(body, "messages.#").Int() > 1:
			claude(90000, "lo", claudeEnd).write(rw, r)
		default:
			claude(70000, "hel", "").write(rw, r)
		}
	}))}
	t.Cleanup(up.Close)
	priced, config := pricedDeployment(t, up, map[string]string{"talker": "anthropic " + model}, "", "      catalog_sync: false\n      models:\n"+pricedModels(1, model))
	priced.serve(t, start(t, config))
	w := &webPrices{budgetWorld: &budgetWorld{pricedWorld: priced, config: config}}
	w.signed = w.signIn(t)
	versions := map[string]int64{w.change(t, "set", `"upstream_model":"`+model+`"`, dollars(1)): 1}

	var answered atomic.Int64
	answered.Store(1)
	var stop atomic.Bool
	var least sync.Map
	var group sync.WaitGroup
	defer group.Wait()
	defer stop.Store(true)
	for range callers {
		group.Go(func() {
			for !stop.Load() {
				before := answered.Load()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+w.addr+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
				if err != nil {
					t.Error(err)
					return
				}
				req.Header.Set("Authorization", "Bearer "+callerKey)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				text, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if err != nil || !strings.HasSuffix(string(text), streamDone) {
					t.Errorf("status %d, %v: %s", resp.StatusCode, err, text)
					return
				}
				least.Store(resp.Header.Get("X-Godwit-Call-Id"), [2]int64{before, answered.Load()})
			}
		})
	}
	text, reloads := readFile(t, config), 0
	for price := int64(2); price <= changes; price++ {
		versions[w.change(t, "set", `"upstream_model":"`+model+`"`, dollars(int(price)))] = price
		answered.Store(price)
		if price%reloadEvery == 0 {
			atomicWrite(t, config, strings.Replace(text, "{input: 1,", fmt.Sprintf("{input: %d,", 1000+price), 1))
			reloads++
			eventually(t, w.run, "the reload", func() bool { return w.run.reloads() == reloads })
		}
	}
	stop.Store(true)
	group.Wait()

	calls, crossed := 0, 0
	least.Range(func(_, span any) bool {
		calls++
		if s := span.([2]int64); s[0] != s[1] {
			crossed++
		}
		return true
	})
	var lines []gjson.Result
	eventually(t, w.run, "two cost lines of every call", func() bool {
		lines, _ = costLines(t, w.costs)
		return len(lines) == 2*calls
	})
	tries := map[string][]gjson.Result{}
	for _, line := range lines {
		tries[line.Get("call_id").Str] = append(tries[line.Get("call_id").Str], line)
	}
	if len(versions) != changes || calls == 0 || crossed == 0 {
		t.Errorf("%d versions of %d prices; %d of %d calls crossed a change", len(versions), changes, crossed, calls)
	}
	for id, try := range tries {
		span, known := least.Load(id)
		if !known || len(try) != 2 {
			t.Errorf("call %s, known %t, has %d cost lines", id, known, len(try))
			continue
		}
		version := try[0].Get("price_version").Str
		price := versions[version]
		if got, want := [2]int64{try[0].Get("cost_micros").Int(), try[1].Get("cost_micros").Int()}, [2]int64{70000 * price, 90000*price + 8000}; try[1].Get("price_version").Str != version || got != want || price < span.([2]int64)[0] {
			t.Errorf("a call begun after price %d cost %d under versions %s and %s, want %d", span.([2]int64)[0], got, version, try[1].Get("price_version").Str, want)
		}
	}
	t.Logf("%d calls, %d of them across a change, %d prices, %d reloads", calls, crossed, changes, reloads)
}
