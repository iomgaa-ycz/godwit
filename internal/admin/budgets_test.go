package admin

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func budgetWorld(t *testing.T, scenario string) (*Handler, teamPerson, teamPerson) {
	t.Helper()
	h, _ := teamFixture(t, "team_"+scenario)
	return h, signedIn(t, h, fixtureUsername), signedIn(t, h, "alice")
}

func budgetsByID(t *testing.T, value any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, item := range value.([]any) {
		rule := item.(map[string]any)
		out[rule["id"].(string)] = rule
	}
	return out
}

func TestMemberBudgetsHoldOnlyTheListedFields(t *testing.T) {
	h, admin, alice := budgetWorld(t, "budgets")
	answer := onlyFields(t, "budgets", alice.read("my/budgets"), myBudgetNames)
	onlyFields(t, "token_weights", answer["token_weights"], myWeightNames)
	every := budgetsByID(t, admin.read("budgets")["rules"])
	for _, item := range items(t, answer["own"]) {
		rule := onlyFields(t, "own", item, myOwnBudgets)
		if stored := every[rule["id"].(string)]; rule["editable"] != (stored["managed_by"] == "member") || rule["editable"] == false && rule["note"] != nil {
			t.Fatalf("own rule %v is stored as %v", rule, stored)
		}
	}
	for id, rule := range budgetsByID(t, items(t, answer["shared"])) {
		onlyFields(t, "shared", rule, mySharedBudgets)
		for _, name := range strings.Fields("project metric cap cap_currency cycle cycle_hours enforce cycle_start cycle_end counted_since used reserved estimated cap_reached problem") {
			if rule[name] != every[id][name] {
				t.Errorf("%s of %s is %v for a member and %v for an administrator", name, id, rule[name], every[id][name])
			}
		}
	}
	private := []string{"Trial of n", "Covers vip-model too", "Observe first", "Everything from the first day on", "Reviewed on Monday", "Night runs", "re:(m|vip)", "re:(m|fast", "vip-1", "std-1", "own-1", "vip-model", "VIP-Model", "m-large", "n-small", "hidden", "bob", "carol", "only-direct", userNamed(t, h, "bob").ID, keyNamed(t, h, "bob-key").ID, `"count_log"`, `"unpriced_models"`, `"user_id"`, `"username"`, `"uncovered_aliases"`}
	for path, body := range map[string]string{
		"my/budgets": "", "my/budgets/update": `{"id":"bud_laptop_own","cap":9000000}`, "my/budgets/reset": `{"id":"bud_laptop_own"}`, "my/budgets/create": `{"key_id":"{{key:laptop}}","metric":"requests","cap":1,"cycle":"day"}`,
	} {
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		} else {
			onlyFields(t, path, alice.write(path, body), myOwnBudgets)
		}
		text := alice.send(method, path, body).Body.String()
		for _, secret := range private {
			if strings.Contains(text, secret) {
				t.Errorf("%s shows %s: %s", path, secret, text)
			}
		}
	}
}

func budgetVisibility(t *testing.T, admin, member teamPerson) (visible, editable []string) {
	t.Helper()
	answer := member.read("my/budgets")
	own, shared := budgetsByID(t, answer["own"]), budgetsByID(t, answer["shared"])
	var missing []byte
	for id := range budgetsByID(t, admin.read("budgets")["rules"]) {
		for path, body := range map[string]string{"update": `{"id":%q,"note":"x"}`, "reset": `{"id":%q}`, "delete": `{"id":%q}`} {
			rule, listed := own[id]
			if _, isShared := shared[id]; !listed && isShared {
				rule, listed = shared[id], true
			}
			if listed && rule["editable"] == true {
				if path == "delete" {
					visible, editable = append(visible, id), append(editable, id)
				}
				continue
			}
			w := member.send(http.MethodPost, "my/budgets/"+path, fmt.Sprintf(body, id))
			if listed {
				if wantCode(t, w, 403, "forbidden"); path == "delete" {
					visible = append(visible, id)
				}
				continue
			}
			if wantCode(t, w, 404, "not_found"); missing == nil {
				missing = member.send(http.MethodPost, "my/budgets/delete", `{"id":"bud_never"}`).Body.Bytes()
			}
			if !bytes.Equal(w.Body.Bytes(), missing) {
				t.Errorf("%s %s answers %s, not %s", path, id, w.Body.String(), missing)
			}
		}
	}
	slices.Sort(visible)
	slices.Sort(editable)
	return visible, editable
}

