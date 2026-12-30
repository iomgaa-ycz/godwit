package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

var errBudgetForbidden = errors.New("the budget is managed by an administrator")

type budgetPlace int

const (
	budgetHidden budgetPlace = iota
	budgetShared
	budgetOwn
)

type memberBudgets struct {
	budgetBook
	userID string
	usable map[string]struct{}
}

func (h *Handler) memberBudgets(b budgetBook, who principal) memberBudgets {
	scope, usable := h.memberScope(who), map[string]struct{}{}
	for _, m := range b.models {
		if scope.access.AllowsModel(m.name) && slices.ContainsFunc(h.budgets.Models.ModelRoutes(m.name), func(r account.ModelRoute) bool { return scope.sees(r.Account) }) {
			usable[m.name] = struct{}{}
		}
	}
	return memberBudgets{budgetBook: b, userID: who.user.ID, usable: usable}
}

func (m memberBudgets) place(r budgetsapi.Rule) (place budgetPlace, models []string) {
	switch owner, _ := m.auth.KeyOwner(r.KeyID); {
	case r.KeyID != "" && owner != m.userID, r.UserID != "" && r.UserID != m.userID, r.Project != "" && !m.auth.MayUseProject(m.userID, r.Project):
		return budgetHidden, nil
	case r.KeyID != "" || r.UserID != "":
		place = budgetOwn
	default:
		place = budgetShared
	}
	if r.ModelPattern == "" {
		return place, nil
	}
	models = slices.DeleteFunc(slices.Clone(m.matches[r.ModelPattern].matched), func(name string) bool { _, ok := m.usable[name]; return !ok })
	if len(models) == 0 && r.ManagedBy != budgetsapi.ManagedByMember {
		return budgetHidden, nil
	}
	return place, models
}

func (m memberBudgets) writable(id string) (budgetsapi.Rule, error) {
	r, err := m.find(id)
	if err != nil {
		return r.Rule, err
	}
	place, _ := m.place(r.Rule)
	switch {
	case place == budgetHidden:
		return r.Rule, store.ErrBudgetNotFound
	case r.ManagedBy != budgetsapi.ManagedByMember:
		return r.Rule, errBudgetForbidden
	}
	return r.Rule, nil
}

type myOwnBudget struct {
	ID                string   `json:"id"`
	Origin            string   `json:"origin"`
	ManagedBy         string   `json:"managed_by"`
	Editable          bool     `json:"editable"`
	Project           *string  `json:"project"`
	KeyID             *string  `json:"key_id"`
	ModelPattern      *string  `json:"model_pattern"`
	MatchedModels     []string `json:"matched_models"`
	MatchedModelCount *int     `json:"matched_model_count"`
	Metric            string   `json:"metric"`
	Cap               int64    `json:"cap"`
	CapCurrency       *string  `json:"cap_currency"`
	Cycle             string   `json:"cycle"`
	CycleHours        *int     `json:"cycle_hours"`
	Enforce           bool     `json:"enforce"`
	Note              *string  `json:"note"`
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

type mySharedBudget struct {
	ID                string   `json:"id"`
	Origin            string   `json:"origin"`
	ManagedBy         string   `json:"managed_by"`
	Editable          bool     `json:"editable"`
	Project           *string  `json:"project"`
	ModelPattern      *string  `json:"model_pattern"`
	MatchedModels     []string `json:"matched_models"`
	MatchedModelCount *int     `json:"matched_model_count"`
	Metric            string   `json:"metric"`
	Cap               int64    `json:"cap"`
	CapCurrency       *string  `json:"cap_currency"`
	Cycle             string   `json:"cycle"`
	CycleHours        *int     `json:"cycle_hours"`
	Enforce           bool     `json:"enforce"`
	CycleStart        string   `json:"cycle_start"`
	CycleEnd          *string  `json:"cycle_end"`
	CountedSince      string   `json:"counted_since"`
	Used              int64    `json:"used"`
	Reserved          int64    `json:"reserved"`
	Estimated         int64    `json:"estimated"`
	CapReached        bool     `json:"cap_reached"`
	Problem           *string  `json:"problem"`
}

type myBudgetsAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	Timezone     string           `json:"timezone"`
	Unpriced     string           `json:"unpriced"`
	TokenWeights tokenWeightsJSON `json:"token_weights"`
	Own          []myOwnBudget    `json:"own"`
	Shared       []mySharedBudget `json:"shared"`
}

func memberPattern(r budgetsapi.Rule) *string {
	if r.ManagedBy != budgetsapi.ManagedByMember && strings.HasPrefix(r.ModelPattern, modelkey.ExpressionPrefix) {
		return nil
	}
	return optional(r.ModelPattern)
}

func (m memberBudgets) own(r budgetsapi.RuleState, models []string) myOwnBudget {
	matched, count := listedModels(r.ModelPattern, models)
	out := myOwnBudget{
		ID: r.ID, Origin: r.Origin, ManagedBy: r.ManagedBy, Editable: r.ManagedBy == budgetsapi.ManagedByMember, Project: optional(r.Project), KeyID: optional(r.KeyID),
		ModelPattern: memberPattern(r.Rule), MatchedModels: matched, MatchedModelCount: count,
		Metric: r.Metric, Cap: r.Cap, CapCurrency: optional(r.CapCurrency), Cycle: r.Cycle, CycleHours: positive(r.CycleHours), Enforce: r.Enforce,
		TargetMissing: m.targetMissing(r.Rule), CreatedAt: recordTime(r.CreatedAt), UpdatedAt: recordTime(r.UpdatedAt),
		CycleStart: millisTime(r.CycleStart), CycleEnd: recordTime(r.CycleEnd), CountedSince: millisTime(r.CountedSince),
		Used: r.Used, Reserved: r.Reserved, Estimated: r.Estimated, UnpricedAttempts: r.UnpricedAttempts, WouldRejectCalls: r.WouldRejectCalls,
		CapReached: r.CapReached, Backfilling: r.Backfilling, Problem: optional(r.Problem),
	}
	if out.Editable {
		out.Note = &r.Note
	}
	return out
}

