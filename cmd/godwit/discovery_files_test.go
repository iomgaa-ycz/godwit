package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type countedLogs struct {
	*logBuf
	mu     sync.Mutex
	events map[string]int
}

func newCountedLogs() *countedLogs { return &countedLogs{logBuf: &logBuf{}, events: map[string]int{}} }

func (c *countedLogs) count(event string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events[event]++
}

func (c *countedLogs) total(event string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.events[event]
}

func discoveryAccount(id string, models ...string) account.Account {
	return account.Account{
		ID: id, Adapter: "up", Models: models,
		Credential: contract.NewCredential([]byte("not-a-real-key")),
		AutoModels: true, AutoModelsSet: true,
	}
}

func changeCredential(t *testing.T, tb *account.Table, id string) {
	t.Helper()
	var next account.Account
	for _, a := range tb.Accounts() {
		if a.ID == id {
			next = a
		}
	}
	next.Credential = contract.NewCredential([]byte("another-not-real-key"))
	plan, err := account.NewPlan([]account.Account{next}, func(string, json.RawMessage) (any, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	tb.Apply(plan)
}

func discoveryTable(t *testing.T, accts ...account.Account) *account.Table {
	t.Helper()
	tb, err := account.New(accts)
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func discoveryIdentity(t *testing.T, tb *account.Table, id string) string {
	t.Helper()
	for _, v := range tb.DiscoveryAccounts() {
		if v.Account.ID == id {
			return v.Identity
		}
	}
	t.Fatalf("no discovery view for account %q", id)
	return ""
}

func openDiscovery(t *testing.T, dataDir string, logs *countedLogs) *discoveryFiles {
	t.Helper()
	return openDiscoveryFiles(dataDir, logs.logger(), logs.count)
}

func discoveryDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "discovery")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	return dir
}

func listFileOf(t *testing.T, dir, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, id+".json")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDiscoveryFilesAbsentDirectoryStaysAbsent(t *testing.T) {
	dataDir := t.TempDir()
	logs := newCountedLogs()
	f := openDiscovery(t, dataDir, logs)
	if f.enabled() {
		t.Fatal("an absent discovery directory must not be used")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "discovery")); !os.IsNotExist(err) {
		t.Fatalf("Godwit created the discovery directory: %v", err)
	}
	if logs.find(func(l string) bool {
		return strings.Contains(l, "does not exist") && strings.Contains(l, "discovered again after a restart")
	}) == "" {
		t.Fatalf("no record that the lists stay in memory\nlog: %s", logs)
	}
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	tb.SetListSink(f.sink())
	if _, err := tb.SetGoodList("a1", discoveryIdentity(t, tb, "a1"), []string{"x"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	f.load(tb, func(string) bool { return true })
	if _, err := os.Stat(filepath.Join(dataDir, "discovery")); !os.IsNotExist(err) {
		t.Fatalf("Godwit created the discovery directory: %v", err)
	}
}

func TestDiscoveryFilesCanonicalizesTheDirectory(t *testing.T) {
	realDir := discoveryDir(t)
	link := filepath.Join(t.TempDir(), "discovery")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	f := openDiscovery(t, filepath.Dir(link), newCountedLogs())
	if !f.enabled() {
		t.Fatal("a discovery directory reached through a link must be used")
	}
	resolved, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	if f.dir != resolved {
		t.Fatalf("directory %q, want the canonical %q", f.dir, resolved)
	}
}

func TestDiscoveryFilesWarnsAndKeepsMemoryWhenCanonicalizationFails(t *testing.T) {
	dataDir := t.TempDir()
	link := filepath.Join(dataDir, "discovery")
	if err := os.Symlink(filepath.Join(dataDir, "missing-target"), link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	logs := newCountedLogs()
	f := openDiscovery(t, dataDir, logs)
	if f.enabled() {
		t.Fatal("a dangling discovery symlink must not be enabled")
	}
	if logs.total("model_discovery_file_failed") != 1 {
		t.Fatalf("file failures %d, want 1", logs.total("model_discovery_file_failed"))
	}
	if logs.find(func(l string) bool {
		return strings.Contains(l, "WARN") && strings.Contains(l, "cannot be canonicalized")
	}) == "" {
		t.Fatalf("expected a warn log for canonicalization failure\nlog: %s", logs)
	}
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	tb.SetListSink(f.sink())
	if _, err := tb.SetGoodList("a1", discoveryIdentity(t, tb, "a1"), []string{"x"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if got := tb.ServedAccounts()[0].Auto; strings.Join(got, "|") != "x" {
		t.Fatalf("served %q, want in-memory discovery to keep working", got)
	}
}

func TestDiscoveryFilesWritesTheListAtomically(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	if !f.enabled() {
		t.Fatal("the discovery directory was not used")
	}
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	tb.SetListSink(f.sink())
	at := time.Date(2026, 12, 8, 10, 30, 0, 0, time.UTC)
	if _, err := tb.SetGoodList("a1", discoveryIdentity(t, tb, "a1"), []string{"second", "first"}, at, nil); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(filepath.Join(dir, "a1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", info.Mode().Perm())
	}
	var got listFile
	if err := json.Unmarshal([]byte(listFileOf(t, dir, "a1")), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.Account != "a1" || got.Identity != discoveryIdentity(t, tb, "a1") ||
		got.FetchedAt != "2026-12-08T10:30:00Z" || strings.Join(got.Models, "|") != "second|first" {
		t.Fatalf("file %+v, want the validated list in upstream order", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "a1.json" {
		t.Fatalf("directory holds %d entries, want only the list file and no backup or temp file", len(entries))
	}
	if logs.total("model_discovery_file_failed") != 0 {
		t.Fatal("a successful write must not be counted as a failure")
	}
}

func TestDiscoveryFilesDeletesTheFileWhenTheListIsInvalidated(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	tb.SetListSink(f.sink())
	if _, err := tb.SetGoodList("a1", discoveryIdentity(t, tb, "a1"), []string{"x"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	changeCredential(t, tb, "a1")
	if _, err := os.Stat(filepath.Join(dir, "a1.json")); !os.IsNotExist(err) {
		t.Fatalf("an invalidated list must delete its file: %v", err)
	}
}

func TestDiscoveryFilesRefusesUnusableFilesWithoutDeletingThem(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	id := discoveryIdentity(t, tb, "a1")
	good := `{"version":1,"account":"a1","identity":"` + id + `","fetched_at":"2026-12-08T10:30:00Z","models":["x"]}`
	for name, body := range map[string]string{
		"unknown field":  strings.Replace(good, `"models"`, `"extra":1,"models"`, 1),
		"trailing data":  good + " {}",
		"wrong version":  strings.Replace(good, `"version":1`, `"version":2`, 1),
		"other account":  strings.Replace(good, `"account":"a1"`, `"account":"a2"`, 1),
		"other identity": strings.Replace(good, id, "0000", 1),
		"no models":      strings.Replace(good, `["x"]`, `[]`, 1),
		"invalid name":   strings.Replace(good, `["x"]`, `[" x"]`, 1),
		"too many":       strings.Replace(good, `["x"]`, "["+strings.TrimSuffix(strings.Repeat(`"x",`, account.MaxListedNames+1), ",")+"]", 1),
		"bad time":       strings.Replace(good, `"2026-12-08T10:30:00Z"`, `"yesterday"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "a1.json"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			f.load(tb, func(string) bool { return true })
			if got := tb.ServedAccounts()[0].Auto; len(got) != 0 {
				t.Fatalf("loaded %q from an unusable file", got)
			}
			if _, err := os.Stat(filepath.Join(dir, "a1.json")); err != nil {
				t.Fatalf("an unusable file must not be deleted: %v", err)
			}
			if logs.total("model_discovery_invalid") == 0 {
				t.Fatal("an unusable file must be counted")
			}
		})
	}
	t.Run("adapter that cannot list", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "a1.json"), []byte(good), 0o600); err != nil {
			t.Fatal(err)
		}
		f.load(tb, func(string) bool { return false })
		if got := tb.ServedAccounts()[0].Auto; len(got) != 0 {
			t.Fatalf("loaded %q for an adapter that cannot list", got)
		}
	})
	t.Run("a usable file", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "a1.json"), []byte(good), 0o600); err != nil {
			t.Fatal(err)
		}
		f.load(tb, func(string) bool { return true })
		if got := tb.ServedAccounts()[0].Auto; strings.Join(got, "|") != "x" {
			t.Fatalf("loaded %q, want x", got)
		}
	})
}

func TestDiscoveryFilesStartupCleanupOnlyRemovesOrphanListFiles(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	id := ""
	tb := discoveryTable(t, discoveryAccount("a1", "m"), account.Account{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true})
	id = discoveryIdentity(t, tb, "a1")
	write(t, filepath.Join(dir, "a1.json"), `{"version":1,"account":"a1","identity":"`+id+`","fetched_at":"2026-12-08T10:30:00Z","models":["x"]}`)
	for name, body := range map[string]string{
		"gone.json":       `{"version":1,"account":"gone","identity":"x","fetched_at":"2026-12-08T10:30:00Z","models":["x"]}`,
		"t1.json":         `{"version":1,"account":"t1","identity":"x","fetched_at":"2026-12-08T10:30:00Z","models":["x"]}`,
		".a1.json.tmp":    "partial",
		"notes.txt":       "keep me",
		"bad name.json":   `{"version":1}`,
		"a1.json.backup":  "keep me too",
		"nested.json.bak": "keep me as well",
	} {
		write(t, filepath.Join(dir, name), body)
	}
	f.load(tb, func(string) bool { return true })

	for _, gone := range []string{"gone.json", "t1.json"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s must be deleted: %v", gone, err)
		}
	}
	for _, kept := range []string{"a1.json", ".a1.json.tmp", "notes.txt", "bad name.json", "a1.json.backup", "nested.json.bak"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("%s must be kept: %v", kept, err)
		}
	}
}

func TestDiscoveryFilesKeepsEveryFileWhenTheAccountTableIsEmpty(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	write(t, filepath.Join(dir, "gone.json"), `{"version":1}`)
	f.load(discoveryTable(t), func(string) bool { return true })
	if _, err := os.Stat(filepath.Join(dir, "gone.json")); err != nil {
		t.Fatalf("an empty account table must not clean up: %v", err)
	}
}

func TestDiscoveryFilesCountsWriteAndDeleteFailures(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	tb.SetListSink(f.sink())
	id := discoveryIdentity(t, tb, "a1")
	if err := os.Mkdir(filepath.Join(dir, "a1.json"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a1.json", "occupied"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tb.SetGoodList("a1", id, []string{"x"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if logs.total("model_discovery_file_failed") != 1 {
		t.Fatalf("write failures %d, want 1", logs.total("model_discovery_file_failed"))
	}
	if got := tb.ServedAccounts()[0].Auto; strings.Join(got, "|") != "x" {
		t.Fatalf("served %q, want the list to work in memory although the file failed", got)
	}
	changeCredential(t, tb, "a1")
	if logs.total("model_discovery_file_failed") != 2 {
		t.Fatalf("file failures %d, want the delete failure counted too", logs.total("model_discovery_file_failed"))
	}
}

func TestDiscoveryFilesSerializesWritesPerAccount(t *testing.T) {
	dir := discoveryDir(t)
	logs := newCountedLogs()
	f := openDiscovery(t, filepath.Dir(dir), logs)
	tb := discoveryTable(t, discoveryAccount("a1", "m"))
	id := discoveryIdentity(t, tb, "a1")
	sink := f.sink()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sink("a1", id, []string{strings.Repeat("x", i+1)}, time.Now())
		}(i)
	}
	wg.Wait()
	var got listFile
	if err := json.Unmarshal([]byte(listFileOf(t, dir, "a1")), &got); err != nil {
		t.Fatalf("a concurrent write left a broken file: %v", err)
	}
	if len(got.Models) != 1 || got.Account != "a1" || got.Version != 1 {
		t.Fatalf("file %+v, want one complete list", got)
	}
}
