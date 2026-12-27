package codexauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

func TestRecordReadFailureDoesNotRefresh(t *testing.T) {
	for _, method := range []string{"get", "recover"} {
		for _, fault := range []string{"main", "main_with_backup", "backup", "main_directory", "backup_directory"} {
			t.Run(method+"/"+fault, func(t *testing.T) {
				var logs concurrentBuffer
				previous := slog.Default()
				slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
				t.Cleanup(func() { slog.SetDefault(previous) })
				var calls atomic.Int32
				c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					w.WriteHeader(http.StatusUnauthorized)
				})
				seed := seedOf(t, "marked-seed-access", "marked-spent-refresh", testNow)
				current := seedOf(t, "marked-current-access", "marked-current-refresh", testNow)
				dir := t.TempDir()
				path := filepath.Join(dir, Fingerprint(seed)+".token")
				put(t, path, current)
				blocked := path
				switch fault {
				case "main_with_backup":
					put(t, filekit.Bak(path), current)
				case "backup", "backup_directory":
					put(t, path, []byte("invalid main"))
					blocked = filekit.Bak(path)
					put(t, blocked, current)
				}
				s := storeFor(t, dir, newState(), c)
				directory := strings.HasSuffix(fault, "_directory")
				if directory {
					if err := os.Remove(blocked); err != nil {
						t.Fatal(err)
					}
					mkdir(t, blocked)
				} else {
					if err := os.Chmod(blocked, 0); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := os.Chmod(blocked, 0o600); err != nil {
							t.Error(err)
						}
					})
				}
				if _, err := os.ReadFile(blocked); err == nil { //nolint:gosec
					t.Fatal("record read fault was not injected")
				}
				obtain := func() (Record, error) {
					if method == "recover" {
						return s.Recover(context.Background(), seed, "account", "direct", secret("marked-seed-access"))
					}
					return s.Get(context.Background(), seed, "account", "direct")
				}
				for i := 0; i < 2; i++ {
					got, err := obtain()
					var re *RefreshError
					if err == nil || errors.As(err, &re) || errors.Is(err, ErrSeedInvalid) || !got.AccessToken.IsZero() {
						t.Errorf("unknown read did not remain a storage error: %v", err)
					}
					output := logs.String()
					if err != nil {
						output += err.Error()
					}
					for _, marker := range []string{"marked-seed-access", "marked-spent-refresh", "marked-current-access", "marked-current-refresh", "marked-id-token"} {
						if strings.Contains(output, marker) {
							t.Fatal("read failure exposed a credential")
						}
					}
				}
				if calls.Load() != 0 {
					t.Error("unknown record read attempted to refresh the spent seed")
				}
				if directory {
					if err := os.Remove(blocked); err != nil {
						t.Fatal(err)
					}
					put(t, blocked, current)
				} else if err := os.Chmod(blocked, 0o600); err != nil {
					t.Fatal(err)
				}
				got, err := obtain()
				if err != nil || string(got.RefreshToken.Reveal()) != "marked-current-refresh" || calls.Load() != 0 {
					t.Fatalf("restored record could not be retried without seed refresh: %v", err)
				}
			})
		}
	}
}

