package codexauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRefreshSchedule(t *testing.T) {
	token := func(exp time.Time) string { return jwt(t, map[string]int64{"exp": exp.Unix()}) }
	for _, tt := range []struct {
		name, access string
		last         time.Time
		want         RefreshReason
	}{
		{"at five minutes", token(testNow.Add(5 * time.Minute)), testNow, ProactiveExpiry},
		{"more than five", token(testNow.Add(5*time.Minute + time.Second)), time.Time{}, ""},
		{"expired", token(testNow.Add(-time.Second)), testNow, ProactiveExpiry},
		{"opaque no timestamp", "opaque", time.Time{}, Scheduled},
		{"opaque older than eight days", "opaque", testNow.Add(-8*24*time.Hour - time.Second), Scheduled},
		{"opaque exactly eight days", "opaque", testNow.Add(-8 * 24 * time.Hour), ""},
		{"opaque fresh", "opaque", testNow, ""},
		{"invalid exp", jwt(t, map[string]string{"exp": "not-an-exp"}), time.Time{}, Scheduled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := Record{AccessToken: secret(tt.access), LastRefresh: tt.last}
			if got := due(r, testNow); got != tt.want {
				t.Fatalf("reason %s, want %s", got, tt.want)
			}
		})
	}
}

func TestRefreshWireAndRecovery(t *testing.T) {
	var requests []map[string]string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/oauth/token" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("originator") != "codex_cli_rs" || !strings.HasPrefix(r.UserAgent(), "codex_cli_rs/"+Version+" (") {
			t.Error("incorrect OAuth request identity")
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 4 || body["client_id"] != ClientID || body["grant_type"] != "refresh_token" {
			t.Error("incorrect OAuth request body")
		}
		requests = append(requests, body)
		_, _ = io.WriteString(w, `{"access_token":"access-new","refresh_token":"refresh-new"}`)
	})
	dir := t.TempDir()
	s := storeFor(t, dir, newState(), c)
	seed := seedOf(t, "seed-access", "seed-refresh", testNow)
	got, err := s.Get(context.Background(), seed, "account", "direct")
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0]["refresh_reason"] != "forced" || requests[0]["refresh_token"] != "seed-refresh" {
		t.Fatal("first use not forced")
	}
	if string(diskRecord(t, dir, seed).AccessToken.Reveal()) != "access-new" {
		t.Fatal("refresh returned before persistence")
	}
	if string(got.IDToken.Reveal()) != "marked-id-token" || !got.LastRefresh.Equal(testNow) {
		t.Fatal("refresh did not preserve ID token and update timestamp")
	}

	got, err = s.Recover(context.Background(), seed, "account", "direct", secret("seed-access"))
	if err != nil || len(requests) != 1 || string(got.AccessToken.Reveal()) != "access-new" {
		t.Fatal("old token recovery refreshed again")
	}
	got, err = s.Recover(context.Background(), seed, "account", "direct", got.AccessToken)
	if err != nil || len(requests) != 2 || requests[1]["refresh_reason"] != "unauthorized_recovery" || requests[1]["refresh_token"] != "refresh-new" {
		t.Fatal("current token recovery did not refresh once")
	}
}

func TestRefreshCancellationAndSingleFlight(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(started)
		<-release
		if r.Context().Err() != nil {
			t.Error("refresh cancelled with caller")
		}
		_, _ = io.WriteString(w, `{"access_token":"shared-new","refresh_token":"shared-rotated"}`)
	})
	dir := t.TempDir()
	s := storeFor(t, dir, newState(), c)
	seed := seedOf(t, "access", "refresh", testNow)
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan error, 1)
	go func() { _, err := s.Get(ctx, seed, "account", "direct"); cancelled <- err }()
	<-started
	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatal("caller did not end promptly on cancellation")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			r, err := s.Get(context.Background(), seed, "account", "direct")
			if err != nil || string(r.AccessToken.Reveal()) != "shared-new" {
				t.Error("waiter did not get shared result")
			}
		})
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("got %d refresh requests", calls.Load())
	}
	if string(diskRecord(t, dir, seed).RefreshToken.Reveal()) != "shared-rotated" {
		t.Fatal("detached refresh not persisted")
	}
}

