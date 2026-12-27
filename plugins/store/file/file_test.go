package file

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type fakeCtx struct {
	contract.Ctx
	cfg      json.RawMessage
	reg      *fakeRegistry
	disposed []func()
}

func (c *fakeCtx) ID() string                  { return ID }
func (c *fakeCtx) Config() json.RawMessage     { return c.cfg }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(f func())          { c.disposed = append(c.disposed, f) }

func (c *fakeCtx) dispose() {
	for _, f := range slices.Backward(c.disposed) {
		f()
	}
	c.disposed = nil
}

type fakeRegistry struct {
	contract.Registry
	store  contract.Store
	undone bool
}

func (r *fakeRegistry) Store(s contract.Store) (contract.Undo, error) {
	r.store = s
	return func() { r.undone = true }, nil
}

func applyConfig(cfg string) (*fakeCtx, error) {
	c := &fakeCtx{cfg: json.RawMessage(cfg), reg: &fakeRegistry{}}
	return c, apply(c)
}

func newStore(t *testing.T, dir string) *store {
	t.Helper()
	cfg, err := json.Marshal(map[string]string{"dir": dir})
	if err != nil {
		t.Fatal(err)
	}
	c, err := applyConfig(string(cfg))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	t.Cleanup(c.dispose)
	return c.reg.store.(*store)
}

var (
	plus8  = time.FixedZone("UTC+8", 8*3600)
	minus5 = time.FixedZone("UTC-5", -5*3600)
	india  = time.FixedZone("UTC+5:30", 5*3600+30*60)
)

func sampleState() contract.State {
	t1 := time.Date(2026, 10, 28, 9, 30, 15, 123456789, plus8)
	t2 := time.Date(2026, 10, 28, 4, 0, 0, 500000000, minus5)
	t3 := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	t4 := time.Date(2026, 10, 29, 5, 30, 0, 0, india)
	return contract.State{
		Cooldowns: []contract.CooldownRecord{
			{AccountID: "acc-1", Until: t1, RateLimit: true, RateCount: 3},
			{
				AccountID: "acc-2", UntilCredentialChange: true,
				CredentialVersion: "version-a",
			},
			{
				AccountID: "acc-3", Until: t2, AuthFailure: true,
				CredentialVersion: "version-b",
			},
			{AccountID: "acc-1", Model: "model-a", UpstreamModel: "upstream/model-a-2", Until: t3},
		},
		Quotas: []contract.QuotaRecord{
			{
				AccountID: "acc-1", ObservedAt: t1,
				Windows: []contract.QuotaWindow{
					{Name: "5h", Used: 42.5, Resets: t4, Span: 5 * time.Hour},
					{Name: "7d", Used: 120, Resets: t3, Span: 7 * 24 * time.Hour},
				},
			},
			{AccountID: "acc-2", ObservedAt: t2, Windows: []contract.QuotaWindow{{Name: "day"}}},
		},
		Affinities: []contract.AffinityRecord{
			{Session: "sess-1", AccountID: "acc-1", Model: "model-a", Turn: 4, CacheRead: 1200, CacheWrite: 300, At: t1},
			{Session: "sess-2", AccountID: "acc-2", Model: "model-b", Turn: 1, At: t3},
		},
	}
}

