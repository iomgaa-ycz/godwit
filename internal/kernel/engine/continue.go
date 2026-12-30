package engine

import (
	"fmt"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const (
	streamContinuations  = 2
	retryPause           = time.Second
	emptyHeldRetries     = 1
	emptyThinkingRetries = 3
	emptyDefaultRetries  = 2
)

const (
	EventContinuation          = "stream_continue"
	EventContinuationSuccess   = "stream_continue_success"
	EventContinuationExhausted = "stream_continue_exhausted"
	EventContinuationRefused   = "stream_continue_prefill_refused"
	EventPrefillPanic          = "stream_prefill_panic"
	EventEmptyReask            = "empty_reply_reask"
	EventEmptyExhausted        = "empty_reply_exhausted"
)

func (at *attempt) retryEvent(event string, n int) {
	c := at.c
	c.e.count(event)
	c.e.log.Info(event, "call", c.id, "account", at.acct.ID, "model", at.model, "retry", n)
}

func emptyReply(v hook.Verdict) bool {
	return v.Kind == hook.VerdictFailure && v.Failure != nil && v.Failure.EmptyReply
}

func (at *attempt) emptyLimit() int {
	c := at.c
	switch {
	case !c.released && !at.lastCandidate:
		return emptyHeldRetries
	case c.releasedThinking:
		return emptyThinkingRetries
	default:
		return emptyDefaultRetries
	}
}

func (at *attempt) readReasks(stream contract.EventStream) (events, held []contract.Event, v hook.Verdict) {
	c := at.c
	for n := 0; ; n++ {
		events, held, v = at.read(stream)
		if !emptyReply(v) || !c.own.stream || at.tr == nil {
			return events, held, v
		}
		if stopped, yes := c.stopped(); yes {
			at.reportQuota(v, v.Failure)
			at.endQuota = nil
			return nil, nil, stopped
		}
		if contract.Counted(at.tally.Usage()) {
			return events, held, v
		}
		if n >= at.emptyLimit() {
			at.retryEvent(EventEmptyExhausted, n)
			return events, held, v
		}
		at.reportQuota(v, v.Failure)
		at.endQuota = nil
		if v = c.pause(retryPause << n); v.Kind != hook.VerdictOK {
			return nil, nil, v
		}
		at.retryEvent(EventEmptyReask, n+1)
		at.addReask()
		at.tally.NextSend()
		at.cool = nil
		reply, sent := at.sendReply()
		if sent.Kind != hook.VerdictOK {
			at.reaskFailed = true
			return nil, nil, sent
		}
		stream = reply.Stream
	}
}

func resumablePrefix(events []contract.Event) bool {
	something := false
	for _, ev := range events {
		if !ev.Class.Resumable() && ev.Class != contract.EventUsage {
			return false
		}
		something = something || ev.Class == contract.EventThinking || ev.Class == contract.EventContent
	}
	return something
}

func requestTurnedAway(v hook.Verdict) bool {
	if v.Failure == nil {
		return false
	}
	switch v.Failure.Status {
	case 400, 404, 422:
		return true
	}
	return false
}

func (at *attempt) canContinue(v hook.Verdict, beforeStream bool, n int) bool {
	c := at.c
	if v.Kind != hook.VerdictFailure && v.Kind != hook.VerdictAttemptStopped {
		return false
	}
	if at.reaskFailed || emptyReply(v) || v.Failure != nil && v.Failure.Refused {
		return false
	}
	if beforeStream && (at.sent.IsZero() || requestTurnedAway(v)) {
		return false
	}
	if !c.own.stream || !c.released || at.tr == nil || n >= streamContinuations {
		return false
	}
	if _, ok := c.kind.Impl.(contract.ContinuableKind); !ok {
		return false
	}
	if !resumablePrefix(c.forwarded) || c.wr.Broken() {
		return false
	}
	if _, stopped := c.stopped(); stopped {
		return false
	}
	return at.supportsPrefill(n)
}

func (at *attempt) supportsPrefill(n int) bool {
	c := at.c
	allow, v := c.g.Prefill(at.up, at.acct, at.model)
	if v.Kind == hook.VerdictDegraded {
		c.e.count(EventPrefillPanic)
		c.e.log.Error("continuation capability panicked", "call", c.id, "account", at.acct.ID, "model", at.model, "retry", n)
	}
	return v.Kind == hook.VerdictOK && allow
}

func (at *attempt) continuationAttempt() (*attempt, []byte, any, hook.Verdict) {
	c := at.c
	kind := c.kind.Impl.(contract.ContinuableKind)
	site := hook.Site{Method: hook.KindCall, PluginID: c.kind.PluginID}
	type continued struct {
		ir     any
		filter contract.EventFilter
	}
	next, err := hook.Do(c.g, site, func() (continued, error) {
		ir, filter, err := kind.Continue(c.scope.Ctx(), c.call, c.forwarded)
		if err != nil {
			return continued{}, fmt.Errorf("build continuation: %w", err)
		}
		return continued{ir: ir, filter: filter}, nil
	})
	if v := c.g.Read(site, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		return nil, nil, nil, v
	}
	encode := hook.Site{Method: hook.IngressEncode, PluginID: c.in.PluginID}
	body, err := hook.Do(c.g, encode, func() ([]byte, error) { return c.in.Impl.Encode(c.scope.Ctx(), c.call, next.ir) })
	if v := c.g.Read(encode, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		return nil, nil, nil, v
	}
	nextAt, ok := c.newAttempt(account.Candidate{
		Account: at.acct, UpstreamModel: at.model,
		Model: at.candidateModel, Generation: at.gen, Limits: at.limits, Watchdog: at.waits,
	})
	if !ok {
		return nil, nil, nil, c.kindBroke(c.scope.Stop(), "continuation candidate is no longer usable")
	}
	nextAt.chain, nextAt.lastCandidate, nextAt.continues = true, at.lastCandidate, at.try.Seq
	nextAt.filter = c.g.Filter(c.kind.PluginID, next.filter)
	return nextAt, body, next.ir, hook.Verdict{Kind: hook.VerdictOK}
}

func (at *attempt) continueReply(end attemptEnd) attemptEnd {
	if !at.canContinue(end.v, false, 0) {
		at.finish(end.v)
		return end
	}
	at.chain = true
	accountVerdict := end.v
	lastCut := end

	defer func() { at.finishAccount(accountVerdict) }()
	at.finish(end.v)
	current := at
	for n := 0; ; n++ {
		if v := at.c.recordedPause(retryPause<<n, contract.WaitContinuation, at.acct.ID, at.c.seq+1); v.Kind != hook.VerdictOK {
			return attemptEnd{at: current, v: v}
		}
		at.retryEvent(EventContinuation, n+1)
		next, body, ir, v := at.continuationAttempt()
		if v.Kind != hook.VerdictOK {
			at.c.clearContinuationSeq()
			return attemptEnd{at: current, v: v}
		}
		next.continues = current.try.Seq
		current = next
		reply, v := next.send(body, ir, at.try.Sub)
		beforeStream := v.Kind != hook.VerdictOK
		end = attemptEnd{at: next, v: v}
		if v.Kind == hook.VerdictUnsupported {
			end.v = at.c.kindBroke(at.c.scope.Stop(), "continuation request became unsupported")
		} else if !beforeStream {
			end.events, end.held, end.v = next.readReasks(reply.Stream)
			next.finish(end.v)

			if !next.openingFailure && (end.v.Kind == hook.VerdictOK || end.v.Kind == hook.VerdictFailure || end.v.Kind == hook.VerdictAttemptStopped) {
				accountVerdict = end.v
				lastCut = end
			}
		}
		if end.v.Kind == hook.VerdictOK {
			at.retryEvent(EventContinuationSuccess, n+1)
			return end
		}
		if beforeStream && requestTurnedAway(end.v) && !next.supportsPrefill(n+1) {
			at.retryEvent(EventContinuationRefused, n+1)
			at.c.setTraceMessage(lastCut.at.message)
			at.c.lastMessage = lastCut.at.message
			return lastCut
		}
		if !next.canContinue(end.v, beforeStream, n+1) {
			if next.openingFailure && !next.sent.IsZero() && end.v.Kind == hook.VerdictFailure && end.v.Failure != nil && end.v.Failure.Status >= 400 && end.v.Failure.Status <= 599 {
				at.c.continuationFailure = end.v.Failure
			}
			at.retryEvent(EventContinuationExhausted, n+1)
			return end
		}
	}
}

func (at *attempt) filterEvents(events []contract.Event) ([]contract.Event, hook.Verdict) {
	var filtered []contract.Event
	site := hook.Site{Method: hook.KindFilter, PluginID: at.c.kind.PluginID}
	for _, ev := range events {
		outs, err := at.filter(ev)
		if err == nil {
			for _, out := range outs {
				if out.Class != ev.Class {
					err = &contract.InternalError{Message: "continuation filter changed an event's class from " + string(ev.Class) + " to " + string(out.Class)}
					break
				}
			}
		}
		if v := at.c.g.Read(site, at.a.Stop(), err); v.Kind != hook.VerdictOK {
			return nil, v
		}
		filtered = append(filtered, outs...)
	}
	return filtered, hook.Verdict{Kind: hook.VerdictOK}
}
