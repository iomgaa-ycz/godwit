package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

const (
	silentReply       = `{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"ok","role":"assistant"}}],"created":1,"id":"x","model":"m","object":"chat.completion"}`
	budgetChildConfig = "GODWIT_BUDGET_CHILD_CONFIG"
	budgetCounts      = "[used,estimated,unpriced_attempts,reserved]"
	everyIngress      = "  - id: store-keys\n  - id: anthropic-messages\n  - id: openai-responses\n  - id: typesafe-systemone\n  - id: systemone\n  - id: typesafe\n  - id: codex\n    config: {dir: %q}\n"
)

type budgetWorld struct {
	pricedWorld
	config, counts string
}

func budgetGateway(t *testing.T, adapters map[string]string, options, prices, budgets string) *budgetWorld {
	t.Helper()
	counts := t.TempDir()
	w, config := pricedDeployment(t, newPricedUpstream(t), adapters, options, "      catalog_sync: false\n"+prices+
		"  - id: budgets\n    config:\n      timezone: UTC\n      dir: "+strconv.Quote(counts)+"\n"+budgets)
	return &budgetWorld{w, config, counts}
}

func everyMetric(models ...string) string {
	var out strings.Builder
	out.WriteString("      rules:\n")
	for _, model := range models {
		pattern := ""
		if model != "all" {
			pattern = ", model_pattern: " + model
		}
		for metric, limit := range map[string]string{"list_cost": "1000", "tokens": "100000000", "requests": "1000"} {
			fmt.Fprintf(&out, "        - {id: %s.%s, metric: %s, cap: %s, cycle: total%s}\n", model, metric, metric, limit, pattern)
		}
	}
	return out.String()
}

func (w *budgetWorld) again(t *testing.T) {
	t.Helper()
	r := start(t, w.config)
	t.Cleanup(func() {
		r.cancel()
		if err := <-r.done; err != nil {
			t.Error(err)
		}
	})
	w.serve(t, r)
	eventually(t, w.run, "the budgets counted from the log", func() bool { return !w.read(t, "budgets").Get("rules.#(backfilling==true)").Exists() })
}

func (w *budgetWorld) stop(t *testing.T) {
	t.Helper()
	err := w.run.stop(t, 10*time.Second)
	if w.run.done <- err; err != nil {
		t.Fatal(err)
	}
}

func (w *budgetWorld) rule(t *testing.T, id string) gjson.Result {
	t.Helper()
	return w.read(t, "budgets").Get("rules.#(id==" + id + ")")
}

func (w *budgetWorld) expect(t *testing.T, what string, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	defer func() {
		if t.Failed() {
			t.Logf("%s: got %v\nwant %v", what, got, want)
		}
	}()
	eventually(t, w.run, what, func() bool {
		clear(got)
		for _, r := range w.read(t, "budgets").Get("rules").Array() {
			if _, asked := want[r.Get("id").Str]; asked {
				got[r.Get("id").Str] = r.Get(budgetCounts).Raw
			}
		}
		return maps.Equal(got, want)
	})
}