func sameState(t *testing.T, got, want contract.State) {
	t.Helper()
	if len(got.Cooldowns) != len(want.Cooldowns) || len(got.Quotas) != len(want.Quotas) || len(got.Affinities) != len(want.Affinities) {
		t.Fatalf("lengths: got %d/%d/%d cooldowns/quotas/affinities, want %d/%d/%d",
			len(got.Cooldowns), len(got.Quotas), len(got.Affinities),
			len(want.Cooldowns), len(want.Quotas), len(want.Affinities))
	}
	for i := range want.Cooldowns {
		g, w := got.Cooldowns[i], want.Cooldowns[i]
		if !g.Until.Equal(w.Until) {
			t.Errorf("cooldown %d: Until %v, want %v", i, g.Until, w.Until)
		}
		g.Until, w.Until = time.Time{}, time.Time{}
		if g != w {
			t.Errorf("cooldown %d: got %+v, want %+v", i, g, w)
		}
	}
	for i := range want.Quotas {
		g, w := got.Quotas[i], want.Quotas[i]
		if g.AccountID != w.AccountID || !g.ObservedAt.Equal(w.ObservedAt) || len(g.Windows) != len(w.Windows) {
			t.Errorf("quota %d: got %+v, want %+v", i, g, w)
			continue
		}
		for j := range w.Windows {
			gw, ww := g.Windows[j], w.Windows[j]
			if !gw.Resets.Equal(ww.Resets) {
				t.Errorf("quota %d window %d: Resets %v, want %v", i, j, gw.Resets, ww.Resets)
			}
			gw.Resets, ww.Resets = time.Time{}, time.Time{}
			if gw != ww {
				t.Errorf("quota %d window %d: got %+v, want %+v", i, j, gw, ww)
			}
		}
	}
	for i := range want.Affinities {
		g, w := got.Affinities[i], want.Affinities[i]
		if !g.At.Equal(w.At) {
			t.Errorf("affinity %d: At %v, want %v", i, g.At, w.At)
		}
		g.At, w.At = time.Time{}, time.Time{}
		if g != w {
			t.Errorf("affinity %d: got %+v, want %+v", i, g, w)
		}
	}
}

type recorder struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recs = append(r.recs, rec.Clone())
	return nil
}
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

func captureLog(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	prev, w, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(r))
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(w)
		log.SetFlags(flags)
	})
	return r
}

func (r *recorder) warnings() []map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]string
	for _, rec := range r.recs {
		if rec.Level != slog.LevelWarn {
			continue
		}
		m := map[string]string{"msg": rec.Message}
		rec.Attrs(func(a slog.Attr) bool {
			m[a.Key] = a.Value.String()
			return true
		})
		out = append(out, m)
	}
	return out
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := newStore(t, dir)
	if err := s.Save(t.Context(), sampleState()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Load(t.Context())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sameState(t, got, sampleState())

	want := readFile(t, "testdata/state.json")
	path := filepath.Join(dir, "state.json")
	if file := readFile(t, path); !bytes.Equal(file, want) {
		t.Errorf("state.json is\n%s\nwant\n%s", file, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
}

func TestSaveWritesEmptyListsAsArrays(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		st   contract.State
		want string
	}{
		"empty state": {
			contract.State{},
			`{"version":2,"cooldowns":[],"quotas":[],"affinities":[]}`,
		},
		"quota without windows": {
			contract.State{Quotas: []contract.QuotaRecord{{AccountID: "a"}}},
			`{"version":2,"cooldowns":[],"quotas":[{"account_id":"a","windows":[],"observed_at":"0001-01-01T00:00:00Z"}],"affinities":[]}`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			s := newStore(t, dir)
			if err := s.Save(t.Context(), c.st); err != nil {
				t.Fatalf("Save: %v", err)
			}
			if got := string(readFile(t, filepath.Join(dir, "state.json"))); got != c.want {
				t.Errorf("file is\n%s\nwant\n%s", got, c.want)
			}
			if _, err := s.Load(t.Context()); err != nil {
				t.Errorf("Load of what Save wrote: %v", err)
			}
		})
	}
}

func TestLoadNoFile(t *testing.T) {
	cases := map[string]bool{"with a backup": true, "without a backup": false}
	for name, hasBak := range cases {
		t.Run(name, func(t *testing.T) {
			s := newStore(t, t.TempDir())
			if hasBak {
				writeFile(t, filekit.Bak(s.path), readFile(t, "testdata/state.json"))
			}
			rec := captureLog(t)
			st, err := s.Load(t.Context())
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if len(st.Cooldowns)+len(st.Quotas)+len(st.Affinities) != 0 {
				t.Errorf("state %+v, want empty", st)
			}
			w := rec.warnings()
			if !hasBak {
				if len(w) != 0 {
					t.Errorf("warnings %v, want none", w)
				}
				return
			}
			if len(w) != 1 {
				t.Fatalf("warnings %v, want one", w)
			}
			if w[0]["path"] != s.path || w[0]["backup"] != s.path+".bak" || !strings.Contains(w[0]["msg"], "first start") {
				t.Errorf("warning %v", w[0])
			}
		})
	}
}