func TestMemberBudgetWritesSeeWhatTheListSees(t *testing.T) {
	_, admin, alice := budgetWorld(t, "budgets")
	bob := signedIn(t, admin.h, "bob")
	stored := admin.h.store.StoredBudgets()
	expect := func(stage string, person teamPerson, visible, editable string) {
		t.Helper()
		got, own := budgetVisibility(t, admin, person)
		if strings.Join(got, " ") != visible || strings.Join(own, " ") != editable {
			t.Errorf("%s: %s sees %v and edits %v", stage, person.user.Username, got, own)
		}
	}
	const aliceOwn = "bud_ci_none bud_laptop_eur bud_laptop_own bud_laptop_re bud_old_own"
	expect("start", alice, "all-month-spend bud_alice_day bud_alice_eval bud_ci_none bud_global_total bud_laptop_admin bud_laptop_eur bud_laptop_own bud_laptop_re bud_old_admin bud_old_own bud_shared_week eval-7h-requests", aliceOwn)
	expect("start", bob, "all-month-spend bud_bob_key_own bud_bob_month bud_global_total bud_hidden_week", "bud_bob_key_own")
	if admin.h.store.StoredBudgets() != stored {
		t.Fatal("a refused request changed a budget")
	}
	admin.write("groups/update", `{"name":"research","model_access":{"models":["n"]}}`)
	expect("without the model m", alice, "all-month-spend bud_alice_day bud_alice_eval bud_ci_none bud_global_total bud_laptop_eur bud_laptop_own bud_laptop_re bud_old_admin bud_old_own eval-7h-requests", aliceOwn)
	admin.write("projects/members/revoke", `{"user_id":"{{user:alice}}","project":"eval"}`)
	expect("without the project eval", alice, "all-month-spend bud_alice_day bud_ci_none bud_global_total bud_laptop_eur bud_laptop_own bud_laptop_re bud_old_admin bud_old_own", aliceOwn)
	if rule := budgetsByID(t, alice.read("my/budgets")["own"])["bud_laptop_re"]; !equalJSON(t, rule["matched_models"], []string{"n"}) || rule["matched_model_count"] != 1.0 || rule["model_pattern"] != "re:(m|n)" {
		t.Fatalf("a rule of the member reports %v", rule)
	}
}

type pairsTable struct {
	pairs  []account.ModelPair
	routes map[string][]account.ModelRoute
}

func (p pairsTable) ModelPairs() []account.ModelPair               { return p.pairs }
func (p pairsTable) ModelRoutes(model string) []account.ModelRoute { return p.routes[model] }

func TestBudgetModelsAreSpelledAsConfiguredAndCapped(t *testing.T) {
	h, admin, _ := budgetWorld(t, "budgets_empty")
	var table pairsTable
	for i := range 24 {
		table.pairs = append(table.pairs, account.ModelPair{Model: fmt.Sprintf("big-%02d", i), Upstream: "large"})
	}
	table.pairs = append(table.pairs, account.ModelPair{Model: "glm", Upstream: "big-up"}, account.ModelPair{Model: "glm", Upstream: "small-up"})
	budgets := h.budgets
	BudgetsConfig{State: budgets.State, Models: table}.apply(h)
	overridden := pricingapi.Price{Rates: scaled(777777, 777777)}
	pricedBy(&pricingtest.FakeTable{
		Snapshot: pricingapi.State{Display: configDisplay}, ListPrices: map[string]pricingapi.Price{"small-up": {Rates: scaled(1, 1)}},
		Quotes: []pricingtest.Quote{{Account: "a", Model: "big-up", Source: pricingapi.PriceAccountDefault, Price: overridden}},
	}).apply(h)
	view := standardGateway().view
	view.models = []engine.AdminModel{{Model: "GLM"}}
	h.reads.Gateway = func() GatewayView { return view }
	created := admin.write("budgets/create", `{"metric":"requests","cap":5,"cycle":"day","model_pattern":"big-*"}`)
	if list := created["matched_models"].([]any); len(list) != 20 || list[19] != "big-19" || created["matched_model_count"] != 24.0 || !equalJSON(t, created["uncovered_aliases"], []string{"GLM"}) {
		t.Fatalf("a wide pattern reports %v", created)
	}
	small := admin.write("budgets/create", `{"metric":"list_cost","cap":5,"cycle":"day","model_pattern":"glm","enforce":false}`)
	if !equalJSON(t, small["matched_models"], []string{"GLM"}) || !equalJSON(t, small["uncovered_aliases"], []string{}) || small["cap_currency"] != "USD" {
		t.Fatalf("a configured spelling reports %v", small)
	}
	if got := admin.read("budgets")["unpriced_models"]; !equalJSON(t, got, []map[string]any{{"model": "GLM", "upstream_models": []string{"big-up"}}}) {
		t.Fatalf("unpriced models %v", got)
	}
	if body := admin.send(http.MethodGet, "budgets", "").Body.String(); strings.Contains(body, "777777") || strings.Contains(body, "0.777") {
		t.Fatalf("a price of one account is shown: %s", body)
	}
}

