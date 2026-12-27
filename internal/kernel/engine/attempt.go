package engine

import (
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type attempt struct {
	message        string
	detail         *contract.AttemptRecord
	admission      contract.AdmissionMode
	admissionWait  time.Duration
	admissionWaits []contract.WaitRecord
	continues      int
	c              *run
	a              *hook.AttemptScope

	acct contract.UpstreamAccount

	model, candidateModel string

	gen uint64

	ticket *breaker.Ticket

	limits admission.Limits
	waits  account.WatchdogWaits
	frozen streamWaits
	permit *admission.Permit
	up     hook.Part[contract.Upstream]

	proto string

	tr *hook.Part[contract.Translator]

	try   contract.Attempt
	tally *hook.Tally

	header http.Header

	sent, first, last time.Time
	received          time.Time

	endQuota *contract.QuotaSignal

	cool           *hook.Verdict
	finished       bool
	accounted      bool
	chain          bool
	filter         contract.EventFilter
	openingFailure bool
	reaskFailed    bool
	lastCandidate  bool
	released       atomic.Bool

	flags *attemptState
}

func (c *run) newAttempt(cand account.Candidate) (at *attempt, ok bool) {
	up, ok := c.set.Upstream(cand.Account.Adapter)
	if !ok {
		c.recordSkip(cand.Account.ID, cand.Model, contract.SkipAdapterMissing, cand.Account.Adapter)
		c.e.count(EventAdapterMissing)
		c.e.log.Warn("account skipped: its adapter is not in the plugin set",
			"call", c.id, "policy", c.own.policyName, "account", cand.Account.ID, "adapter", cand.Account.Adapter)
		return nil, false
	}
	site := hook.Site{Method: hook.UpstreamOther, PluginID: up.PluginID}
	proto, err := hook.Do(c.g, site, func() (string, error) { return up.Impl.Protocol(), nil })
	if v := c.g.Read(site, c.scope.Stop(), err); v.Kind != hook.VerdictOK {
		c.recordSkip(cand.Account.ID, cand.Model, contract.SkipAdapterFailed, cand.Account.Adapter)
		c.e.count(EventAdapterProtocolFailed)
		c.e.log.Warn("account skipped: its adapter's Protocol failed",
			"call", c.id, "policy", c.own.policyName, "account", cand.Account.ID, "adapter", cand.Account.Adapter, "verdict", v.Kind.String())
		return nil, false
	}
	at = &attempt{c: c, acct: cand.Account, model: cand.UpstreamModel, candidateModel: cand.Model, gen: cand.Generation, limits: cand.Limits, waits: cand.Watchdog, up: up, proto: proto, flags: &attemptState{}}
	at.frozen = effectiveStreamWaits(c.defaults, cand.Watchdog)
	if at.acct.Proxy == "" {
		at.acct.Proxy = c.opts.Proxy
	}
	if c.direct() {
		at.acct.Credential = c.upstreamKey
	}
	if proto != "" && proto != c.own.protocol {
		tr, ok := c.set.Translator(c.own.protocol, proto)
		if !ok {
			c.recordSkip(cand.Account.ID, cand.Model, contract.SkipTranslatorMissing, proto)
			c.e.count(EventTranslatorMissing)
			c.e.log.Warn("account skipped: no translator from the inbound protocol to its adapter's",
				"call", c.id, "policy", c.own.policyName, "account", cand.Account.ID, "from", c.own.protocol, "to", proto)
			return nil, false
		}
		at.tr = &tr
	}
	return at, true
}

type attemptEnd struct {
	at *attempt
	v  hook.Verdict

	events, held []contract.Event

	res        *contract.Result
	answer     *contract.Answer
	completion hook.Verdict
}

func (at *attempt) run(body []byte, ir any, sub bool) attemptEnd {
	reply, v := at.send(body, ir, sub)
	if v.Kind != hook.VerdictOK {
		return attemptEnd{at: at, v: v}
	}
	if reply.Stream != nil {
		events, held, v := at.readReasks(reply.Stream)
		end := attemptEnd{at: at, v: v, events: events, held: held}
		if v.Kind == hook.VerdictOK && !at.c.released {
			ans, judged := at.c.complete(contract.Answer{Events: events}, nil)
			end.v = judged
			if judged.Kind == hook.VerdictOK {
				end.answer = &ans
			} else {
				at.c.e.count(EventHeldIncomplete)
				at.c.e.log.Debug("held stream failed completion", "call", at.c.id, "account", at.acct.ID, "verdict", judged.Kind.String())
			}
		}
		return at.continueReply(end)
	}
	res, v := at.result(reply.Result)
	return attemptEnd{at: at, v: v, res: res}
}

func (at *attempt) send(body []byte, ir any, sub bool) (reply contract.Reply, v hook.Verdict) {
	c := at.c
	c.seq++
	c.latest = at
	at.begin(sub)
	if modelkey.Key(at.candidateModel) != c.modelKey {
		c.e.count(EventFallbackAttempt)
		c.e.log.Debug("an attempt uses a fallback model", "call", c.id, "policy", c.own.policyName,
			"requested_model", c.model, "model", at.candidateModel, "upstream_model", at.model, "account", at.acct.ID)
	}
	at.a = c.scope.NewAttempt()
	at.tally = c.g.NewTally(at.up.PluginID, c.measures)
	target := contract.Target{AccountID: at.acct.ID, Adapter: at.acct.Adapter, Model: at.model}

	body, v = c.g.RewriteTry(at.a, c.tries, c.call, target, body)

	at.try = contract.Attempt{
		CallID: c.call.ID, Seq: c.seq, Sub: sub, Target: target,
		Request: contract.AttemptRequest{Body: body, Protocol: c.own.protocol, IR: ir},
	}
	if v.Kind != hook.VerdictOK {
		at.finish(v)
		return contract.Reply{}, v
	}

	if at.tr != nil {
		site := hook.Site{Method: hook.TranslateRequest, PluginID: at.tr.PluginID}

		view := at.try
		out, err := hook.Do(c.g, site, func() ([]byte, error) {
			return at.tr.Impl.Request(at.a.Ctx(), c.call, &view, view.Request.Body)
		})

		if err == nil && out == nil {
			err = &contract.InternalError{Message: "the request translator gave no body"}
		}
		if v := c.g.Read(site, at.a.Stop(), err); v.Kind != hook.VerdictOK {
			at.finish(v)
			return contract.Reply{}, v
		}
		at.try.Request.Body, at.try.Request.Protocol = out, at.proto
	}

	return at.sendReply()
}

func (at *attempt) sendReply() (contract.Reply, hook.Verdict) {
	c := at.c
	at.openingFailure = true

	site := hook.Site{Method: hook.UpstreamSend, PluginID: at.up.PluginID}
	at.sent, at.first, at.last = time.Now(), time.Time{}, time.Time{}
	at.markSent()
	reply, err := hook.Do(c.g, site, func() (contract.Reply, error) {
		if !c.direct() {
			c.e.noteQuotaSend(at.acct.ID, at.gen)
		}
		return at.up.Impl.Send(at.a.Ctx(), c.call, &at.try, at.acct)
	})
	if err != nil {
		if reply.Stream != nil {
			at.closeStream(c.g.Stream(at.up.PluginID, reply.Stream))
		}
		v := c.g.Read(site, at.a.Stop(), err)
		if v.Failure != nil {
			at.header = v.Failure.Header
		}
		if tv := at.tally.Reported(v); tv.Kind != hook.VerdictOK && v.Kind != hook.VerdictStopped {

			if v.Kind == hook.VerdictFailure {
				orig := v
				at.cool = &orig
			}
			v = tv
		}
		at.finish(v)
		return contract.Reply{}, v
	}

	if (reply.Result == nil) == (reply.Stream == nil) || (reply.Stream != nil) != c.own.stream {

		if reply.Stream != nil {
			at.closeStream(c.g.Stream(at.up.PluginID, reply.Stream))
		}
		if reply.Result != nil {
			at.tally.Result(reply.Result)
			if reply.Result.Quota != nil {
				at.endQuota = reply.Result.Quota
			}
		}
		v := c.g.Read(site, at.a.Stop(), &contract.InternalError{
			Message: "upstream adapter's reply has not exactly one of a result and a stream, the one the call wants",
		})
		at.finish(v)
		return contract.Reply{}, v
	}
	at.openingFailure = false
	at.received = time.Now()
	at.header = reply.Header
	return reply, hook.Verdict{Kind: hook.VerdictOK}
}

func (at *attempt) responseTranslator() (contract.ResponseTranslator, hook.Verdict) {
	c := at.c
	site := hook.Site{Method: hook.TranslateResponse, PluginID: at.tr.PluginID}
	rt, err := hook.Do(c.g, site, func() (contract.ResponseTranslator, error) {
		return at.tr.Impl.Response(at.a.Ctx(), c.call, &at.try)
	})
	if err == nil && rt == nil {
		err = &contract.InternalError{Message: "the translator's Response gave no translator"}
	}
	if v := c.g.Read(site, at.a.Stop(), err); v.Kind != hook.VerdictOK {
		return nil, v
	}
	return c.g.ResponseTranslator(at.tr.PluginID, rt), hook.Verdict{Kind: hook.VerdictOK}
}

func (at *attempt) result(res *contract.Result) (*contract.Result, hook.Verdict) {
	c := at.c
	at.first = time.Now()
	at.endQuota = res.Quota
	v := at.tally.Result(res)
	if v.Kind == hook.VerdictOK && at.tr != nil {
		var rt contract.ResponseTranslator
		if rt, v = at.responseTranslator(); v.Kind == hook.VerdictOK {
			site := hook.Site{Method: hook.TranslateResponse, PluginID: at.tr.PluginID}
			out, err := rt.Result(at.a.Ctx(), res)
			if err == nil && out == nil {
				err = &contract.InternalError{Message: "the response translator gave no result"}
			}
			if v = c.g.Read(site, at.a.Stop(), err); v.Kind == hook.VerdictOK {
				res = out
			}
		}
	}
	at.finish(v)
	return res, v
}

func (at *attempt) closeStream(st *hook.Stream) {
	c := at.c
	c.g.Read(hook.Site{Method: hook.StreamClose, PluginID: at.up.PluginID}, hook.Stop{}, st.Close())
	at.endQuota = st.Quota()
	if err := st.QuotaErr(); err != nil {
		c.g.Read(hook.Site{Method: hook.StreamQuota, PluginID: at.up.PluginID}, hook.Stop{}, err)
	}
}

func (at *attempt) finish(v hook.Verdict) {
	if at.finished {
		return
	}
	at.finished = true
	c := at.c
	now := time.Now()
	report := v
	if at.cool != nil {
		report = *at.cool
	}
	var f *contract.Failure
	if report.Kind == hook.VerdictFailure || report.Kind == hook.VerdictAttemptStopped {
		f = report.Failure
	}
	direct := c.direct()
	at.reportQuota(report, f)

	u := at.tally.Usage()
	c.meter.Record(&at.try, u)

	rec := contract.Record{
		Kind: contract.RecordAttempt, At: now, CallID: c.call.ID, Seq: at.try.Seq,
		AccountID: at.acct.ID, DirectKey: direct, Usage: u,
	}
	if f != nil {
		rec.Category, rec.Status = f.Category, f.Status
	}
	if !at.first.IsZero() {
		rec.FirstEvent = at.first.Sub(at.sent)
		if !at.last.IsZero() {
			rec.Generation = at.last.Sub(at.first)
		}
	}
	c.observe(rec)
	at.finishRecord(v, rec)
	at.a.End()
	if !at.chain {
		at.finishAccount(v)
	}
}

func (at *attempt) reportQuota(v hook.Verdict, f *contract.Failure) {
	c := at.c
	if c.direct() {
		return
	}
	for _, q := range quotaOrder(failureQuota(v, f), at.endQuota) {
		if err := c.e.accounts.Quota(at.acct.ID, at.gen, *q); err != nil {
			c.refused(err, at.acct.ID, "quota signal", EventAccountQuota)
		}
	}
}

func (at *attempt) finishAccount(v hook.Verdict) {
	if at.accounted {
		return
	}
	at.accounted = true

	defer func() {
		if at.sent.IsZero() {
			at.permit.Withdraw()
		} else {
			at.permit.Release()
		}
	}()
	c := at.c
	now := time.Now()

	outcome := breakerOutcome(v)

	if at.cool != nil && !at.chain {
		v = *at.cool
	}
	var f *contract.Failure
	if v.Kind == hook.VerdictFailure || v.Kind == hook.VerdictAttemptStopped {
		f = v.Failure
	}
	direct := c.direct()
	if v.Kind == hook.VerdictFailure {
		if !direct {
			target := c.e.changeTarget(c.set, contract.CauseAttempt, c.id, at.try.Seq)
			target = at.marking(target)
			cooled, err := c.e.accounts.FailChangesFor(at.acct.ID, at.gen, at.candidateModel, at.model, f, v.CoolModelOnly, now, &target)
			if err != nil {
				c.refused(err, at.acct.ID, "failure", EventAccountFail)
			}
			at.setCooled(cooled)
		} else if f != nil && f.Category == contract.SourceDead {
			switch {
			case v.CoolModelOnly:
				c.translationFailed = f
				c.e.count(EventDirectKeyTranslationFailed)
				c.e.log.Warn("a template account failed a call with the caller's own upstream key because the request "+
					"cannot be translated for it: the template account is probably set up wrong; the call ends as exhausted",
					"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "model", c.model, "status", f.Status)
			case adapterModelOnly(f):
				c.e.count(EventDirectKeyModelRefused)

				if len(f.Raw) > 0 {
					c.e.log.Info("the upstream refused the model for the caller's own key; "+
						"the call ends as the caller's rejected request",
						"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "model", c.model, "status", f.Status)
				} else {
					c.e.log.Warn("the upstream refused the model for the caller's own key and gave no error body of its own, "+
						"so the answer may be a proxy's or a gateway's and not the API's: check the address of the template account; "+
						"the call ends as the caller's rejected request",
						"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "model", c.model, "status", f.Status)
				}
			}
		}
	}

	if at.ticket != nil {
		rec := c.e.breakers.WriteChanges(at.ticket, now, outcome, breakerThreshold(at.limits), c.traced())
		if rec != nil {
			at.noteTrigger()
			c.attemptChanges([]contract.Record{*rec}, at.try.Seq)
			at.setBreaker(rec.AccountChange.Transition)
		}
	}

	if v.Kind == hook.VerdictOK {
		c.e.progress.mark(modelkey.Key(at.candidateModel), at.acct.ID, at.acct.Adapter, now)
	}

	c.sessionAfter(at, v, at.tally.Usage(), now)
}

func failureQuota(v hook.Verdict, f *contract.Failure) *contract.QuotaSignal {
	if f != nil && f.Quota != nil {
		return f.Quota
	}
	return v.Quota
}

func breakerOutcome(v hook.Verdict) breaker.Outcome {
	switch v.Kind {
	case hook.VerdictOK:
		return breaker.Success
	case hook.VerdictStopped:
		return breaker.Stopped
	case hook.VerdictUnsupported:
		return breaker.NoResult
	case hook.VerdictFailure, hook.VerdictAttemptStopped:
		return failureOutcome(v)
	}
	return breaker.InternalFault
}

func failureOutcome(v hook.Verdict) breaker.Outcome {
	switch f := v.Failure; {
	case f == nil:
		return breaker.InternalFault
	case f.EmptyReply:
		return breaker.NoResult
	case f.Category == contract.Transient && f.Unreached:
		return breaker.Unreached
	case f.Category == contract.Transient && f.Pushback:
		return breaker.Pushback
	case f.Category == contract.Transient:
		return breaker.Failure
	case f.Category == contract.SourceDead && v.CoolModelOnly:
		return breaker.NoResult
	case f.Category == contract.SourceDead:
		return breaker.SourceDead
	case f.Category == contract.RequestRejected && f.Status == 0:
		return breaker.RejectedLocally
	}

	return breaker.Answered
}

func (c *run) refused(err error, accountID, what, errEvent string) {
	switch {
	case errors.Is(err, account.ErrUnknownAccount):
		c.e.count(EventAccountGone)
		c.e.log.Info("a report of an attempt is dropped: its account was removed while the attempt was in flight",
			"call", c.id, "policy", c.own.policyName, "account", accountID, "report", what, "err", err)
	case errors.Is(err, account.ErrStaleAccount):
		c.e.count(EventAccountStale)
		c.e.log.Info("a report of an attempt is dropped: its account was changed while the attempt was in flight",
			"call", c.id, "policy", c.own.policyName, "account", accountID, "report", what, "err", err)
	case errors.Is(err, account.ErrModelLeftServed):
		c.e.count(EventModelLeftServed)
		c.e.log.Info("a report of an attempt is dropped: its model left the set the account serves after the attempt was sent",
			"call", c.id, "policy", c.own.policyName, "account", accountID, "report", what, "err", err)
	default:
		c.e.count(errEvent)
		c.e.log.Error("account table refused an attempt's "+what+"; the outcome stands",
			"call", c.id, "policy", c.own.policyName, "account", accountID, "err", err)
	}
}

func quotaOrder(failed, closed *contract.QuotaSignal) []*contract.QuotaSignal {
	switch {
	case failed == nil && closed == nil:
		return nil
	case failed == nil:
		return []*contract.QuotaSignal{closed}
	case closed == nil:
		return []*contract.QuotaSignal{failed}
	case closed.ObservedAt.Before(failed.ObservedAt):
		return []*contract.QuotaSignal{closed, failed}
	}
	return []*contract.QuotaSignal{failed, closed}
}
