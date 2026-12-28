package admin

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

const (
	sessionCookie = "godwit_admin_session"
	sessionTTL    = 12 * time.Hour
	maxSessions   = 1024

	maxUserSessions    = 16
	maxSessionFailures = 5
)

type session struct {
	userID     string
	role       store.Role
	authEpoch  uint64
	mustChange bool
	failures   int
	expires    time.Time
	serial     chan struct{}
}

func (s *session) matches(u store.User) bool {
	return u.Status == store.UserActive && u.ID == s.userID && u.Role == s.role && u.AuthEpoch == s.authEpoch && u.MustChangePassword == s.mustChange
}

type sessionTable struct {
	mu      sync.Mutex
	entries map[string]*session
}

func (s *sessionTable) create(user store.User, now time.Time) (token string, expires time.Time, err error) {
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return "", time.Time{}, fmt.Errorf("read random session token: %w", err)
	}
	token, expires = hex.EncodeToString(raw[:]), now.Add(sessionTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if oldest, count := s.earliestLocked(user.ID); count >= maxUserSessions {
		delete(s.entries, oldest)
	}
	if oldest, count := s.earliestLocked(""); count >= maxSessions {
		delete(s.entries, oldest)
	}
	s.entries[token] = &session{
		userID: user.ID, role: user.Role, authEpoch: user.AuthEpoch, mustChange: user.MustChangePassword,
		expires: expires, serial: make(chan struct{}, 1),
	}
	return token, expires, nil
}

func (s *sessionTable) earliestLocked(userID string) (token string, count int) {
	var first time.Time
	for key, entry := range s.entries {
		if userID != "" && entry.userID != userID {
			continue
		}
		count++
		if token == "" || entry.expires.Before(first) {
			token, first = key, entry.expires
		}
	}
	return token, count
}

func (s *sessionTable) find(token string, now time.Time) (*session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[token]
	if !ok || !now.Before(entry.expires) || entry.failures >= maxSessionFailures {
		return nil, false
	}
	return entry, true
}

func (s *sessionTable) renew(token string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[token]
	if !ok || !now.Before(entry.expires) {
		return false
	}
	if next := now.Add(sessionTTL); next.After(entry.expires) {
		entry.expires = next
	}
	return true
}

func (s *sessionTable) recordFailure(token string) (live bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[token]
	if !ok {
		return false
	}
	entry.failures++
	if entry.failures >= maxSessionFailures {
		delete(s.entries, token)
		return false
	}
	return true
}

func (s *sessionTable) remove(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, token)
}

func (s *sessionTable) revokeUser(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, entry := range s.entries {
		if entry.userID == userID {
			delete(s.entries, token)
		}
	}
}

func (s *sessionTable) sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
}

func (s *sessionTable) sweepLocked(now time.Time) {
	for token, entry := range s.entries {
		if !now.Before(entry.expires) {
			delete(s.entries, token)
		}
	}
}

func sessionCookies(r *http.Request) (tokens []string, present bool) {
	for _, key := range slices.Sorted(maps.Keys(r.Header)) {
		if !strings.EqualFold(key, "Cookie") {
			continue
		}
		for _, line := range r.Header[key] {
			for part := range strings.SplitSeq(line, ";") {
				name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
				if strings.TrimSpace(name) == sessionCookie {
					present = true
					tokens = append(tokens, strings.Trim(strings.TrimSpace(value), `"`))
				}
			}
		}
	}
	return tokens, present
}

func newSessionCookie(token string, secure bool) *http.Cookie {
	c := &http.Cookie{Name: sessionCookie, Value: token, Path: "/admin", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: int(sessionTTL / time.Second)} //nolint:gosec
	if token == "" {
		c.MaxAge = -1
	}
	return c
}

func setSessionCookie(w http.ResponseWriter, token string, secure bool) {
	w.Header().Set("Set-Cookie", newSessionCookie(token, secure).String())
}
