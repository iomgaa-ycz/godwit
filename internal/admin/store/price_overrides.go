package store

import (
	"errors"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const MaxPriceOverrides = 1000

var (
	ErrPriceOverrideNotFound = errors.New("price override not found")
	ErrRevisionConflict      = errors.New("the price override has another revision")
	ErrTooManyPriceOverrides = errors.New("price override limit reached")
)

func (e auditEvent) changesPrices() bool {
	return e.PriceOverride != nil || e.DeletePriceOverride != nil
}

func (s *Store) applyPriceEventLocked(ev auditEvent) {
	if ev.PriceOverride != nil {
		next := ev.PriceOverride.Clone()
		next.Revision, next.UpdatedAt = ev.Seq, ev.At.UTC()
		s.prices[next.Key()] = &next
	}
	if ev.DeletePriceOverride != nil {
		delete(s.prices, *ev.DeletePriceOverride)
	}
}

func (s *Store) publishPricesLocked() {
	all := make([]pricingapi.Override, 0, len(s.prices))
	for _, o := range s.prices {
		all = append(all, *o)
	}
	s.storedPrices.Store(pricingapi.NewOverrides(all...))
}

func (s *Store) PriceOverrides() *pricingapi.Overrides { return s.storedPrices.Load() }

func revisionIs(cur *pricingapi.Override, expected *uint64) bool {
	if cur == nil || expected == nil {
		return cur == nil && expected == nil
	}
	return cur.Revision == *expected
}

func (s *Store) SetPriceOverride(o pricingapi.Override, expected *uint64, actor AuditActor, now time.Time) (pricingapi.Override, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, before := o.Key(), s.prices[o.Key()]
	if !revisionIs(before, expected) {
		return pricingapi.Override{}, ErrRevisionConflict
	}
	if before == nil && len(s.prices) >= MaxPriceOverrides {
		return pricingapi.Override{}, ErrTooManyPriceOverrides
	}
	o.Revision, o.UpdatedAt = 0, time.Time{}
	if err := s.commitLocked(auditEvent{At: now.UTC(), Op: "set_price_override", Actor: actor, PriceOverride: &o, PriceOverrideBefore: before}, false); err != nil {
		return pricingapi.Override{}, err
	}
	return s.prices[key].Clone(), nil
}

func (s *Store) DeletePriceOverride(account, upstreamModel string, expected *uint64, actor AuditActor, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := pricingapi.KeyOfOverride(account, upstreamModel)
	before, exists := s.prices[key]
	if !exists {
		return ErrPriceOverrideNotFound
	}
	if !revisionIs(before, expected) {
		return ErrRevisionConflict
	}
	return s.commitLocked(auditEvent{At: now.UTC(), Op: "delete_price_override", Actor: actor, DeletePriceOverride: &key, PriceOverrideBefore: before}, false)
}