func TestLoadUnreadableFileIsAnError(t *testing.T) {
	t.Parallel()
	s := newStore(t, t.TempDir())
	if err := os.Mkdir(s.path, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load(t.Context())
	if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), s.path) {
		t.Errorf("Load gave %+v, %v; want an error that names %s", st, err, s.path)
	}
}

func TestLoadReadsBackupOfZeroedFile(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir)
	writeFile(t, s.path, make([]byte, 64))
	writeFile(t, filekit.Bak(s.path), readFile(t, "testdata/state.json"))
	rec := captureLog(t)
	st, err := s.Load(t.Context())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sameState(t, st, sampleState())
	w := rec.warnings()
	if len(w) != 1 {
		t.Fatalf("warnings %v, want one", w)
	}
	if w[0]["path"] != s.path || w[0]["backup"] != s.path+".bak" || w[0]["why"] != "64 bytes, every one zero" {
		t.Errorf("warning %v", w[0])
	}
}

func TestLoadBothBad(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir)
	writeFile(t, s.path, make([]byte, 64))
	writeFile(t, filekit.Bak(s.path), []byte(`{"version":3}`))
	_, err := s.Load(t.Context())
	var ue *filekit.UnreadableError
	if !errors.As(err, &ue) || !errors.Is(err, filekit.ErrUnreadable) {
		t.Fatalf("error %v, want an *UnreadableError", err)
	}
	if ue.Path != s.path || !strings.Contains(err.Error(), s.path) {
		t.Errorf("error %q does not name %s", err, s.path)
	}
}

func TestLoadRefuses(t *testing.T) {
	t.Parallel()
	const empty = `{"version":2,"cooldowns":[],"quotas":[],"affinities":[]}`
	cases := map[string]struct{ content, want string }{
		"version 1":     {`{"version":1,"cooldowns":[],"quotas":[],"affinities":[]}`, "version 1"},
		"version 3":     {`{"version":3,"cooldowns":[],"quotas":[],"affinities":[]}`, "version 3"},
		"no version":    {`{"cooldowns":[],"quotas":[],"affinities":[]}`, "version 0"},
		"unknown field": {`{"version":2,"cooldowns":[],"quotas":[],"affinities":[],"extra":1}`, `unknown field "extra"`},
		"unknown field in a record": {
			`{"version":2,"cooldowns":[{"account_id":"a","reason":"x"}],"quotas":[],"affinities":[]}`,
			`unknown field "reason"`,
		},
		"model without upstream model": {
			`{"version":2,"cooldowns":[{"account_id":"a","model":"m","upstream_model":"","until":"2026-10-28T12:00:00Z"}],"quotas":[],"affinities":[]}`,
			"must both be set or both be empty",
		},
		"model with missing upstream field": {
			`{"version":2,"cooldowns":[{"account_id":"a","model":"m","until":"2026-10-28T12:00:00Z"}],"quotas":[],"affinities":[]}`,
			"must both be set or both be empty",
		},
		"account with upstream model": {
			`{"version":2,"cooldowns":[{"account_id":"a","model":"","upstream_model":"m","until":"2026-10-28T12:00:00Z"}],"quotas":[],"affinities":[]}`,
			"must both be set or both be empty",
		},
		"object after":  {empty + `{}`, "data after the JSON object"},
		"garbage after": {empty + `]`, "data after the JSON object"},
		"bad time": {
			`{"version":2,"cooldowns":[{"account_id":"a","until":"yesterday"}],"quotas":[],"affinities":[]}`,
			"parsing time",
		},
		"wrong type": {`{"version":2,"cooldowns":[],"quotas":[],"affinities":{}}`, "affinities"},
		"empty file": {``, "it is empty"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStore(t, t.TempDir())
			writeFile(t, s.path, []byte(c.content))
			_, err := s.Load(t.Context())
			if !errors.Is(err, filekit.ErrUnreadable) {
				t.Fatalf("error %v, want an unreadable file", err)
			}
			for _, part := range []string{s.path, c.want} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q lacks %q", err, part)
				}
			}
		})
	}
}

