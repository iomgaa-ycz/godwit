package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const budgetLocksEnv = "GODWIT_BUDGET_TEST_LOCKS"

func TestTZDatabaseIsBuiltIn(t *testing.T) {
	main, err := build.ImportDir(".", 0)
	if err != nil || !slices.Contains(main.Imports, "time/tzdata") {
		t.Fatalf("godwit does not import time/tzdata: %v, %v", main.Imports, err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := []byte(readFile(t, path))
	const zone, header = "Asia/Shanghai", 30
	for at := 0; ; at++ {
		next := bytes.Index(program[at:], []byte(zone))
		if next < 0 {
			t.Fatalf("the program has no time zone file for %s", zone)
		}
		if at += next; at >= header && bytes.HasPrefix(program[at-header:], []byte("PK\x03\x04")) {
			break
		}
	}
	if _, err := time.LoadLocation(zone); err != nil {
		t.Fatal(err)
	}
}

type countingMeter struct {
	contract.Meter
	budgetstest.FakeState
}

type fakeBudgetsConfig struct {
	Dir, Currency string
	ListCost      []string
}

func (c fakeBudgetsConfig) apply(ctx contract.Ctx) error {
	if c.Dir != "" {
		release, err := filekit.Lock(filepath.Join(c.Dir, "budgets"))
		if err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		ctx.OnDispose(func() { _ = release() })
		if err := ctx.Go("writer", func(context.Context) error {
			return os.WriteFile(filepath.Join(c.Dir, "meta.json"), ctx.Config(), 0o600)
		}); err != nil {
			return fmt.Errorf("writer: %w", err)
		}
	}
	p := &countingMeter{FakeState: budgetstest.FakeState{Directory: c.Dir, Locked: c.Currency, Config: []budgetsapi.Rule{{ID: "calls", Metric: budgetsapi.MetricRequests}}}}
	for _, id := range c.ListCost {
		p.Config = append(p.Config, budgetsapi.Rule{ID: id, Metric: budgetsapi.MetricListCost, Cap: 987654321})
	}
	_, err := ctx.Registry().Meter(ctx.ID(), p)
	return errors.Join(err, ctx.Provide(budgetsapi.ServiceState, p))
}

func budgetsRuntime(t *testing.T) *pluginrt.Runtime {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	rt, err := pluginrt.NewWithHost([]contract.Manifest{
		{ID: "budgets", Slots: []string{"meter"}, Provides: []string{budgetsapi.ServiceState}, Apply: func(ctx contract.Ctx) error {
			var c fakeBudgetsConfig
			if err := json.Unmarshal(ctx.Config(), &c); err != nil {
				return fmt.Errorf("config: %w", err)
			}
			return c.apply(ctx)
		}},
		{ID: "pricing", Slots: []string{"meter"}, Provides: []string{pricingapi.ServiceTable}, Apply: func(ctx contract.Ctx) error {
			_, err := ctx.Registry().Meter(ctx.ID(), &countingMeter{})
			table := &pricingtest.FakeTable{Snapshot: pricingapi.State{Display: pricingapi.Display{Currency: "USD"}}, ListPrices: map[string]pricingapi.Price{"up": {}}}
			return errors.Join(err, ctx.Provide(pricingapi.ServiceTable, table))
		}},
	}, hook.NewGuard(log), log, pluginrt.Host{Reads: []string{budgetsapi.ServiceState, pricingapi.ServiceTable}})
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func publishedPlugins(rt *pluginrt.Runtime) string {
	set, release := rt.Acquire()
	defer release()
	return fmt.Sprint(set.Gen(), set.MemberIDs())
}

func budgetFiles(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range dirs {
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if text := readFile(t, path); text != "" || !strings.HasSuffix(path, ".lock") {
				out[path] = text
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestBudgetLocksProbe(t *testing.T) {
	locks := os.Getenv(budgetLocksEnv)
	if locks == "" {
		t.Skip("runs only as the child of the tests below")
	}
	for _, path := range filepath.SplitList(locks) {
		if _, err := filekit.Lock(strings.TrimSuffix(path, ".lock")); err != nil {
			t.Error(err)
		}
	}
}

func requireUnlocked(t *testing.T, patterns ...string) {
	t.Helper()
	var locks []string
	for _, pattern := range patterns {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		locks = append(locks, found...)
	}
	if len(locks) == 0 {
		t.Fatalf("no lock file matches %v", patterns)
	}
	child := exec.Cmd{Path: os.Args[0], Args: []string{os.Args[0], "-test.run=^TestBudgetLocksProbe$"}, Env: append(os.Environ(), budgetLocksEnv+"="+strings.Join(locks, string(filepath.ListSeparator)))}
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("a directory is still locked: %v\n%s", err, out)
	}
}

func TestBudgetChecksRunInOrderBeforeAnythingIsPublished(t *testing.T) {
	base, err := filekit.CanonicalDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	counts, state := filepath.Join(base, "counts"), filepath.Join(base, "admin")
	if err := errors.Join(os.Mkdir(counts, 0o750), os.Mkdir(state, 0o750)); err != nil {
		t.Fatal(err)
	}
	identities, err := store.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = identities.Close() }()
	write(t, filepath.Join(counts, "counts-2026-12.jsonl"), "old\n")
	costs := []string{"team-month", "eval-day"}
	entriesOf := func(plugins string, c fakeBudgetsConfig) (out []pluginrt.Entry) {
		config, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range strings.Fields(plugins) {
			out = append(out, pluginrt.Entry{ID: id, Config: config})
		}
		return out
	}
	stop := func(rt *pluginrt.Runtime) {
		stopPlugins(t.Context(), rt, left{}, slog.New(slog.DiscardHandler))
		if err := os.Remove(filepath.Join(counts, "meta.json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		plugins string
		config  fakeBudgetsConfig
		open    bool
		want    []string
	}{
		{"every fault", "budgets pricing", fakeBudgetsConfig{state, "EUR", costs}, false, []string{`"pricing" is listed after plugin "budgets"`}},
		{"no pricing", "budgets", fakeBudgetsConfig{state, "EUR", costs}, false, []string{`"pricing" is not enabled: team-month, eval-day`}},
		{"another currency", "pricing budgets", fakeBudgetsConfig{state, "EUR", costs}, false, []string{"keeps counts in EUR in " + state, "records costs in USD", "another directory"}},
		{"another currency in memory", "pricing budgets", fakeBudgetsConfig{"", "EUR", costs}, false, []string{"EUR in memory", "costs in USD", "restart Godwit"}},
		{"the management directory", "pricing budgets", fakeBudgetsConfig{state, "USD", costs}, false, []string{state, "admin.state_dir"}},
		{"the management directory without pricing", "budgets", fakeBudgetsConfig{state, "EUR", nil}, false, []string{state, "admin.state_dir"}},
		{"no management", "pricing budgets", fakeBudgetsConfig{state, "EUR", costs}, true, []string{"keeps counts in EUR"}},
		{"faults without the plugin", "pricing", fakeBudgetsConfig{}, false, nil},
		{"counts without pricing", "budgets", fakeBudgetsConfig{counts, "EUR", nil}, false, nil},
		{"the same currency", "pricing budgets", fakeBudgetsConfig{counts, "USD", costs}, false, nil},
		{"no currency yet", "pricing budgets", fakeBudgetsConfig{counts, "", costs}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				managed := identities
				if tc.open {
					managed = nil
				}
				check, err := checkBudgets(managed)
				if err != nil {
					t.Fatal(err)
				}
				entries := entriesOf(tc.plugins, tc.config)
				for _, reload := range []bool{false, true} {
					rt := budgetsRuntime(t)
					if reload {
						if err := startPlugins(rt, entriesOf("pricing budgets", fakeBudgetsConfig{Dir: counts, Currency: "USD"}), check); err != nil {
							t.Fatal(err)
						}
					}
					synctest.Wait()
					before, inForce := budgetFiles(t, base), publishedPlugins(rt)
					err = startPlugins(rt, entries, check)
					synctest.Wait()
					after, published := budgetFiles(t, base), publishedPlugins(rt)
					stop(rt)
					if len(tc.want) == 0 {
						if err != nil || published == inForce || tc.config.Dir != "" && after[filepath.Join(counts, "meta.json")] != string(entries[0].Config) {
							t.Fatalf("reload %t: %v with %s and the files %v", reload, err, published, after)
						}
						continue
					}
					if published != inForce || !maps.Equal(before, after) {
						t.Fatalf("reload %t: a refusal published %s and left %v", reload, published, after)
					}
					for _, text := range tc.want {
						if err == nil || !strings.Contains(err.Error(), text) || strings.Contains(err.Error(), "987654321") {
							t.Fatalf("reload %t: got %v, want %q in it", reload, err, text)
						}
					}
				}
			})
		})
	}
	requireUnlocked(t, filepath.Join(counts, "budgets.lock"), filepath.Join(state, "budgets.lock"))
	if err := startPlugins(budgetsRuntime(t), []pluginrt.Entry{{ID: "budgets", Config: []byte(`[]`)}}, nil); err == nil || !strings.Contains(err.Error(), `plugin "budgets" is failed`) {
		t.Fatalf("a plugin that failed: %v", err)
	}
}

type budgetDeployment struct {
	deployment
	counts, prices, state string
	admin                 adminServer
}

func deployBudgets(t *testing.T, managed bool) *budgetDeployment {
	t.Helper()
	up, _ := upstream(t, nil)
	b := &budgetDeployment{deployment: deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(up.URL)})}
	b.counts, b.prices = filepath.Join(b.dir, "budgets"), filepath.Join(b.dir, "pricing")
	for _, dir := range []string{b.counts, b.prices} {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "kept.txt"), "kept in "+dir)
	}
	adminYAML, key := adminConfig(t)
	b.admin.key = key
	b.state = gjson.Parse(strings.TrimPrefix(adminYAML, "admin:\n  state_dir: ")).Str
	if managed {
		write(t, b.config, adminYAML+readFile(t, b.config))
	}
	return b
}

