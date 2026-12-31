package store

import (
	"errors"
	"maps"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
)

const (
	MaxAdminBudgets         = 500
	MaxMemberBudgetsPerKey  = 8
	MaxMemberBudgetsPerUser = 32
	BudgetWriteLimit        = 10
	BudgetWriteWindow       = time.Minute
)

var (
	ErrBudgetNotFound       = errors.New("budget not found")
	ErrBudgetPricingMissing = errors.New("a budget in list_cost needs the accounting currency of the pricing plugin")
	ErrTooManyBudgets       = errors.New("budget limit reached")
	ErrBudgetRateLimited    = errors.New("budgets are being changed too quickly")
)

type storedBudget struct {
	ID           string    `json:"id"`
	Origin       string    `json:"origin"`
	ManagedBy    string    `json:"managed_by"`
	Project      string    `json:"project,omitempty"`
	UserID       string    `json:"user_id,omitempty"`
	KeyID        string    `json:"key_id,omitempty"`
	ModelPattern string    `json:"model_pattern,omitempty"`
	Metric       string    `json:"metric"`
	Cap          int64     `json:"cap"`
	CapCurrency  string    `json:"cap_currency,omitempty"`
	Cycle        string    `json:"cycle"`
	CycleHours   int       `json:"cycle_hours,omitempty"`
	Enforce      bool      `json:"enforce"`
	Note         string    `json:"note,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (b storedBudget) clone() storedBudget { return b }

type BudgetActor struct {
	AuditActor
	MemberOnly bool
}

type BudgetCatalog struct {
	ConfiguresProject func(name string) bool
	ConfiguresKey     func(id string) bool
}

type BudgetChange struct {
	Cap     *int64
	Enforce *bool
	Note    *string
}

func (e auditEvent) changesBudgets() bool {
	return e.Budget != nil || e.DeleteBudgetID != "" || e.ResetBudgetID != ""
}

func (s *Store) applyBudgetEventLocked(ev auditEvent) {
	if ev.Budget != nil {
		s.putBudgetLocked(*ev.Budget)
	}
	if ev.DeleteBudgetID != "" {
		delete(s.budgets, ev.DeleteBudgetID)
		delete(s.budgetResets, ev.DeleteBudgetID)
	}
	if ev.ResetBudgetID != "" {
		s.budgetResets[ev.ResetBudgetID] = ev.At.UTC()
	}
}

func (s *Store) noteMemberBudgetLocked(ev auditEvent) {
	if ev.MemberBudget {
		s.budgetWrites[ev.Actor.UserID] = append(s.recentBudgetWritesLocked(ev.Actor.UserID, ev.At), ev.At)
	}
}

func (s *Store) putBudgetLocked(b storedBudget) { s.budgets[b.ID] = &b }

func (s *Store) publishBudgetsLocked() {
	next := &budgetsapi.StoredRules{Rules: make([]budgetsapi.Rule, 0, len(s.budgets)), Resets: maps.Clone(s.budgetResets)}
	for _, b := range sortedValues(s.budgets) {
		next.Rules = append(next.Rules, budgetsapi.Rule(b))
	}
	s.storedRules.Store(next)
}

func (s *Store) StoredBudgets() *budgetsapi.StoredRules { return s.storedRules.Load() }

func (s *Store) KeyLineage(keyID string) (parentID, userID string, ok bool) {
	k, ok := s.AuthSnapshot().keys[keyID]
	if !ok {
		return "", "", false
	}
	return k.ParentID, k.OwnerID, true
}

func (a *AuthSnapshot) KeyOwner(keyID string) (userID string, ok bool) {
	k, ok := a.keys[keyID]
	if !ok {
		return "", false
	}
	return k.OwnerID, true
}

func (a *AuthSnapshot) KeyRejected(keyID string, now time.Time) KeyReject {
	k, ok := a.keys[keyID]
	if !ok {
		return KeyRejectDisabled
	}
	owner, ok := a.users[k.OwnerID]
	if !ok {
		return KeyRejectDisabled
	}
	return checkChain(owner, a.chain(k), now)
}

func (a *AuthSnapshot) MayUseProject(userID, project string) bool {
	u, ok := a.users[userID]
	return ok && a.mayUseProject(u, project)
}

func (a *AuthSnapshot) UserActive(userID string) bool {
	u, ok := a.users[userID]
	return ok && u.Status == UserActive
}

func (s *Store) CheckBudgetKey(userID, keyID string, now time.Time) error {
	auth := s.AuthSnapshot()
	if owner, ok := auth.KeyOwner(keyID); !ok || owner != userID {
		return ErrKeyNotFound
	}
	if auth.KeyRejected(keyID, now) != "" {
		return ErrKeyNotActive
	}
	return nil
}

func (s *Store) checkBudgetTargetLocked(r budgetsapi.Rule, catalog BudgetCatalog, now time.Time) error {
	auth := s.AuthSnapshot()
	if r.UserID != "" && !auth.UserActive(r.UserID) {
		return ErrUserNotFound
	}
	if r.Project != "" {
		if _, stored := s.projectLocked(r.Project); !stored && !catalog.ConfiguresProject(r.Project) {
			return ErrProjectNotFound
		}
	}
	if r.KeyID == "" {
		return nil
	}
	if owner, stored := auth.KeyOwner(r.KeyID); stored {
		return s.CheckBudgetKey(owner, r.KeyID, now)
	}
	if !catalog.ConfiguresKey(r.KeyID) {
		return ErrKeyNotFound
	}
	return nil
}

func (s *Store) checkBudgetRoomLocked(r budgetsapi.Rule) error {
	auth := s.AuthSnapshot()
	owner, _ := auth.KeyOwner(r.KeyID)
	all, onKey := 0, 0
	for _, b := range s.budgets {
		if b.ManagedBy != r.ManagedBy {
			continue
		}
		if r.ManagedBy == budgetsapi.ManagedByMember {
			if other, _ := auth.KeyOwner(b.KeyID); other != owner {
				continue
			}
			if b.KeyID == r.KeyID {
				onKey++
			}
		}
		all++
	}
	if r.ManagedBy == budgetsapi.ManagedByMember && (onKey >= MaxMemberBudgetsPerKey || all >= MaxMemberBudgetsPerUser) || all >= MaxAdminBudgets {
		return ErrTooManyBudgets
	}
	return nil
}

func (s *Store) recentBudgetWritesLocked(userID string, now time.Time) []time.Time {
	var recent []time.Time
	for _, at := range s.budgetWrites[userID] {
		if now.Sub(at).Abs() < BudgetWriteWindow {
			recent = append(recent, at)
		}
	}
	return recent
}

func (s *Store) commitBudgetLocked(verb string, ev auditEvent, actor BudgetActor, now time.Time) error {
	ev.At, ev.Op, ev.Actor, ev.MemberBudget = now.UTC(), verb+"_budget", actor.AuditActor, actor.MemberOnly
	if actor.MemberOnly {
		ev.Op = verb + "_my_budget"
		if len(s.recentBudgetWritesLocked(actor.UserID, now)) >= BudgetWriteLimit {
			return ErrBudgetRateLimited
		}
	}
	return s.commitLocked(ev, s.diskVersion < snapshotVersion)
}

func (s *Store) CreateBudget(r budgetsapi.Rule, catalog BudgetCatalog, actor BudgetActor, now time.Time) (budgetsapi.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.Origin, r.ManagedBy, r.CreatedAt, r.UpdatedAt = OriginStore, budgetsapi.ManagedByAdmin, now.UTC(), now.UTC()
	var err error
	if actor.MemberOnly {
		r.Project, r.UserID, r.ManagedBy = "", "", budgetsapi.ManagedByMember
		err = s.CheckBudgetKey(actor.UserID, r.KeyID, now)
	} else {
		err = s.checkBudgetTargetLocked(r, catalog, now)
	}
	if err != nil {
		return budgetsapi.Rule{}, err
	}
	if r.Metric == budgetsapi.MetricListCost && r.CapCurrency == "" {
		return budgetsapi.Rule{}, ErrBudgetPricingMissing
	}
	if err := s.checkBudgetRoomLocked(r); err != nil {
		return budgetsapi.Rule{}, err
	}
	if r.ID, err = s.newBudgetIDLocked(); err != nil {
		return budgetsapi.Rule{}, err
	}
	stored := storedBudget(r)
	return r, s.commitBudgetLocked("create", auditEvent{Budget: &stored}, actor, now)
}

func (s *Store) newBudgetIDLocked() (string, error) {
	for range 8 {
		id, err := randomID(budgetsapi.StoredIDPrefix)
		if err != nil {
			return "", err
		}
		if _, exists := s.budgets[id]; !exists {
			return id, nil
		}
	}
	return "", ErrNameConflict
}

func (s *Store) writableBudgetLocked(id string, actor BudgetActor) (storedBudget, error) {
	b, ok := s.budgets[id]
	if !ok {
		return storedBudget{}, ErrBudgetNotFound
	}
	if !actor.MemberOnly {
		return *b, nil
	}
	if owner, stored := s.AuthSnapshot().KeyOwner(b.KeyID); !stored || owner != actor.UserID || b.ManagedBy != budgetsapi.ManagedByMember {
		return storedBudget{}, ErrBudgetNotFound
	}
	return *b, nil
}

func (s *Store) countingBudgetLocked(id string, actor BudgetActor, now time.Time) (storedBudget, error) {
	b, err := s.writableBudgetLocked(id, actor)
	if err == nil && actor.MemberOnly {
		err = s.CheckBudgetKey(actor.UserID, b.KeyID, now)
	}
	return b, err
}

func (s *Store) UpdateBudget(id string, change BudgetChange, actor BudgetActor, now time.Time) (budgetsapi.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.countingBudgetLocked(id, actor, now)
	if err != nil {
		return budgetsapi.Rule{}, err
	}
	next := cur
	if change.Cap != nil {
		next.Cap = *change.Cap
	}
	if change.Enforce != nil {
		next.Enforce = *change.Enforce
	}
	if change.Note != nil {
		next.Note = *change.Note
	}
	if next != cur {
		next.UpdatedAt = now.UTC()
	}
	return budgetsapi.Rule(next), s.commitBudgetLocked("update", auditEvent{Budget: &next, BudgetBefore: &cur}, actor, now)
}

func (s *Store) DeleteBudget(id string, actor BudgetActor, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.writableBudgetLocked(id, actor)
	if err != nil {
		return err
	}
	return s.commitBudgetLocked("delete", auditEvent{DeleteBudgetID: id, BudgetBefore: &cur}, actor, now)
}

func (s *Store) ResetBudget(id string, configured bool, actor BudgetActor, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !configured || actor.MemberOnly {
		if _, err := s.countingBudgetLocked(id, actor, now); err != nil {
			return err
		}
	}
	return s.commitBudgetLocked("reset", auditEvent{ResetBudgetID: id}, actor, now)
}