func TestCloseDrainsCancelledRefresh(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, `{"access_token":"saved-on-close"}`)
	})
	dir := t.TempDir()
	g := newState()
	s := storeFor(t, dir, g, c)
	seed := seedOf(t, "a", "r", testNow)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := s.Get(ctx, seed, "account", "direct"); result <- err }()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller: %v", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()

	for {
		g.mu.Lock()
		marked := s.closed
		g.mu.Unlock()
		if marked {
			break
		}
		runtime.Gosched()
	}
	select {
	case err := <-closed:
		t.Fatalf("close lost in-flight rotation: %v", err)
	default:
	}
	close(release)
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if string(diskRecord(t, dir, seed).AccessToken.Reveal()) != "saved-on-close" {
		t.Fatal("close released directory before refresh was saved")
	}
}

func TestForcedTemporaryFailureRetriesSeed(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "marked-refresh-token")
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"ok"}`)
	})
	dir := t.TempDir()
	s := storeFor(t, dir, newState(), c)
	seed := seedOf(t, "access", "refresh", testNow)
	_, err := s.Get(context.Background(), seed, "account", "direct")
	var re *RefreshError
	if !errors.As(err, &re) || re.Permanent || re.Reason != Forced {
		t.Fatalf("wrong forced failure: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, Fingerprint(seed)+".token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed forced refresh was persisted")
	}
	if s.state.records[Fingerprint(seed)].record != nil {
		t.Fatal("failed forced refresh retained a record")
	}
	if _, err := s.Get(context.Background(), seed, "account", "direct"); err != nil || calls.Load() != 2 {
		t.Fatal("forced failure was not retried")
	}
}

func TestPermanentFailuresAreRemembered(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{{"401", 401, "not JSON"}, {"grant", 400, `{"error":"INVALID_GRANT"}`}}
	for _, code := range []string{"refresh_token_expired", "refresh_token_reused", "refresh_token_invalidated"} {
		for _, shape := range []string{`{"error":"%s"}`, `{"error":{"code":"%s"}}`, `{"code":"%s"}`} {
			cases = append(cases, struct {
				name   string
				status int
				body   string
			}{code + shape, 403, fmt.Sprintf(shape, strings.ToUpper(code))})
		}
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) > 1 {
					_, _ = io.WriteString(w, `{"access_token":"new-login"}`)
					return
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			s := storeFor(t, t.TempDir(), newState(), c)
			seed := seedOf(t, "access", "refresh", testNow)
			for range 2 {
				_, err := s.Get(context.Background(), seed, "account", "direct")
				var re *RefreshError
				if !errors.As(err, &re) || !re.Permanent {
					t.Fatalf("not permanent: %v", err)
				}
			}
			if calls.Load() != 1 {
				t.Fatal("permanent failure requested refresh again")
			}
			nextSeed := seedOf(t, "new-seed", "new-refresh", testNow)
			if _, err := s.Get(context.Background(), nextSeed, "account", "direct"); err != nil {
				t.Fatal("new seed did not restore login")
			}
		})
	}
}

func TestTemporaryFailuresAndReasons(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{{"other status", 503, `{"error":"busy"}`}, {"invalid grant outside 400", 403, `{"error":"invalid_grant"}`}, {"not json", 200, "marked-refresh-token"}, {"missing access", 200, `{"refresh_token":"marked-rotated-refresh"}`}}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			for _, reason := range []RefreshReason{Forced, ProactiveExpiry, Scheduled, UnauthorizedRecovery} {
				_, err := c.refresh(context.Background(), Record{RefreshToken: secret("marked-refresh-token")}, "direct", reason)
				var re *RefreshError
				if !errors.As(err, &re) || re.Permanent || re.Reason != reason {
					t.Fatalf("incorrect temporary classification: %v", err)
				}
			}
		})
	}
	for _, tt := range []struct {
		name, access string
		last         time.Time
		wantReason   RefreshReason
		wantError    bool
	}{
		{"unexpired exp fallback", jwt(t, map[string]int64{"exp": testNow.Add(time.Minute).Unix()}), testNow, ProactiveExpiry, false},
		{"expired no fallback", jwt(t, map[string]int64{"exp": testNow.Add(-time.Minute).Unix()}), testNow, ProactiveExpiry, true},
		{"scheduled opaque fallback", "opaque", time.Time{}, Scheduled, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["refresh_reason"] != string(tt.wantReason) && body["refresh_reason"] != string(UnauthorizedRecovery) {
					t.Error("incorrect proactive reason")
				}
				w.WriteHeader(500)
			})
			g := newState()
			s := storeFor(t, t.TempDir(), g, c)
			seed := seedOf(t, tt.access, "refresh", tt.last)
			r, _ := ParseSeed(seed)
			g.records[Fingerprint(seed)] = &entry{record: &r}
			got, err := s.Get(context.Background(), seed, "account", "direct")
			if (err != nil) != tt.wantError {
				t.Fatalf("error %v; wantError %v", err, tt.wantError)
			}
			if err == nil && string(got.AccessToken.Reveal()) != tt.access {
				t.Fatal("fallback did not return old access token")
			}

			_, err = s.Recover(context.Background(), seed, "account", "direct", r.AccessToken)
			var re *RefreshError
			if !errors.As(err, &re) || re.Reason != UnauthorizedRecovery || re.Permanent {
				t.Fatal("401 temporary failure was hidden")
			}
		})
	}
}

func TestWriteFailureReturnsNewAndRetriesAllDirty(t *testing.T) {
	var logs concurrentBuffer
	oldLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLog) })
	dir := t.TempDir()
	seed := seedOf(t, "marked-old-access", "marked-old-refresh", testNow)
	bad := filepath.Join(dir, Fingerprint(seed)+".token")
	var once sync.Once
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() {
			if err := os.Mkdir(bad, 0o700); err != nil {
				t.Error(err)
			}
		})
		_, _ = io.WriteString(w, `{"access_token":"marked-new-access","refresh_token":"marked-new-refresh"}`)
	})
	s := storeFor(t, dir, newState(), c)
	got, err := s.Get(context.Background(), seed, "account", "direct")
	if err != nil || string(got.AccessToken.Reveal()) != "marked-new-access" {
		t.Fatal("write failure discarded new tokens")
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatal("write failure not logged")
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}

	other := seedOf(t, "other-access", "other-refresh", testNow)
	if _, err := s.Get(context.Background(), other, "other-account", "direct"); err != nil {
		t.Fatal(err)
	}
	if string(diskRecord(t, dir, seed).RefreshToken.Reveal()) != "marked-new-refresh" {
		t.Fatal("earlier dirty record not retried")
	}
	for _, token := range []string{"marked-old-access", "marked-old-refresh", "marked-new-access", "marked-new-refresh", "marked-id-token"} {
		if strings.Contains(logs.String(), token) {
			t.Fatal("token leaked to log")
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRefreshDeadlineNetworkTimeoutAndProxy(t *testing.T) {
	c := NewClient()
	if c.http.Timeout != 45*time.Second {
		t.Fatal("authentication client timeout is not 45s")
	}
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		left := time.Until(deadline)
		if !ok || left > 45*time.Second || left < 44*time.Second {
			t.Errorf("refresh deadline %v", left)
		}
		return nil, errors.New("network marked-access-token marked-refresh-token")
	})
	s := storeFor(t, t.TempDir(), newState(), c)
	seed := seedOf(t, "marked-access-token", "marked-refresh-token", testNow)
	_, err := s.Get(context.Background(), seed, "account", "direct")
	var re *RefreshError
	if !errors.As(err, &re) || re.Permanent || strings.Contains(err.Error(), "marked-") {
		t.Fatal("network failure not safe temporary error")
	}

	var proxied atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Store(r.URL.IsAbs() && r.URL.Host == "auth.invalid")
		_, _ = io.WriteString(w, `{"access_token":"proxy-access"}`)
	}))
	t.Cleanup(proxy.Close)
	via := NewClient()
	via.baseURL = "http://auth.invalid"
	via.now = func() time.Time { return testNow }
	t.Cleanup(via.http.CloseIdleConnections)
	s2 := storeFor(t, t.TempDir(), newState(), via)
	if _, err := s2.Get(context.Background(), seed, "account", proxy.URL); err != nil || !proxied.Load() {
		t.Fatal("refresh did not use explicit proxy")
	}

	timeoutRelease := make(chan struct{})
	timeoutClient := testClient(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-timeoutRelease:
		}
	})
	t.Cleanup(func() { close(timeoutRelease) })
	timeoutClient.http.Timeout = 10 * time.Millisecond
	s3 := storeFor(t, t.TempDir(), newState(), timeoutClient)
	if _, err := s3.Get(context.Background(), seed, "account", "direct"); !errors.As(err, &re) || re.Permanent {
		t.Fatal("timeout not temporary")
	}
}
