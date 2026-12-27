package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const (
	EventQuotaQueryFailed      = "quota_query_failed"
	EventQuotaQueryDiscarded   = "quota_query_discarded"
	EventQuotaQueryDisabled    = "quota_query_disabled"
	EventQuotaQuerySucceeded   = "quota_query_succeeded"
	EventQuotaQueryStopTimeout = "quota_query_stop_timeout"
	quotaQueryTimeout          = 30 * time.Second
	quotaQueryStopWait         = 10 * time.Second
)

type quotaUse struct{ generation, seq uint64 }

type quotaUses struct {
	mu   sync.Mutex
	used map[string]quotaUse
	wake chan struct{}
}

func (e *Engine) noteQuotaSend(id string, gen uint64) {
	e.quotaUses.mu.Lock()
	if e.quotaUses.used == nil {
		e.quotaUses.used = make(map[string]quotaUse)
	}
	u := e.quotaUses.used[id]
	if gen >= u.generation {
		if gen != u.generation {
			u = quotaUse{generation: gen}
		}
		u.seq++
		e.quotaUses.used[id] = u
	}
	if e.quotaUses.wake != nil {
		select {
		case e.quotaUses.wake <- struct{}{}:
		default:
		}
	}
	e.quotaUses.mu.Unlock()
}

type QuotaQueries struct {
	e        *Engine
	stop     chan struct{}
	done     chan struct{}
	mu       sync.Mutex
	stopping bool
	states   map[string]*quotaQueryState
	pending  map[string]bool
}

type quotaQueryState struct {
	generation     uint64
	consumed       uint64
	ended          time.Time
	disabledLogged bool
}

type quotaQueryResult struct {
	signal contract.QuotaSignal
	err    error
	ended  time.Time
}

type quotaQuery struct {
	account   account.QuotaAccount
	state     *quotaQueryState
	cancel    context.CancelFunc
	timer     *time.Timer
	deadline  time.Time
	result    chan quotaQueryResult
	abandoned bool
}

func (e *Engine) StartQuotaQueries(ctx context.Context) *QuotaQueries {
	q := &QuotaQueries{e: e, stop: make(chan struct{}), done: make(chan struct{}), states: make(map[string]*quotaQueryState)}
	e.quotaUses.mu.Lock()
	e.quotaUses.wake = make(chan struct{}, 1)
	e.quotaUses.mu.Unlock()
	go q.run(context.WithoutCancel(ctx))
	return q
}

func (q *QuotaQueries) Stop() { <-q.StopDispatch() }

func (q *QuotaQueries) StopDispatch() <-chan struct{} {
	q.mu.Lock()
	if !q.stopping {
		q.stopping = true
		close(q.stop)
	}
	q.mu.Unlock()
	return q.done
}

