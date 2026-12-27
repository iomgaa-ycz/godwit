package admission

import (
	"context"
	"slices"
	"time"
)

const (
	rpmWindow = time.Minute

	rpmSlack = time.Second

	rpmSpan = rpmWindow + rpmSlack

	rpmLongest = 2 * time.Minute
)

func longest(wait time.Duration) time.Duration {
	if wait > 0 && wait < rpmLongest {
		return wait
	}
	return rpmLongest
}

func (t *Table) prune(id string, now time.Time) []time.Time {
	ts := t.sends[id]
	cut := now.Add(-rpmSpan)
	i := 0
	for i < len(ts) && !ts[i].After(cut) {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(t.sends, id)
		return nil
	}
	t.sends[id] = ts
	return ts
}

func (t *Table) reserve(ctx context.Context, id string, lim Limits, now time.Time) (time.Time, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	ts := t.prune(id, now)
	at := now
	if len(ts) >= lim.MaxRPM {
		at = ts[len(ts)-lim.MaxRPM].Add(rpmSpan)
	}

	if n := len(ts); n > 0 && ts[n-1].After(at) {
		at = ts[n-1]
	}
	d := at.Sub(now)
	if d > longest(lim.QueueWait) {
		return time.Time{}, &Rejected{Account: id, Reason: ReasonRPM, RetryAfter: d}
	}
	if D, set := ctx.Deadline(); set && ctx.Err() == nil && D.After(now) && !at.Before(D) {
		return time.Time{}, &Rejected{Account: id, Reason: ReasonRPM, RetryAfter: d, DeadlineLeft: D.Sub(now)}
	}
	t.sends[id] = append(ts, at)
	return at, nil
}

func (t *Table) giveBack(id string, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unreserve(id, at)
}

func (t *Table) unreserve(id string, at time.Time) {
	ts := t.sends[id]
	if i := slices.IndexFunc(ts, at.Equal); i >= 0 {
		ts = slices.Delete(ts, i, i+1)
	}
	if len(ts) == 0 {
		delete(t.sends, id)
		return
	}
	t.sends[id] = ts
}

func (t *Table) pace(ctx context.Context, id string, lim Limits, timings ...*Timing) (time.Time, error) {
	now := time.Now()
	at, err := t.reserve(ctx, id, lim, now)
	if err != nil {
		return time.Time{}, err
	}
	d := at.Sub(now)
	if d <= 0 {
		return at, nil
	}
	if len(timings) > 0 {
		timing := timings[0]
		timing.RPMStart = time.Now()
		defer func() {
			timing.RPMWait = time.Since(timing.RPMStart)
			timing.notify(Notice{Stage: StageRPM, Start: timing.RPMStart, Wait: timing.RPMWait, Account: id})
		}()
		timing.notify(Notice{Stage: StageRPM, Begin: true, Start: timing.RPMStart, Account: id})
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return at, nil
	case <-ctx.Done():

		t.giveBack(id, at)
		return time.Time{}, ended(ctx, id)
	}
}
