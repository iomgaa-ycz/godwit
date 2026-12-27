package engine

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func (c *run) answer() contract.Outcome {
	s := c.rounds(c.own.body, c.own.ir, false)
	switch {
	case s.out != nil:
		c.deadlineWait = s.bound
		return c.fail(*s.out)
	case s.v.Kind != hook.VerdictOK:
		return c.fail(c.outcomeOf(s.v))

	case c.own.stream:
		return c.streamed(s.end)
	}
	return c.whole(s.end)
}

func (c *run) streamed(end attemptEnd) contract.Outcome {
	var ans contract.Answer
	v := hook.Verdict{Kind: hook.VerdictOK}
	if end.answer != nil {
		ans = *end.answer
	} else {
		events := end.events
		if c.released {
			events = append(slices.Clone(c.forwarded), end.held...)
		}
		ans, v = c.complete(contract.Answer{Events: events}, nil)
		if v.Kind == hook.VerdictFailure && v.Failure.Refused {
			c.reportSafetyRefusal(end.at.acct.ID, end.at.candidateModel, v.Failure, "end")
		}
	}
	if v.Kind != hook.VerdictOK {

		if c.released && cutOff(v) {
			c.forgetSession(end.at)
		}
		return c.fail(c.outcomeOf(v))
	}
	c.recordSession(end.at, end.at.tally.Usage(), time.Now())
	c.released = true
	c.releaseRecord()

	for _, ev := range end.held {
		if v := c.forwardUpstream(ev, end.at.header); v.Kind != hook.VerdictOK {
			return c.fail(c.outcomeOf(v))
		}
	}
	c.cache.Store(ans)
	return contract.Outcome{Kind: contract.OutcomeSuccess}
}

func sameClass(in contract.Event, outs []contract.Event) error {
	if in.Class != contract.EventEnd {
		for _, out := range outs {
			if out.Class != in.Class {
				return &contract.InternalError{
					Message: "response translator changed an event's class from " + string(in.Class) + " to " + string(out.Class),
				}
			}
		}
		return nil
	}
	if n := len(outs); n == 0 || outs[n-1].Class != contract.EventEnd {
		return &contract.InternalError{Message: "response translator did not end the translated end event with an end event"}
	}
	for _, out := range outs[:len(outs)-1] {
		if out.Class != contract.EventMetadata {
			return &contract.InternalError{
				Message: "response translator put a " + string(out.Class) + " event before the end event; only metadata events may come before it",
			}
		}
	}
	return nil
}

func (at *attempt) read(s contract.EventStream) (events, held []contract.Event, v hook.Verdict) {
	st := at.c.g.Stream(at.up.PluginID, s)
	defer at.closeStream(st)
	wd := at.startWatchdog(st)
	defer at.stopWatchdog(wd)
	at.c.publishStreamHeader(at)
	defer at.c.publishStreamHeader(nil)
	var rt contract.ResponseTranslator
	if at.tr != nil {
		if rt, v = at.responseTranslator(); v.Kind != hook.VerdictOK {
			return nil, nil, v
		}
	}
	events, held, v = at.pump(st, rt)
	return events, held, v
}

