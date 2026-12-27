package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

var (
	ErrRestoreUnavailable = errors.New("manual restoration is unavailable")

	ErrRestoreInProgress = errors.New("a manual restoration is in progress")

	ErrRestoreUnsupported = errors.New("adapter does not implement quota restoration")
)

type ManualResult struct {
	Result string
	Quota  *contract.QuotaRecord
}

type manualJob struct {
	done     chan struct{}
	cancel   context.CancelFunc
	deadline time.Time
	result   ManualResult
	ended    time.Time
}

type ManualRestorations struct {
	e            *Engine
	ctx          context.Context //nolint:containedctx
	mu           sync.Mutex
	active       *manualJob
	stopping     chan struct{}
	done         chan struct{}
	stopped      bool
	stopDeadline time.Time
}

func (e *Engine) StartManualRestorations(ctx context.Context) *ManualRestorations {
	return &ManualRestorations{e: e, ctx: context.WithoutCancel(ctx), stopping: make(chan struct{}), done: make(chan struct{})}
}

func (m *ManualRestorations) StopDispatch() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case <-m.stopping:
		return m.done
	default:
	}
	close(m.stopping)
	job := m.active
	if job == nil {
		m.stopped = true
		close(m.done)
		return m.done
	}
	job.cancel()
	m.stopDeadline = time.Now().Add(quotaQueryStopWait)
	go func() {
		timer := time.NewTimer(quotaQueryStopWait)
		defer timer.Stop()
		select {
		case <-job.done:
		case <-timer.C:
			m.e.count("manual_restore_stop_timeout")
			m.e.log.Warn("manual restoration did not stop within ten seconds")
		}
		m.mu.Lock()
		m.stopped = true
		close(m.done)
		m.mu.Unlock()
	}()
	return m.done
}

func (m *ManualRestorations) Restore(id string) (ManualResult, error) {
	m.mu.Lock()
	select {
	case <-m.stopping:
		m.mu.Unlock()
		return ManualResult{}, ErrRestoreUnavailable
	default:
	}
	if m.active != nil {
		m.mu.Unlock()
		return ManualResult{}, ErrRestoreInProgress
	}
	e := m.e
	e.publishMu.RLock()
	set, release := e.rt.Acquire()
	opts := *e.opts.Load()
	v, err := e.accounts.AdminAccount(id)
	e.publishMu.RUnlock()
	if err != nil {
		release()
		m.mu.Unlock()
		return ManualResult{}, fmt.Errorf("manual restoration account: %w", err)
	}
	up, ok := set.Upstream(v.Account.Adapter)
	var restorer contract.QuotaRestorer
	if ok {
		restorer, ok = up.Impl.(contract.QuotaRestorer)
	}
	if !ok {
		release()
		m.mu.Unlock()
		return ManualResult{}, ErrRestoreUnsupported
	}
	if v.Account.Proxy == "" {
		v.Account.Proxy = opts.Proxy
	}
	ctx, cancel := context.WithTimeout(m.ctx, quotaRestoreTimeout)
	end, _ := ctx.Deadline()
	job := &manualJob{done: make(chan struct{}), cancel: cancel, deadline: end}
	m.active = job
	go func() {
		defer release()
		defer cancel()
		r := contract.RestoreResult{}
		panicked := false
		settings, err := parseAccount(set, e.g)(v.Account.Adapter, v.RawSettings)
		if err == nil {
			v.Account.Settings = settings
			r, err = hook.Do(e.g, hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}, func() (contract.RestoreResult, error) {
				returned := false
				defer func() {
					if !returned {
						panicked = true
					}
				}()
				result, callErr := restorer.RestoreQuota(ctx, v.Account, contract.RestoreManual)
				returned = true
				if callErr != nil {
					return result, fmt.Errorf("manual quota restoration: %w", callErr)
				}
				return result, nil
			})
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		job.ended = time.Now()
		result := ManualResult{Result: "not_restored"}
		switch {
		case m.stopped || (!m.stopDeadline.IsZero() && !job.ended.Before(m.stopDeadline)):
			result.Result = "discarded"
			e.restoreDiscarded(v, "manual restoration stopped")
		case err != nil:
			result.Result = "adapter_error"
			if panicked {
				result.Result = "panic"
			} else if errors.Is(err, contract.ErrRestoreUncertain) {
				result.Result = "uncertain"
			}
			e.restoreFailed(v, err)
		case r.Restored:
			result.Result = "discarded"
			if restored, reading := e.applyRestorationReading(v, r, contract.RestoreManual, ""); restored {
				result.Result, result.Quota = "restored", reading
			}
		}
		job.result = result
		m.active = nil
		m.record(id, v.Account.Adapter, result.Result)
		close(job.done)
	}()
	m.mu.Unlock()
	timer := time.NewTimer(time.Until(end))
	defer timer.Stop()
	select {
	case <-m.stopping:
		return ManualResult{}, ErrRestoreUnavailable
	case <-job.done:
		select {
		case <-m.stopping:
			return ManualResult{}, ErrRestoreUnavailable
		default:
		}
		if job.ended.Before(end) {
			return job.result, nil
		}
	case <-timer.C:
	}
	m.record(id, v.Account.Adapter, "timeout")
	e.log.Warn("manual restoration timed out", "account", id, "adapter", v.Account.Adapter, "err", context.DeadlineExceeded)
	return ManualResult{Result: "timeout"}, nil
}

func (m *ManualRestorations) record(id, adapter, result string) {
	m.e.count("manual_restore_" + result)
	m.e.log.Info("manual restoration result", "account", id, "adapter", adapter, "result", result)
}