func (q *QuotaQueries) run(ctx context.Context) {
	defer close(q.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var active *quotaQuery
	for {
		select {
		case <-q.stop:
			q.shutdown(active)
			return
		default:
		}
		if active == nil {
			active = q.next(ctx)
		}
		var results <-chan quotaQueryResult
		var deadline <-chan time.Time
		if active != nil {
			results = active.result
			if !active.abandoned {
				deadline = active.timer.C
			}
		}
		select {
		case <-q.stop:
			q.shutdown(active)
			return
		case r := <-results:
			active.cancel()
			active.timer.Stop()
			q.complete(active, r)
			active = nil
		case <-deadline:
			q.timeout(active)
		case <-q.e.quotaUses.wake:
		case <-tick.C:
		}
	}
}

func (q *QuotaQueries) next(ctx context.Context) *quotaQuery {
	e := q.e
	e.publishMu.RLock()
	set, release := e.rt.Acquire()
	opts := *e.opts.Load()
	views := e.accounts.QuotaAccounts()
	kept := false
	defer func() {
		if !kept {
			release()
		}
	}()
	present := make(map[string]bool, len(views))
	for _, v := range views {
		present[v.Account.ID] = true
	}
	e.quotaUses.mu.Lock()
	for id := range e.quotaUses.used {
		if !present[id] {
			delete(e.quotaUses.used, id)
		}
	}
	e.quotaUses.mu.Unlock()

	e.publishMu.RUnlock()
	for id := range q.states {
		if !present[id] {
			delete(q.states, id)
		}
	}
	for id := range q.pending {
		if !present[id] {
			delete(q.pending, id)
		}
	}
	if len(q.pending) == 0 {
		q.pending = present
	}
	for _, v := range views {
		if !q.pending[v.Account.ID] {
			continue
		}
		delete(q.pending, v.Account.ID)
		up, ok := set.Upstream(v.Account.Adapter)
		if !ok {
			continue
		}
		querier, ok := up.Impl.(contract.QuotaQuerier)
		if !ok {
			continue
		}
		if v.Account.Proxy == "" {
			v.Account.Proxy = opts.Proxy
		}
		s := q.states[v.Account.ID]
		if s == nil || s.generation != v.Generation {
			s = &quotaQueryState{generation: v.Generation}
			q.states[v.Account.ID] = s
		}
		site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}
		interval, err := hook.Do(e.g, site, func() (time.Duration, error) { return querier.QuotaInterval(v.Account), nil })
		if err != nil {
			if !s.disabledLogged {
				s.disabledLogged = true
				q.fail(v, err)
			}
			continue
		}
		if interval <= 0 {
			if !s.disabledLogged {
				s.disabledLogged = true
				e.count(EventQuotaQueryDisabled)
				e.log.Debug("quota query disabled: nonpositive interval", "account", v.Account.ID, "adapter", v.Account.Adapter)
			}
			continue
		}
		e.quotaUses.mu.Lock()
		u := e.quotaUses.used[v.Account.ID]
		if u.generation != v.Generation || u.seq == s.consumed || (!s.ended.IsZero() && time.Since(s.ended) < interval) {
			e.quotaUses.mu.Unlock()
			continue
		}
		q.mu.Lock()
		if q.stopping {
			q.mu.Unlock()
			e.quotaUses.mu.Unlock()
			return nil
		}
		s.consumed = u.seq
		ctx, cancel := context.WithTimeout(ctx, quotaQueryTimeout)
		end, _ := ctx.Deadline()
		job := &quotaQuery{account: v, state: s, cancel: cancel, deadline: end, timer: time.NewTimer(time.Until(end)), result: make(chan quotaQueryResult)}
		kept = true
		go func() {
			signal, err := hook.Do(e.g, site, func() (contract.QuotaSignal, error) { return querier.QueryQuota(ctx, v.Account) })
			r := quotaQueryResult{signal: signal, err: err, ended: time.Now()}
			release()
			select {
			case job.result <- r:
			case <-q.done:
				q.discard(v, "scheduler stopped")
			}
		}()
		q.mu.Unlock()
		e.quotaUses.mu.Unlock()
		return job
	}
	return nil
}

func (q *QuotaQueries) timeout(job *quotaQuery) {
	job.abandoned = true
	job.cancel()
	job.state.ended = job.deadline
	q.fail(job.account, context.DeadlineExceeded)
}

func (q *QuotaQueries) complete(job *quotaQuery, r quotaQueryResult) {
	if !job.abandoned && !r.ended.Before(job.deadline) {
		q.timeout(job)
	}
	if job.abandoned {
		q.discard(job.account, "query returned after abandonment")
		return
	}
	job.state.ended = r.ended
	if r.err != nil {
		q.fail(job.account, r.err)
		return
	}
	err := q.e.accounts.Quota(job.account.Account.ID, job.account.Generation, r.signal)
	switch {
	case errors.Is(err, account.ErrStaleAccount), errors.Is(err, account.ErrUnknownAccount):
		q.discard(job.account, "account removed or changed")
	case err != nil:
		q.fail(job.account, err)
	default:
		q.e.count(EventQuotaQuerySucceeded)
		q.e.log.Debug("quota query applied", "account", job.account.Account.ID, "adapter", job.account.Account.Adapter)
	}
}

func (q *QuotaQueries) shutdown(job *quotaQuery) {
	if job == nil {
		return
	}
	defer job.timer.Stop()
	job.cancel()
	if job.abandoned {
		return
	}
	until := time.Now().Add(quotaQueryStopWait)
	timer := time.NewTimer(quotaQueryStopWait)
	defer timer.Stop()
	select {
	case r := <-job.result:
		if !r.ended.Before(until) {
			q.stopTimeout(job)
			q.discard(job.account, "query returned after shutdown wait")
			return
		}
		q.complete(job, r)
	case <-job.timer.C:
		q.timeout(job)
	case <-timer.C:
		q.stopTimeout(job)
	}
}

func (q *QuotaQueries) stopTimeout(job *quotaQuery) {
	q.e.count(EventQuotaQueryStopTimeout)
	q.e.log.Warn("quota query did not stop within ten seconds; late result will be discarded", "account", job.account.Account.ID, "adapter", job.account.Account.Adapter)
}

func (q *QuotaQueries) fail(v account.QuotaAccount, err error) {
	q.e.count(EventQuotaQueryFailed)
	q.e.log.Warn("quota query failed", "account", v.Account.ID, "adapter", v.Account.Adapter, "err", err)
}

func (q *QuotaQueries) discard(v account.QuotaAccount, reason string) {
	q.e.count(EventQuotaQueryDiscarded)
	q.e.log.Info("quota query result discarded", "account", v.Account.ID, "adapter", v.Account.Adapter, "reason", reason)
}
