package engine

import (
	"slices"
	"strconv"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type ledger struct {
	counted int

	nonPushback int
	rows        [5]int
	rounds      int

	start      time.Time
	productive time.Duration

	perAccount map[string]int

	last *contract.Failure
}

type settled struct {
	end attemptEnd
	v   hook.Verdict
	out *contract.Outcome

	failure *contract.Failure

	bound bool
}

const deadlineWaitMessage = "no account can serve this model before the call's deadline"

func (c *run) deadline() time.Time {
	if c.call == nil {
		return time.Time{}
	}
	return c.call.Deadline
}

type roundEnd struct {
	sent, refused, unusable int
	unsupported             int

	hint time.Duration

	skipEnd, last *contract.Failure

	rejected *admission.Rejected
}

func (c *run) rounds(body []byte, ir any, sub bool) settled {
	var (
		hint time.Duration

		skip, failed *contract.Failure
	)
	if c.led.start.IsZero() {
		c.led.start = time.Now()
	}
	view := c.view(time.Now())
	defer func() {
		if c.led.rounds == 0 {
			c.recordView(view, 0)
		}
	}()
	for {
		if v, stopped := c.stopped(); stopped {
			return settled{v: v}
		}
		if v, stalled := c.stall(time.Now()); stalled {
			return settled{v: v}
		}
		if len(view.cands) > 0 {
			if v, limited := c.roundLimit(); limited {
				return settled{v: v}
			}
			c.led.rounds++
			c.recordView(view, c.led.rounds)
			r, s := c.tryRound(view.cands, body, ir, sub)
			if s != nil {
				return *s
			}
			if r.last != nil {
				failed = r.last
			}
			if r.sent == 0 && r.rejected != nil && c.own.policy.OnFull == contract.FullEnd {

				c.recordStop(contract.CallStopAdmissionFull)
				c.e.count(EventAdmissionExhausted)
				c.e.log.Info("the call ends: no account had room for an attempt in this round",
					"call", c.id, "policy", c.own.policyName, "account", r.rejected.Account, "reason", string(r.rejected.Reason),
					"retry_after", r.rejected.RetryAfter)
				o := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: r.rejected.RetryAfter}
				return settled{out: &o, failure: failed}
			}
			if r.sent == 0 && r.refused == 0 && r.unusable == 0 && r.unsupported == 0 && r.rejected == nil {

				c.recordStop(contract.CallStopNoCandidates)
				o := c.exhausted(c.led.last)
				return settled{out: &o, failure: failed}
			}

			view = c.view(time.Now())
			if len(view.cands) == 0 && view.back.IsZero() && !view.shut && c.sent == 0 && c.unsupported != nil {
				c.recordStop(contract.CallStopUnsupported)
				c.useUnsupportedMessage()
				c.lastMessage = c.unsupportedMessage
				o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: c.unsupported.Error()}
				return settled{out: &o}
			}
			if len(view.cands) == 0 && view.back.IsZero() && !view.shut && c.led.last != nil && c.led.last.Refused {
				c.recordStop(contract.CallStopNoCandidates)
				o := c.exhausted(c.led.last)
				return settled{out: &o, failure: failed}
			}
			if v, limited := c.roundLimit(); limited {
				return settled{v: v}
			}
			hint, skip = r.hint, r.skipEnd
			if c.own.policy.OnFull == contract.FullWait {
				if r.sent == 0 && r.rejected != nil {
					hint = max(hint, r.rejected.RetryAfter)
				}
				if skip != nil {
					hint = max(hint, skip.RetryAfter)
				}
				if r.sent == 0 && r.rejected != nil || skip != nil {
					c.e.count(EventFullWait)
					c.e.log.Info("the call waits for capacity in another round", "call", c.id, "policy", c.own.policyName, "retry_after", hint)
				}
			}
		}

		if v, stopped := c.stopped(); stopped {
			return settled{v: v}
		}
		if v, stalled := c.stall(time.Now()); stalled {
			return settled{v: v}
		}
		if v, limited := c.roundLimit(); limited {
			return settled{v: v}
		}
		if c.restoreQuota(view) {
			hint, skip = 0, nil
			view = c.view(time.Now())
			continue
		}
		if v, stopped := c.stopped(); stopped {
			return settled{v: v}
		}
		if v, stalled := c.stall(time.Now()); stalled {
			return settled{v: v}
		}
		t := time.Now()
		d, comes := c.roundWait(view, hint, t)
		switch {
		case comes && d > c.own.policy.RoundWaitMax:

			c.recordStop(contract.CallStopWaitTooLong)
			c.e.count(EventRoundWaitTooLong)
			c.e.log.Info("the call does not wait for the next round: the wait is longer than the policy allows",
				"call", c.id, "policy", c.own.policyName, "wait", d, "limit", c.own.policy.RoundWaitMax)
			return settled{
				out:     &contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: d},
				failure: failed,
			}
		case skip != nil && c.own.policy.OnFull == contract.FullEnd:
			c.recordStop(contract.CallStopAdapterFull)

			o := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: skip.RetryAfter}
			if o.RetryAfter == 0 {
				o.RetryAfter = c.retryAfter(c.led.last)
			}
			return settled{out: &o, failure: failed}
		case !comes:
			c.recordStop(contract.CallStopNoCandidates)

			o := c.exhausted(c.led.last)
			return settled{out: &o, failure: failed}
		}
		if D := c.deadline(); D.After(t) && !t.Add(d).Before(D) {
			c.recordStop(contract.CallStopWaitTooLong)
			c.e.count(EventRoundWaitTooLong)
			c.e.log.Info("the call does not wait for the next round: the wait would end at or after the call's deadline",
				"call", c.id, "policy", c.own.policyName, "wait", d, "deadline_left", D.Sub(t))
			return settled{
				out:     &contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: d, Message: deadlineWaitMessage},
				failure: failed,
				bound:   true,
			}
		}
		now := time.Now()
		if v, stalled := c.stall(now); stalled {
			return settled{v: v}
		}
		d = c.held(d, now)
		c.e.count(EventRoundWait)
		c.e.log.Info("the call waits for the next round", "call", c.id, "policy", c.own.policyName, "wait", d, "counted_failures", c.led.counted)
		c.noteRoundNext()
		if v := c.recordedPause(d, contract.WaitRound, "", 0); v.Kind != hook.VerdictOK {
			return settled{v: v}
		}
		hint = 0
		view = c.view(time.Now())
	}
}

