package engine

import (
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func (c *run) outcomeOf(v hook.Verdict) contract.Outcome {
	c.safetyRefusalEnded = false
	c.deadlineWait = false
	if o, ok := v.Outcome(); ok {
		if v.Kind == hook.VerdictStopped && (v.Reason == contract.StopRetryBudget || v.Reason == contract.StopStalled) {
			o.RetryAfter = c.retryAfter(c.led.last)
		}
		return o
	}
	if (v.Kind == hook.VerdictFailure || v.Kind == hook.VerdictAttemptStopped) && v.Failure != nil {

		if c.subEnd != nil && v.Failure == c.subEnd.failure {
			c.safetyRefusalEnded = c.subEnd.outcome.Kind == contract.OutcomeRequestRejected && v.Failure.Refused
			c.deadlineWait = c.subEnd.bound
			return c.subEnd.outcome
		}
		switch f := v.Failure; {
		case f.Refused:
			return c.safetyOutcome(f)

		case f == c.continuationFailure:
			o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: f.Status, Message: f.Message}
			copyUpstreamError(&o, f)
			return o
		case f.Category == contract.RequestRejected:
			o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: f.Status, Message: f.Message}
			copyUpstreamError(&o, f)
			return o
		case f.Category == contract.ResultInvalid:
			o := contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: f.Message}
			copyUpstreamError(&o, f)
			return o
		case f.Category == contract.SourceDead && c.direct() && !c.translationFault(v):
			status := f.Status
			if status < 400 || status > 599 {
				status = 0
			}
			o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: status, Message: f.Message}
			copyUpstreamError(&o, f)
			return o
		}
		return c.exhausted(v.Failure)
	}

	c.e.log.Error("call engine ended a call on a verdict that ends nothing; internal error",
		"call", c.id, "verdict", v.Kind.String())
	return contract.Outcome{Kind: contract.OutcomeInternal}
}

func (c *run) translationFault(v hook.Verdict) bool {
	return v.CoolModelOnly || (v.Failure != nil && v.Failure == c.translationFailed)
}

func adapterModelOnly(f *contract.Failure) bool {
	return f.Cooldown != nil && f.Cooldown.Scope == contract.CooldownModel
}

func copyUpstreamError(o *contract.Outcome, f *contract.Failure) {
	o.Raw, o.Protocol, o.Type, o.Code, o.Param = f.Raw, f.Protocol, f.Type, f.Code, f.Param
}

func (c *run) exhausted(last *contract.Failure) contract.Outcome {
	c.safetyRefusalEnded = false
	if last != nil && last.Refused {
		return c.safetyOutcome(last)
	}
	return contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: c.retryAfter(last)}
}

func (c *run) retryAfter(last *contract.Failure) time.Duration {
	if c.direct() {
		if last != nil {
			return last.RetryAfter
		}
		return 0
	}
	now := time.Now()
	if v := c.poolView(now); len(v.cands) == 0 && v.back.After(now) {
		return v.back.Sub(now)
	}
	return 0
}

func (c *run) fail(o contract.Outcome) contract.Outcome {
	c.stopKeepalive()
	if o.Kind == contract.OutcomeCanceled {
		return o
	}
	wr := c.writer()
	var up http.Header
	var at *attempt
	if (o.Kind == contract.OutcomeRequestRejected || o.Kind == contract.OutcomeResultInvalid) && c.latest != nil {
		at = c.latest
		up = c.latest.header
	}
	header := c.responseHeaders(up, at, o.Kind)
	if c.safetyRefusalEnded && o.Kind == contract.OutcomeRequestRejected {
		header.Del("Retry-After")
	}
	account := ""
	if at != nil {
		account = at.acct.ID
	}
	wr.Fail(o, header, account)
	return o
}

func (c *run) writer() *hook.Writer {
	if c.wr == nil {
		c.wr = c.g.NewWriter(c.scope, c.in, c.w, c.call, nil, c.progress)
	}
	return c.wr
}

func (c *run) close(o contract.Outcome) {
	c.stopKeepalive()
	c.projectPermit.Release()
	c.unregister()

	if c.wr != nil {
		defer c.wr.Close()
	}

	c.subMu.Lock()
	c.ended = true
	seq := c.seq
	c.subMu.Unlock()
	c.noteEnd(o.Kind)
	if c.meter != nil {
		c.meter.End(o.Kind)
	}
	now := time.Now()
	if c.hit {
		c.observe(contract.Record{
			Kind: contract.RecordCacheHit, At: now, CallID: c.id,
			Outcome: o.Kind, Status: o.StatusCode(), Usage: c.hitUsage,
		})
	}
	if o.Kind != contract.OutcomeSuccess {
		c.observe(contract.Record{
			Kind: contract.RecordCallFailure, At: now, CallID: c.id, Seq: seq,
			DirectKey: c.direct(),
			Outcome:   o.Kind, Status: o.StatusCode(),
		})
	}
	c.emitCallEnd(o, now, seq)
}

func (c *run) observe(rec contract.Record) {
	for _, q := range c.set.Observers() {
		q.Impl.Record(rec)
	}
}

func (c *run) observeEvent(try *contract.Attempt, ev contract.Event) {
	for _, q := range c.set.Observers() {
		q.Impl.Event(c.call, try, ev)
	}
}