func (w *budgetWorld) lines(t *testing.T) []gjson.Result {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(w.counts, "count-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []gjson.Result
	for _, name := range files {
		for text := range strings.Lines(readFile(t, name)) {
			if !gjson.Valid(text) {
				t.Errorf("a broken count line: %s", text)
			}
			out = append(out, gjson.Parse(text))
		}
	}
	return out
}

func (w *budgetWorld) replayed(t *testing.T) map[string]string {
	t.Helper()
	var cost, tokens, requests int64
	for _, line := range w.lines(t) {
		cost += line.Get("list_cost_micros").Int()
		tokens += line.Get("standard_tokens").Int()
		if line.Get("type").Str == "request" {
			requests++
		}
	}
	return totals(cost, tokens, requests)
}

func totals(cost, tokens, requests int64) map[string]string {
	return map[string]string{"all.list_cost": fmt.Sprintf("[%d,0,0,0]", cost), "all.tokens": fmt.Sprintf("[%d,0,0,0]", tokens), "all.requests": fmt.Sprintf("[%d,0,0,0]", requests)}
}

func TestBudgetsCountEveryWayACallEnds(t *testing.T) {
	unavailable, limited := pricedReply{status: 503, body: `{"error":{"message":"unavailable"}}`}, pricedReply{status: 429, body: limitedReply}
	left := claude(7, "hel", claudeEnd).gated()
	own := map[string]string{contract.HeaderKey: callerKey, contract.HeaderDirectKey: "true", "Authorization": "Bearer sk-test-own"}
	calls := []struct {
		model   string
		headers map[string]string
		stream  bool
		scripts map[string][]pricedReply
		costs   string
	}{
		{"m-retry", nil, false, map[string][]pricedReply{"m-retry": {unavailable, answered(2, 0)}}, `[0,4000]`},
		{"m-switch", nil, false, map[string][]pricedReply{"m-switch": {answered(2, 0)}}, `[4000]`},
		{"m-switch", nil, false, map[string][]pricedReply{"m-switch": {limited, answered(2, 0)}}, `[0,12000]`},
		{"m-dear", nil, false, map[string][]pricedReply{"m-dear": {answered(2, 0)}}, `[10000]`},
		{"m-main", nil, false, map[string][]pricedReply{"m-main": {unavailable}, "m-backup": {answered(2, 0)}}, `[0,16000]`},
		{"m-cached", nil, false, map[string][]pricedReply{"m-cached": {answered(20, 10)}}, `[13000]`},
		{"m-continued", nil, true, map[string][]pricedReply{"m-continued": {claude(7, "hel", ""), claude(11, "lo", claudeEnd)}}, `[7000,19000]`},
		{"m-left", nil, true, map[string][]pricedReply{"m-left": {left}}, `[7000]`},
		{"m-own", own, false, map[string][]pricedReply{"m-own": {answered(2, 0)}}, `[null]`},
		{"m-silent", nil, false, map[string][]pricedReply{"m-silent": {{body: silentReply}}}, `[0]`},
	}
	want := map[string]string{}
	for model, counts := range map[string][3]string{
		"m-retry": {"4000", "7", "1"}, "m-switch": {"8000", "14", "2"}, "m-dear": {"4000", "7", "1"}, "m-main": {"0", "0", "0"}, "m-backup": {"16000", "7", "1"},
		"m-cached": {"13000", "16", "1"}, "m-continued": {"26000", "38", "1"}, "m-left": {"7000", "7", "1"}, "m-own": {"0", "7", "1"},
	} {
		for i, metric := range []string{"list_cost", "tokens", "requests"} {
			want[model+"."+metric] = "[" + counts[i] + ",0,0,0]"
		}
	}
	w := budgetGateway(t, map[string]string{
		"flaky": "openai-compat m-retry", "a-limited": "openai-compat m-switch", "b-spare": "openai-compat m-switch", "dear": "openai-compat m-dear", "down": "openai-compat m-main",
		"backup": "openai-compat m-backup", "cached": "openai-compat m-cached", "talker": "anthropic m-continued", "leaver": "anthropic m-left", "silent": "openai-compat m-silent",
		"drained": "anthropic m-drained",
	}, "allow_direct_keys: true\nmodels:\n  m-main: {policy: online, fallback: [m-backup]}\n",
		"      models:\n"+pricedModels(1000, "m-retry", "m-switch", "m-dear", "m-main", "m-cached", "m-continued", "m-left", "m-drained", "m-own", "m-silent")+pricedModels(7000, "m-backup")+
			"      accounts:\n        dear: {price_rate: 2.5, models: {m-dear: {input: 2000, output: 6000, cache_read: 0, cache_write: 0}}}\n"+
			"        b-spare: {price_rate: 0.5, models: {m-switch: {input: 3000, output: 6000, cache_read: 0, cache_write: 0}}}\n",
		everyMetric("all", "m-retry", "m-switch", "m-dear", "m-main", "m-backup", "m-cached", "m-continued", "m-left", "m-own", "m-silent"))
	write(t, filepath.Join(w.d.accounts, "tpl.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m-own"],"template":true,"settings":{"base_url":%q}}`, w.up.URL))
	w.again(t)
	seen := map[string]int{}
	for _, tc := range calls {
		for model, replies := range tc.scripts {
			w.up.on(model, replies...)
		}
		if tc.model == "m-left" {
			w.leave(t, tc.model, left)
		} else if err := w.whole(t.Context(), tc.model, tc.headers, tc.stream); err != nil {
			t.Fatal(err)
		}
		seen[tc.model]++
		if got := w.detail(t, tc.model, seen[tc.model]).Get("attempt_records.#.cost_micros").Raw; got != tc.costs {
			t.Errorf("%s: the ledger has costs %s, want %s", tc.model, got, tc.costs)
		}
	}
	w.expect(t, "every way a call ends", want)
	silent := map[string]gjson.Result{}
	for _, metric := range []string{"list_cost", "tokens", "requests"} {
		silent[metric] = w.rule(t, "m-silent."+metric)
	}
	cost, tokens := silent["list_cost"].Get("used").Int(), silent["tokens"].Get("used").Int()
	input := tokens - 5*1024
	if input <= 0 || cost != 1000*input+2000*1024 || silent["list_cost"].Get("estimated").Int() != cost || silent["tokens"].Get("estimated").Int() != tokens ||
		silent["requests"].Get(budgetCounts).Raw != "[1,0,0,0]" {
		t.Errorf("a success without usage: %v", silent)
	}
	if got := w.detail(t, "m-silent", 1).Get("[pricing_status,cost_micros,list_cost_micros]").Raw; got != `["no_usage",0,0]` {
		t.Errorf("the estimate reached the ledger: %s", got)
	}

	drained := claude(5, "o", claudeEnd).gated()
	w.up.on("m-drained", drained)
	done := make(chan error, 1)
	go func() { done <- w.whole(context.Background(), "m-drained", nil, true) }()
	<-drained.arrived
	w.run.cancel()
	eventually(t, w.run, "the drain", func() bool { return !dials(w.addr) })
	close(drained.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	w.stop(t)
	w.again(t)
	w.expect(t, "every way a call ends, after a restart", want)
	w.expect(t, "the sum, with the drained call", map[string]string{
		"all.list_cost": fmt.Sprintf("[%d,%d,0,0]", 91000+cost, cost), "all.tokens": fmt.Sprintf("[%d,%d,0,0]", 128+input+5, input+5), "all.requests": "[11,0,0,0]",
	})
	for _, line := range w.lines(t) {
		for _, private := range []string{`"cost_micros"`, "price", "account", "b-spare"} {
			if strings.Contains(line.Raw, private) {
				t.Errorf("the count log tells what an account really cost: %s", line.Raw)
			}
		}
	}
}

func TestACacheHitCountsOneRequestOnly(t *testing.T) {
	w := budgetGateway(t, map[string]string{"cached": "openai-compat m-cached"}, "", "      models:\n"+pricedModels(1000, "m-cached"), everyMetric("all", "m-cached"))
	write(t, w.config, strings.Replace(readFile(t, w.config), pluginKind, "  - id: "+cachedChatID+"\n", 1))
	w.again(t)
	w.up.on("m-cached", answered(2, 0))
	for calls := range 2 {
		if err := w.whole(t.Context(), "m-cached", nil, false); err != nil {
			t.Fatal(err)
		}
		want := totals(4000, 7, int64(calls+1))
		want["m-cached.requests"] = want["all.requests"]
		w.expect(t, "a call and its cache hit", want)
	}
}

type teamBudgets struct {
	*budgetWorld
	key, keyID, userID string
	send               func(path, body string) gjson.Result
}

var budgetAsks = map[string]string{
	"/v1/chat/completions": `{"model":"%s-chat","messages":[{"role":"user","content":"hi"}]}`,
	"/v1/messages":         `{"model":"%s-messages","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
	"/v1/responses":        `{"model":"%s-responses","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`,
	"/v1/systemone":        `{"model":"%s-one","state":{"message":"hi"},"questions":{"positive":{"type":"noul","instructions":"Is it positive?"}}}`,
}

func serveTeamBudgets(t *testing.T, families ...string) *teamBudgets {
	t.Helper()
	tokens, adapters, prices := t.TempDir(), map[string]string{}, "      models:\n"
	var responses []string
	for _, family := range families {
		adapters[family+"-c"], adapters[family+"-m"], adapters[family+"-s"] = "openai-compat "+family+"-chat", "anthropic "+family+"-messages", "typesafe "+family+"-one"
		responses = append(responses, strconv.Quote(family+"-responses"))
		if family != "nameless" {
			prices += pricedModels(1000, family+"-chat", family+"-messages", family+"-one", family+"-responses")
		}
	}
	w := budgetGateway(t, adapters, "", prices, fmt.Sprintf(everyIngress, tokens))
	login, err := (&codexauth.Record{
		AccessToken: contract.NewCredential([]byte("test-access")), RefreshToken: contract.NewCredential([]byte("test-refresh")), IDToken: contract.NewCredential([]byte("test-id")),
		LastRefresh: time.Now().UTC(), AccountID: "chatgpt-test",
	}).AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(tokens, codexauth.Fingerprint(login)+".token"), string(login))
	write(t, filepath.Join(w.d.accounts, "codex.json"), fmt.Sprintf(`{"adapter":"codex","models":[%s],"credential":%q,"proxy":"direct","settings":{"base_url":%q}}`, strings.Join(responses, ","), login, w.up.URL))
	w.again(t)
	out, signed := &teamBudgets{budgetWorld: w}, w.signIn(t)
	out.send = func(path, body string) gjson.Result {
		t.Helper()
		a := w.fetch(t, "POST", "/admin/v1/"+path, signed(body))
		if a.status != http.StatusOK {
			t.Fatalf("%s: %d %s", path, a.status, a.body)
		}
		return gjson.Parse(a.body)
	}
	made := out.send("my/keys", `{"name":"laptop","bound_project":"~`+testAdminName+`"}`)
	out.key, out.keyID, out.userID = made.Get("key").Str, made.Get("item.id").Str, made.Get("item.owner_id").Str
	return out
}

func (w *teamBudgets) call(t *testing.T, model string) {
	t.Helper()
	w.up.on(model+"-chat", answered(2, 0))
	if status, body, err := postBodyAs(w.addr, w.key, fmt.Sprintf(budgetAsks["/v1/chat/completions"], model)); err != nil || status != http.StatusOK {
		t.Fatalf("a call for %s: %d %s %v", model, status, body, err)
	}
}

func (w *teamBudgets) refused(t *testing.T, family string, status int, code, message string, reset time.Time) {
	t.Helper()
	for path, ask := range budgetAsks {
		a := w.fetch(t, "POST", path, func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+w.key)
			r.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(ask, family)))
		})
		if got := gjson.Get(a.body, "[error.code,error.details.error_code,detail.code]").Raw; a.status != status || got != `["`+code+`"]` || !strings.Contains(a.body, strconv.Quote(message)[1:len(message)-1]) {
			t.Errorf("%s for %s: %d %s, want %d %s and %s", path, family, a.status, a.body, status, code, message)
		}
		advice, wait := "", 0.0
		if status == http.StatusTooManyRequests {
			advice, wait = "false", time.Until(reset).Seconds()
		}
		if seconds, err := strconv.ParseFloat(cmp.Or(a.header.Get("Retry-After"), "0"), 64); err != nil || math.Abs(seconds-wait) > 2 || a.header.Get("X-Should-Retry") != advice {
			t.Errorf("%s for %s: headers %v, want a wait of %.0f and %q", path, family, a.header, wait, advice)
		}
	}
}

