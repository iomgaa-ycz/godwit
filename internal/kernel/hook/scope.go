package hook

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const handedOverCallTimeout = 5 * time.Second

var errScopeEnded = errors.New("hook: scope ended")

type Stop struct {
	Call    contract.StopReason
	Attempt contract.StopReason
}

type CallScope struct {
	req    context.Context
	ctx    context.Context
	cancel context.CancelCauseFunc

	endDeadline context.CancelFunc
	deadlineSet bool

	unwatch func() bool

	mu     sync.Mutex
	handed bool

	rewritePanicked      atomic.Bool
	rewriteFlushFailures atomic.Uint64
}

func NewCallScope(req context.Context, deadline time.Time) *CallScope {
	base := context.WithoutCancel(req)
	endDeadline := context.CancelFunc(func() {})
	if !deadline.IsZero() {
		base, endDeadline = context.WithDeadlineCause(base, deadline,
			&contract.Stopped{Reason: contract.StopDeadline, Err: context.DeadlineExceeded})
	}
	ctx, cancel := context.WithCancelCause(base)
	c := &CallScope{req: req, ctx: ctx, cancel: cancel, endDeadline: endDeadline, deadlineSet: !deadline.IsZero()}
	c.unwatch = context.AfterFunc(req, c.callerGone)
	return c
}

func (c *CallScope) SetDeadline(deadline time.Time) bool {
	if c.deadlineSet {
		return false
	}
	c.deadlineSet = true
	if deadline.IsZero() {
		return true
	}
	c.ctx, c.endDeadline = context.WithDeadlineCause(c.ctx, deadline,
		&contract.Stopped{Reason: contract.StopDeadline, Err: context.DeadlineExceeded})
	return true
}

func (c *CallScope) callerGone() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handed {
		return
	}
	c.cancel(&contract.Stopped{Reason: contract.StopCallerGone, Err: context.Cause(c.req)})
}

func (c *CallScope) Ctx() context.Context { return c.ctx }

func (c *CallScope) Request() context.Context { return c.req }

func (c *CallScope) StopRetryBudget() {
	c.cancel(&contract.Stopped{Reason: contract.StopRetryBudget, Err: context.Canceled})
}

func (c *CallScope) StopStalled() {
	c.cancel(&contract.Stopped{Reason: contract.StopStalled, Err: context.Canceled})
}

func (c *CallScope) End() {
	c.unwatch()
	c.cancel(errScopeEnded)
	c.endDeadline()
}

func (c *CallScope) HandedOver() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handed
}

func (c *CallScope) markHandedOver() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handed = true
}

func (c *CallScope) Stop() Stop {
	if c.ctx.Err() == nil || c.HandedOver() {
		return Stop{}
	}
	var s *contract.Stopped
	if !errors.As(context.Cause(c.ctx), &s) {
		return Stop{}
	}
	return Stop{Call: s.Reason}
}

func (c *CallScope) AfterHandOverContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(c.req), handedOverCallTimeout)
}

type AttemptScope struct {
	call   *CallScope
	ctx    context.Context
	cancel context.CancelCauseFunc
}

func (c *CallScope) NewAttempt() *AttemptScope {
	ctx, cancel := context.WithCancelCause(c.ctx)
	return &AttemptScope{call: c, ctx: ctx, cancel: cancel}
}

func (a *AttemptScope) Ctx() context.Context { return a.ctx }

func (a *AttemptScope) StopWatchdog() {
	a.cancel(&contract.Stopped{Reason: contract.StopWatchdog, Err: context.Canceled})
}

func (a *AttemptScope) End() { a.cancel(errScopeEnded) }

func (a *AttemptScope) Stop() Stop {
	s := a.call.Stop()
	if s.Call != "" || a.ctx.Err() == nil {
		return s
	}
	var st *contract.Stopped
	if errors.As(context.Cause(a.ctx), &st) && st.Reason == contract.StopWatchdog {
		s.Attempt = contract.StopWatchdog
	}
	return s
}