func TestLoadRefusesTheOldVersionWithoutOverwritingIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := newStore(t, dir)
	old := []byte(`{"version":1,"cooldowns":[{"account_id":"a","model":"m","until":"2026-10-28T12:00:00Z","until_credential_change":false,"credential_version":"","rate_limit":false,"rate_count":0,"auth_failure":false}],"quotas":[],"affinities":[]}`)
	path := filepath.Join(dir, "state.json")
	writeFile(t, path, old)
	if _, err := s.Load(t.Context()); err == nil || !strings.Contains(err.Error(), "version 1") {
		t.Fatalf("Load = %v, want an explicit version 1 error", err)
	}
	if got := readFile(t, path); !bytes.Equal(got, old) {
		t.Errorf("the old file changed:\n%s\nwant\n%s", got, old)
	}
}

func TestOldVersionStopsLoadAndSaveEvenWithGoodBackup(t *testing.T) {
	t.Parallel()
	oldFiles := map[string]string{
		"valid":         `{"version":1,"cooldowns":[],"quotas":[],"affinities":[]}`,
		"unknown field": `{"version":1,"cooldowns":[],"quotas":[],"affinities":[],"extra":1}`,
	}
	const current = `{"version":2,"cooldowns":[],"quotas":[],"affinities":[]}`
	for name, old := range oldFiles {
		for _, backup := range []string{"", current} {
			for _, operation := range []string{"Load", "Save"} {
				t.Run(fmt.Sprintf("%s/%s/backup=%t", operation, name, backup != ""), func(t *testing.T) {
					s := newStore(t, t.TempDir())
					writeFile(t, s.path, []byte(old))
					if backup != "" {
						writeFile(t, filekit.Bak(s.path), []byte(backup))
					}
					var err error
					if operation == "Load" {
						_, err = s.Load(t.Context())
					} else {
						err = s.Save(t.Context(), sampleState())
					}
					if err == nil || !strings.Contains(err.Error(), "version 1") {
						t.Errorf("%s = %v, want an explicit version 1 error", operation, err)
					}
					if got := string(readFile(t, s.path)); got != old {
						t.Errorf("%s replaced the old state: %s", operation, got)
					}
					if backup != "" {
						if got := string(readFile(t, filekit.Bak(s.path))); got != backup {
							t.Errorf("%s changed the backup: %s", operation, got)
						}
					} else if _, err := os.Stat(filekit.Bak(s.path)); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("%s created a backup: %v", operation, err)
					}
					if copies, err := filepath.Glob(s.path + ".bad-*"); err != nil || len(copies) != 0 {
						t.Errorf("%s treated an old version as corruption: copies=%v, err=%v", operation, copies, err)
					}
				})
			}
		}
	}
}

func TestEncodeAndSaveRejectInvalidCooldownIdentity(t *testing.T) {
	for _, c := range []contract.CooldownRecord{
		{AccountID: "a", Model: "m"},
		{AccountID: "a", UpstreamModel: "up"},
	} {
		t.Run(fmt.Sprintf("model=%s/upstream=%s", c.Model, c.UpstreamModel), func(t *testing.T) {
			st := contract.State{Cooldowns: []contract.CooldownRecord{c}}
			if _, err := encode(st); err == nil {
				t.Error("encode accepted an invalid cooldown identity")
			}
			s := newStore(t, t.TempDir())
			if err := s.Save(t.Context(), sampleState()); err != nil {
				t.Fatal(err)
			}
			before := readFile(t, s.path)
			if err := s.Save(t.Context(), st); err == nil {
				t.Error("Save accepted an invalid cooldown identity")
			}
			if !bytes.Equal(readFile(t, s.path), before) {
				t.Error("invalid Save changed the existing state")
			}
			if _, err := os.Stat(filekit.Bak(s.path)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("invalid Save touched the backup: %v", err)
			}
		})
	}
}

