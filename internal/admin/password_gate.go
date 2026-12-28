package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	hashSlots = 4
	hashWait  = 2 * time.Second
)

type attemptResult int

const (
	attemptAnswered attemptResult = iota
	attemptMatched
	attemptMismatched
)

type passwordAttempt struct {
	username string
	signIn   bool
	serial   chan struct{}
	alive    func() bool
	check    func() (bool, error)
}

func usernameKey(username string) string {
	if len(username) <= 32 {
		return username
	}
	sum := sha256.Sum256([]byte(username))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func normalizeUsername(username string) string { return strings.ToLower(username) }

func retryAfter(d time.Duration) string {
	return strconv.FormatInt(max(1, int64((d+time.Second-1)/time.Second)), 10)
}

func (h *Handler) banned(w http.ResponseWriter, now time.Time, retry time.Duration) {
	w.Header().Set("Retry-After", retryAfter(retry))
	h.refuse(w, now, 403, "banned")
}

func (h *Handler) busy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	h.refuse(w, h.now(), 503, "auth_busy")
}

func acquire(ctx context.Context, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
	}
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (h *Handler) hashSlot(ctx context.Context) (release func(), ok bool) {
	ctx, cancel := context.WithTimeout(ctx, hashWait)
	defer cancel()
	if !acquire(ctx, h.hashing) {
		return nil, false
	}
	return func() { <-h.hashing }, true
}

func (h *Handler) passwordBlocked(a access, username string, signIn bool, now time.Time) (time.Duration, bool) {
	if _, retry, banned := h.blocked(a.key, now); banned {
		return retry, true
	}
	if signIn {
		if retry, banned := h.throttled(&h.signIns, "sign_in", a.key+"\x00"+username, now); banned {
			return retry, true
		}
	}
	return h.throttled(&h.usernames, "username", username, now)
}

func (h *Handler) throttled(t *throttle, name, key string, now time.Time) (time.Duration, bool) {
	retry, full, banned := t.blocked(key, now)
	if full && t.announceFull(now) {
		h.log.Warn("management password failure table is full", "table", name)
	}
	return retry, banned
}

func (h *Handler) holdPassword(a access, username string, signIn bool) (retry time.Duration, banned, held bool) {
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if retry, banned := h.passwordBlocked(a, username, signIn, now); banned {
		return retry, true, false
	}
	pair := a.key + "\x00" + username
	if signIn && !h.signIns.hasRoom(pair) || !h.usernames.hasRoom(username) {
		return 0, false, false
	}
	if signIn {
		h.signIns.hold(pair, now)
	}
	h.usernames.hold(username, now)
	return 0, false, true
}

func (h *Handler) settlePassword(a access, username string, signIn, failed, matched bool) {
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if signIn && h.signIns.release(a.key+"\x00"+username, now, failed, matched) {
		h.count("ban_started")
		h.log.Warn("management sign-in banned", "peer", a.ip.String())
	}
	if h.usernames.release(username, now, failed, false) {
		h.count("username_locked")
		h.log.Warn("management username locked", "peer", a.ip.String())
	}
}

func (h *Handler) attemptPassword(w http.ResponseWriter, r *http.Request, a access, p passwordAttempt) attemptResult {
	username := usernameKey(p.username)
	now := h.now()
	h.mu.Lock()
	retry, banned := h.passwordBlocked(a, username, p.signIn, now)
	h.mu.Unlock()
	if banned {
		h.banned(w, now, retry)
		return attemptAnswered
	}
	ctx, cancel := context.WithTimeout(r.Context(), hashWait)
	defer cancel()
	if p.serial != nil {
		if !acquire(ctx, p.serial) {
			h.busy(w)
			return attemptAnswered
		}
		defer func() { <-p.serial }()
	}
	if !acquire(ctx, h.hashing) {
		h.busy(w)
		return attemptAnswered
	}
	defer func() { <-h.hashing }()
	if p.alive != nil && !p.alive() {
		h.refuse(w, h.now(), 401, "unauthorized")
		return attemptAnswered
	}
	retry, banned, held := h.holdPassword(a, username, p.signIn)
	if banned {
		h.banned(w, h.now(), retry)
		return attemptAnswered
	}
	if !held {
		h.busy(w)
		return attemptAnswered
	}
	failed, matched := false, false
	defer func() { h.settlePassword(a, username, p.signIn, failed, matched) }()
	ok, err := p.check()
	if err != nil {
		h.log.Error("management password check failed", "err", err)
		writeError(w, 500, "internal_error")
		return attemptAnswered
	}
	failed, matched = !ok, ok
	if !ok {
		h.count("invalid_password")
		h.log.Warn("management password rejected", "peer", a.ip.String())
		return attemptMismatched
	}
	return attemptMatched
}
