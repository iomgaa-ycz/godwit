package weighted

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const ID = "weighted"

const pruneThreshold = 1024

const seatKeep = 24 * time.Hour

const sweepEvery = time.Hour

func init() {
	contract.Register(contract.Manifest{ID: ID, Slots: []string{"strategy"}, Builtin: true, Apply: apply})
}

func apply(ctx contract.Ctx) error {
	if err := checkConfig(ctx.Config()); err != nil {
		return err
	}

	s := newStrategy()
	undo, err := ctx.Registry().Strategy(ID, s)
	if err != nil {
		return fmt.Errorf("%s: register strategy: %w", ID, err)
	}
	ctx.OnDispose(undo)
	if err := ctx.Go("sweep", s.sweepHourly); err != nil {
		return fmt.Errorf("%s: start the pool sweep: %w", ID, err)
	}
	return nil
}

func checkConfig(raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var none struct{}
	if err := dec.Decode(&none); err != nil {
		return fmt.Errorf("%s: takes no configuration (only null or {}): %w", ID, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: configuration has data after its JSON value", ID)
	}
	return nil
}

type strategy struct {
	mu    sync.Mutex
	pools map[string]*pool
}

var _ contract.Strategy = (*strategy)(nil)

func newStrategy() *strategy { return &strategy{pools: map[string]*pool{}} }

func (s *strategy) sweepHourly(ctx context.Context) error {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.sweep(time.Now())
		}
	}
}

func (s *strategy) sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, p := range s.pools {
		p.dropExpired(now)
		if len(p.seats) == 0 {
			delete(s.pools, key)
		}
	}
}

type pool struct {
	seats map[string]*seat
}

type seat struct {
	weight    int
	current   int
	expiresAt time.Time
}

func (s *strategy) Order(_ context.Context, call *contract.Call, cands []contract.Candidate) ([]int, error) {
	if len(cands) == 0 {
		return []int{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := modelkey.Key(cands[0].Model)
	if call.Pool != "" {
		key += "\x00" + call.Pool
	}
	p := s.pools[key]
	if p == nil {
		p = &pool{seats: map[string]*seat{}}
		s.pools[key] = p
	}
	best := p.pick(cands)

	order := make([]int, 0, len(cands))
	order = append(order, best)
	for i := range cands {
		if i != best {
			order = append(order, i)
		}
	}
	return order, nil
}

func weightOf(c contract.Candidate) int { return max(c.Weight, 1) }

func (p *pool) pick(cands []contract.Candidate) int {
	now := time.Now()

	changed := false
	for _, c := range cands {
		if st := p.seats[c.AccountID]; st != nil {
			if !now.Before(st.expiresAt) {
				delete(p.seats, c.AccountID)
			} else if st.weight != weightOf(c) {
				changed = true
			}
		}
	}
	if changed {
		for _, st := range p.seats {
			st.current = 0
		}
	}
	for _, c := range cands {
		st := p.seats[c.AccountID]
		if st == nil {
			st = &seat{}
			p.seats[c.AccountID] = st
		}
		st.weight = weightOf(c)
		st.expiresAt = now.Add(seatKeep)
	}
	p.prune(now)
	best, total := 0, 0
	for i, c := range cands {
		st := p.seats[c.AccountID]
		st.current += st.weight
		total += st.weight
		if st.current > p.seats[cands[best].AccountID].current {
			best = i
		}
	}
	p.seats[cands[best].AccountID].current -= total
	return best
}

func (p *pool) prune(now time.Time) {
	if len(p.seats) > pruneThreshold {
		p.dropExpired(now)
	}
}

func (p *pool) dropExpired(now time.Time) {
	for id, st := range p.seats {
		if !now.Before(st.expiresAt) {
			delete(p.seats, id)
		}
	}
}