func (b *budgetDeployment) with(t *testing.T, plugins string) string {
	t.Helper()
	head, _, _ := strings.Cut(readFile(t, b.config), "  - id: budgets\n")
	head, _, _ = strings.Cut(head, "  - id: pricing\n")
	pricing := "  - id: pricing\n    config: {dir: " + strconv.Quote(b.prices) + ", catalog_sync: false, fx_sync: false, models: {test-model: {input: 1, output: 1, cache_read: 1, cache_write: 1}}}\n"
	return head + strings.NewReplacer("P", pricing, "B", "  - id: budgets\n    config:\n      dir: ", "C", strconv.Quote(b.counts)+"\n", "S", strconv.Quote(b.state)+"\n",
		"R", "      rules: [{id: team-spend, metric: list_cost, cap: 987654.321, cycle: month}, {id: team-calls, metric: requests, cap: 9, cycle: day}]\n").Replace(plugins)
}

var refusedBudgets = []struct {
	name, plugins, want string
	managed             bool
}{
	{"order", "BCRP", `"pricing" is listed after plugin "budgets"`, false},
	{"no pricing", "BCR", `"pricing" is not enabled: team-spend`, false},
	{"order with management", "BSRP", `"pricing" is listed after plugin "budgets"`, true},
	{"the management directory", "PBSR", "admin.state_dir", true},
}

