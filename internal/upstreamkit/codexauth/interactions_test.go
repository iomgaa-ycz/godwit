package codexauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

type observedWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *observedWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestMixedRefreshCallers(t *testing.T) {
	for _, tt := range []struct {
		name      string
		getFirst  bool
		access    string
		last      time.Time
		getReason RefreshReason
		getError  bool
		status    int
	}{
		{"recovery joins proactive", true, jwt(t, map[string]int64{"exp": testNow.Add(time.Minute).Unix()}), testNow, ProactiveExpiry, false, 503},
		{"get joins recovery", false, jwt(t, map[string]int64{"exp": testNow.Add(time.Minute).Unix()}), testNow, ProactiveExpiry, false, 503},
		{"expired get joins recovery", false, jwt(t, map[string]int64{"exp": testNow.Add(-time.Minute).Unix()}), testNow, ProactiveExpiry, true, 503},
		{"get not due joins recovery", false, jwt(t, map[string]int64{"exp": testNow.Add(time.Hour).Unix()}), testNow, "", false, 503},
		{"recovery joins scheduled", true, "opaque", time.Time{}, Scheduled, false, 503},
		{"get joins scheduled recovery", false, "opaque", time.Time{}, Scheduled, false, 503},
		{"shared success", true, jwt(t, map[string]int64{"exp": testNow.Add(time.Minute).Unix()}), testNow, ProactiveExpiry, false, 200},
		{"shared permanent rejection", true, jwt(t, map[string]int64{"exp": testNow.Add(time.Minute).Unix()}), testNow, ProactiveExpiry, true, 401},
		{"shared recovery rejection", false, jwt(t, map[string]int64{"exp": testNow.Add(time.Hour).Unix()}), testNow, ProactiveExpiry, true, 401},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			started, finish := make(chan struct{}), make(chan struct{})
			var release sync.Once
			t.Cleanup(func() { release.Do(func() { close(finish) }) })
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				wireReason := UnauthorizedRecovery
				if tt.getFirst {
					wireReason = tt.getReason
				}
				if body["refresh_reason"] != string(wireReason) {
					t.Error("caller policy changed the shared request reason")
				}
				if calls.Add(1) == 1 {
					close(started)
				}
				select {
				case <-finish:
				case <-ctx.Done():
				}
				w.WriteHeader(tt.status)
				if tt.status == 200 {
					_, _ = io.WriteString(w, `{"access_token":"shared-new","refresh_token":"shared-rotated"}`)
				}
			})
			g := newState()
			dir := t.TempDir()
			s := storeFor(t, dir, g, c)
			seed := seedOf(t, tt.access, "refresh", tt.last)
			current, err := ParseSeed(seed)
			if err != nil {
				t.Fatal(err)
			}
			g.records[Fingerprint(seed)] = &entry{record: &current}
			type result struct {
				record Record
				err    error
			}
			getResult, recoveryResult := make(chan result, 1), make(chan result, 1)
			get := func(callCtx context.Context) {
				r, err := s.Get(callCtx, seed, "account", "direct")
				getResult <- result{r, err}
			}
			recoverToken := func(callCtx context.Context) {
				r, err := s.Recover(callCtx, seed, "account", "direct", current.AccessToken)
				recoveryResult <- result{r, err}
			}
			first, second := get, recoverToken
			if !tt.getFirst {
				first, second = recoverToken, get
			}
			go first(ctx)
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("refresh did not start")
			}
			waiterCtx := &observedWaitContext{Context: ctx, waiting: make(chan struct{})}
			go second(waiterCtx)
			select {
			case <-waiterCtx.waiting:
			case <-ctx.Done():
				t.Fatal("second caller did not join refresh")
			}
			release.Do(func() { close(finish) })
			gotGet, gotRecovery := <-getResult, <-recoveryResult
			if calls.Load() != 1 {
				t.Fatalf("shared callers sent %d refresh requests", calls.Load())
			}
			if tt.status == 200 {
				for _, got := range []result{gotGet, gotRecovery} {
					if got.err != nil || string(got.record.AccessToken.Reveal()) != "shared-new" {
						t.Fatal("shared success did not reach both callers")
					}
				}
				if string(diskRecord(t, dir, seed).RefreshToken.Reveal()) != "shared-rotated" {
					t.Fatal("shared success not persisted")
				}
				return
			}
			var re *RefreshError
			if !errors.As(gotRecovery.err, &re) || re.Reason != UnauthorizedRecovery || re.Permanent != (tt.status == 401) {
				t.Fatalf("recovery must expose its own failure: %v", gotRecovery.err)
			}
			if tt.getError {
				if !errors.As(gotGet.err, &re) || re.Reason != tt.getReason || re.Permanent != (tt.status == 401) {
					t.Fatalf("get must expose its own failure: %v", gotGet.err)
				}
			} else if gotGet.err != nil || string(gotGet.record.AccessToken.Reveal()) != tt.access {
				t.Fatalf("get must retain usable current token: %v", gotGet.err)
			}
			if tt.status == 401 {
				_, err := s.Get(ctx, seed, "account", "direct")
				if !errors.As(err, &re) || !re.Permanent || re.Reason != tt.getReason {
					t.Fatalf("cached get rejection has the wrong classification: %v", err)
				}
				_, err = s.Recover(ctx, seed, "account", "direct", current.AccessToken)
				if !errors.As(err, &re) || !re.Permanent || re.Reason != UnauthorizedRecovery || calls.Load() != 1 {
					t.Fatalf("cached recovery rejection has the wrong classification: %v", err)
				}
			}
		})
	}
}