func (m memberBudgets) shared(r budgetsapi.RuleState, models []string) mySharedBudget {
	matched, count := listedModels(r.ModelPattern, models)
	return mySharedBudget{
		ID: r.ID, Origin: r.Origin, ManagedBy: r.ManagedBy, Editable: false, Project: optional(r.Project),
		ModelPattern: memberPattern(r.Rule), MatchedModels: matched, MatchedModelCount: count,
		Metric: r.Metric, Cap: r.Cap, CapCurrency: optional(r.CapCurrency), Cycle: r.Cycle, CycleHours: positive(r.CycleHours), Enforce: r.Enforce,
		CycleStart: millisTime(r.CycleStart), CycleEnd: recordTime(r.CycleEnd), CountedSince: millisTime(r.CountedSince),
		Used: r.Used, Reserved: r.Reserved, Estimated: r.Estimated, CapReached: r.CapReached, Problem: optional(r.Problem),
	}
}

func (h *Handler) readMyBudgets(w http.ResponseWriter, r *http.Request, args routeArgs) {
	b, ok := h.openBudgetBook(w, r)
	if !ok {
		return
	}
	m := h.memberBudgets(b, args.who)
	answer := myBudgetsAnswer{
		SnapshotAt: snapshotTime(b.now), currencyJSON: currencyOf(h.display(b.now)), Timezone: b.view.Timezone, Unpriced: b.view.Unpriced, TokenWeights: tokenWeightsOf(b.view.Weights),
		Own: []myOwnBudget{}, Shared: []mySharedBudget{},
	}
	for _, rule := range b.view.Rules {
		switch place, models := m.place(rule.Rule); place {
		case budgetOwn:
			answer.Own = append(answer.Own, m.own(rule, models))
		case budgetShared:
			answer.Shared = append(answer.Shared, m.shared(rule, models))
		case budgetHidden:
		}
	}
	writeJSONUnlessCancelled(r.Context(), w, 200, answer)
}

func (c *teamCall) memberActor() store.BudgetActor {
	return store.BudgetActor{AuditActor: c.actor, MemberOnly: true}
}

func (h *Handler) myBudget(ctx context.Context, c *teamCall, id string) (budgetsapi.Rule, error) {
	b, err := h.budgetBook(ctx, c.now)
	if err != nil {
		return budgetsapi.Rule{}, err
	}
	return h.memberBudgets(b, c.args.who).writable(id)
}

func (h *Handler) checkMyBudgetKey(c *teamCall, keyID string) error {
	if err := h.store.CheckBudgetKey(c.args.who.user.ID, keyID, c.now); err != nil {
		return fmt.Errorf("key of the budget: %w", err)
	}
	return nil
}

func (h *Handler) myCountingBudget(ctx context.Context, c *teamCall, id string) error {
	r, err := h.myBudget(ctx, c, id)
	if err != nil {
		return err
	}
	return h.checkMyBudgetKey(c, r.KeyID)
}

func (h *Handler) myBudgetAnswer(ctx context.Context, c *teamCall, id string, err error) (any, error) {
	b, r, err := h.writtenBudget(ctx, c, id, err)
	if err != nil {
		return nil, err
	}
	m := h.memberBudgets(b, c.args.who)
	_, models := m.place(r.Rule)
	return m.own(r, models), nil
}

func (h *Handler) createMyBudget(ctx context.Context, c *teamCall) (any, error) {
	r, malformed, invalid := c.newBudget()
	if malformed != nil || r.KeyID == "" {
		return nil, errBadRequest
	}
	if _, err := h.configuresBudget(""); err != nil {
		return nil, err
	}
	if err := h.checkMyBudgetKey(c, r.KeyID); err != nil {
		return nil, err
	}
	if invalid != nil {
		return nil, invalid
	}
	r, err := h.checkBudget(r)
	if err != nil {
		return nil, err
	}
	r.CapCurrency = h.budgetCurrency(r.Metric)
	r, err = h.store.CreateBudget(r, store.BudgetCatalog{}, c.memberActor(), c.now)
	return h.myBudgetAnswer(ctx, c, r.ID, err)
}

func (h *Handler) updateMyBudget(ctx context.Context, c *teamCall) (any, error) {
	id, change, err := c.budgetChange()
	if err == nil {
		err = h.myCountingBudget(ctx, c, id)
	}
	if err == nil {
		err = h.checkBudgetChange(change)
	}
	if err != nil {
		return nil, err
	}
	_, err = h.store.UpdateBudget(id, change, c.memberActor(), c.now)
	return h.myBudgetAnswer(ctx, c, id, err)
}

func (h *Handler) deleteMyBudget(ctx context.Context, c *teamCall) (any, error) {
	id, err := c.text("id")
	if err == nil {
		_, err = h.myBudget(ctx, c, id)
	}
	if err != nil {
		return nil, err
	}
	return c.budgetDeleted(id, h.store.DeleteBudget(id, c.memberActor(), c.now))
}

func (h *Handler) resetMyBudget(ctx context.Context, c *teamCall) (any, error) {
	id, err := c.text("id")
	if err == nil {
		err = h.myCountingBudget(ctx, c, id)
	}
	if err != nil {
		return nil, err
	}
	return h.myBudgetAnswer(ctx, c, id, h.store.ResetBudget(id, false, c.memberActor(), c.now))
}