func TestStartupRefusedByBudgetsLeavesNothingBehind(t *testing.T) {
	var locks []string
	top := t
	for _, tc := range refusedBudgets {
		t.Run(tc.name, func(t *testing.T) {
			b := deployBudgets(top, tc.managed)
			write(t, b.config, b.with(t, tc.plugins))
			before, logs := budgetFiles(t, b.dir, b.state), &logBuf{}
			synctest.Test(t, func(t *testing.T) {
				if err := run(t.Context(), b.config, logs.logger(), io.Discard); err == nil || !strings.Contains(err.Error(), "config file "+b.config) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "987654") {
					t.Fatalf("run returned %v, want %q in it", err, tc.want)
				}
			})
			if after := budgetFiles(t, b.dir, b.state); !maps.Equal(before, after) || strings.Contains(logs.String(), "987654") {
				t.Fatalf("files %v, before %v\nlog: %s", after, before, logs)
			}
			write(t, b.config, b.with(t, "PBCR"))
			startAndWait(t, b.config).started(t)
			locks = append(locks, filepath.Join(b.prices, "*.lock"), filepath.Join(b.counts, "*.lock"))
		})
	}
	requireUnlocked(t, locks...)
}

func TestReloadRefusedByBudgetsKeepsWhatIsInForce(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(fmt.Sprintf("management %t", managed), func(t *testing.T) {
			b := deployBudgets(t, managed)
			good := b.with(t, "PBCR")
			write(t, b.config, good)
			r := startAndWait(t, b.config)
			b.admin.addr, b.admin.run = r.started(t), r
			before, routines, tries := budgetFiles(t, b.counts, b.prices, b.state), runtime.NumGoroutine(), 0
			for _, tc := range refusedBudgets {
				if tc.managed && !managed {
					continue
				}
				tries++
				atomicWrite(t, b.config, b.with(t, tc.plugins))
				eventually(t, r, tc.name+" refused", func() bool { return len(r.records("ERROR", "configuration file refused")) == tries })
				if got := r.records("ERROR", "configuration file refused")[tries-1].Get("err").Str; !strings.Contains(got, tc.want) || strings.Contains(got, "987654") {
					t.Errorf("%s: refused with %s", tc.name, got)
				}
				eventually(t, r, "no goroutine left behind", func() bool { return runtime.NumGoroutine() <= routines })
				if after := budgetFiles(t, b.counts, b.prices, b.state); !maps.Equal(before, after) {
					t.Errorf("%s: files %v, before %v", tc.name, after, before)
				}
			}
			if status, body, err := postChat(b.admin.addr); err != nil || status != 200 || r.reloads() != 0 {
				t.Fatalf("a call after the refusals: %d %s %v, %d reloads", status, body, err, r.reloads())
			}
			atomicWrite(t, b.config, strings.Replace(good, "cap: 9,", "cap: 10,", 1))
			eventually(t, r, "the corrected configuration", func() bool { return r.reloads() == 1 })
		})
	}
}

