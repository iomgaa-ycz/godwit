package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const budgetCheckSlots = 4

func (c *teamCall) newBudget() (r budgetsapi.Rule, malformed, invalid error) {
	var hours *int
	r.Enforce = true
	malformed = errors.Join(
		decodeField(c.fields, "metric", &r.Metric), decodeField(c.fields, "cap", &r.Cap), decodeField(c.fields, "cycle", &r.Cycle),
		decodeNullable(c.fields, "cycle_hours", &hours), decodeField(c.fields, "enforce", &r.Enforce), decodeField(c.fields, "note", &r.Note),
	)
	for name, into := range map[string]*string{"project": &r.Project, "user_id": &r.UserID, "key_id": &r.KeyID, "model_pattern": &r.ModelPattern} {
		var text *string
		malformed = errors.Join(malformed, decodeNullable(c.fields, name, &text))
		if text == nil {
			continue
		}
		if *text == "" {
			invalid = errBadRequest
		}
		*into = *text
	}
	if hours != nil {
		r.CycleHours = *hours
		if *hours == 0 {
			invalid = errBadRequest
		}
	}
	return r, malformed, invalid
}

func (c *teamCall) budgetChange() (id string, change store.BudgetChange, err error) {
	id, err = c.changedText("id")
	return id, change, errors.Join(err, decodeField(c.fields, "cap", &change.Cap), decodeField(c.fields, "enforce", &change.Enforce), decodeField(c.fields, "note", &change.Note))
}

func (h *Handler) checkBudget(r budgetsapi.Rule) (budgetsapi.Rule, error) {
	h.budgetChecks <- struct{}{}
	defer func() { <-h.budgetChecks }()
	checked, err := budgetsapi.CheckRule(r)
	if err != nil {
		return r, errBadRequest
	}
	return checked, nil
}

func (h *Handler) checkBudgetChange(change store.BudgetChange) error {
	r := budgetsapi.Rule{Metric: budgetsapi.MetricRequests, Cycle: budgetsapi.CycleTotal}
	if change.Cap != nil {
		r.Cap = *change.Cap
	}
	if change.Note != nil {
		r.Note = *change.Note
	}
	_, err := h.checkBudget(r)
	return err
}

func (h *Handler) budgetCurrency(metric string) (currency string) {
	if metric == budgetsapi.MetricListCost {
		h.pricing.read(func(t pricingapi.Table) { _, currency = t.CurrentPrices() })
	}
	return currency
}

func (h *Handler) configuresBudget(id string) (configured bool, err error) {
	err = h.budgets.read(func(s budgetsapi.State) {
		configured = slices.ContainsFunc(s.ConfigRules(), func(r budgetsapi.Rule) bool { return r.ID == id })
	})
	return configured, err
}

func (h *Handler) budgetCatalog(ctx context.Context) (store.BudgetCatalog, error) {
	if _, err := h.configuresBudget(""); err != nil {
		return store.BudgetCatalog{}, err
	}
	if !h.reads.ready() || h.team.Projects == nil {
		return store.BudgetCatalog{}, errTeamUnwired
	}
	gateway := h.reads.Gateway()
	defer gateway.Release()
	keys, err := staticKeyIDs(ctx, gateway)
	if err != nil {
		return store.BudgetCatalog{}, err
	}
	return store.BudgetCatalog{ConfiguresProject: h.team.Projects.ConfiguresProject, ConfiguresKey: func(id string) bool { _, ok := keys[id]; return ok }}, nil
}

func (h *Handler) writtenBudget(ctx context.Context, c *teamCall, id string, err error) (budgetBook, budgetsapi.RuleState, error) {
	if err != nil {
		return budgetBook{}, budgetsapi.RuleState{}, fmt.Errorf("write budget: %w", err)
	}
	c.target = id
	b, err := h.budgetBook(ctx, c.now)
	if err != nil {
		return b, budgetsapi.RuleState{}, err
	}
	r, err := b.find(id)
	return b, r, err
}

func (h *Handler) budgetAnswer(ctx context.Context, c *teamCall, id string, err error) (any, error) {
	b, r, err := h.writtenBudget(ctx, c, id, err)
	if err != nil {
		return nil, err
	}
	return b.budget(r), nil
}

type deletedBudget struct {
	ID     string `json:"id"`
	Result string `json:"result"`
}

func (c *teamCall) budgetDeleted(id string, err error) (any, error) {
	if err != nil {
		return nil, fmt.Errorf("delete budget: %w", err)
	}
	c.target = id
	return deletedBudget{ID: id, Result: "deleted"}, nil
}

func (h *Handler) createBudget(ctx context.Context, c *teamCall) (any, error) {
	r, malformed, invalid := c.newBudget()
	if malformed != nil || invalid != nil {
		return nil, errBadRequest
	}
	r, err := h.checkBudget(r)
	if err != nil {
		return nil, err
	}
	catalog, err := h.budgetCatalog(ctx)
	if err != nil {
		return nil, err
	}
	r.CapCurrency = h.budgetCurrency(r.Metric)
	r, err = h.store.CreateBudget(r, catalog, store.BudgetActor{AuditActor: c.actor}, c.now)
	return h.budgetAnswer(ctx, c, r.ID, err)
}

func (h *Handler) updateBudget(ctx context.Context, c *teamCall) (any, error) {
	id, change, err := c.budgetChange()
	if err == nil {
		err = h.checkBudgetChange(change)
	}
	if err == nil {
		err = h.refuseConfigBudget(id)
	}
	if err != nil {
		return nil, err
	}
	_, err = h.store.UpdateBudget(id, change, store.BudgetActor{AuditActor: c.actor}, c.now)
	return h.budgetAnswer(ctx, c, id, err)
}

func (h *Handler) refuseConfigBudget(id string) error {
	configured, err := h.configuresBudget(id)
	if configured {
		return errConfigReadOnly
	}
	return err
}

func (h *Handler) deleteBudget(_ context.Context, c *teamCall) (any, error) {
	id, err := c.text("id")
	if err == nil {
		err = h.refuseConfigBudget(id)
	}
	if err != nil {
		return nil, err
	}
	return c.budgetDeleted(id, h.store.DeleteBudget(id, store.BudgetActor{AuditActor: c.actor}, c.now))
}

func (h *Handler) resetBudget(ctx context.Context, c *teamCall) (any, error) {
	id, err := c.text("id")
	if err != nil {
		return nil, err
	}
	configured, err := h.configuresBudget(id)
	if err != nil {
		return nil, err
	}
	return h.budgetAnswer(ctx, c, id, h.store.ResetBudget(id, configured, store.BudgetActor{AuditActor: c.actor}, c.now))
}