func (at *attempt) pump(st *hook.Stream, rt contract.ResponseTranslator) (events, held []contract.Event, v hook.Verdict) {
	c := at.c
	var pending []contract.Event
	var rawBytes int
	thinking := false
	allowThinking := c.g.ReleaseThinking(at.up, at.acct, at.model)

	allowThinking = allowThinking || at.lastCandidate
	began := at.received
	for {
		ev, err := st.Next()
		if err != nil {
			return events, nil, c.g.Read(hook.Site{Method: hook.StreamNext, PluginID: at.up.PluginID}, at.a.Stop(), err)
		}
		now := time.Now()
		if ev.Class.RefreshesWatchdog() {
			c.refreshWatchdog()
		}
		if at.first.IsZero() {
			at.first = now
		}
		at.last = now
		c.observeEvent(&at.try, ev)
		if v := at.tally.Event(ev); v.Kind != hook.VerdictOK {
			return events, nil, v
		}
		if ev.Class == contract.EventError {
			return events, nil, c.g.Read(hook.Site{Method: hook.StreamErrorEvent, PluginID: at.up.PluginID}, at.a.Stop(), ev.Err)
		}
		outs := []contract.Event{ev}
		if rt != nil {
			outs, err = rt.Event(at.a.Ctx(), ev)
			site := hook.Site{Method: hook.TranslateResponse, PluginID: at.tr.PluginID}
			if err == nil {
				err = sameClass(ev, outs)
			}
			if v := c.g.Read(site, at.a.Stop(), err); v.Kind != hook.VerdictOK {
				return events, nil, v
			}
		}
		if at.filter != nil {
			outs, v = at.filterEvents(outs)
			if v.Kind != hook.VerdictOK {
				return events, nil, v
			}
		}
		if !c.released {
			events = append(events, outs...)
		}
		if ev.Class == contract.EventEnd {
			return events, append(pending, outs...), hook.Verdict{Kind: hook.VerdictOK}
		}
		if !c.released {
			pending = append(pending, outs...)
			rawBytes += len(ev.Raw)
			thinking = thinking || ev.Class == contract.EventThinking
			sizeLimit := rawBytes > streamHoldBytes
			timeLimit := thinking && time.Since(began) > streamHoldDuration
			if !ev.Class.CountsAsContent() && (ev.Class != contract.EventThinking || !allowThinking) && !sizeLimit && !timeLimit {
				continue
			}
			if sizeLimit || timeLimit {
				c.e.count(EventHoldLimit)
				c.e.log.Debug("held stream released at limit", "call", c.id, "account", at.acct.ID, "bytes", sizeLimit, "duration", timeLimit)
			}
			c.released = true
			c.releaseRecord()
			c.releasedThinking = ev.Class == contract.EventThinking && allowThinking
			events = nil
			outs, pending = pending, nil
		}
		at.released.Store(true)
		for _, out := range outs {
			if v := c.forwardUpstream(out, at.header); v.Kind != hook.VerdictOK {
				return events, nil, v
			}
		}
	}
}

func (c *run) forwardUpstream(ev contract.Event, up http.Header) hook.Verdict {
	v := c.forward(ev, up)
	if v.Kind == hook.VerdictOK {
		c.forwarded = append(c.forwarded, ev)
	}
	return v
}

func (c *run) forward(ev contract.Event, up http.Header) hook.Verdict {
	if ev.Class == contract.EventEnd {
		c.stopKeepalive()
	}
	c.writeActivity(true)
	defer c.writeActivity(false)
	if _, v := c.wr.EnsureStream(c.responseHeaders(up, c.latest, ""), c.latestAccount()); v.Kind != hook.VerdictOK {
		return v
	}
	return c.wr.WriteEvent(ev)
}

func (c *run) whole(end attemptEnd) contract.Outcome {
	ans, v := *end.answer, end.completion

	c.subMu.Lock()
	c.ended = true
	answered, reasked := c.latest, c.subAnswered
	c.subMu.Unlock()
	if v.Kind == hook.VerdictOK && ans.Result == nil {
		v = c.g.Read(hook.Site{Method: hook.KindComplete, PluginID: c.kind.PluginID}, c.scope.Stop(),
			&contract.InternalError{Message: "Complete passed a non-streamed answer with no result"})
	}
	if v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}

	if !reasked {
		c.recordSession(end.at, end.at.tally.Usage(), time.Now())
	}
	if v := c.wr.WriteResultHeaders(ans.Result, c.responseHeaders(answered.header, answered, ""), answered.acct.ID); v.Kind != hook.VerdictOK {
		return c.fail(c.outcomeOf(v))
	}
	c.cache.Store(ans)
	return contract.Outcome{Kind: contract.OutcomeSuccess}
}

func (c *run) complete(a contract.Answer, sub contract.SubAttempter) (contract.Answer, hook.Verdict) {
	site := hook.Site{Method: hook.KindComplete, PluginID: c.kind.PluginID}
	ans, err := hook.Do(c.g, site, func() (contract.Answer, error) {
		return c.kind.Impl.Complete(c.scope.Ctx(), c.call, a, sub)
	})
	v := c.g.Read(site, c.scope.Stop(), err)
	propagated := false
	if err != nil {
		propagated, v = c.completionSource(site, err, v)
	}
	if v.Kind != hook.VerdictOK && c.latest != nil && !propagated {
		c.latest.recordVerdict(v)
	}
	return ans, v
}

type subAttempter struct {
	c       *run
	expired bool
	used    bool
}

