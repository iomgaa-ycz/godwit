package engine

import (
	"context"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type QuotaRestorations struct {
	e        *Engine
	stop     chan struct{}
	done     chan struct{}
	mu       sync.Mutex
	stopping bool
	started  time.Time
	states   map[string]*quotaRestoreState
	pending  map[string]bool
}

type quotaRestoreState struct {
	generation     uint64
	ended          time.Time
	disabledLogged bool
}

type quotaRestoreResult struct {
	result contract.RestoreResult
	err    error
	ended  time.Time
}

type quotaRestoreJob struct {
	account   account.QuotaAccount
	state     *quotaRestoreState
	cancel    context.CancelFunc
	timer     *time.Timer
	deadline  time.Time
	result    chan quotaRestoreResult
	abandoned bool
}

func (e *Engine) StartQuotaRestorations(ctx context.Context) *QuotaRestorations {
	q := &QuotaRestorations{e: e, stop: make(chan struct{}), done: make(chan struct{}), started: time.Now(), states: make(map[string]*quotaRestoreState)}
	go q.run(context.WithoutCancel(ctx))
	return q
}

func (q *QuotaRestorations) Stop() { <-q.StopDispatch() }

func (q *QuotaRestorations) StopDispatch() <-chan struct{} {
	q.mu.Lock()
	if !q.stopping {
		q.stopping = true
		close(q.stop)
	}
	q.mu.Unlock()
	return q.done
}

func (q *QuotaRestorations) run(ctx context.Context) {
	defer close(q.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var active *quotaRestoreJob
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
		var results <-chan quotaRestoreResult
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
		case <-tick.C:
		}
	}
}

func (q *QuotaRestorations) next(ctx context.Context) *quotaRestoreJob {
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
		restorer, ok := up.Impl.(contract.QuotaRestorer)
		if !ok {
			continue
		}
		if v.Account.Proxy == "" {
			v.Account.Proxy = opts.Proxy
		}
		s := q.states[v.Account.ID]
		if s == nil || s.generation != v.Generation {
			s = &quotaRestoreState{generation: v.Generation}
			q.states[v.Account.ID] = s
		}
		site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}
		interval, err := hook.Do(e.g, site, func() (time.Duration, error) { return restorer.RestoreInterval(v.Account), nil })
		if err != nil {
			if !s.disabledLogged {
				s.disabledLogged = true
				q.e.restoreFailed(v, err)
			}
			continue
		}
		if interval <= 0 {
			if !s.disabledLogged {
				s.disabledLogged = true
				e.count(EventQuotaRestoreDisabled)
				e.log.Debug("quota restoration inquiry disabled: nonpositive interval", "account", v.Account.ID, "adapter", v.Account.Adapter)
			}
			continue
		}
		due := maxTime(q.started.Add(quotaRestoreStartup), v.GenerationStarted)
		if !s.ended.IsZero() {
			due = s.ended.Add(interval)
		}
		if time.Now().Before(due) {
			continue
		}
		q.mu.Lock()
		if q.stopping {
			q.mu.Unlock()
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, quotaRestoreTimeout)
		end, _ := ctx.Deadline()
		job := &quotaRestoreJob{account: v, state: s, cancel: cancel, deadline: end, timer: time.NewTimer(time.Until(end)), result: make(chan quotaRestoreResult)}
		kept = true
		go func() {
			result, err := hook.Do(e.g, site, func() (contract.RestoreResult, error) {
				return restorer.RestoreQuota(ctx, v.Account, contract.RestoreScheduled)
			})
			r := quotaRestoreResult{result: result, err: err, ended: time.Now()}
			release()
			select {
			case job.result <- r:
			case <-q.done:
				q.e.restoreDiscarded(v, "scheduler stopped")
			}
		}()
		q.mu.Unlock()
		return job
	}
	return nil
}

func (q *QuotaRestorations) timeout(job *quotaRestoreJob) {
	job.abandoned = true
	job.cancel()
	job.state.ended = job.deadline
	q.e.restoreFailed(job.account, context.DeadlineExceeded)
}

func (q *QuotaRestorations) complete(job *quotaRestoreJob, r quotaRestoreResult) {
	if !job.abandoned && !r.ended.Before(job.deadline) {
		q.timeout(job)
	}
	if job.abandoned {
		q.e.restoreDiscarded(job.account, "inquiry returned after abandonment")
		return
	}
	job.state.ended = r.ended
	if r.err != nil {
		q.e.restoreFailed(job.account, r.err)
		return
	}
	q.e.applyRestoration(job.account, r.result, contract.RestoreScheduled, "")
}

func (q *QuotaRestorations) shutdown(job *quotaRestoreJob) {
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
			q.e.restoreDiscarded(job.account, "inquiry returned after shutdown wait")
			return
		}
		q.complete(job, r)
	case <-job.timer.C:
		q.timeout(job)
	case <-timer.C:
		q.stopTimeout(job)
	}
}

func (q *QuotaRestorations) stopTimeout(job *quotaRestoreJob) {
	q.e.count(EventQuotaRestoreStopTimeout)
	q.e.log.Warn("quota restoration inquiry did not stop within ten seconds; late result will be discarded", "account", job.account.Account.ID, "adapter", job.account.Account.Adapter)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
