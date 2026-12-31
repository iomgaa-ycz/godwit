package admin

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/api/admin/admintest"
	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const standardBudgets = `all-month-spend config - - list_cost 500000000 USD month warn Observe first
eval-7h-requests config project:eval - requests 40 - hours:7 enforce
bud_global_total admin - - tokens 9007199254740991 - total enforce Everything from the first day on
bud_gone_month admin project:gone - requests 1000 - month enforce
bud_hidden_week admin project:hidden vip-* list_cost 3000000 USD week enforce
bud_shared_week admin project:shared re:(m|vip).* tokens 200000000 - week enforce Covers vip-model too
bud_alice_day admin user:alice n list_cost 2000000 USD day enforce Trial of n
bud_bob_month admin user:bob - list_cost 50000000 USD month enforce
bud_carol_week admin user:carol - requests 70 - week enforce
bud_alice_eval admin user:alice,project:eval - requests 300 - month warn
bud_alice_shared admin user:alice,project:shared vip-* tokens 5000 - day enforce
bud_bob_key_own member key:bob-key - requests 20 - day enforce Night runs
bud_ci_none member key:ci gpt-* requests 10 - week enforce
bud_laptop_admin admin key:laptop re:(m|fast|vip-model) requests 100 - day enforce Reviewed on Monday
bud_laptop_eur member key:laptop - list_cost 10000000 EUR month enforce
bud_laptop_own member key:laptop N* list_cost 8000000 USD week enforce Keep some for Friday
bud_laptop_re member key:laptop re:(m|n) tokens 3000000 - day enforce
bud_old_admin admin key:old - tokens 1000 - month enforce
bud_old_own member key:old - requests 5 - total enforce
bud_root_own member key:root - requests 200 - week enforce`

const settingsBudgets = `team-total config - * tokens 1000000 - total enforce
team-b-day config key:team-b - requests 0 - day enforce Closed for now
bud_gone_spend admin project:gone - list_cost 6000000 USD month enforce
bud_alice_month admin user:alice M tokens 900000 - month enforce`

const degradedBudgets = `bud_n_week admin - re:n list_cost 7000000 USD week warn`

