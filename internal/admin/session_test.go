package admin

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

func newTable() *sessionTable { return &sessionTable{entries: map[string]*session{}} }

func (s *sessionTable) expiry(token string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.entries[token]; entry != nil {
		return entry.expires
	}
	return time.Time{}
}

func sessionUser(id string) store.User {
	return store.User{ID: id, Username: id, Role: store.RoleAdmin, Status: store.UserActive, AuthEpoch: 1}
}

func (s *sessionTable) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

func TestSessionTokenAndSlidingRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newTable()
		start := time.Now()
		token, expires, err := s.create(sessionUser("u"), start)
		if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(token) || !expires.Equal(start.Add(sessionTTL)) {
			t.Fatal(token, expires, err)
		}
		other, _, _ := s.create(sessionUser("u"), start)
		if other == token {
			t.Fatal("repeated token")
		}
		time.Sleep(time.Hour)
		if !s.renew(token, time.Now()) || !s.expiry(token).Equal(time.Now().Add(sessionTTL)) {
			t.Fatal("renewal did not slide")
		}
		if !s.renew(token, start) || !s.expiry(token).Equal(time.Now().Add(sessionTTL)) {
			t.Fatal("a backwards clock moved the expiry")
		}
		for range 30 {
			time.Sleep(11 * time.Hour)
			if !s.renew(token, time.Now()) {
				t.Fatal("continuous activity expired")
			}
		}
		if s.renew(other, time.Now()) {
			t.Fatal("untouched session survived past its expiry")
		}
		time.Sleep(sessionTTL - time.Nanosecond)
		if !s.renew(token, time.Now()) {
			t.Fatal("expired one tick early")
		}
		time.Sleep(sessionTTL)
		if s.renew(token, time.Now()) {
			t.Fatal("expired session renewed")
		}
		if s.renew("missing", time.Now()) {
			t.Fatal("unknown token renewed")
		}
	})
}

func TestSessionExactExpiryIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newTable()
		token, expires, _ := s.create(sessionUser("u"), time.Now())
		time.Sleep(sessionTTL)
		if !time.Now().Equal(expires) || s.renew(token, time.Now()) {
			t.Fatal("a session at its exact expiry was renewed")
		}
		if s.expiry(token) != expires {
			t.Fatal("a refused renewal changed the entry")
		}
	})
}

func TestSessionCapacityEvictsEarliestExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newTable()
		base := time.Now()
		tokens := make([]string, maxSessions)
		for i := range tokens {
			tokens[i], _, _ = s.create(sessionUser(fmt.Sprintf("u-%d", i)), base.Add(time.Duration(i)*time.Second))
		}
		time.Sleep(10 * time.Second)
		if !s.renew(tokens[0], time.Now()) {
			t.Fatal("renewal failed")
		}
		fresh, _, _ := s.create(sessionUser("u"), time.Now())
		if len(s.entries) != maxSessions {
			t.Fatal(len(s.entries))
		}
		if _, ok := s.entries[tokens[1]]; ok {
			t.Fatal("earliest expiry survived")
		}
		for _, kept := range []string{tokens[0], tokens[2], fresh} {
			if _, ok := s.entries[kept]; !ok {
				t.Fatal("wrong session evicted")
			}
		}
		time.Sleep(sessionTTL + time.Hour)
		third, _, _ := s.create(sessionUser("u"), time.Now())
		if len(s.entries) != 1 || s.expiry(third).IsZero() {
			t.Fatal("expired sessions were evicted after live ones", len(s.entries))
		}
	})
}

func TestSessionRemoveWinsOverInFlightRenewals(t *testing.T) {
	s := newTable()
	now := time.Now()
	for range 50 {
		token, _, _ := s.create(sessionUser("u"), now)
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				for range 50 {
					s.renew(token, now)
				}
			})
		}
		s.remove(token)
		wg.Wait()
		if s.renew(token, now) {
			t.Fatal("removed session renewed")
		}
		if _, ok := s.entries[token]; ok {
			t.Fatal("renewal rebuilt a removed session")
		}
	}
}

func TestMinuteCleanupDeletesExpiredSessionsAndCloseStopsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		token, _, _ := h.sessions.create(fixtureUser(t, h), h.now())
		time.Sleep(sessionTTL - time.Minute)
		synctest.Wait()
		if h.sessions.expiry(token).IsZero() {
			t.Fatal("live session removed")
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !h.sessions.expiry(token).IsZero() {
			t.Fatal("minute cleanup did not remove the expired session")
		}
		h.Close()
		h2, _, _ := adminFixture(t, false)
		if h2.sessions.size() != 0 {
			t.Fatal("a new handler accepts old tokens")
		}
	})
}

func TestSessionCookieDetectionAndWireFormat(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header []string
		tokens []string
	}{
		{"none", nil, nil},
		{"unrelated", []string{"theme=dark; other=1"}, nil},
		{"lookalike", []string{"godwit_admin_session2=x; xgodwit_admin_session=y"}, nil},
		{"empty", []string{"godwit_admin_session="}, []string{""}},
		{"single", []string{"a=1; godwit_admin_session=abc; b=2"}, []string{"abc"}},
		{"repeated", []string{"godwit_admin_session=one; godwit_admin_session=two", "godwit_admin_session=three"}, []string{"one", "two", "three"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptestRequest(t, "GET", "/admin/v1/counters")
			r.Header["Cookie"] = tc.header
			got, present := sessionCookies(r)
			if fmt.Sprint(got) != fmt.Sprint(tc.tokens) || present != (tc.tokens != nil) {
				t.Fatalf("%q %t", got, present)
			}
		})
	}
	if got := newSessionCookie("abc", true).String(); got != "godwit_admin_session=abc; Path=/admin; Max-Age=43200; HttpOnly; Secure; SameSite=Lax" {
		t.Fatal(got)
	}
	if got := newSessionCookie("", false).String(); !strings.Contains(got, "Max-Age=0") || strings.Contains(got, "Secure") || strings.Contains(got, "Domain") {
		t.Fatal(got)
	}
}