func TestBudgetsAreReadableWithoutTheConfiguredKeys(t *testing.T) {
	h, admin, _ := budgetWorld(t, "budgets_settings")
	if rule := budgetsByID(t, admin.read("budgets")["rules"])["team-b-day"]; rule["target_missing"] != false {
		t.Fatalf("a configured key is missing: %v", rule)
	}
	h.reads.Gateway().(*fakeView).service = fakeKeys{err: errors.New("offline")}
	if rule := budgetsByID(t, admin.read("budgets")["rules"])["team-b-day"]; rule["target_missing"] != false {
		t.Fatalf("an unreadable key list makes %v", rule)
	}
	wantCode(t, admin.send(http.MethodPost, "budgets/create", `{"metric":"requests","cap":5,"cycle":"day","key_id":"team-b"}`), 500, "internal_error")
}

func TestBudgetPatternChecksAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, admin, alice := budgetWorld(t, "budgets")
		view := h.reads.Gateway()
		h.reads.Gateway = func() GatewayView { return view }
		for range budgetCheckSlots {
			h.budgetChecks <- struct{}{}
		}
		answers := make(chan int, 3)
		for _, send := range []func() int{
			func() int {
				return admin.send("POST", "budgets/create", `{"metric":"requests","cap":5,"cycle":"day"}`).Code
			},
			func() int { return admin.send("POST", "budgets/update", `{"id":"bud_alice_day","cap":5}`).Code },
			func() int {
				return alice.send("POST", "my/budgets/create", `{"key_id":"{{key:laptop}}","metric":"requests","cap":5,"cycle":"day","model_pattern":"re:.*"}`).Code
			},
		} {
			go func() { answers <- send() }()
		}
		synctest.Wait()
		if len(answers) != 0 || len(h.store.StoredBudgets().Rules) != 18 {
			t.Fatalf("%d writes passed a full check", len(answers))
		}
		if w := admin.send("POST", "budgets/reset", `{"id":"bud_alice_day"}`); w.Code != 200 {
			t.Fatalf("a write without a pattern waits: %d", w.Code)
		}
		<-h.budgetChecks
		synctest.Wait()
		for range 3 {
			if code := <-answers; code != 200 {
				t.Fatalf("a released write answers %d", code)
			}
		}
	})
}

func TestEveryBudgetRouteNeedsThePlugin(t *testing.T) {
	h, admin, alice := budgetWorld(t, "budgets")
	for name, state := range map[string]BudgetsState{"unwired": nil, "disabled": func(func(budgetsapi.State)) bool { return false }} {
		h.budgets.State = state
		wantCode(t, admin.send("GET", "budgets", ""), 503, "budgets_unavailable")
		wantCode(t, alice.send("GET", "my/budgets", ""), 503, "budgets_unavailable")
		for path, body := range map[string]string{
			"budgets/create": `{"metric":"requests","cap":5,"cycle":"day","user_id":"usr_none"}`, "budgets/update": `{"id":"bud_none","cap":1}`, "budgets/delete": `{"id":"bud_none"}`, "budgets/reset": `{"id":"bud_none"}`,
		} {
			admin.refused(path, body, 503, "budgets_unavailable")
			admin.refused(path, `{}`, 400, "bad_request")
			if path == "budgets/create" {
				body = `{"metric":"requests","cap":-1,"cycle":"day","key_id":"key_none"}`
			}
			alice.refused("my/"+path, body, 503, "budgets_unavailable")
			alice.refused("my/"+path, `{}`, 400, "bad_request")
		}
		if len(h.store.StoredBudgets().Rules) != 18 {
			t.Fatalf("%s: a refused write changed the rules", name)
		}
	}
}

func TestBudgetWritesAreAuditedAsTheirRoute(t *testing.T) {
	h, admin, alice := budgetWorld(t, "budgets")
	rule := alice.write("my/budgets/create", `{"key_id":"{{key:ci}}","metric":"list_cost","cap":5,"cycle":"hours","cycle_hours":7,"note":"mine"}`)
	stored := h.store.StoredBudgets().Rules
	got := stored[slices.IndexFunc(stored, func(r budgetsapi.Rule) bool { return r.ID == rule["id"] })]
	if got.ManagedBy != budgetsapi.ManagedByMember || got.CapCurrency != "USD" || got.UserID != "" || got.CycleHours != 7 || !got.Enforce || !got.CreatedAt.Equal(h.now()) {
		t.Fatalf("a member stored %+v", got)
	}
	admin.write("budgets/update", fmt.Sprintf(`{"id":%q,"cap":6}`, rule["id"]))
	if changed := budgetsByID(t, alice.read("my/budgets")["own"])[got.ID]; changed["cap"] != 6.0 || changed["managed_by"] != "member" || changed["note"] != "mine" {
		t.Fatalf("an administrator changed the rule to %v", changed)
	}
	if _, err := h.store.UpdateBudget("eval-7h-requests", store.BudgetChange{}, store.BudgetActor{}, h.now()); !errors.Is(err, store.ErrBudgetNotFound) {
		t.Fatalf("the store holds a configured rule: %v", err)
	}
	admin.refused("budgets/delete", `{"id":"eval-7h-requests"}`, 409, "config_read_only")
}
