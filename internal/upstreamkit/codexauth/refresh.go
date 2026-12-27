package codexauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type RefreshReason string

const (
	Forced               RefreshReason = "forced"
	ProactiveExpiry      RefreshReason = "proactive_expiry"
	Scheduled            RefreshReason = "scheduled"
	UnauthorizedRecovery RefreshReason = "unauthorized_recovery"
)

type RefreshError struct {
	Reason    RefreshReason
	Permanent bool
}

func (e *RefreshError) Error() string {
	if e.Permanent {
		return "codex token refresh rejected; sign in again"
	}
	return "codex token refresh temporarily failed"
}

type flight struct {
	done   chan struct{}
	record Record
	err    error
}

func (s *Store) Get(ctx context.Context, seed []byte, accountID, proxy string) (Record, error) {
	return s.obtain(ctx, seed, accountID, proxy, nil)
}

func (s *Store) Recover(ctx context.Context, seed []byte, accountID, proxy string, used contract.Credential) (Record, error) {
	return s.obtain(ctx, seed, accountID, proxy, &used)
}

func (s *Store) obtain(ctx context.Context, seed []byte, accountID, proxy string, used *contract.Credential) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, fmt.Errorf("obtain codex tokens: %w", err)
	}
	key := Fingerprint(seed)
	g := s.state
	g.mu.Lock()
	if s.closed {
		g.mu.Unlock()
		return Record{}, errors.New("codex token store is closed")
	}
	e := g.records[key]
	if e == nil {
		e = &entry{}
		g.records[key] = e
	}
	if e.permanent != nil {
		err := *e.permanent
		err.Reason = failureReason(e.record, used)
		g.mu.Unlock()
		return Record{}, &err
	}
	if e.record == nil {

		if f := e.flight; f != nil {
			g.mu.Unlock()
			return s.await(ctx, f, Record{}, failureReason(nil, used), accountID)
		}
		var err error
		e.record, err = s.read(key)
		if err != nil {
			g.mu.Unlock()
			return Record{}, err
		}
		if e.record != nil {

			e.dirty = true
			g.persist(accountID)
		}
	}
	callerReason := failureReason(e.record, used)
	reason := RefreshReason("")
	var current Record
	if e.record == nil {
		var err error
		current, err = ParseSeed(seed)
		if err != nil {
			slog.Error("codex login seed is invalid", "account_id", accountID)
			g.mu.Unlock()
			return Record{}, err
		}
		reason = Forced
	} else {
		current = *e.record
		if used != nil {
			if string(current.AccessToken.Reveal()) != string(used.Reveal()) {
				g.mu.Unlock()
				return current, nil
			}
			reason = UnauthorizedRecovery
		} else {
			reason = due(current, s.client.now())
		}
	}
	if e.flight != nil {
		f := e.flight
		g.mu.Unlock()
		return s.await(ctx, f, current, callerReason, accountID)
	}
	if reason == "" {
		g.mu.Unlock()
		return current, nil
	}
	f := &flight{done: make(chan struct{})}
	e.flight = f
	s.pending.Add(1)

	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	go func() {
		defer s.pending.Done()
		defer cancel()
		next, err := s.client.refresh(refreshCtx, current, proxy, reason)
		g.mu.Lock()
		defer g.mu.Unlock()
		if err == nil {
			e.record = &next
			e.dirty = true
			g.persist(accountID)
		} else {
			var re *RefreshError
			if errors.As(err, &re) && re.Permanent {
				e.permanent = re
				slog.Error("codex token refresh rejected; sign in again", "account_id", accountID)
			}
		}

		f.record, f.err = next, err
		e.flight = nil
		close(f.done)
	}()
	g.mu.Unlock()
	return s.await(ctx, f, current, callerReason, accountID)
}

func failureReason(current *Record, used *contract.Credential) RefreshReason {
	if used != nil {
		return UnauthorizedRecovery
	}
	if current == nil {
		return Forced
	}
	if _, ok := expiry(*current); ok {
		return ProactiveExpiry
	}
	return Scheduled
}

func (s *Store) await(ctx context.Context, f *flight, current Record, reason RefreshReason, accountID string) (Record, error) {
	select {
	case <-ctx.Done():
		return Record{}, fmt.Errorf("wait for codex token refresh: %w", ctx.Err())
	case <-f.done:
		var re *RefreshError
		if !errors.As(f.err, &re) {
			return f.record, f.err
		}
		if !re.Permanent && reason != Forced && reason != UnauthorizedRecovery && usable(current, s.client.now()) {
			slog.Warn("codex token refresh temporarily failed; using current access token", "account_id", accountID, "refresh_reason", reason)
			return current, nil
		}
		err := *re
		err.Reason = reason
		return Record{}, &err
	}
}

func due(r Record, now time.Time) RefreshReason {
	if exp, ok := expiry(r); ok {
		if !exp.After(now.Add(5 * time.Minute)) {
			return ProactiveExpiry
		}
	} else if r.LastRefresh.IsZero() || r.LastRefresh.Before(now.Add(-8*24*time.Hour)) {
		return Scheduled
	}
	return ""
}

func usable(r Record, now time.Time) bool {
	if r.AccessToken.IsZero() {
		return false
	}
	exp, ok := expiry(r)
	return !ok || exp.After(now)
}
