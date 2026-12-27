package engine

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type admitted uint8

const (
	admitSend admitted = iota

	admitRejected

	admitUnusable

	admitEnded

	admitSkipped
)

func (c *run) admitAttempt(at *attempt, order []account.Candidate, i int, skipped, done map[string]struct{}, alone bool) (_ *attempt, res admitted, rej *admission.Rejected) {
	group := c.laneGroup(order, i, skipped, done)
	wants := make([]admission.Want, len(group))
	for x, j := range group {
		wants[x] = admission.Want{ID: order[j].Account.ID, Limits: order[j].Limits}
	}
	queueIn := len(wants)
	if alone {
		queueIn = 1
	}
	stopWatch := c.watchStall()
	var queueFull, rpmFull fullSample
	timing := admission.Timing{Notify: func(n admission.Notice) { c.admissionNotice(n, &queueFull, &rpmFull) }}
	p, k, rejs, err := c.e.admit.AdmitAny(c.scope.Ctx(), wants, queueIn, &timing)
	if err != nil {
		err = fmt.Errorf("admission: %w", err)
	}
	stopWatch()
	ended := false
	if err != nil {
		_, ended = c.stopped()
	}
	for x, r := range rejs {
		if r != nil && (!ended || r.Reason != admission.ReasonQueueWait) {
			c.notAdmitted(order[group[x]], r)
			done[r.Account] = struct{}{}
			rej = r
		}
	}
	if ended {
		return nil, admitEnded, nil
	}
	if k >= 0 {
		j := group[k]
		granted := order[j]
		copy(order[i+1:j+1], order[i:j])
		order[i] = granted
	}
	if err != nil {
		if _, stopped := c.stopped(); !stopped && errors.As(err, &rej) {
			return nil, admitRejected, rej
		}
		return nil, admitEnded, nil
	}
	if k > 0 {
		var ok bool
		if at, ok = c.newAttempt(order[i]); !ok {
			p.Withdraw()
			return nil, admitSkipped, rej
		}
	}
	at.noteAdmission(timing)
	if why := c.e.accounts.Unusable(at.acct.ID, at.gen, at.candidateModel, time.Now()); why != "" {
		p.Withdraw()
		at.flushAdmission(0)
		c.recordSkip(at.acct.ID, at.candidateModel, contract.SkipUnusable, why)
		c.e.count(EventAdmittedUnusable)
		c.e.log.Info("an admitted attempt is not sent: its account can no longer take it; the next candidate is tried",
			"call", c.id, "policy", c.own.policyName, "account", at.acct.ID, "model", at.candidateModel, "why", why)
		return nil, admitUnusable, nil
	}
	at.permit = p
	return at, admitSend, nil
}

func (c *run) notAdmitted(cand account.Candidate, rej *admission.Rejected) {
	c.recordSkip(cand.Account.ID, cand.Model, contract.SkipReason(rej.Reason), "")
	c.e.count(EventAdmissionRejected)
	fields := []any{"call", c.id, "policy", c.own.policyName, "account", cand.Account.ID, "reason", string(rej.Reason), "retry_after", rej.RetryAfter}
	if rej.DeadlineLeft > 0 {
		fields = append(fields, "deadline_left", rej.DeadlineLeft)
	}
	c.e.log.Info("an attempt is not admitted: its account has no room for it; the next candidate is tried", fields...)
}

func (c *run) laneGroup(order []account.Candidate, i int, skipped, done map[string]struct{}) []int {
	group := []int{i}
	wanted := modelkey.Key(order[i].Model)
	for j := i + 1; j < len(order); j++ {
		mate := order[j]
		_, skip := skipped[mate.Account.Adapter]
		_, gone := done[mate.Account.ID]
		if !skip && !gone && modelkey.Key(mate.Model) == wanted {
			group = append(group, j)
		}
	}
	return group
}

const unbounded = time.Duration(math.MaxInt64)

func (c *run) watchStall() (stop func()) {
	d := c.held(unbounded, time.Now())
	if d == unbounded {
		return func() {}
	}
	done := make(chan struct{})
	t := time.AfterFunc(d, func() {
		defer close(done)

		if _, stopped := c.stopped(); !stopped {
			c.stall(time.Now())
		}
	})
	return func() {
		if !t.Stop() {
			<-done
		}
	}
}

func breakerThreshold(lim admission.Limits) int {
	return max(breaker.DefaultThreshold, 2*lim.MaxConcurrency)
}

func (c *run) admissionNotice(n admission.Notice, queueFull, rpmFull *fullSample) {
	stage, full := contract.WaitAdmission, queueFull
	if n.Stage == admission.StageRPM {
		stage, full = contract.WaitRPM, rpmFull
	}
	if n.Begin {
		*full = sampleFull(c.e.gov.Full())
		c.enterWait(stage, n.Account, n.Start, time.Time{})
		return
	}
	c.keepWait(contract.WaitRecord{Stage: stage, Account: n.Account, Start: n.Start, Duration: n.Wait, Full: full.names, FullTruncated: full.truncated})
}

func (at *attempt) noteAdmission(timing admission.Timing) {
	c := at.c
	if !c.traced() {
		return
	}
	at.admission = contract.AdmissionImmediate
	at.admissionWait = timing.QueueWait + timing.RPMWait
	if !timing.QueueStart.IsZero() {
		at.admission = contract.AdmissionQueued
		at.admissionWaits = append(at.admissionWaits, contract.WaitRecord{Stage: contract.WaitAdmission, Account: at.acct.ID, Start: timing.QueueStart, Duration: timing.QueueWait})
	}
	if !timing.RPMStart.IsZero() {
		if at.admission != contract.AdmissionQueued {
			at.admission = contract.AdmissionRPM
		}
		at.admissionWaits = append(at.admissionWaits, contract.WaitRecord{Stage: contract.WaitRPM, Account: at.acct.ID, Start: timing.RPMStart, Duration: timing.RPMWait})
	}
}