//nolint:contextcheck
func (s *subAttempter) SubAttempt(ctx context.Context, ir any) (result *contract.Result, err error) {
	c := s.c
	c.subMu.Lock()
	defer c.subMu.Unlock()
	seq := c.seq
	defer func() {
		if err != nil && c.seq > seq {
			err = &subAttemptError{err: err, message: c.lastMessage}
		}
	}()
	if c.ended || s.expired {
		return nil, &contract.InternalError{Message: "sub-attempt asked for after the call ended"}
	}
	s.used = true
	if c.beginSubAttempt() {
		defer c.endSubAttempt()
	}
	if stop := c.scope.Stop(); stop.Call != "" {
		return nil, &contract.Stopped{Reason: stop.Call, Err: c.scope.Ctx().Err()}
	}
	if err := ctx.Err(); err != nil {
		return nil, &contract.InternalError{Message: "sub-attempt asked for with a context that is already done", Err: err}
	}
	site := hook.Site{Method: hook.IngressEncode, PluginID: c.in.PluginID}
	body, err := hook.Do(c.g, site, func() ([]byte, error) { return c.in.Impl.Encode(c.scope.Ctx(), c.call, ir) })
	if v := c.g.Read(site, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		return nil, verdictError(v)
	}
	c.subEnd = nil
	st := c.rounds(body, ir, true)
	switch {
	case st.out != nil:

		f := st.failure
		if f == nil {
			f = &contract.Failure{Category: contract.Transient, Message: "no candidate account for the sub-attempt"}
		}
		c.subEnd = &subEnd{failure: f, outcome: *st.out, bound: st.bound}
		return nil, f
	case st.v.Kind != hook.VerdictOK:
		return nil, verdictError(st.v)
	}
	return st.end.res, nil
}

type subEnd struct {
	failure *contract.Failure
	outcome contract.Outcome
	bound   bool
}

func verdictError(v hook.Verdict) error {
	switch v.Kind {
	case hook.VerdictStopped:
		return &contract.Stopped{Reason: v.Reason, Err: v.Err}
	case hook.VerdictFailure, hook.VerdictAttemptStopped:
		return v.Failure
	}
	return &contract.InternalError{Message: "sub-attempt", Err: v.Err}
}

func (c *run) replay(reply contract.Reply, cached *contract.Result) (o contract.Outcome, done bool) {
	if reply.Result != nil {

		v := c.wr.WriteResultHeaders(reply.Result, c.responseHeaders(nil, nil, ""))
		if !c.wr.Begun() {
			return c.fail(c.outcomeOf(v)), true
		}
		c.landed(cached.Usage)
		if v.Kind != hook.VerdictOK {
			return c.fail(c.outcomeOf(v)), true
		}
		return contract.Outcome{Kind: contract.OutcomeSuccess}, true
	}
	s := reply.Stream
	defer c.cache.CloseReplayed(s)
	landed := false
	for {
		ev, v := c.cache.NextReplayed(s, landed)
		if v.Kind == hook.VerdictDegraded && !landed {
			return contract.Outcome{}, false
		}
		if v.Kind != hook.VerdictOK {
			if landed {
				c.landed(cached.Usage)
			}
			return c.fail(c.outcomeOf(v)), true
		}
		if !landed && c.scope.Request().Err() != nil {
			return c.fail(contract.Outcome{Kind: contract.OutcomeCanceled}), true
		}

		landed = true
		v = c.forward(ev, nil)

		if v.Kind != hook.VerdictOK || ev.Class == contract.EventEnd {
			c.landed(cached.Usage)
			if v.Kind != hook.VerdictOK {
				return c.fail(c.outcomeOf(v)), true
			}
			return contract.Outcome{Kind: contract.OutcomeSuccess}, true
		}
	}
}

func (c *run) landed(u contract.Usage) {
	u = maps.Clone(u)
	if err := contract.ValidateUsage(c.measures, u); err != nil {

		c.kindBroke(hook.Stop{}, "invalid usage in a cache replay: "+err.Error())
		u = nil
	}
	c.hit, c.hitUsage = true, u
	c.meter.CacheHit(u)
}

type subAttemptError struct {
	err     error
	message string
}

func (e *subAttemptError) Error() string { return e.err.Error() }
func (e *subAttemptError) Unwrap() error { return e.err }

func (c *run) completionSource(site hook.Site, err error, v hook.Verdict) (bool, hook.Verdict) {
	var source *subAttemptError
	var internal *contract.InternalError
	var stopped *contract.Stopped
	inspectErr := c.g.Invoke(site, func() error {
		errors.As(err, &source)
		if source != nil {
			if v.Kind == hook.VerdictInternal {
				errors.As(err, &internal)
			}
			if v.Kind == hook.VerdictStopped {
				errors.As(err, &stopped)
			}
		}
		return nil
	})
	if inspectErr != nil {
		v = c.g.Read(site, c.scope.Stop(), inspectErr)
	}
	propagated := source != nil && (v.Failure != nil && source.err == v.Failure || internal != nil && source.err == internal || stopped != nil && source.err == stopped) //nolint:errorlint
	if propagated {
		c.lastMessage = source.message
		c.setTraceMessage(source.message)
	}
	return propagated, v
}