func TestDecodeRejectsInvalidCooldownIdentity(t *testing.T) {
	t.Parallel()
	for _, record := range []string{
		`{"account_id":"a","model":"m"}`,
		`{"account_id":"a","model":"m","upstream_model":""}`,
		`{"account_id":"a","model":"","upstream_model":"up"}`,
	} {
		t.Run(record, func(t *testing.T) {
			b := []byte(`{"version":2,"cooldowns":[{"account_id":"b"},` + record + `],"quotas":[],"affinities":[]}`)
			got, err := decode(b)
			if err == nil || !strings.Contains(err.Error(), "must both be set or both be empty") {
				t.Errorf("decode = %v, want invalid cooldown identity", err)
			}
			sameState(t, got, contract.State{})
		})
	}
}

func TestSaveKeepsLastGenerationAsBackup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := newStore(t, dir)
	if err := s.Save(t.Context(), sampleState()); err != nil {
		t.Fatal(err)
	}
	first := readFile(t, s.path)
	second := contract.State{Affinities: []contract.AffinityRecord{{Session: "s", AccountID: "a"}}}
	if err := s.Save(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if bak := readFile(t, filekit.Bak(s.path)); !bytes.Equal(bak, first) {
		t.Errorf(".bak is\n%s\nwant the first write\n%s", bak, first)
	}
	if bytes.Equal(readFile(t, s.path), first) {
		t.Error("state.json is still the first write")
	}
	got, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sameState(t, got, contract.State{
		Affinities: []contract.AffinityRecord{{Session: "s", AccountID: "a"}},
	})
}

func TestSaveSetsInvalidFileAside(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir)
	if err := s.Save(t.Context(), sampleState()); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(t.Context(), contract.State{}); err != nil {
		t.Fatal(err)
	}
	good := readFile(t, filekit.Bak(s.path))
	bad := []byte(`{"version":2,"cooldowns":[],"quotas":[],"affinities":[],"extra":1}`)
	writeFile(t, s.path, bad)
	rec := captureLog(t)

	third := contract.State{Affinities: []contract.AffinityRecord{{Session: "s3", AccountID: "a"}}}
	if err := s.Save(t.Context(), third); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if bak := readFile(t, filekit.Bak(s.path)); !bytes.Equal(bak, good) {
		t.Errorf(".bak is\n%s\nwant it untouched\n%s", bak, good)
	}
	copies, err := filepath.Glob(s.path + ".bad-*")
	if err != nil || len(copies) != 1 {
		t.Fatalf("copies %v (err %v), want one .bad-<time>", copies, err)
	}
	if kept := readFile(t, copies[0]); !bytes.Equal(kept, bad) {
		t.Errorf("%s holds\n%s\nwant the invalid file", copies[0], kept)
	}
	w := rec.warnings()
	if len(w) != 1 {
		t.Fatalf("warnings %v, want one", w)
	}
	if w[0]["path"] != s.path || w[0]["copy"] != copies[0] || !strings.Contains(w[0]["why"], `unknown field "extra"`) {
		t.Errorf("warning %v", w[0])
	}
	got, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sameState(t, got, third)
}

func TestSaveStopsWhenTheBackupCannotBeKept(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := newStore(t, dir)
	if err := s.Save(t.Context(), sampleState()); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, s.path)
	bak := filekit.Bak(s.path)
	if err := os.Mkdir(bak, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bak, "inside"), []byte("x"))

	err := s.Save(t.Context(), contract.State{})
	if err == nil || !strings.Contains(err.Error(), bak) {
		t.Fatalf("Save error %v, want one that names %s", err, bak)
	}
	if after := readFile(t, s.path); !bytes.Equal(after, before) {
		t.Errorf("state.json is now\n%s\nwant it untouched\n%s", after, before)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"state.json", "state.json.bak", "state.json.lock"}; !slices.Equal(names, want) {
		t.Errorf("directory holds %v, want %v only", names, want)
	}
}

func TestSaveFailsWhenTheDirectoryIsGone(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, dir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	err := s.Save(t.Context(), sampleState())
	if err == nil || !strings.Contains(err.Error(), s.path) {
		t.Errorf("Save error %v, want one that names %s", err, s.path)
	}
}