func (c *run) tryRound(cands []account.Candidate, body []byte, ir any, sub bool) (r roundEnd, s *settled) {
	skipped := map[string]struct{}{}

	done := map[string]struct{}{}

	order, stuck := c.stick(c.rank(cands))
	order = c.demote(order)
	var at *attempt

	defer func() {
		if at != nil {
			at.permit.Release()
		}
	}()
	for i := 0; i < len(order); i++ {
		cand := order[i]
		if v, stopped := c.stopped(); stopped {
			return r, &settled{v: v}
		}
		if _, no := done[cand.Account.ID]; no {
			continue
		}
		if _, no := skipped[cand.Account.Adapter]; no {
			c.recordSkip(cand.Account.ID, cand.Model, contract.SkipAdapterSkipped, cand.Account.Adapter)
			continue
		}
		if c.excludedCandidate(cand) {
			continue
		}
		var ok bool
		if at, ok = c.newAttempt(cand); !ok {
			continue
		}
		if !c.direct() {
			var res admitted
			var rej *admission.Rejected
			at, res, rej = c.admitAttempt(at, order, i, skipped, done, i == 0 && cand.Account.ID == stuck)
			if rej != nil || res != admitSkipped {
				r.rejected = rej
			}
			switch res {
			case admitEnded:
				v, _ := c.stopped()
				return r, &settled{v: v}
			case admitRejected, admitSkipped:
				continue
			case admitUnusable:
				r.unusable++
				continue
			}
			cand = order[i]
		}
		if !c.enter(at) {
			at.flushAdmission(0)
			c.recordSkip(at.acct.ID, at.candidateModel, contract.SkipBreakerGate, "")
			at.permit.Withdraw()
			r.refused++
			continue
		}
		rest := slices.DeleteFunc(slices.Clone(order[i+1:]), func(m account.Candidate) bool {
			_, no := done[m.Account.ID]
			return no
		})
		at.lastCandidate = c.nextCandidate(rest, skipped) == ""
		began := time.Now()
		end := at.run(body, ir, sub)
		if end.v.Kind == hook.VerdictUnsupported {
			c.excluded[account.ExcludedKey(cand.Account.ID, cand.Model)] = struct{}{}
			if c.unsupported == nil {
				c.unsupported = end.v.Unsupported
				c.setUnsupportedMessage(at.message)
				c.unsupportedMessage, c.lastMessage = at.message, at.message
			}
			r.unsupported++
			c.e.count(EventTranslatorUnsupported)
			c.e.log.Info("candidate skipped: the target protocol cannot express a feature", "call", c.id,
				"account", cand.Account.ID, "model", cand.Model, "feature", end.v.Unsupported.Feature)
			continue
		}
		r.sent++
		c.sent++
		took := time.Since(began)
		if end.v.Kind == hook.VerdictOK {
			c.led.productive += took
		}
		refusal := end.v.Failure
		if end.v.Kind == hook.VerdictOK && !sub && !c.own.stream {
			c.subMu.Lock()
			c.subAnswered = false
			c.subMu.Unlock()
			entry := &subAttempter{c: c}
			ans, verdict := c.complete(contract.Answer{Result: end.res}, entry)
			c.subMu.Lock()
			entry.expired = true
			used := entry.used
			c.subMu.Unlock()
			end.answer, end.completion = &ans, verdict
			if !used && verdict.Kind == hook.VerdictFailure {
				refusal = verdict.Failure
			}
		}
		if !sub && refusal != nil && refusal.Refused && !c.released && !c.wr.Broken() {
			order = append(order[:i+1], rest...)
			c.rejectSafety(cand, refusal, order[i+1:], skipped)
			r.last, c.led.last, r.skipEnd = refusal, refusal, nil
			c.setLastFailureMessage(at.message)
			if end.v.Kind != hook.VerdictOK {
				c.led.productive += took
			}
			continue
		}
		if refusal != nil && refusal.Refused {
			c.reportSafetyRefusal(cand.Account.ID, cand.Model, refusal, "end")
		}
		if end.v.Kind == hook.VerdictOK {
			return r, &settled{end: end}
		}
		f, again := c.retriable(end.v)
		if !again {
			c.recordStop(contract.CallStopFinalFailure)
			c.led.productive += took
			return r, &settled{v: end.v}
		}
		if f.EmptyReply && !at.lastCandidate {
			matesLast(order[i+1:], cand)
		}
		row, rule, _ := c.failureRule(f)
		if rule.Count && !c.direct() || c.direct() && !f.Pushback {
			c.led.productive += took
		}
		r.hint = max(r.hint, c.charge(at, f))
		r.last, r.skipEnd = f, nil
		if f.SkipAdapter {
			skipped[cand.Account.Adapter] = struct{}{}
			r.skipEnd = f
		}
		if rule.MaxFailures != contract.Unlimited && c.led.rows[row] >= int(rule.MaxFailures) {
			c.recordStop(contract.CallStopFailureLimit)
			c.e.count(EventFailureLimit)
			c.e.log.Info("the call ends on its failure row limit", "call", c.id, "policy", c.own.policyName, "row", row, "failures", c.led.rows[row], "limit", rule.MaxFailures)
			return r, &settled{v: end.v}
		}
		if c.own.policy.RetryBudget != contract.Unlimited && c.led.counted > int(c.own.policy.RetryBudget) {
			c.recordStop(contract.CallStopRetryBudget)
			c.scope.StopRetryBudget()
			v, _ := c.stopped()
			return r, &settled{v: v}
		}
		c.e.count(EventRetry)
		c.e.log.Info("an attempt failed; the call goes on",
			"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "category", string(f.Category), "status", f.Status,
			"counted_failures", c.led.counted, "retries", c.own.policy.RetryBudget)
	}
	return r, nil
}