func TestBudgetsHostGivesOnlyWhatIsInForce(t *testing.T) {
	bare := &budgetsHost{}
	_, _, known := bare.KeyLineage("key_a")
	_, served := bare.ServedModel("a", "up")
	empty := bare.StoredRules()
	if prices, currency, ok := bare.ListPrices(); prices != nil || currency != "" || ok || known || served || bare.Routes("m") != nil || !bare.ProcessStart().IsZero() || bare.StoredRules() != empty || len(empty.Rules) != 0 {
		t.Fatal("a host without anything behind it answers")
	}
	identities, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = identities.Close() }()
	accounts, err := account.New([]account.Account{
		{ID: "a", Adapter: "x", Models: []string{"m"}, UpstreamNames: map[string]string{"m": "up"}}, {ID: "tpl", Adapter: "x", Models: []string{"m"}, UpstreamNames: map[string]string{"m": "up"}, Template: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	host, rt, now := &budgetsHost{identities: identities}, budgetsRuntime(t), time.Now()
	host.serve(rt, accounts)
	host.SetProcessStart(now)
	if _, _, ok := host.ListPrices(); ok {
		t.Fatal("prices without a price table")
	}
	if err := startPlugins(rt, []pluginrt.Entry{{ID: "pricing"}}, everyCheck()); err != nil {
		t.Fatal(err)
	}
	prices, currency, ok := host.ListPrices()
	if _, every := prices.(pricingapi.Prices); every || !ok || currency != "USD" {
		t.Fatalf("list prices %T in %q, %t", prices, currency, ok)
	}
	if _, priced := prices.ListPrice("up"); !priced {
		t.Fatal("the list price is missing")
	}
	model, served := host.ServedModel("tpl", "up")
	if routes := host.Routes("M"); !slices.Equal(routes, []budgetsapi.Route{{Account: "a", UpstreamModel: "up"}}) || model != "m" || !served || !host.ProcessStart().Equal(now) || host.StoredRules() != identities.StoredBudgets() {
		t.Fatalf("routes %v, model %q", routes, model)
	}
	stopPlugins(t.Context(), rt, left{}, slog.New(slog.DiscardHandler))
	if _, _, ok := host.ListPrices(); ok {
		t.Fatal("prices of a stopped plugin")
	}
}

func TestBudgetsAreServedAndUnpricedRulesAreReported(t *testing.T) {
	b := deployBudgets(t, true)
	identities, err := store.Open(b.state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := identities.CreateBudget(budgetsapi.Rule{Metric: budgetsapi.MetricListCost, Cap: 987654321, CapCurrency: "USD", Cycle: budgetsapi.CycleDay}, store.BudgetCatalog{}, store.BudgetActor{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := identities.Close(); err != nil {
		t.Fatal(err)
	}
	write(t, b.config, b.with(t, ""))
	r := startAndWait(t, b.config)
	b.admin.addr = r.started(t)
	expect := func(stage string, enabled bool, status, warnings int) {
		t.Helper()
		if a := b.admin.fetch(t, "GET", "/admin/v1/capabilities", b.admin.bearer); gjson.Get(a.body, "features.budgets").Raw != strconv.FormatBool(enabled) {
			t.Errorf("%s: capabilities %s", stage, a.body)
		}
		if a := b.admin.fetch(t, "GET", "/admin/v1/budgets", b.admin.bearer); a.status != status || strings.Contains(a.body, `"budgets_unavailable"`) == enabled || enabled && gjson.Get(a.body, "timezone").Str != "Local" {
			t.Errorf("%s: budgets %d %s", stage, a.status, a.body)
		}
		eventually(t, r, stage, func() bool { return len(r.records("WARN", "stored list_cost budgets cannot be counted")) == warnings })
	}
	expect("off", false, 503, 0)
	atomicWrite(t, b.config, b.with(t, "BC"))
	eventually(t, r, "budgets enabled", func() bool { return r.reloads() == 1 })
	expect("without pricing", true, 200, 1)
	atomicWrite(t, b.config, b.with(t, "PBC"))
	eventually(t, r, "pricing enabled", func() bool { return r.reloads() == 2 })
	expect("with pricing", true, 200, 1)
	if strings.Contains(r.logs.String(), "987654321") || len(r.records("WARN", "service is provided but")) != 0 {
		t.Fatalf("log: %s", r.logs)
	}
}
