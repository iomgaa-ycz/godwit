package admin

import (
	"time"
)

const (
	maxSignInKeys = 8192
	maxUsernames  = 4096

	signInFailures   = 5
	usernameFailures = 10
	usernameWindow   = 15 * time.Minute
	passwordBan      = 15 * time.Minute

	idleLimit      = 2 * time.Hour
	fullRetryAfter = time.Minute
	fullLogEvery   = 10 * time.Minute
)

type throttleEntry struct {
	failures    []time.Time
	until, last time.Time
	inflight    int
}

type throttle struct {
	limit    int
	capacity int
	window   time.Duration
	ban      time.Duration
	entries  map[string]*throttleEntry
	fullAt   time.Time
}

func newThrottle(limit, capacity int, window, ban time.Duration) throttle {
	return throttle{limit: limit, capacity: capacity, window: window, ban: ban, entries: make(map[string]*throttleEntry)}
}

func (e *throttleEntry) refresh(now time.Time, window time.Duration) {
	if !e.until.IsZero() && !now.Before(e.until) {
		e.until, e.failures = time.Time{}, nil
	}
	if window == 0 {
		return
	}
	for len(e.failures) != 0 && now.Sub(e.failures[0]) >= window {
		e.failures = e.failures[1:]
	}
}

func (t *throttle) idlest(now time.Time) (string, bool) {
	var key string
	var last time.Time
	found := false
	for candidate, e := range t.entries {
		if e.inflight != 0 || now.Before(e.until) {
			continue
		}
		if !found || e.last.Before(last) {
			key, last, found = candidate, e.last, true
		}
	}
	return key, found
}

func (t *throttle) blocked(key string, now time.Time) (retry time.Duration, full, banned bool) {
	if e := t.entries[key]; e != nil {
		e.refresh(now, t.window)
		return e.until.Sub(now), false, now.Before(e.until)
	}
	if len(t.entries) < t.capacity {
		return 0, false, false
	}
	if _, ok := t.idlest(now); ok {
		return 0, false, false
	}
	return fullRetryAfter, true, true
}

func (t *throttle) hasRoom(key string) bool {
	e := t.entries[key]
	return e == nil || len(e.failures)+e.inflight < t.limit
}

func (t *throttle) hold(key string, now time.Time) {
	e := t.entries[key]
	if e == nil {
		if len(t.entries) >= t.capacity {
			if oldest, ok := t.idlest(now); ok {
				delete(t.entries, oldest)
			}
		}
		e = &throttleEntry{}
		t.entries[key] = e
	}
	e.inflight++
	e.last = now
}

func (t *throttle) release(key string, now time.Time, failed, forget bool) (started bool) {
	e := t.entries[key]
	if e == nil {
		return false
	}
	e.inflight--
	e.refresh(now, t.window)
	switch {
	case failed:
		e.failures = append(e.failures, now)
		e.last = now
		if len(e.failures) >= t.limit {
			e.until = now.Add(t.ban)
			started = true
		}
	case forget:
		e.failures = nil
	}
	if e.inflight == 0 && len(e.failures) == 0 && e.until.IsZero() {
		delete(t.entries, key)
	}
	return started
}

func (t *throttle) sweep(now time.Time) {
	for key, e := range t.entries {
		if e.inflight == 0 && now.Sub(e.last) > idleLimit && !now.Before(e.until) {
			delete(t.entries, key)
		}
	}
}

func (t *throttle) announceFull(now time.Time) bool {
	if !t.fullAt.IsZero() && now.Sub(t.fullAt) < fullLogEvery {
		return false
	}
	t.fullAt = now
	return true
}