func (c *run) enter(at *attempt) bool {
	if c.direct() {
		return true
	}
	tk, _, rec := c.e.breakers.EnterChanges(at.acct.ID, at.gen, time.Now(), c.id+"/"+strconv.Itoa(c.seq+1), c.traced())
	if rec != nil {
		at.noteTrigger()
		c.attemptChanges([]contract.Record{*rec}, c.seq+1)
	}
	at.ticket = tk
	return tk != nil
}

func (c *run) failureRule(f *contract.Failure) (row int, rule contract.FailureRule, ok bool) {
	p := c.own.policy
	switch {
	case f == nil || f.Category == contract.ResultInvalid:
		return 0, rule, false
	case f.Pushback:
		return 0, p.Pushback, true
	case f.Unreached:
		return 1, p.Unreached, true
	case f.Category == contract.Transient:
		return 2, p.Transient, true
	case f.Category == contract.SourceDead:
		return 3, p.SourceDead, true
	case f.Category == contract.RequestRejected && f.Status != 0:
		return 4, p.RequestRejected, true
	}
	return 0, rule, false
}

func (c *run) retriable(v hook.Verdict) (f *contract.Failure, again bool) {
	if v.Kind != hook.VerdictFailure && v.Kind != hook.VerdictAttemptStopped || c.released || c.wr.Broken() {
		return nil, false
	}
	_, rule, ok := c.failureRule(v.Failure)
	return v.Failure, ok && rule.Retry
}

func (c *run) charge(at *attempt, f *contract.Failure) (hint time.Duration) {
	c.led.last = f
	c.setLastFailureMessage(at.message)
	row, rule, _ := c.failureRule(f)
	c.led.rows[row]++
	if rule.Count {
		c.led.counted++
	}
	if !f.Pushback {
		c.led.nonPushback++
	}
	if !c.direct() && (f.Category == contract.Transient || f.Category == contract.SourceDead) {
		c.led.perAccount[at.acct.ID]++
	}

	if c.direct() || (f.Category == contract.Transient && !f.Pushback && f.Cooldown == nil) || f.Category == contract.RequestRejected {
		return f.RetryAfter
	}
	return 0
}

func (c *run) roundLimit() (hook.Verdict, bool) {
	limit := c.own.policy.MaxRounds
	if limit == contract.Unlimited || c.led.rounds < int(limit) {
		return hook.Verdict{}, false
	}
	c.recordStop(contract.CallStopRoundLimit)
	c.e.count(EventRoundLimit)
	c.e.log.Info("the call ends on its round limit", "call", c.id, "policy", c.own.policyName, "rounds", c.led.rounds, "limit", limit)
	c.scope.StopRetryBudget()
	v, _ := c.stopped()
	return v, true
}

func (c *run) stopped() (v hook.Verdict, stopped bool) {
	stop := c.scope.Stop()
	if stop.Call == "" {
		return hook.Verdict{}, false
	}
	return hook.Verdict{Kind: hook.VerdictStopped, Reason: stop.Call, Err: c.scope.Ctx().Err()}, true
}
