package codex

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

const resetWeek = 7 * 24 * time.Hour

type resetSpent struct {
	Until  time.Time              `json:"until"`
	At     time.Time              `json:"at"`
	Result contract.RestoreResult `json:"result"`
}

type resetMutex chan struct{}

func (mu resetMutex) Lock()   { mu <- struct{}{} }
func (mu resetMutex) Unlock() { <-mu }

func (mu resetMutex) lock(ctx context.Context) error {
	select {
	case mu <- struct{}{}:

		if err := ctx.Err(); err != nil {
			mu.Unlock()
			return fmt.Errorf("codex reset canceled: %w", err)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("codex reset canceled: %w", ctx.Err())
	}
}

type resetState struct {
	mu                          resetMutex
	loaded                      bool
	spent                       map[string]resetSpent
	weekNext, expiryNext, until map[string]time.Time
	blockedUntil                time.Time
	uses                        []resetUse
	manual                      []manualReset
	now                         func() time.Time
	dirs                        func() []string
	attempts, rereadFailures    atomic.Uint64
	invalidCounts               atomic.Uint64
}

func newResetState() *resetState {
	return &resetState{mu: make(resetMutex, 1), spent: map[string]resetSpent{}, weekNext: map[string]time.Time{}, expiryNext: map[string]time.Time{}, until: map[string]time.Time{}, now: time.Now, dirs: codexauth.ActiveDirs}
}

var (
	resetProcess                        = newResetState()
	_            contract.QuotaRestorer = (*adapter)(nil)
)

func (a *adapter) resetState() *resetState {
	if a.resets != nil {
		return a.resets
	}
	return resetProcess
}

func (*adapter) RestoreInterval(acct contract.UpstreamAccount) time.Duration {
	s, ok := acct.Settings.(settings)
	if ok && (s.AutoReset == "expiring" || s.AutoReset == "both") {
		return 5 * time.Minute
	}
	return 0
}

func (a *adapter) RestoreQuota(ctx context.Context, acct contract.UpstreamAccount, cause contract.RestoreCause) (contract.RestoreResult, error) {
	s, ok := acct.Settings.(settings)
	if !ok {
		return contract.RestoreResult{}, nil
	}
	switch cause {
	case contract.RestoreNoCandidate:
		if s.AutoReset == "week" || s.AutoReset == "both" {
			return a.restoreWeek(ctx, acct)
		}
	case contract.RestoreManual:
		return a.restoreManual(ctx, acct)
	case contract.RestoreScheduled:
		if s.AutoReset == "expiring" || s.AutoReset == "both" {
			return a.restoreExpiring(ctx, acct)
		}
	}
	return contract.RestoreResult{}, nil
}

func (a *adapter) restoreWeek(ctx context.Context, acct contract.UpstreamAccount) (contract.RestoreResult, error) {
	state := a.resetState()
	asked := state.now()
	if err := state.mu.lock(ctx); err != nil {
		return contract.RestoreResult{}, err
	}
	defer state.mu.Unlock()
	now := state.now()
	if ctx.Err() != nil {
		return contract.RestoreResult{}, fmt.Errorf("codex reset canceled: %w", ctx.Err())
	}
	if now.Before(state.blockedUntil) {
		return contract.RestoreResult{}, nil
	}
	spent := state.spent[acct.ID]
	if now.Before(spent.Until) && asked.Before(spent.At) {
		return spent.Result, nil
	}
	if now.Before(state.weekNext[acct.ID]) {
		return contract.RestoreResult{}, nil
	}
	reading, err := a.resetRead(ctx, acct)
	now = state.now()
	if err != nil {
		state.weekNext[acct.ID] = now.Add(10 * time.Minute)
		return contract.RestoreResult{}, err
	}
	week := weekExhausted(reading.quota, now)
	wait := time.Minute
	if !week.IsZero() {
		wait = 10 * time.Minute
	}
	state.weekNext[acct.ID] = now.Add(wait)
	if now.Before(spent.Until) {
		blocked, _ := resetBlocked(reading.quota, now)
		if !blocked {
			return contract.RestoreResult{Restored: true, Quota: &reading.quota}, nil
		}
		return contract.RestoreResult{}, nil
	}
	if state.manualResetSince(acct.ID, now.Add(-resetWeek)) {
		if blocked, _ := resetBlocked(reading.quota, now); !blocked {
			return contract.RestoreResult{Restored: true, Quota: &reading.quota}, nil
		}
	}
	if week.IsZero() || reading.count <= 0 {
		return contract.RestoreResult{}, nil
	}
	credit, err := a.resetFirst(ctx, acct)
	if err != nil {
		slog.WarnContext(ctx, "codex reset credits unavailable; none used", "account_id", acct.ID, "reason", "week", "count", state.attempts.Add(1))
		return contract.RestoreResult{}, err
	}
	out, err := a.resetConsume(ctx, acct, "week", credit, state)
	if err != nil || !out.Restored {
		state.weekNext[acct.ID] = now.Add(10 * time.Minute)
		return out, err
	}
	state.spent[acct.ID] = resetSpent{week, state.now(), out}
	state.saveWeeks(state.dirs())
	return out, nil
}

func weekExhausted(q contract.QuotaSignal, now time.Time) time.Time {
	for _, w := range q.Windows {
		if w.Span >= 24*time.Hour && w.Used >= 100 && w.Resets.After(now) {
			return w.Resets
		}
	}
	return time.Time{}
}

func resetBlocked(q contract.QuotaSignal, now time.Time) (blocked bool, back time.Time) {
	unknown := false
	for _, w := range q.Windows {
		if w.Used >= 100 && (w.Resets.IsZero() || w.Resets.After(now)) {
			blocked = true
			if w.Resets.IsZero() {
				unknown = true
			} else if w.Resets.After(back) {
				back = w.Resets
			}
		}
	}
	if unknown {
		back = time.Time{}
	}
	return
}

func nextResetLook(until, now time.Time) time.Time {
	if near := until.Add(-time.Hour); near.After(now) {
		next := now.Add(30 * time.Minute)
		if near.Before(next) {
			next = near
		}
		return next
	}
	return now.Add(5 * time.Minute)
}

func expiringNow(q contract.QuotaSignal, until, now time.Time) bool {
	if until.IsZero() || !until.After(now) {
		return false
	}
	used := false
	for _, w := range q.Windows {
		used = used || w.Used > 0
	}
	blocked, back := resetBlocked(q, now)
	at := until.Add(-30 * time.Minute)
	return used && (!at.After(now) || blocked && (back.IsZero() || !back.Before(at)))
}

func (a *adapter) expiryRead(ctx context.Context, acct contract.UpstreamAccount) (resetReading, resetCredit, error) {
	reading, err := a.resetRead(ctx, acct)
	if err != nil || reading.count <= 0 {
		return reading, resetCredit{}, err
	}

	credit, _ := a.resetFirst(ctx, acct)
	return reading, credit, nil
}

func (state *resetState) expiryDecision(id string, reading resetReading, credit resetCredit, err error, now time.Time) bool {
	if err != nil {
		next := now.Add(30 * time.Minute)
		if u := state.until[id]; !u.IsZero() {
			next = nextResetLook(u, now)
		}
		state.expiryNext[id] = next
		return false
	}
	state.until[id] = credit.until
	if reading.count <= 0 || credit.until.IsZero() {
		state.expiryNext[id] = now.Add(6 * time.Hour)
		return false
	}
	state.expiryNext[id] = nextResetLook(credit.until, now)
	if !credit.until.After(now) {
		state.expiryNext[id] = now.Add(5 * time.Minute)
	}
	return expiringNow(reading.quota, credit.until, now)
}

func (a *adapter) restoreExpiring(ctx context.Context, acct contract.UpstreamAccount) (contract.RestoreResult, error) {
	state := a.resetState()
	if err := state.mu.lock(ctx); err != nil {
		return contract.RestoreResult{}, err
	}
	due := !state.now().Before(state.expiryNext[acct.ID])
	state.mu.Unlock()
	if !due {
		return contract.RestoreResult{}, nil
	}
	reading, credit, err := a.expiryRead(ctx, acct)
	if lockErr := state.mu.lock(ctx); lockErr != nil {
		return contract.RestoreResult{}, lockErr
	}
	defer state.mu.Unlock()
	now := state.now()
	if ctx.Err() != nil {
		return contract.RestoreResult{}, fmt.Errorf("codex reset canceled: %w", ctx.Err())
	}
	if now.Before(state.expiryNext[acct.ID]) {
		return contract.RestoreResult{}, nil
	}
	if !state.expiryDecision(acct.ID, reading, credit, err, now) {
		return contract.RestoreResult{}, err
	}

	reading, credit, err = a.expiryRead(ctx, acct)
	now = state.now()
	if !state.expiryDecision(acct.ID, reading, credit, err, now) {
		return contract.RestoreResult{}, err
	}
	out, err := a.resetConsume(ctx, acct, "expiring", credit, state)
	if out.Restored {
		state.expiryNext[acct.ID] = state.now().Add(5 * time.Minute)
	}
	return out, err
}