func (w *teamBudgets) exceeded(t *testing.T, model string, full ...string) {
	t.Helper()
	slices.Sort(full)
	var last gjson.Result
	for _, id := range full {
		r := w.rule(t, id)
		if !r.Get("cap_reached").Bool() {
			t.Errorf("the budget is not used up: %s", r.Raw)
		}
		if r.Get("cycle_end").Str > last.Get("cycle_end").Str {
			last = r
		}
	}
	w.refused(t, model, http.StatusTooManyRequests, "budget_exceeded", `budget "`+last.Get("id").Str+`" (`, last.Get("cycle_end").Time())
}

func TestStoredBudgetsStackAndTakeEffectAtOnce(t *testing.T) {
	w := serveTeamBudgets(t, "opus", "opus-mini", "sonnet", "nameless")
	create := func(body string) string {
		t.Helper()
		made := w.send("budgets/create", "{"+body+"}")
		if got := w.rule(t, made.Get("id").Str); got.Get(budgetCounts).Raw != "[0,0,0,0]" || got.Get("cap").Raw != made.Get("cap").Raw {
			t.Fatalf("a new budget is not in force: %s, then %s", made.Raw, got.Raw)
		}
		return made.Get("id").Str
	}
	change := func(path, body, field, want string) {
		t.Helper()
		made := w.send("budgets/"+path, "{"+body+"}")
		if got := w.rule(t, made.Get("id").Str).Get(field).Raw; got != want || made.Get(field).Raw != want {
			t.Fatalf("%s: %s, then %s, want %s", path, made.Raw, got, want)
		}
	}
	week := create(`"user_id":"` + w.userID + `","metric":"list_cost","cap":20000,"cycle":"week"`)
	opus := create(`"user_id":"` + w.userID + `","model_pattern":"opus-*","metric":"list_cost","cap":8000,"cycle":"week"`)
	daily := create(`"key_id":"` + w.keyID + `","metric":"requests","cap":3,"cycle":"day"`)
	w.call(t, "opus")
	w.call(t, "opus-mini")
	w.exceeded(t, "opus", opus)
	w.call(t, "sonnet")
	w.expect(t, "three calls", map[string]string{week: "[12000,0,0,0]", opus: "[8000,0,0,0]", daily: "[3,0,0,0]"})
	w.exceeded(t, "sonnet", daily)
	w.exceeded(t, "opus-mini", daily, opus)
	change("update", `"id":"`+daily+`","cap":100`, "cap", "100")
	w.call(t, "sonnet")
	w.exceeded(t, "opus", opus)
	change("reset", `"id":"`+opus+`"`, budgetCounts, "[0,0,0,0]")
	w.call(t, "opus")
	w.expect(t, "five calls and a reset", map[string]string{week: "[20000,0,0,0]", opus: "[4000,0,0,0]", daily: "[5,0,0,0]"})
	w.exceeded(t, "sonnet", week)
	w.refused(t, "nameless", http.StatusForbidden, "model_unpriced", `model "nameless-`, time.Time{})

	t.Setenv("GODWIT_URL", "http://"+w.addr)
	t.Setenv(adminTokenEnv, w.adminServer.key)
	for _, args := range [][]string{{"budgets", "list"}, {"my", "budgets", "list"}} {
		for _, raw := range []string{"-json=false", "-json"} {
			var stdout, stderr bytes.Buffer
			if code := cli(t.Context(), append(args, raw), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), week) || !strings.Contains(stdout.String(), opus) || !strings.Contains(stdout.String(), daily) {
				t.Errorf("%v %s: exit %d\n%s%s", args, raw, code, &stdout, &stderr)
			}
		}
	}
	w.send("budgets/delete", `{"id":"`+week+`"}`)
	w.call(t, "sonnet")
	w.stop(t)
	w.again(t)
	w.expect(t, "the stored budgets after a restart", map[string]string{opus: "[4000,0,0,0]", daily: "[6,0,0,0]"})
}

