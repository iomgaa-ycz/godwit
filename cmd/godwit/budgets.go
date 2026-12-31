package main

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const (
	pricingPlugin = "pricing"
	budgetsPlugin = "budgets"
)

type budgetsHost struct {
	identities *store.Store
	start      atomic.Pointer[time.Time]
	runtime    atomic.Pointer[pluginrt.Runtime]
	accounts   atomic.Pointer[account.Table]
}

var (
	_ budgetsapi.Host = (*budgetsHost)(nil)

	noStoredBudgets budgetsapi.StoredRules
)

func (h *budgetsHost) SetProcessStart(at time.Time) { h.start.Store(&at) }

func (h *budgetsHost) serve(rt *pluginrt.Runtime, accounts *account.Table) {
	h.runtime.Store(rt)
	h.accounts.Store(accounts)
}

func (h *budgetsHost) ProcessStart() time.Time {
	if at := h.start.Load(); at != nil {
		return *at
	}
	return time.Time{}
}

func (h *budgetsHost) StoredRules() *budgetsapi.StoredRules {
	if h.identities == nil {
		return &noStoredBudgets
	}
	return h.identities.StoredBudgets()
}

func (h *budgetsHost) KeyLineage(keyID string) (parentID, userID string, ok bool) {
	if h.identities == nil {
		return "", "", false
	}
	return h.identities.KeyLineage(keyID)
}

func (h *budgetsHost) Routes(model string) []budgetsapi.Route {
	accounts := h.accounts.Load()
	if accounts == nil {
		return nil
	}
	served := accounts.ModelRoutes(model)
	out := make([]budgetsapi.Route, len(served))
	for i, r := range served {
		out[i] = budgetsapi.Route{Account: r.Account, UpstreamModel: r.Upstream}
	}
	return out
}

func (h *budgetsHost) ServedModel(accountID, upstreamModel string) (string, bool) {
	accounts := h.accounts.Load()
	if accounts == nil {
		return "", false
	}
	return accounts.ServedModel(accountID, upstreamModel)
}

type listPrices struct{ budgetsapi.ListPrices }

func (h *budgetsHost) ListPrices() (prices budgetsapi.ListPrices, currency string, ok bool) {
	rt := h.runtime.Load()
	if rt == nil {
		return nil, "", false
	}
	ok = readService(rt, pricingapi.ServiceTable, func(t pricingapi.Table) {
		var every pricingapi.Prices
		every, currency = t.CurrentPrices()
		prices = listPrices{every}
	})
	return prices, currency, ok
}

func budgetsConfig(rt *pluginrt.Runtime, accounts *account.Table) admin.BudgetsConfig {
	return admin.BudgetsConfig{
		State:  func(read func(budgetsapi.State)) bool { return readService(rt, budgetsapi.ServiceState, read) },
		Models: accounts,
	}
}

type pluginCheck = func(*pluginrt.Set) error

func startPlugins(rt *pluginrt.Runtime, entries []pluginrt.Entry, check pluginCheck) error {
	prepared, err := rt.Prepare(entries)
	if err != nil {
		return fmt.Errorf("prepare the plugins: %w", err)
	}
	if err = prepared.CheckActive(entries); err == nil {
		err = check(prepared.Set())
	}
	if err != nil {
		return errors.Join(err, prepared.Discard())
	}
	if err := prepared.Commit(); err != nil {
		return fmt.Errorf("publish the plugins: %w", err)
	}
	return nil
}

func everyCheck(checks ...pluginCheck) pluginCheck {
	return func(set *pluginrt.Set) error {
		for _, check := range checks {
			if err := check(set); err != nil {
				return err
			}
		}
		return nil
	}
}

func checkBudgets(identities *store.Store) (pluginCheck, error) {
	if identities == nil {
		return checkBudgetsPricing, nil
	}
	stateDir, err := filekit.CanonicalDir(identities.Dir())
	if err != nil {
		return nil, fmt.Errorf("management state directory: %w", err)
	}
	return everyCheck(checkBudgetsPricing, func(set *pluginrt.Set) error {
		if budgets, ok := serviceOf[budgetsapi.State](set, budgetsapi.ServiceState); ok && budgets.Dir() == stateDir {
			return fmt.Errorf("plugin %q writes to %s, which is also admin.state_dir; give it a directory of its own", budgetsPlugin, stateDir)
		}
		return nil
	}), nil
}

func checkBudgetsPricing(set *pluginrt.Set) error {
	budgets, ok := serviceOf[budgetsapi.State](set, budgetsapi.ServiceState)
	if !ok {
		return nil
	}
	meters := set.Meter()
	at := func(id string) int {
		return slices.IndexFunc(meters, func(p hook.Part[contract.Meter]) bool { return p.PluginID == id })
	}
	if counts := at(budgetsPlugin); counts >= 0 && at(pricingPlugin) > counts {
		return fmt.Errorf("plugin %q is listed after plugin %q; list %q first, because %q reads the cost it records for each attempt", pricingPlugin, budgetsPlugin, pricingPlugin, budgetsPlugin)
	}
	table, priced := serviceOf[pricingapi.Table](set, pricingapi.ServiceTable)
	if !priced {
		if ids := listCostIDs(budgets.ConfigRules()); len(ids) != 0 {
			return fmt.Errorf("plugin %q has budgets with metric %s but plugin %q is not enabled: %s", budgetsPlugin, budgetsapi.MetricListCost, pricingPlugin, strings.Join(ids, ", "))
		}
		return nil
	}
	_, currency := table.CurrentPrices()
	switch locked := budgets.DirCurrency(); {
	case locked == "" || locked == currency:
		return nil
	case budgets.Dir() == "":
		return fmt.Errorf("plugin %q keeps counts in %s in memory but plugin %q now records costs in %s; restart Godwit to change the currency", budgetsPlugin, locked, pricingPlugin, currency)
	default:
		return fmt.Errorf("plugin %q keeps counts in %s in %s but plugin %q now records costs in %s; give plugin %q another directory", budgetsPlugin, locked, budgets.Dir(), pricingPlugin, currency, budgetsPlugin)
	}
}

func listCostIDs(rules []budgetsapi.Rule) (ids []string) {
	for _, r := range rules {
		if r.Metric == budgetsapi.MetricListCost {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func warnUnpricedBudgets(log *slog.Logger, rt *pluginrt.Runtime, host budgetsapi.Host) {
	set, release := rt.Acquire()
	defer release()
	_, counted := serviceOf[budgetsapi.State](set, budgetsapi.ServiceState)
	_, priced := serviceOf[pricingapi.Table](set, pricingapi.ServiceTable)
	if !counted || priced {
		return
	}
	if ids := listCostIDs(host.StoredRules().Rules); len(ids) != 0 {
		log.Warn("stored list_cost budgets cannot be counted because the pricing plugin is not enabled", "budgets", len(ids))
	}
}
