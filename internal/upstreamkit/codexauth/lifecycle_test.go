package codexauth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

func TestSwitchCopiesUnusedRecords(t *testing.T) {
	for _, source := range []string{"main", "corrupt_main", "missing_main"} {
		t.Run(source, func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
			})
			seed := seedOf(t, "seed", "spent-refresh", testNow)
			current := seedOf(t, "disk-current", "disk-refresh", testNow)
			a, b := t.TempDir(), t.TempDir()
			path := filepath.Join(a, Fingerprint(seed)+".token")
			if source == "main" {
				put(t, path, current)
			} else {
				put(t, filekit.Bak(path), current)
				if source == "corrupt_main" {
					put(t, path, []byte("corrupt"))
				}
			}
			g := newState()
			old := storeFor(t, a, g, c)
			next := storeFor(t, b, g, c)
			if string(diskRecord(t, b, seed).RefreshToken.Reveal()) != "disk-refresh" {
				t.Fatal("switch did not copy the unused login")
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := next.Get(context.Background(), seed, "account", "direct"); err != nil {
				t.Fatalf("first use after switch lost the saved login: %v", err)
			}
			if err := next.Close(); err != nil {
				t.Fatal(err)
			}
			restarted := storeFor(t, b, newState(), c)
			got, err := restarted.Get(context.Background(), seed, "account", "direct")
			if err != nil || string(got.RefreshToken.Reveal()) != "disk-refresh" || calls.Load() != 0 {
				t.Fatalf("restart reused the spent seed: %v", err)
			}
		})
	}
}

func TestSwitchCopiesAllActiveDirectories(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	g := newState()
	a, b, d := t.TempDir(), t.TempDir(), t.TempDir()
	old := storeFor(t, a, g, c)

	seed := seedOf(t, "seed", "spent", testNow)
	put(t, filepath.Join(b, Fingerprint(seed)+".token"), seedOf(t, "current", "current-refresh", testNow))
	peer := storeFor(t, b, g, c)
	next := storeFor(t, d, g, c)
	for _, dir := range []string{a, b, d} {
		if string(diskRecord(t, dir, seed).RefreshToken.Reveal()) != "current-refresh" {
			t.Fatal("unused record did not reach the whole write group")
		}
	}
	if err := errors.Join(old.Close(), peer.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := next.Get(context.Background(), seed, "account", "direct"); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchIgnoresInvalidRecords(t *testing.T) {
	g := newState()
	a, b := t.TempDir(), t.TempDir()
	seed := seedOf(t, "seed", "refresh", testNow)
	key := Fingerprint(seed)
	put(t, filepath.Join(a, key+".token"), []byte("invalid main"))
	put(t, filekit.Bak(filepath.Join(a, key+".token")), []byte("invalid backup"))

	for _, name := range []string{"readme", "short.token", strings.Repeat("z", 64) + ".token", key + ".token.bad-123"} {
		put(t, filepath.Join(a, name), seed)
	}
	storeFor(t, a, g, NewClient())
	storeFor(t, b, g, NewClient())
	if len(g.records) != 0 {
		t.Fatal("invalid content or unrelated files became memory records")
	}
	if _, err := os.Stat(filepath.Join(b, key+".token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid record was copied")
	}
}

func TestSwitchReadFailureDoesNotJoin(t *testing.T) {
	for _, fault := range []string{"directory", "main", "main_with_backup", "backup", "backup_without_main"} {
		t.Run(fault, func(t *testing.T) {
			var log concurrentBuffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"access_token":"fresh","refresh_token":"fresh-refresh"}`)
			})
			g := newState()
			a, b := t.TempDir(), t.TempDir()
			seed := seedOf(t, "marked-access-token", "marked-refresh-token", testNow)
			path := filepath.Join(a, Fingerprint(seed)+".token")
			put(t, path, seed)
			blocked, mode := path, os.FileMode(0o600)
			switch fault {
			case "directory":
				blocked, mode = a, 0o700
			case "main_with_backup":
				put(t, filekit.Bak(path), seed)
			case "backup", "backup_without_main":
				blocked = filekit.Bak(path)
				put(t, blocked, seed)
				if fault == "backup" {
					put(t, path, []byte("invalid"))
				} else if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			old := storeFor(t, a, g, c)
			if err := os.Chmod(blocked, 0); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.Chmod(blocked, mode); err != nil {
					t.Error(err)
				}
			}()
			var faultErr error
			if fault == "directory" {
				_, faultErr = os.ReadDir(blocked)
			} else {
				_, faultErr = os.ReadFile(blocked) //nolint:gosec
			}
			if !errors.Is(faultErr, os.ErrPermission) {
				t.Fatalf("permission fault was not injected: %v", faultErr)
			}
			joined, err := open(b, g, c)
			if err == nil {
				_ = joined.Close()
				t.Fatal("unknown source contents allowed a directory switch")
			}
			for _, marker := range []string{"marked-access-token", "marked-refresh-token", "marked-id-token"} {
				if strings.Contains(err.Error()+log.String(), marker) {
					t.Fatal("read failure exposed a credential")
				}
			}
			if len(g.dirs) != 1 || g.dirs[a] != old || g.dirs[b] != nil {
				t.Fatal("failed read changed the write group")
			}
			unlock, lockErr := filekit.Lock(filepath.Join(b, "tokens"))
			if lockErr != nil {
				t.Fatal("failed join retained the directory lock")
			}
			if err := unlock(); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(blocked, mode); err != nil {
				t.Fatal(err)
			}

			other := seedOf(t, "other", "other-refresh", testNow)
			if _, err := old.Get(context.Background(), other, "other", "direct"); err != nil {
				t.Fatal(err)
			}
			next := storeFor(t, b, g, c)
			if string(diskRecord(t, b, seed).RefreshToken.Reveal()) != "marked-refresh-token" {
				t.Fatal("retry failed to copy the previously unreadable record")
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := next.Get(context.Background(), seed, "account", "direct"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSwitchPrefersMemoryToDisk(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"memory-current","refresh_token":"memory-refresh"}`)
	})
	g := newState()
	a, b := t.TempDir(), t.TempDir()
	seed := seedOf(t, "old", "old-refresh", testNow)
	old := storeFor(t, a, g, c)
	if _, err := old.Get(context.Background(), seed, "account", "direct"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a, Fingerprint(seed)+".token")
	put(t, path, seed)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Error(err)
		}
	}()
	put(t, filepath.Join(b, Fingerprint(seed)+".token"), seed)
	next := storeFor(t, b, g, c)
	got, err := next.Get(context.Background(), seed, "account", "direct")
	if err != nil || string(got.RefreshToken.Reveal()) != "memory-refresh" ||
		string(diskRecord(t, b, seed).RefreshToken.Reveal()) != "memory-refresh" {
		t.Fatalf("switch did not prefer memory over stale or unreadable disk: %v", err)
	}
}