func TestTheLastUnitGoesToOneCaller(t *testing.T) {
	const callers, limit = 100, 5
	w := budgetGateway(t, map[string]string{"a": "openai-compat m-last"}, "", "      models:\n"+pricedModels(1000, "m-last"),
		"      rules:\n        - {id: requests, metric: requests, cap: "+strconv.Itoa(limit)+", cycle: total}\n        - {id: tokens, metric: tokens, cap: 1000000, cycle: total}\n")
	w.again(t)
	var held []pricedReply
	for range limit {
		held = append(held, answered(2, 0).gated())
	}
	w.up.on("m-last", held...)
	statuses := make(chan int, callers)
	for range callers {
		go func() {
			status, _, err := postBodyAs(w.addr, callerKey, `{"model":"m-last","messages":[{"role":"user","content":"hi"}]}`)
			if err != nil {
				t.Error(err)
			}
			statuses <- status
		}()
	}
	for range callers - limit {
		if status := <-statuses; status != http.StatusTooManyRequests {
			t.Errorf("a call past the last unit got %d", status)
		}
	}
	w.expect(t, "the reservations of the calls in progress", map[string]string{"requests": fmt.Sprintf("[0,0,0,%d]", limit)})
	for _, reply := range held {
		<-reply.arrived
		close(reply.release)
	}
	for range limit {
		if status := <-statuses; status != http.StatusOK {
			t.Errorf("an admitted call got %d", status)
		}
	}
	w.expect(t, "no reservation left", map[string]string{"requests": fmt.Sprintf("[%d,0,0,0]", limit), "tokens": fmt.Sprintf("[%d,0,0,0]", 7*limit)})
}