func TestForcedFlightSurvivesReadFailure(t *testing.T) {
	for _, method := range []string{"get", "recover"} {
		for _, peer := range []bool{false, true} {
			for _, outcome := range []string{"success", "temporary", "permanent", "cancelled"} {
				t.Run(fmt.Sprintf("%s/peer=%t/%s", method, peer, outcome), func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					started, finish := make(chan struct{}), make(chan struct{})
					var release sync.Once
					defer release.Do(func() { close(finish) })
					var calls atomic.Int32
					c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
						var body map[string]string
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							t.Error(err)
						}
						if body["refresh_reason"] != string(Forced) {
							t.Error("waiter changed the forced request reason")
						}
						if calls.Add(1) == 1 {
							close(started)
						}
						select {
						case <-finish:
						case <-ctx.Done():
						}
						switch outcome {
						case "temporary":
							w.WriteHeader(http.StatusServiceUnavailable)
						case "permanent":
							w.WriteHeader(http.StatusUnauthorized)
						default:
							_, _ = w.Write([]byte(`{"access_token":"shared-access","refresh_token":"shared-refresh"}`))
						}
					})
					g := newState()
					s := storeFor(t, t.TempDir(), g, c)
					seed := seedOf(t, "seed-access", "seed-refresh", testNow)
					type result struct {
						r   Record
						err error
					}
					first, second := make(chan result, 1), make(chan result, 1)
					go func() { r, err := s.Get(ctx, seed, "account", "direct"); first <- result{r, err} }()
					select {
					case <-started:
					case <-ctx.Done():
						t.Fatal("forced refresh did not start")
					}
					waitStore := s
					if peer {
						waitStore = storeFor(t, t.TempDir(), g, c)
					}
					path := filepath.Join(waitStore.dir, Fingerprint(seed)+".token")
					mkdir(t, path)
					waitCtx, stopWaiting := context.WithCancel(ctx)
					defer stopWaiting()
					wait := &observedWaitContext{Context: waitCtx, waiting: make(chan struct{})}
					go func() {
						var r Record
						var err error
						if method == "get" {
							r, err = waitStore.Get(wait, seed, "account", "direct")
						} else {
							r, err = waitStore.Recover(wait, seed, "account", "direct", secret("seed-access"))
						}
						second <- result{r, err}
					}()
					var follower result
					consumed := false
					select {
					case follower = <-second:
						consumed = true
						t.Errorf("waiter returned before the active refresh: %v", follower.err)
					case <-wait.waiting:
					case <-ctx.Done():
						t.Fatal("waiter did not join or return")
					}
					if outcome == "cancelled" && !consumed {
						stopWaiting()
						follower, consumed = <-second, true
						if !errors.Is(follower.err, context.Canceled) || !follower.r.AccessToken.IsZero() {
							t.Fatalf("waiter cancellation failed: %v", follower.err)
						}
					}
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					release.Do(func() { close(finish) })
					leader := <-first
					if !consumed {
						follower = <-second
					}
					if calls.Load() != 1 {
						t.Fatal("waiter sent an extra refresh")
					}
					for i, got := range []result{leader, follower} {
						if i == 1 && outcome == "cancelled" {
							continue
						}
						if outcome == "temporary" || outcome == "permanent" {
							wantReason := Forced
							if i == 1 && method == "recover" {
								wantReason = UnauthorizedRecovery
							}
							var re *RefreshError
							if !errors.As(got.err, &re) || re.Reason != wantReason || re.Permanent != (outcome == "permanent") || !got.r.AccessToken.IsZero() {
								t.Fatalf("shared failure lost caller classification: %v", got.err)
							}
						} else if got.err != nil || string(got.r.RefreshToken.Reveal()) != "shared-refresh" {
							t.Fatalf("shared success lost: %v", got.err)
						}
					}
					_, err := waitStore.Get(ctx, seed, "account", "direct")
					switch outcome {
					case "temporary", "permanent":
						var re *RefreshError
						wantCalls := int32(1)
						if outcome == "temporary" {
							wantCalls = 2
						}
						if !errors.As(err, &re) || re.Reason != Forced || re.Permanent != (outcome == "permanent") || calls.Load() != wantCalls {
							t.Fatalf("retry or permanent rejection changed: %v", err)
						}
					default:
						if err != nil || calls.Load() != 1 {
							t.Fatalf("completed refresh unavailable after waiter: %v", err)
						}
						for _, store := range []*Store{s, waitStore} {
							if string(diskRecord(t, store.dir, seed).RefreshToken.Reveal()) != "shared-refresh" {
								t.Fatal("successful refresh was not persisted to all directories")
							}
						}
					}
				})
			}
		}
	}
}

func TestRecordMissingOrInvalidStillUsesSeed(t *testing.T) {
	for _, source := range []string{"missing", "invalid_main", "invalid_both", "valid_backup"} {
		t.Run(source, func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				_, _ = w.Write([]byte(`{"access_token":"fresh","refresh_token":"fresh-refresh"}`))
			})
			seed := seedOf(t, "seed", "seed-refresh", testNow)
			dir := t.TempDir()
			path := filepath.Join(dir, Fingerprint(seed)+".token")
			if source != "missing" {
				put(t, path, []byte("invalid"))
			}
			if source == "invalid_both" {
				put(t, filekit.Bak(path), []byte("also invalid"))
			}
			if source == "valid_backup" {
				put(t, filekit.Bak(path), seedOf(t, "backup", "backup-refresh", testNow))
			}
			s := storeFor(t, dir, newState(), c)
			got, err := s.Get(context.Background(), seed, "account", "direct")
			want, wantCalls := "fresh-refresh", int32(1)
			if source == "valid_backup" {
				want, wantCalls = "backup-refresh", 0
			}
			if err != nil || string(got.RefreshToken.Reveal()) != want || calls.Load() != wantCalls {
				t.Fatalf("missing/invalid record or backup behavior changed: %v", err)
			}
		})
	}
}