func TestSwitchCopyFailureRetainsUnusedRecord(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"new","refresh_token":"new-refresh"}`)
	})
	g := newState()
	a, b := t.TempDir(), t.TempDir()
	seed := seedOf(t, "seed", "spent", testNow)
	put(t, filepath.Join(a, Fingerprint(seed)+".token"), seedOf(t, "current", "current-refresh", testNow))
	old := storeFor(t, a, g, c)
	blocked := filepath.Join(b, Fingerprint(seed)+".token")
	mkdir(t, blocked)
	if s, err := open(b, g, c); err == nil {
		_ = s.Close()
		t.Fatal("failed copy joined the write group")
	}
	if len(g.dirs) != 1 || g.dirs[b] != nil {
		t.Fatal("failed copy changed active directories")
	}
	current, err := old.Get(context.Background(), seed, "account", "direct")
	if err != nil || string(current.RefreshToken.Reveal()) != "current-refresh" {
		t.Fatalf("failed switch lost the unused source: %v", err)
	}
	if _, err := old.Recover(context.Background(), seed, "account", "direct", current.AccessToken); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	storeFor(t, b, g, c)
	if string(diskRecord(t, b, seed).RefreshToken.Reveal()) != "new-refresh" {
		t.Fatal("copy retry lost the intervening refresh")
	}
}

func TestReopenPreservesUnwrittenRotation(t *testing.T) {
	g := newState()
	dir := t.TempDir()
	seed := seedOf(t, "old", "old-refresh", testNow)
	path := filepath.Join(dir, Fingerprint(seed)+".token")
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"access_token":"unwritten","refresh_token":"unwritten-refresh"}`)
	})
	s := storeFor(t, dir, g, c)
	if _, err := s.Get(context.Background(), seed, "account", "direct"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	put(t, path, seed)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := storeFor(t, dir, g, c)
	got, err := reopened.Get(context.Background(), seed, "account", "direct")
	if err != nil || string(got.RefreshToken.Reveal()) != "unwritten-refresh" {
		t.Fatalf("reopen lost an unwritten rotation: %v", err)
	}
	if string(diskRecord(t, dir, seed).RefreshToken.Reveal()) != "unwritten-refresh" {
		t.Fatal("reopen did not retry the unwritten record")
	}
}

func TestReopenRetainsPermanentFailure(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	g := newState()
	dir := t.TempDir()
	seed := seedOf(t, "old", "old-refresh", testNow)
	s := storeFor(t, dir, g, c)
	_, err := s.Get(context.Background(), seed, "account", "direct")
	var re *RefreshError
	if !errors.As(err, &re) || !re.Permanent {
		t.Fatal("expected a permanent failure")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := storeFor(t, dir, g, c)
	_, err = reopened.Get(context.Background(), seed, "account", "direct")
	if !errors.As(err, &re) || !re.Permanent || calls.Load() != 1 {
		t.Fatal("reopen bypassed permanent failure memory")
	}
}