func TestChangesDuringACall(t *testing.T) {
	const rules = "      rules: [{id: config, metric: tokens, cap: 1000000, cycle: total}]\n"
	w := budgetGateway(t, map[string]string{"talker": "anthropic m-continued"}, "", "      models:\n"+pricedModels(1000, "m-continued"), rules+"  - id: store-keys\n")
	w.again(t)
	signed := w.signIn(t)
	send := func(path, body string) string {
		t.Helper()
		a := w.fetch(t, "POST", "/admin/v1/budgets/"+path, signed("{"+body+"}"))
		if a.status != http.StatusOK {
			t.Fatalf("%s: %d %s", path, a.status, a.body)
		}
		return gjson.Get(a.body, "id").Str
	}
	kept, cleared := send("create", `"metric":"tokens","cap":1000000,"cycle":"month"`), send("create", `"metric":"list_cost","cap":1000000000,"cycle":"month"`)
	counted := func(id string) int64 { return w.rule(t, id).Get("used").Int() }
	w.across(t, "m-continued", 1, func() {
		if tokens, cost := counted(kept), counted(cleared); tokens != 70000 || cost != 70*million || w.rule(t, kept).Get("reserved").Int() == 0 {
			t.Errorf("after the first attempt: %d tokens, %d of cost", tokens, cost)
		}
		send("update", `"id":"`+kept+`","cap":1`)
		send("reset", `"id":"`+cleared+`"`)
		if r := w.rule(t, kept); !r.Get("cap_reached").Bool() || counted(cleared) != 0 {
			t.Errorf("the changes are not in force: %s", r.Raw)
		}
		atomicWrite(t, w.config, strings.Replace(readFile(t, w.config), rules, "      token_weights: {output: 10}\n"+strings.Replace(rules, "1000000", "200000", 1), 1))
		eventually(t, w.run, "the new weights", func() bool { return w.run.reloads() == 1 })
	})
	want := map[string]string{"config": "[160040,0,0,0]", kept: "[160040,0,0,0]", cleared: "[90008000,0,0,0]"}
	w.expect(t, "the call and the changes during it", want)
	if got := w.read(t, "budgets").Get("[token_weights.output,rules.#(id==config).cap]").Raw; got != `["10",200000]` {
		t.Errorf("in force after the reload: %s", got)
	}
	if status, body, err := postBodyAs(w.addr, callerKey, `{"model":"m-continued","messages":[{"role":"user","content":"hi"}]}`); err != nil || status != http.StatusTooManyRequests || !strings.Contains(body, kept) {
		t.Errorf("the next call: %d %s %v", status, body, err)
	}
	w.stop(t)
	w.again(t)
	w.expect(t, "the same after a restart", want)
}

