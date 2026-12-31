package admin

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

var errBudgetsUnavailable = errors.New("the budgets plugin is not enabled")

type BudgetsState func(read func(budgetsapi.State)) bool

type BudgetsConfig struct {
	State  BudgetsState
	Models interface {
		ModelPairs() []account.ModelPair
		ModelRoutes(model string) []account.ModelRoute
	}
}

func (c BudgetsConfig) apply(h *Handler) { h.budgets = c }

func (c BudgetsConfig) read(use func(budgetsapi.State)) error {
	if c.State == nil || !c.State(use) {
		return errBudgetsUnavailable
	}
	return nil
}

type budgetBook struct {
	h          *Handler
	now        time.Time
	auth       *store.AuthSnapshot
	view       budgetsapi.View
	configKeys map[string]struct{}
	models     []servedModel
	matches    map[string]budgetMatch
}

func (h *Handler) budgetBook(ctx context.Context, now time.Time) (budgetBook, error) {
	b := budgetBook{h: h, now: now}
	if err := h.budgets.read(func(s budgetsapi.State) { b.view = s.View() }); err != nil {
		return b, err
	}
	if !h.reads.ready() || h.team.Projects == nil {
		return b, errTeamUnwired
	}
	b.auth = h.store.AuthSnapshot().WithConfigProjects(h.team.Projects.ConfiguresProject)
	gateway := h.reads.Gateway()
	defer gateway.Release()
	var err error
	if b.configKeys, err = staticKeyIDs(ctx, gateway); err != nil {
		h.log.Warn("budgets on configured keys cannot be checked", "err", err)
	}
	b.models = servedModels(h.budgets.Models.ModelPairs(), gateway.Models())
	b.matches = h.budgetMatches.of(b.models, b.view.Rules)
	b.view.Rules = slices.SortedFunc(slices.Values(b.view.Rules), func(x, y budgetsapi.RuleState) int {
		return cmp.Or(strings.Compare(x.Origin, y.Origin), cmp.Compare(budgetScope(x.Rule), budgetScope(y.Rule)), strings.Compare(x.ID, y.ID))
	})
	return b, nil
}

func budgetScope(r budgetsapi.Rule) int {
	switch {
	case r.KeyID != "":
		return 4
	case r.UserID != "" && r.Project != "":
		return 3
	case r.UserID != "":
		return 2
	case r.Project != "":
		return 1
	}
	return 0
}

func (b budgetBook) find(id string) (budgetsapi.RuleState, error) {
	i := slices.IndexFunc(b.view.Rules, func(r budgetsapi.RuleState) bool { return r.ID == id })
	if i < 0 {
		return budgetsapi.RuleState{}, store.ErrBudgetNotFound
	}
	return b.view.Rules[i], nil
}

func (b budgetBook) targetMissing(r budgetsapi.Rule) bool {
	if r.Project != "" {
		if _, stored := b.h.store.GetProject(r.Project); !stored && !b.h.team.Projects.ConfiguresProject(r.Project) {
			return true
		}
	}
	return r.UserID != "" && !b.auth.UserActive(r.UserID) || r.KeyID != "" && b.keyMissing(r.KeyID)
}

func (b budgetBook) keyMissing(id string) bool {
	if _, stored := b.auth.KeyOwner(id); stored {
		return b.auth.KeyRejected(id, b.now) == store.KeyRejectDisabled
	}
	_, configured := b.configKeys[id]
	return !configured && b.configKeys != nil
}

type tokenWeightsJSON struct {
	Input        string `json:"input"`
	Output       string `json:"output"`
	CacheRead    string `json:"cache_read"`
	CacheWrite   string `json:"cache_write"`
	CacheWrite1h string `json:"cache_write_1h"`
}

func tokenWeightsOf(w budgetsapi.TokenWeights) tokenWeightsJSON {
	return tokenWeightsJSON{
		Input: budgetsapi.FormatWeight(w.Input), Output: budgetsapi.FormatWeight(w.Output), CacheRead: budgetsapi.FormatWeight(w.CacheRead),
		CacheWrite: budgetsapi.FormatWeight(w.CacheWrite), CacheWrite1h: budgetsapi.FormatWeight(w.CacheWrite1h),
	}
}

type countLogJSON struct {
	Storage      string  `json:"storage"`
	WriteErrors  uint64  `json:"write_errors"`
	LastErrorAt  *string `json:"last_error_at"`
	FailingSince *string `json:"failing_since"`
}

type unpricedModelJSON struct {
	Model          string   `json:"model"`
	UpstreamModels []string `json:"upstream_models"`
}

type budgetJSON struct {
	ID                string   `json:"id"`
	Origin            string   `json:"origin"`
	ManagedBy         string   `json:"managed_by"`
	Project           *string  `json:"project"`
	UserID            *string  `json:"user_id"`
	Username          *string  `json:"username"`
	KeyID             *string  `json:"key_id"`
	ModelPattern      *string  `json:"model_pattern"`
	MatchedModels     []string `json:"matched_models"`
	MatchedModelCount *int     `json:"matched_model_count"`
	UncoveredAliases  []string `json:"uncovered_aliases"`
	Metric            string   `json:"metric"`
	Cap               int64    `json:"cap"`
	CapCurrency       *string  `json:"cap_currency"`
	Cycle             string   `json:"cycle"`
	CycleHours        *int     `json:"cycle_hours"`
	Enforce           bool     `json:"enforce"`
	Note              string   `json:"note"`
	TargetMissing     bool     `json:"target_missing"`
	CreatedAt         *string  `json:"created_at"`
	UpdatedAt         *string  `json:"updated_at"`
	CycleStart        string   `json:"cycle_start"`
	CycleEnd          *string  `json:"cycle_end"`
	CountedSince      string   `json:"counted_since"`
	Used              int64    `json:"used"`
	Reserved          int64    `json:"reserved"`
	Estimated         int64    `json:"estimated"`
	UnpricedAttempts  int64    `json:"unpriced_attempts"`
	WouldRejectCalls  int64    `json:"would_reject_calls"`
	CapReached        bool     `json:"cap_reached"`
	Backfilling       bool     `json:"backfilling"`
	Problem           *string  `json:"problem"`
}

type budgetsAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	Timezone       string              `json:"timezone"`
	Unpriced       string              `json:"unpriced"`
	TokenWeights   tokenWeightsJSON    `json:"token_weights"`
	CountLog       countLogJSON        `json:"count_log"`
	UnpricedModels []unpricedModelJSON `json:"unpriced_models"`
	Rules          []budgetJSON        `json:"rules"`
}

func positive(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

const maxListedModels = 20

func listedModels(pattern string, models []string) (listed []string, count *int) {
	if pattern == "" {
		return nil, nil
	}
	return models[:min(len(models), maxListedModels)], new(len(models))
}

func (b budgetBook) budget(r budgetsapi.RuleState) budgetJSON {
	match := b.matches[r.ModelPattern]
	matched, count := listedModels(r.ModelPattern, match.matched)
	uncovered, _ := listedModels(r.ModelPattern, match.uncovered)
	user, _ := b.h.store.UserByID(r.UserID)
	return budgetJSON{
		ID: r.ID, Origin: r.Origin, ManagedBy: r.ManagedBy, Project: optional(r.Project), UserID: optional(r.UserID), Username: optional(user.Username), KeyID: optional(r.KeyID),
		ModelPattern: optional(r.ModelPattern), MatchedModels: matched, MatchedModelCount: count, UncoveredAliases: uncovered,
		Metric: r.Metric, Cap: r.Cap, CapCurrency: optional(r.CapCurrency), Cycle: r.Cycle, CycleHours: positive(r.CycleHours), Enforce: r.Enforce, Note: r.Note,
		TargetMissing: b.targetMissing(r.Rule), CreatedAt: recordTime(r.CreatedAt), UpdatedAt: recordTime(r.UpdatedAt),
		CycleStart: millisTime(r.CycleStart), CycleEnd: recordTime(r.CycleEnd), CountedSince: millisTime(r.CountedSince),
		Used: r.Used, Reserved: r.Reserved, Estimated: r.Estimated, UnpricedAttempts: r.UnpricedAttempts, WouldRejectCalls: r.WouldRejectCalls,
		CapReached: r.CapReached, Backfilling: r.Backfilling, Problem: optional(r.Problem),
	}
}

func (b budgetBook) unpricedModels() []unpricedModelJSON {
	every, covered := false, map[string]struct{}{}
	for _, r := range b.view.Rules {
		if r.Metric != budgetsapi.MetricListCost || b.targetMissing(r.Rule) {
			continue
		}
		every = every || r.ModelPattern == ""
		for _, name := range b.matches[r.ModelPattern].matched {
			covered[name] = struct{}{}
		}
	}
	out := []unpricedModelJSON{}
	b.h.pricing.read(func(t pricingapi.Table) {
		prices, _ := t.CurrentPrices()
		for _, m := range b.models {
			if _, ok := covered[m.name]; !ok && !every {
				continue
			}
			missing := slices.DeleteFunc(slices.Clone(m.upstreams), func(upstream string) bool { _, ok := prices.ListPrice(upstream); return ok })
			if len(missing) > 0 {
				out = append(out, unpricedModelJSON{Model: m.name, UpstreamModels: missing})
			}
		}
	})
	return out
}

func (h *Handler) readBudgets(w http.ResponseWriter, r *http.Request, _ routeArgs) {
	b, ok := h.openBudgetBook(w, r)
	if !ok {
		return
	}
	v := b.view
	answer := budgetsAnswer{
		SnapshotAt: snapshotTime(b.now), currencyJSON: currencyOf(h.display(b.now)), Timezone: v.Timezone, Unpriced: v.Unpriced, TokenWeights: tokenWeightsOf(v.Weights),
		CountLog:       countLogJSON{Storage: v.CountLog.Storage, WriteErrors: v.CountLog.WriteErrors, LastErrorAt: recordTime(v.CountLog.LastErrorAt), FailingSince: recordTime(v.CountLog.FailingSince)},
		UnpricedModels: b.unpricedModels(), Rules: make([]budgetJSON, len(v.Rules)),
	}
	for i, r := range v.Rules {
		answer.Rules[i] = b.budget(r)
	}
	writeJSONUnlessCancelled(r.Context(), w, 200, answer)
}

func (h *Handler) openBudgetBook(w http.ResponseWriter, r *http.Request) (budgetBook, bool) {
	b, err := h.budgetBook(r.Context(), h.now())
	switch {
	case errors.Is(err, errBudgetsUnavailable):
		writeError(w, 503, "budgets_unavailable")
	case err != nil:
		h.unreadable(w)
	}
	return b, err == nil
}
