package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const pricedAccountsProbe = "priced-accounts-probe"

type failingTable struct{ pricingapi.Table }

func (failingTable) State(time.Time) pricingapi.State { panic("fixture price table failure") }

func init() {
	contract.Register(contract.Manifest{ID: pricedAccountsProbe, Slots: []string{}, Provides: []string{pricingapi.ServiceTable}, Apply: func(ctx contract.Ctx) error {
		var config struct{ Accounts []string }
		if err := json.Unmarshal(ctx.Config(), &config); err != nil {
			return errors.Join(errors.New("priced accounts probe"), err)
		}
		return ctx.Provide(pricingapi.ServiceTable, &pricingtest.FakeTable{Snapshot: pricingapi.State{Configured: config.Accounts}})
	}})
}

func pricedAccounts(names string) string {
	return fmt.Sprintf("  - id: %s\n    config:\n      accounts: [%s]\n", pricedAccountsProbe, names)
}

func pricingHost(t *testing.T, value any, log *slog.Logger) *pluginrt.Runtime {
	t.Helper()
	m := contract.Manifest{ID: "host-pricing-test", Slots: []string{}, Provides: []string{pricingapi.ServiceTable}, Apply: func(ctx contract.Ctx) error {
		return ctx.Provide(pricingapi.ServiceTable, value)
	}}
	rt, err := pluginrt.New([]contract.Manifest{m}, hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := rt.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	if value != nil {
		if err := rt.Reconcile([]pluginrt.Entry{{ID: m.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	return rt
}

func TestHostPricingLookup(t *testing.T) {
	accounts, err := account.New([]account.Account{
		{ID: "a", Adapter: "x", Models: []string{"m"}, Credential: contract.NewCredential([]byte("fake-pricing-key"))}, {ID: "tpl", Adapter: "x", Models: []string{"m"}, Template: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	table := &pricingtest.FakeTable{Snapshot: pricingapi.State{Configured: []string{"tpl", "gone", "a"}}}
	for _, tc := range []struct {
		name  string
		value any
		found bool
		level string
	}{
		{"missing", nil, false, ""}, {"wrong type", 42, false, ""}, {"table", table, true, "WARN"}, {"failing table", failingTable{table}, true, "ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs strings.Builder
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			pricing := pricingConfig(pricingHost(t, tc.value, slog.New(slog.DiscardHandler)), accounts)
			var got pricingapi.Table
			if found := pricing.Table(func(read pricingapi.Table) { got = read }); found != tc.found || found != (got != nil) {
				t.Fatalf("found %t, table %v", found, got)
			}
			warnUnknownPricedAccounts(log, pricing)
			record := gjson.Parse(logs.String())
			if strings.Count(logs.String(), "\n") != map[bool]int{true: 1}[tc.found] || record.Get("level").Str != tc.level || tc.level == "WARN" && record.Get("account").Str != "gone" {
				t.Fatalf("log %s", logs.String())
			}
		})
	}
}

func TestRunWarnsAboutPricedAccountsThatDoNotExist(t *testing.T) {
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins+pricedAccounts("gone-2, a, tpl, gone-1"), map[string]string{
		"a": accountFile(up.URL), "tpl": `{"adapter":"openai-compat","models":["test-model"],"template":true,"settings":{"base_url":"` + up.URL + `/v1"}}`,
	})
	r := startAndWait(t, d.config)
	r.started(t)
	var want []string
	expect := func(what string, reloads int, more ...string) {
		t.Helper()
		want = append(want, more...)
		var got []string
		eventually(t, r, what, func() bool {
			got = got[:0]
			for _, rec := range r.records("WARN", "pricing configuration names an account that does not exist") {
				got = append(got, rec.Get("account").Str)
			}
			return r.reloads() == reloads && len(got) >= len(want)
		})
		if !slices.Equal(got, want) {
			t.Fatalf("%s: warned about %v, want %v", what, got, want)
		}
	}
	expect("the warnings at startup", 0, "gone-1", "gone-2")
	atomicWrite(t, filepath.Join(d.accounts, "gone-1.json"), accountFile(up.URL))
	expect("the warning after an account was added", 1, "gone-2")
	atomicWrite(t, d.config, strings.Replace(readFile(t, d.config), "[gone-2, a, tpl, gone-1]", "[a, gone-3]", 1))
	expect("the warning after the configuration changed", 2, "gone-3")
}

func TestRunAnswersPricing(t *testing.T) {
	up, _ := upstream(t, nil)
	for name, tc := range map[string]struct {
		plugins, enabled, code string
		status                 int
	}{
		"off": {allPlugins, `"pricing":false`, `"pricing_unavailable"`, 503},
		"on":  {allPlugins + "  - id: pricing\n    config: " + string(pricingtest.Config()) + "\n", `"pricing":true`, `"ledger_unavailable"`, 200},
	} {
		t.Run(name, func(t *testing.T) {
			d := deploy(t, "127.0.0.1:0", tc.plugins, map[string]string{"a": accountFile(up.URL)})
			adminYAML, key := adminConfig(t)
			write(t, d.config, readFile(t, d.config)+adminYAML)
			r := startAndWait(t, d.config)
			s := adminServer{addr: r.started(t), key: key, run: r}
			if a := s.fetch(t, "GET", "/admin/v1/capabilities", s.bearer); !strings.Contains(a.body, tc.enabled) {
				t.Fatalf("capabilities %s", a.body)
			}
			if a := s.fetch(t, "GET", "/admin/v1/calls?sort_by=cost", s.bearer); a.status != 503 || !strings.Contains(a.body, tc.code) {
				t.Fatalf("calls by cost: %d %s", a.status, a.body)
			}
			a := s.fetch(t, "GET", "/admin/v1/pricing", s.bearer)
			if a.status != tc.status {
				t.Fatalf("pricing: %d %s", a.status, a.body)
			}
			if tc.status == 200 && (gjson.Get(a.body, "currency").Str != "USD" || gjson.Get(a.body, "models.#").Int() != 1 || gjson.Get(a.body, "models.0.upstream_model").Str != "test-model" || gjson.Get(a.body, "models.0.accounts.0.account").Str != "a") {
				t.Fatalf("pricing: %s", a.body)
			}
		})
	}
}