func TestBudgetGatewayProcess(t *testing.T) {
	config := os.Getenv(budgetChildConfig)
	if config == "" {
		t.Skip("runs only as the child of the test below")
	}
	ctx, stop := signal.NotifyContext(t.Context(), syscall.SIGTERM)
	defer stop()
	if code := cli(ctx, []string{"serve", "-config", config}, io.Discard, os.Stderr); code != 0 {
		t.Fatal(code)
	}
}

func TestBudgetsAfterAnAbruptEnd(t *testing.T) {
	w := budgetGateway(t, map[string]string{"talker": "anthropic m-continued", "slow": "anthropic m-slow"}, "shutdown_wait: 1s\n", "      models:\n"+pricedModels(1000, "m-continued", "m-slow"), everyMetric("all"))
	calls := 0
	for _, end := range []os.Signal{os.Kill, syscall.SIGTERM, os.Kill} {
		child := exec.Cmd{Path: os.Args[0], Args: []string{os.Args[0], "-test.run=^TestBudgetGatewayProcess$"}, Env: append(os.Environ(), budgetChildConfig+"="+w.config)}
		r := &running{logs: &logBuf{}, done: make(chan error, 1)}
		child.Stderr = r.logs
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { r.done <- child.Wait() }()
		w.serve(t, r)
		w.expect(t, "the counts of the processes before", w.replayed(t))
		calls++
		w.across(t, "m-continued", calls, func() {})
		slow := claude(5, "o", claudeEnd).gated()
		w.up.on("m-slow", slow)
		cut := make(chan struct{})
		go func() { defer close(cut); _ = w.whole(context.Background(), "m-slow", nil, true) }()
		<-slow.arrived
		eventually(t, r, "the count lines on disk", func() bool {
			return strings.HasPrefix(w.replayed(t)["all.requests"], fmt.Sprintf("[%d,", calls)) && len(w.lines(t)) == 3*calls
		})
		if err := child.Process.Signal(end); err != nil {
			t.Fatal(err)
		}
		_ = r.wait(t, 10*time.Second)
		<-cut
		if got, want := w.replayed(t), totals(int64(160008000*calls), int64(160020*calls), int64(calls)); !maps.Equal(got, want) {
			t.Errorf("the log after %v has %v, want %v", end, got, want)
		}
	}
	w.again(t)
	w.expect(t, "the counts of all processes", w.replayed(t))
}