func parseBudget(t *testing.T, h *Handler, row string) budgetsapi.Rule {
	t.Helper()
	f := strings.SplitN(row, " ", 10)
	if len(f) < 9 {
		t.Fatalf("budget row %q", row)
	}
	value := func(s string) string { return strings.TrimPrefix(s, "-") }
	limit, err := strconv.ParseInt(f[5], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	created := stateFixtureNow.Add(-15 * time.Hour)
	r := budgetsapi.Rule{ID: f[0], Origin: budgetsapi.OriginStore, ManagedBy: f[1], ModelPattern: value(f[3]), Metric: f[4], Cap: limit, CapCurrency: value(f[6]), Enforce: f[8] == "enforce", CreatedAt: created, UpdatedAt: created}
	if r.ManagedBy == "config" {
		r.Origin, r.ManagedBy, r.CreatedAt, r.UpdatedAt = budgetsapi.OriginConfig, budgetsapi.ManagedByAdmin, time.Time{}, time.Time{}
	}
	cycle, hours, _ := strings.Cut(f[7], ":")
	r.Cycle = cycle
	r.CycleHours, _ = strconv.Atoi(hours)
	if len(f) == 10 {
		r.Note = f[9]
	}
	for _, part := range strings.Split(value(f[2]), ",") {
		switch kind, name, _ := strings.Cut(part, ":"); {
		case kind == "project":
			r.Project = name
		case kind == "user":
			r.UserID = userNamed(t, h, name).ID
		case name == "team-b":
			r.KeyID = name
		case kind == "key":
			r.KeyID = keyNamed(t, h, name).ID
		}
	}
	switch r.ID {
	case "bud_laptop_own":
		r.CreatedAt, r.UpdatedAt = stateFixtureNow.Add(-20*time.Hour), stateFixtureNow.Add(-17*time.Hour-30*time.Minute+250*time.Millisecond)
	case "bud_old_own":
		r.CreatedAt = stateFixtureNow.Add(-22*time.Hour - 30*time.Minute)
		r.UpdatedAt = r.CreatedAt
	}
	return r
}

type countingBudgets struct {
	h        *Handler
	config   []budgetsapi.Rule
	settings budgetsapi.View
	counts   map[string]budgetsapi.RuleState
	currency string
}

func budgetCycle(r budgetsapi.Rule, now time.Time, zone *time.Location) (start, end time.Time) {
	local := now.In(zone)
	midnight := func(month time.Month, day int) time.Time {
		return time.Date(local.Year(), month, day, 0, 0, 0, 0, zone)
	}
	switch r.Cycle {
	case budgetsapi.CycleHours:
		span, epoch := time.Duration(r.CycleHours)*time.Hour, time.Unix(0, 0)
		start = epoch.Add(now.Sub(epoch).Truncate(span))
		return start, start.Add(span)
	case budgetsapi.CycleDay:
		return midnight(local.Month(), local.Day()), midnight(local.Month(), local.Day()+1)
	case budgetsapi.CycleWeek:
		monday := local.Day() - int(local.Weekday()+6)%7
		return midnight(local.Month(), monday), midnight(local.Month(), monday+7)
	case budgetsapi.CycleMonth:
		return midnight(local.Month(), 1), midnight(local.Month()+1, 1)
	}
	return r.CreatedAt, time.Time{}
}

func (b *countingBudgets) View() budgetsapi.View {
	out, stored, now := b.settings, b.h.store.StoredBudgets(), b.h.now()
	zone, err := time.LoadLocation(out.Timezone)
	if err != nil {
		panic(err)
	}
	for _, r := range slices.Concat(stored.Rules, b.config) {
		s, counted := b.counts[r.ID]
		if !counted {
			s.CycleStart, s.CycleEnd = budgetCycle(r, now, zone)
			s.CountedSince, s.Backfilling = s.CycleStart, r.Cycle != budgetsapi.CycleTotal && s.CycleStart.Before(now)
		}
		if at := stored.Resets[r.ID]; at.After(s.CountedSince) {
			s = budgetsapi.RuleState{CycleStart: s.CycleStart, CycleEnd: s.CycleEnd, CountedSince: at, Reserved: s.Reserved}
		}
		s.Rule, s.CapReached = r, s.Used+s.Reserved >= r.Cap
		switch {
		case r.Metric != budgetsapi.MetricListCost:
		case b.currency == "":
			s.Problem = budgetsapi.ProblemPricingUnavailable
		case r.CapCurrency != b.currency:
			s.Problem = budgetsapi.ProblemCurrencyChanged
		}
		out.Rules = append(out.Rules, s)
	}
	return out
}

func (b *countingBudgets) ConfigRules() []budgetsapi.Rule { return b.config }
func (b *countingBudgets) Dir() string                    { return "" }
func (b *countingBudgets) DirCurrency() string            { return b.currency }

var budgetCases = sync.OnceValues(admintest.Cases)

func countsOf(t *testing.T, id string) map[string]budgetsapi.RuleState {
	t.Helper()
	cases, err := budgetCases()
	i := slices.IndexFunc(cases, func(c admintest.Case) bool { return c.ID == id })
	if err != nil || i < 0 {
		t.Fatalf("no case %q: %v", id, err)
	}
	var body struct {
		Rules []struct {
			ID               string    `json:"id"`
			CycleStart       time.Time `json:"cycle_start"`
			CycleEnd         time.Time `json:"cycle_end"`
			CountedSince     time.Time `json:"counted_since"`
			Used             int64     `json:"used"`
			Reserved         int64     `json:"reserved"`
			Estimated        int64     `json:"estimated"`
			UnpricedAttempts int64     `json:"unpriced_attempts"`
			WouldRejectCalls int64     `json:"would_reject_calls"`
			Backfilling      bool      `json:"backfilling"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(cases[i].Expect.Body, &body); err != nil {
		t.Fatal(err)
	}
	out := map[string]budgetsapi.RuleState{}
	for _, r := range body.Rules {
		out[r.ID] = budgetsapi.RuleState{CycleStart: r.CycleStart, CycleEnd: r.CycleEnd, CountedSince: r.CountedSince, Used: r.Used, Reserved: r.Reserved, Estimated: r.Estimated, UnpricedAttempts: r.UnpricedAttempts, WouldRejectCalls: r.WouldRejectCalls, Backfilling: r.Backfilling}
	}
	return out
}

func storeBudgets(t *testing.T, h *Handler, rules []budgetsapi.Rule) {
	t.Helper()
	dir := h.store.Dir()
	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Seq uint64 `json:"seq"`
	}
	files, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = files.Close() }()
	raw, err := files.ReadFile("snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	log, err := files.OpenFile("audit.jsonl", os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	encoder := json.NewEncoder(log)
	write := func(at time.Time, op string, fields map[string]any) {
		snapshot.Seq++
		fields["seq"], fields["at"], fields["op"] = snapshot.Seq, at, op
		if err := encoder.Encode(fields); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range rules {
		if r.Origin == budgetsapi.OriginConfig {
			continue
		}
		write(r.UpdatedAt, "create_budget", map[string]any{"budget": map[string]any{
			"id": r.ID, "origin": r.Origin, "managed_by": r.ManagedBy, "project": r.Project, "user_id": r.UserID, "key_id": r.KeyID, "model_pattern": r.ModelPattern, "metric": r.Metric, "cap": r.Cap,
			"cap_currency": r.CapCurrency, "cycle": r.Cycle, "cycle_hours": r.CycleHours, "enforce": r.Enforce, "note": r.Note, "created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
		}})
		if r.ID == "bud_laptop_own" {
			write(stateFixtureNow.Add(-12*time.Hour), "reset_budget", map[string]any{"reset_budget_id": r.ID})
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if h.store, err = store.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.store.Close() })
}

func budgetAccounts(t *testing.T) *account.Table {
	t.Helper()
	made := func(id string, template bool, names map[string]string) account.Account {
		a := account.Account{ID: id, Adapter: "up", Template: template, UpstreamNames: names}
		for name := range names {
			a.Models = append(a.Models, name)
		}
		return a
	}
	table, err := account.New([]account.Account{
		made("vip-1", false, map[string]string{"m": "m-large", "VIP-Model": "vip-model"}),
		made("vip-2", false, map[string]string{"fast": "m-large"}),
		made("std-1", false, map[string]string{"m": "m-large", "n": "n-small-1230", "vip-model": "vip-model"}),
		made("own-1", false, map[string]string{"m": "m-large", "n": "n-small"}),
		made("relay", true, map[string]string{"only-direct": "only-direct"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func addBudgets(t *testing.T, h *Handler, scenario string) {
	t.Helper()
	newKey := func(owner, name string, access store.KeyAccess) {
		if _, _, err := h.store.CreateKey(userNamed(t, h, owner).ID, name, access, store.KeyCatalog{}, store.AuditActor{}, stateFixtureNow.Add(-23*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	newKey(fixtureUsername, "root", store.KeyAccess{})
	scenario, unpriced := strings.CutSuffix(strings.TrimPrefix(strings.TrimPrefix(scenario, "budgets"), "_"), "no_pricing")
	scenario, rate := strings.CutSuffix(strings.TrimSuffix(scenario, "_"), "rate")
	scenario = strings.TrimSuffix(scenario, "_")
	state := &countingBudgets{h: h, currency: "USD", settings: budgetsapi.View{Timezone: "Asia/Shanghai", Unpriced: budgetsapi.UnpricedDeny, Weights: budgetsapi.DefaultTokenWeights(), CountLog: budgetsapi.CountLog{Storage: budgetsapi.StorageFile}}}
	rows, counts := strings.Split(standardBudgets, "\n"), "budgets-success"
	member := func(key string, n int) {
		for range n {
			rows = append(rows, fmt.Sprintf("bud_more_%03d member key:%s - requests 5 - day enforce", len(rows), key))
		}
	}
	switch scenario {
	case "":
	case "empty":
		rows = nil
	case "settings":
		rows, counts = strings.Split(settingsBudgets, "\n"), "budgets-success-settings"
		state.settings = budgetsapi.View{Timezone: "America/New_York", Unpriced: budgetsapi.UnpricedAllow, Weights: budgetsapi.TokenWeights{Input: 1000, Output: 4500, CacheWrite: 1125, CacheWrite1h: 1000000}, CountLog: budgetsapi.CountLog{Storage: budgetsapi.StorageMemory}}
	case "degraded":
		rows, counts = []string{degradedBudgets}, "budgets-success-degraded"
		state.settings.CountLog = budgetsapi.CountLog{Storage: budgetsapi.StorageFile, WriteErrors: 3, LastErrorAt: stateFixtureNow.Add(-30*time.Second + 250*time.Millisecond), FailingSince: stateFixtureNow.Add(-2 * time.Minute)}
	case "expired":
		newKey("alice", "expired", store.KeyAccess{ExpiresAt: new(stateFixtureNow.Add(-time.Hour))})
		rows = append(rows, "bud_expired_own member key:expired - requests 6 - day enforce")
	case "admin_full":
		for managed := strings.Count(standardBudgets, " admin "); managed < store.MaxAdminBudgets; managed++ {
			rows = append(rows, fmt.Sprintf("bud_more_%03d admin project:eval - requests 5 - day enforce", managed))
		}
	case "key_full":
		member("laptop", 5)
	case "user_full":
		newKey("alice", "third", store.KeyAccess{})
		newKey("alice", "fourth", store.KeyAccess{})
		member("laptop", 4)
		member("ci", 6)
		member("old", 6)
		member("third", 7)
		member("fourth", 4)
	default:
		t.Fatalf("unknown budgets fixture %q", scenario)
	}
	var rules []budgetsapi.Rule
	for _, row := range rows {
		if unpriced && strings.HasPrefix(row, "all-month-spend ") {
			continue
		}
		rules = append(rules, parseBudget(t, h, row))
	}
	storeBudgets(t, h, rules)
	state.config = slices.DeleteFunc(rules, func(r budgetsapi.Rule) bool { return r.Origin != budgetsapi.OriginConfig })
	state.counts = countsOf(t, counts)
	if rate {
		alice := store.BudgetActor{AuditActor: store.AuditActor{UserID: userNamed(t, h, "alice").ID, AuthMethod: store.AuthSession}, MemberOnly: true}
		for range store.BudgetWriteLimit {
			if _, err := h.store.UpdateBudget("bud_laptop_re", store.BudgetChange{}, alice, stateFixtureNow.Add(-30*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if unpriced {
		state.currency = ""
	} else {
		price := pricingapi.Price{Rates: scaled(1000000, 5000000)}
		pricedBy(&pricingtest.FakeTable{Snapshot: pricingapi.State{Display: configDisplay}, ListPrices: map[string]pricingapi.Price{"m-large": price, "n-small": price}}).apply(h)
	}
	BudgetsConfig{State: func(read func(budgetsapi.State)) bool { read(state); return true }, Models: budgetAccounts(t)}.apply(h)
}
