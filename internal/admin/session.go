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
)

const (
	sessionCookie = "godwit_admin_session"
	sessionTTL    = 12 * time.Hour
	maxSessions   = 1024
)

type sessionTable struct {
	mu      sync.Mutex
	entries map[string]time.Time
}

func (s *sessionTable) create(now time.Time) (token string, expires time.Time, err error) {
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return "", time.Time{}, fmt.Errorf("read random session token: %w", err)
	}
	token, expires = hex.EncodeToString(raw[:]), now.Add(sessionTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if len(s.entries) >= maxSessions {
		var oldest string
		var first time.Time
		for key, at := range s.entries {
			if first.IsZero() || at.Before(first) {
				oldest, first = key, at
			}
		}
		delete(s.entries, oldest)
	}
	s.entries[token] = expires
	return token, expires, nil
}

func (s *sessionTable) renew(token string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	expires, ok := s.entries[token]
	if !ok || !now.Before(expires) {
		return false
	}
	if next := now.Add(sessionTTL); next.After(expires) {
		s.entries[token] = next
	}
	return true
}

func (s *sessionTable) remove(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, token)
}

func (s *sessionTable) sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
}

func (s *sessionTable) sweepLocked(now time.Time) {
	for token, expires := range s.entries {
		if !now.Before(expires) {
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
