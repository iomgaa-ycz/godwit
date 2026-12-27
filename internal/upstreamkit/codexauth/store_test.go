package codexauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
)

var testNow = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

func jwt(t *testing.T, c any) string {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(b) + ".fake-signature"
}

func seedOf(t *testing.T, access, refresh string, last time.Time) []byte {
	t.Helper()
	r := Record{AccessToken: secret(access), RefreshToken: secret(refresh), IDToken: secret("marked-id-token"), AccountID: "chatgpt-account", LastRefresh: last}
	b, err := r.AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func put(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func diskRecord(t *testing.T, dir string, seed []byte) Record {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, Fingerprint(seed)+".token")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	r, err := decodeRecord(b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := NewClient()
	c.baseURL = server.URL
	c.now = func() time.Time { return testNow }
	t.Cleanup(c.http.CloseIdleConnections)
	return c
}

func storeFor(t *testing.T, dir string, g *state, c *Client) *Store {
	t.Helper()
	s, err := open(dir, g, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestParseSeed(t *testing.T) {
	id := jwt(t, map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "from-jwt", "chatgpt_plan_type": "plus"}})
	for _, tt := range []struct {
		name, body, want string
		invalid          bool
	}{
		{"official optional", `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":"` + id + `","access_token":"a","refresh_token":"r","account_id":"explicit","new_optional":true},"last_refresh":"2026-11-11T12:00:00Z","future":{}}`, "explicit", false},
		{"null id fallback", `{"tokens":{"refresh_token":"r","id_token":"` + id + `","account_id":null}}`, "from-jwt", false},
		{"missing id fallback", `{"tokens":{"refresh_token":"r","id_token":"` + id + `"}}`, "from-jwt", false},
		{"opaque id", `{"tokens":{"refresh_token":"r","id_token":"opaque"}}`, "", false},
		{"not json", "marked-refresh-token", "", true},
		{"missing tokens", `{"auth_mode":"chatgpt"}`, "", true},
		{"missing refresh", `{"tokens":{"access_token":"marked-access-token"}}`, "", true},
		{"api key mode", `{"auth_mode":"apikey","tokens":{"refresh_token":"r"}}`, "", true},
		{"trailing json", `{"tokens":{"refresh_token":"r"}} {}`, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ParseSeed([]byte(tt.body))
			if tt.invalid {
				if !errors.Is(err, ErrSeedInvalid) {
					t.Fatalf("want invalid seed category, got %v", err)
				}
				return
			}
			if err != nil || r.AccountID != tt.want {
				t.Fatalf("account %q, error %v", r.AccountID, err)
			}
			if strings.Contains(fmt.Sprintf("%+v", r), "marked-id-token") {
				t.Fatal("record exposes tokens")
			}
		})
	}
}

func TestTokenDirectory(t *testing.T) {
	g := newState()
	dir := t.TempDir()
	s := storeFor(t, dir, g, NewClient())
	if _, err := open(dir, g, NewClient()); err == nil {
		t.Fatal("second open succeeded")
	}
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := open(link, g, NewClient()); err == nil {
		t.Fatal("alias bypassed exclusive open")
	}
	for _, bad := range []string{"", "~other", filepath.Join(dir, "absent"), filepath.Join(dir, "missing", "child"), "/proc"} {
		if got, err := open(bad, g, NewClient()); err == nil {
			_ = got.Close()
			t.Fatalf("accepted unusable dir %q", bad)
		}
	}
	seed := seedOf(t, "access-1", "refresh-1", testNow)
	key := Fingerprint(seed)
	if len(key) != 64 || key != fmt.Sprintf("%x", sha256ForTest(seed)) {
		t.Fatal("incorrect fingerprint")
	}
	r, _ := ParseSeed(seed)
	g.mu.Lock()
	e := &entry{record: &r, dirty: true}
	g.records[key] = e
	g.persist("account")
	g.mu.Unlock()
	path := filepath.Join(dir, key+".token")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	r.AccessToken = secret("access-2")
	g.mu.Lock()
	e.record = &r
	e.dirty = true
	g.persist("account")
	g.mu.Unlock()
	bak, err := os.ReadFile(filekit.Bak(path))
	if err != nil {
		t.Fatal(err)
	}
	old, err := decodeRecord(bak)
	if err != nil || string(old.AccessToken.Reveal()) != "access-1" {
		t.Fatal("backup is not previous valid record")
	}
	put(t, path, []byte("corrupt marked-access-token"))
	if got, err := s.read(key); err != nil || got == nil || string(got.AccessToken.Reveal()) != "access-1" {
		t.Fatal("did not recover from backup")
	}
	put(t, filekit.Bak(path), []byte("also corrupt"))
	if got, err := s.read(key); err != nil || got != nil {
		t.Fatal("two corrupt records were accepted")
	}
	files, err := filepath.Glob(filepath.Join(dir, ".*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary files remain: %v %v", files, err)
	}
}

func sha256ForTest(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

func TestDirectoryWriteGroupAndSwitch(t *testing.T) {
	g := newState()
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected network refresh")
		w.WriteHeader(http.StatusUnauthorized)
	})
	dir1, dir2 := t.TempDir(), t.TempDir()
	s1 := storeFor(t, dir1, g, c)
	seed := seedOf(t, "before", "refresh", testNow)
	key := Fingerprint(seed)
	r, _ := ParseSeed(seed)
	g.mu.Lock()
	e := &entry{record: &r, dirty: true}
	g.records[key] = e
	g.persist("account")
	g.mu.Unlock()
	s2 := storeFor(t, dir2, g, c)
	if string(diskRecord(t, dir2, seed).AccessToken.Reveal()) != "before" {
		t.Fatal("new directory did not get memory record")
	}
	update := func(access string) {
		g.mu.Lock()
		next := *e.record
		next.AccessToken = secret(access)
		e.record = &next
		e.dirty = true
		g.persist("account")
		g.mu.Unlock()
	}
	update("both")
	for _, d := range []string{dir1, dir2} {
		if string(diskRecord(t, d, seed).AccessToken.Reveal()) != "both" {
			t.Fatal("write group missed update")
		}
	}

	bad := t.TempDir()
	mkdir(t, filepath.Join(bad, key+".token"))
	if got, err := open(bad, g, c); err == nil {
		_ = got.Close()
		t.Fatal("failed copy joined group")
	}
	if g.dirs[bad] != nil || len(g.dirs) != 2 {
		t.Fatal("failed switch changed write group")
	}
	update("old-still-works")
	if string(diskRecord(t, dir1, seed).AccessToken.Reveal()) != "old-still-works" {
		t.Fatal("old directory stopped working")
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	update("remaining")
	if string(diskRecord(t, dir1, seed).AccessToken.Reveal()) != "old-still-works" || string(diskRecord(t, dir2, seed).AccessToken.Reveal()) != "remaining" {
		t.Fatal("closed directory still in group")
	}

	put(t, filepath.Join(dir2, key+".token"), []byte("bad"))
	got, err := s2.Get(context.Background(), seed, "account", "direct")
	if err != nil || string(got.AccessToken.Reveal()) != "remaining" {
		t.Fatal("did not prefer shared process record")
	}
}

func TestGetFromDirectoryBeforeSeed(t *testing.T) {
	calls := atomic.Int32{}
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"access_token":"new"}`)
	})
	dir := t.TempDir()
	seed := []byte("not JSON but has a current disk record")
	r := Record{AccessToken: secret("disk-current"), RefreshToken: secret("disk-refresh"), LastRefresh: testNow}
	b, err := r.AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, Fingerprint(seed)+".token"), b)
	s := storeFor(t, dir, newState(), c)
	got, err := s.Get(context.Background(), seed, "account", "direct")
	if err != nil || string(got.AccessToken.Reveal()) != "disk-current" || calls.Load() != 0 {
		t.Fatal("did not load directory before parsing seed")
	}

	put(t, filepath.Join(dir, Fingerprint(seed)+".token"), []byte("corrupt"))
	if _, err := s.Get(context.Background(), seed, "account", "direct"); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshCrossesDirectoryCopy(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-finish
		_, _ = io.WriteString(w, `{"access_token":"latest","refresh_token":"rotated"}`)
	})
	g := newState()
	d1, d2 := t.TempDir(), t.TempDir()
	s1 := storeFor(t, d1, g, c)
	seed := seedOf(t, "seed-access", "seed-refresh", testNow)
	done := make(chan error, 1)
	go func() { _, err := s1.Get(context.Background(), seed, "account", "direct"); done <- err }()
	<-started
	storeFor(t, d2, g, c)
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{d1, d2} {
		if string(diskRecord(t, d, seed).RefreshToken.Reveal()) != "rotated" {
			t.Fatal("refresh completing after copy missed a directory")
		}
	}
}

func TestCanonicalDirectoryRemainsFixed(t *testing.T) {
	d1, d2, links := t.TempDir(), t.TempDir(), t.TempDir()
	link := filepath.Join(links, "tokens")
	if err := os.Symlink(d1, link); err != nil {
		t.Fatal(err)
	}
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"access_token":"new"}`) })
	s := storeFor(t, link, newState(), c)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(d2, link); err != nil {
		t.Fatal(err)
	}
	seed := seedOf(t, "a", "r", testNow)
	if _, err := s.Get(context.Background(), seed, "account", "direct"); err != nil {
		t.Fatal(err)
	}
	diskRecord(t, d1, seed)
	if _, err := os.Stat(filepath.Join(d2, Fingerprint(seed)+".token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("IO followed repointed symlink")
	}
}

type concurrentBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *concurrentBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.b.Write(p)
	if err != nil {
		return n, fmt.Errorf("capture test log: %w", err)
	}
	return n, nil
}
func (b *concurrentBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func TestActiveDirsTracksOpenAndClosedStores(t *testing.T) {
	g := newState()
	first, second := t.TempDir(), t.TempDir()
	one := storeFor(t, first, g, NewClient())
	two := storeFor(t, second, g, NewClient())
	got := g.activeDirs()
	want := []string{first, second}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
	got[0] = "changed"
	if !slices.Equal(g.activeDirs(), want) {
		t.Fatal("export exposed mutable directory list")
	}
	if err := one.Close(); err != nil {
		t.Fatal(err)
	}
	if got := g.activeDirs(); !slices.Equal(got, []string{second}) {
		t.Fatal(got)
	}
	if err := two.Close(); err != nil {
		t.Fatal(err)
	}
	if len(g.activeDirs()) != 0 {
		t.Fatal("closed store still active")
	}
}
