package admission

import (
	"context"
	"errors"
	"slices"
	"time"
)

type lane struct {
	limit int
	busy  int
	homed int
	queue []*waiter
}

type waiter struct {
	ready chan struct{}
	lanes []*lane
	wants []int
	home  *lane
	got   int
	gone  bool
}

func (ln *lane) grant() {
	for len(ln.queue) > 0 && (ln.limit <= 0 || ln.busy < ln.limit) {
		w := ln.queue[0]
		ln.queue = ln.queue[1:]
		ln.busy++
		w.got = slices.Index(w.lanes, ln)
		w.leave()
		close(w.ready)
	}
}

func (w *waiter) leave() {
	for i, ln := range w.lanes {
		if i == w.got {
			continue
		}
		if j := slices.Index(ln.queue, w); j >= 0 {
			ln.queue = slices.Delete(ln.queue, j, j+1)
		}
	}
	if w.home != nil {
		w.home.homed--
		w.home = nil
	}
}

func (w *waiter) drop(ln *lane) {
	if i := slices.Index(w.lanes, ln); i >= 0 {
		w.lanes = slices.Delete(w.lanes, i, i+1)
		w.wants = slices.Delete(w.wants, i, i+1)
	}
}

func (t *Table) free(id string, ln *lane) {
	ln.busy--
	ln.grant()
	t.drop(id, ln)
}

func (t *Table) drop(id string, ln *lane) {
	if ln.busy <= 0 && len(ln.queue) == 0 && t.lanes[id] == ln {
		delete(t.lanes, id)
	}
}

func (t *Table) lane(want Want) *lane {
	ln := t.lanes[want.ID]
	if ln == nil {
		return nil
	}
	ln.limit = want.Limits.MaxConcurrency
	ln.grant()
	if ln.limit <= 0 {
		return nil
	}
	return ln
}

func open(ln *lane) bool {
	return ln == nil || ln.busy < ln.limit && len(ln.queue) == 0
}

func (t *Table) takeLocked(ctx context.Context, wants []Want, queueIn int, timings ...*Timing) (int, *lane, []*Rejected, error) {
	lanes := make([]*lane, len(wants))
	for i, want := range wants {
		lanes[i] = t.lane(want)
	}
	now := time.Now()
	for i, want := range wants {
		if open(lanes[i]) && (want.Limits.MaxRPM <= 0 || len(t.prune(want.ID, now)) < want.Limits.MaxRPM) {
			return t.takeOpen(i, want, lanes[i])
		}
	}
	for i, want := range wants {
		if open(lanes[i]) {
			return t.takeOpen(i, want, lanes[i])
		}
	}
	w := &waiter{ready: make(chan struct{}), got: -1}
	var wait time.Duration
	bounded := true
	for i, want := range wants[:max(1, min(queueIn, len(wants)))] {
		if w.home == nil && (want.Limits.QueueLimit <= 0 || lanes[i].homed < want.Limits.QueueLimit) {
			w.home = lanes[i]
		}
		w.lanes, w.wants = append(w.lanes, lanes[i]), append(w.wants, i)
		if want.Limits.QueueWait > 0 {
			wait = max(wait, want.Limits.QueueWait)
		} else {
			bounded = false
		}
	}
	if w.home == nil {
		t.mu.Unlock()
		return refuse(wants, w.wants, &Rejected{Reason: ReasonQueueFull, RetryAfter: retryShortly})
	}
	w.home.homed++
	for _, ln := range w.lanes {
		ln.queue = append(ln.queue, w)
	}
	queued := slices.Clone(w.wants)
	alone := ""
	if len(queued) == 1 {
		alone = wants[queued[0]].ID
	}
	t.mu.Unlock()
	var timing *Timing
	if len(timings) > 0 {
		timing = timings[0]
		timing.QueueStart = time.Now()
		timing.notify(Notice{Stage: StageQueue, Begin: true, Start: timing.QueueStart, Account: alone})
	}
	var timeout <-chan time.Time
	if dl, has := ctx.Deadline(); bounded && (!has || time.Now().Add(wait).Before(dl)) {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		timeout = timer.C
	}
	k, ln, held, err := t.await(ctx, w, wants, timeout)
	if timing != nil {
		timing.QueueWait = time.Since(timing.QueueStart)
		granted := alone
		if k >= 0 {
			granted = wants[k].ID
		}
		timing.notify(Notice{Stage: StageQueue, Start: timing.QueueStart, Wait: timing.QueueWait, Account: granted})
	}
	var r *Rejected
	if !errors.As(err, &r) {
		return k, ln, nil, err
	}
	if len(held) == 0 {
		held = queued
	}
	return refuse(wants, held, r)
}

func refuse(wants []Want, at []int, r *Rejected) (int, *lane, []*Rejected, error) {
	rejs := make([]*Rejected, len(wants))
	for _, i := range at {
		rejs[i] = &Rejected{Account: wants[i].ID, Reason: r.Reason, RetryAfter: r.RetryAfter}
	}
	return -1, nil, rejs, lastOf(rejs)
}

func (t *Table) takeOpen(i int, want Want, ln *lane) (int, *lane, []*Rejected, error) {
	if ln == nil && want.Limits.MaxConcurrency > 0 {
		ln = &lane{limit: want.Limits.MaxConcurrency}
		t.lanes[want.ID] = ln
	}
	if ln != nil {
		ln.busy++
	}
	t.mu.Unlock()
	return i, ln, nil, nil
}

func (t *Table) await(ctx context.Context, w *waiter, wants []Want, timeout <-chan time.Time) (int, *lane, []int, error) {
	var err error
	select {
	case <-w.ready:
		if w.gone {
			return -1, nil, nil, &Rejected{Account: wants[0].ID, Reason: ReasonRemoved, RetryAfter: retryShortly}
		}
		return w.wants[w.got], w.lanes[w.got], nil, nil
	case <-ctx.Done():
		err = ended(ctx, wants[0].ID)
	case <-timeout:
		err = &Rejected{Account: wants[0].ID, Reason: ReasonQueueWait, RetryAfter: retryShortly}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if w.got >= 0 {
		t.free(wants[w.wants[w.got]].ID, w.lanes[w.got])
		return -1, nil, []int{w.wants[w.got]}, err
	}
	if w.gone && errors.As(err, new(*Rejected)) {
		return -1, nil, nil, &Rejected{Account: wants[0].ID, Reason: ReasonRemoved, RetryAfter: retryShortly}
	}
	held := slices.Clone(w.wants)
	w.leave()
	for i, ln := range w.lanes {
		t.drop(wants[w.wants[i]].ID, ln)
	}
	return -1, nil, held, err
}

func lastOf(rejs []*Rejected) error {
	for i := len(rejs) - 1; i >= 0; i-- {
		if rejs[i] != nil {
			return rejs[i]
		}
	}
	return nil
}