func TestChangedTokenRecoveryDuringRefresh(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			started, finish := make(chan struct{}), make(chan struct{})
			var release sync.Once
			defer release.Do(func() { close(finish) })
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					_, _ = io.WriteString(w, `{"access_token":"token-b","refresh_token":"refresh-b"}`)
					return
				}
				close(started)
				select {
				case <-finish:
				case <-ctx.Done():
				}
				w.WriteHeader(status)
			})
			s := storeFor(t, t.TempDir(), newState(), c)
			seed := seedOf(t, "token-a", "refresh-a", testNow)
			current, err := s.Get(ctx, seed, "account", "direct")
			if err != nil {
				t.Fatal(err)
			}
			flightResult := make(chan error, 1)
			go func() {
				_, err := s.Recover(ctx, seed, "account", "direct", current.AccessToken)
				flightResult <- err
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("refresh of token B did not start")
			}
			type result struct {
				record Record
				err    error
			}
			recovered := make(chan result, 1)
			waitCtx := &observedWaitContext{Context: ctx, waiting: make(chan struct{})}
			go func() {
				r, err := s.Recover(waitCtx, seed, "account", "direct", secret("token-a"))
				recovered <- result{r, err}
			}()
			select {
			case got := <-recovered:
				if got.err != nil || string(got.record.AccessToken.Reveal()) != "token-b" {
					t.Fatalf("changed-token recovery did not return token B: %v", got.err)
				}
			case <-waitCtx.waiting:
				t.Fatal("changed-token recovery joined the refresh of token B")
			case <-ctx.Done():
				t.Fatal("changed-token recovery did not return promptly")
			}
			release.Do(func() { close(finish) })
			var re *RefreshError
			if err := <-flightResult; !errors.As(err, &re) || re.Permanent != (status == http.StatusUnauthorized) {
				t.Fatalf("refresh of token B has incorrect failure: %v", err)
			}
			got, err := s.Recover(ctx, seed, "account", "direct", secret("token-a"))
			if status == http.StatusUnauthorized {
				if !errors.As(err, &re) || !re.Permanent || re.Reason != UnauthorizedRecovery {
					t.Fatalf("changed-token recovery bypassed permanent rejection: %v", err)
				}
			} else if err != nil || string(got.AccessToken.Reveal()) != "token-b" {
				t.Fatalf("temporary failure lost token B: %v", err)
			}
			if calls.Load() != 2 {
				t.Fatal("changed-token recovery sent another refresh")
			}
		})
	}
}

func TestLateDiskLoadDuringDirectorySwitch(t *testing.T) {
	for _, backup := range []bool{false, true} {
		name := "main"
		if backup {
			name = "backup"
		}
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
			})
			g := newState()
			d1, d2 := t.TempDir(), t.TempDir()
			seed := seedOf(t, "seed-access", "spent-seed-refresh", testNow)
			access := jwt(t, map[string]int64{"exp": testNow.Add(time.Hour).Unix()})
			b := seedOf(t, access, "current-refresh", testNow)
			path := filepath.Join(d1, Fingerprint(seed)+".token")
			if backup {
				put(t, path, []byte("corrupt"))
				put(t, filekit.Bak(path), b)
			} else {
				put(t, path, b)
			}
			s1 := storeFor(t, d1, g, c)
			s2 := storeFor(t, d2, g, c)
			for _, s := range []*Store{s1, s2} {
				r, err := s.Get(context.Background(), seed, "account", "direct")
				if err != nil || string(r.RefreshToken.Reveal()) != "current-refresh" {
					t.Fatalf("did not use shared current record: %v", err)
				}
			}
			if err := s1.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s2.Close(); err != nil {
				t.Fatal(err)
			}

			restarted := storeFor(t, d2, newState(), c)
			r, err := restarted.Get(context.Background(), seed, "account", "direct")
			if err != nil || string(r.RefreshToken.Reveal()) != "current-refresh" || calls.Load() != 0 {
				t.Fatalf("directory switch lost the late-loaded record: %v", err)
			}
		})
	}
}

func TestLateDiskLoadWriteFailureRetries(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"access_token":"other-login"}`)
	})
	g := newState()
	d1, d2 := t.TempDir(), t.TempDir()
	seed := seedOf(t, "old", "spent", testNow)
	key := Fingerprint(seed)

	put(t, filepath.Join(d2, key+".token"), seedOf(t, "disk-current", "disk-refresh", testNow))
	storeFor(t, d1, g, c)
	s2 := storeFor(t, d2, g, c)
	blocked := filepath.Join(d1, key+".token")
	mkdir(t, blocked)
	if _, err := s2.Get(context.Background(), seed, "account", "direct"); err != nil || calls.Load() != 0 {
		t.Fatalf("write failure must retain loaded tokens: %v", err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	other := seedOf(t, "other-seed", "other-refresh", testNow)
	if _, err := s2.Get(context.Background(), other, "other", "direct"); err != nil {
		t.Fatal(err)
	}
	if string(diskRecord(t, d1, seed).RefreshToken.Reveal()) != "disk-refresh" || calls.Load() != 1 {
		t.Fatal("next write did not retry the late-loaded record")
	}
}