func TestALongOutageOfTheCountLog(t *testing.T) {
	const reply = `{"model":%q,"messages":[{"role":"user","content":"hi"}]}`
	for policy, status := range map[string]int{"degrade": http.StatusOK, "deny": http.StatusServiceUnavailable} {
		t.Run(policy, func(t *testing.T) {
			w := budgetGateway(t, map[string]string{"a": "openai-compat m-counted", "b": "openai-compat m-free"}, "", "      models:\n"+pricedModels(1000, "m-counted", "m-free"),
				"      on_write_error: "+policy+"\n      rules: [{id: counted, model_pattern: m-counted, metric: requests, cap: 1000, cycle: total}]\n")
			w.again(t)
			ask := func(model string, want int) {
				t.Helper()
				if want == http.StatusOK {
					w.up.on(model, answered(2, 0))
				}
				if got, body, err := postBodyAs(w.addr, callerKey, fmt.Sprintf(reply, model)); err != nil || got != want || want != http.StatusOK && !strings.Contains(body, `"budget_log_unwritable"`) {
					t.Errorf("a call for %s: %d %s %v, want %d", model, got, body, err, want)
				}
			}
			failing := func() bool { return w.read(t, "budgets").Get("count_log.failing_since").Str != "" }
			obstacle := filepath.Join(w.counts, "meta.json")
			if err := os.Mkdir(obstacle, 0o750); err != nil {
				t.Fatal(err)
			}
			ask("m-counted", http.StatusOK)
			eventually(t, w.run, "the outage", failing)
			for range 3 {
				ask("m-counted", status)
				ask("m-free", http.StatusOK)
			}
			if err := os.Remove(obstacle); err != nil {
				t.Fatal(err)
			}
			eventually(t, w.run, "the end of the outage", func() bool { return !failing() })
			ask("m-counted", http.StatusOK)
			want := map[string]string{"counted": map[string]string{"degrade": "[5,0,0,0]", "deny": "[2,0,0,0]"}[policy]}
			w.expect(t, "every admitted call", want)
			w.stop(t)
			w.again(t)
			w.expect(t, "every admitted call after a restart", want)
		})
	}
}

func TestTheRealBudgetsRefuseAnotherCurrency(t *testing.T) {
	b := deployBudgets(t, true)
	good := b.with(t, "PBCR")
	other := strings.Replace(good, "catalog_sync: false,", "catalog_sync: false, currency: EUR, display_currency: \"\", exchange_rates: {EUR: 0.9},", 1)
	other = strings.Replace(other, strconv.Quote(b.prices), strconv.Quote(t.TempDir()), 1)
	want := "keeps counts in USD in " + b.counts
	write(t, b.config, good)
	r := start(t, b.config)
	b.admin.addr = r.started(t)
	call := func(what string) {
		t.Helper()
		if status, body, err := postChat(b.admin.addr); err != nil || status != http.StatusOK {
			t.Fatalf("%s: %d %s %v", what, status, body, err)
		}
	}
	call("a call that fixes the currency")
	eventually(t, r, "the currency on disk", func() bool {
		raw, err := os.ReadFile(filepath.Join(b.counts, "meta.json"))
		return err == nil && gjson.GetBytes(raw, "currency").Str == "USD"
	})
	atomicWrite(t, b.config, other)
	eventually(t, r, "the refusal", func() bool { return len(r.records("ERROR", "configuration file refused")) == 1 })
	if got := r.records("ERROR", "configuration file refused")[0].Get("err").Str; !strings.Contains(got, want) || !strings.Contains(got, "costs in EUR") {
		t.Errorf("refused with %s", got)
	}
	call("a call after the refused reload")
	if got := gjson.Get(b.admin.fetch(t, "GET", "/admin/v1/budgets", b.admin.bearer).body, "rules.#(id==team-calls).used").Int(); got != 2 {
		t.Errorf("%d calls are counted, want both", got)
	}
	if err := r.stop(t, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), b.config, (&logBuf{}).logger(), io.Discard); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("run returned %v, want %q in it", err, want)
	}
	write(t, b.config, good)
	startAndWait(t, b.config).started(t)
}