func TestCancelledContext(t *testing.T) {
	t.Parallel()
	s := newStore(t, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Save(ctx, sampleState()); !errors.Is(err, context.Canceled) {
		t.Errorf("Save error %v, want context.Canceled", err)
	}
	if _, err := os.Stat(s.path); err == nil {
		t.Error("Save wrote a file under a cancelled context")
	}
	if _, err := s.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Load error %v, want context.Canceled", err)
	}
}

func TestApplyRefusesBadConfig(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	a := filepath.Join(tmp, "a-file")
	writeFile(t, a, []byte("x"))
	quote := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	missing := filepath.Join(tmp, "missing")
	cases := map[string]struct {
		cfg   string
		wants []string
	}{
		"no configuration": {``, []string{"no configuration; it must give dir"}},
		"null":             {`null`, []string{"dir is not set"}},
		"no dir":           {`{}`, []string{"dir is not set"}},
		"empty dir":        {`{"dir":""}`, []string{"dir is not set"}},
		"missing": {
			`{"dir":` + quote(missing) + `}`,
			[]string{fmt.Sprintf("dir %q: ", missing), "no such file or directory"},
		},
		"a file": {
			`{"dir":` + quote(a) + `}`,
			[]string{fmt.Sprintf("dir %q: ", a), "is not a directory"},
		},
		"~user": {
			`{"dir":"~someone/state"}`,
			[]string{`dir "~someone/state": `, "is not supported"},
		},
		"dir of a number": {`{"dir":1}`, []string{"cannot unmarshal number"}},
		"unknown field":   {`{"dir":` + quote(tmp) + `,"extra":1}`, []string{`unknown field "extra"`}},
		"data after":      {`{"dir":` + quote(tmp) + `} {}`, []string{"data after its JSON object"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, err := applyConfig(c.cfg)
			if err == nil {
				t.Fatal("Apply succeeded")
			}
			if !strings.HasPrefix(err.Error(), ID+": ") {
				t.Errorf("error %q does not start with %q", err, ID+": ")
			}
			for _, want := range c.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if ctx.reg.store != nil {
				t.Error("a store was registered")
			}
		})
	}
}

func TestApplyRegistersStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg, err := json.Marshal(map[string]string{"dir": dir})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := applyConfig(string(cfg))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	s, ok := ctx.reg.store.(*store)
	if want := filepath.Join(realPath(t, dir), "state.json"); !ok || s.path != want {
		t.Errorf("registered %#v, want a store on %s", ctx.reg.store, want)
	}

	if len(ctx.disposed) != 2 {
		t.Fatalf("%d cleanups registered, want 2", len(ctx.disposed))
	}
	ctx.dispose()
	if !ctx.reg.undone {
		t.Error("the registered cleanup does not undo the store")
	}
}

func TestApplyDirUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, err := applyConfig(`{"dir":"~/x"}`)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	t.Cleanup(ctx.dispose)
	s, ok := ctx.reg.store.(*store)
	if want := filepath.Join(realPath(t, home), "x", "state.json"); !ok || s.path != want {
		t.Errorf("registered %#v, want a store on %s", ctx.reg.store, want)
	}
}

func TestBalancesRoundTripAndLegacy(t *testing.T) {
	st := sampleState()
	st.Quotas[0].Balances = []contract.QuotaBalance{{Currency: "USD", Total: "001.2300", Granted: "0", ToppedUp: "1.2300"}, {Currency: "CNY", Total: "-0.01", Granted: "0", ToppedUp: "-0.01"}}
	b, err := encode(st)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decode(b)
	if err != nil || !slices.Equal(got.Quotas[0].Balances, st.Quotas[0].Balances) {
		t.Fatalf("balance round trip: %+v %v", got.Quotas, err)
	}
	old, err := os.ReadFile("testdata/state.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err = decode(old)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range got.Quotas {
		if len(q.Balances) != 0 {
			t.Fatal("legacy file acquired balances")
		}
	}
}
