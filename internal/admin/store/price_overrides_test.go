package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const versionThree = `{"version":3,"seq":7,"users":[{"id":"usr_root","username":"root","role":"admin","status":"active"}],"tokens":[],"budget_resets":{"config-rule":"2026-12-28T10:00:00Z"}}`

func priceOf(account, model string, input int64) pricingapi.Override {
	return pricingapi.Override{Account: account, UpstreamModel: model, Currency: "CNY", Price: &pricingapi.Price{
		Rates: pricingapi.Rates{Input: input, Output: 8, CacheRead: 1, CacheWrite: 2, CacheWrite1h: 2},
		Tiers: []pricingapi.Tier{{Above: 200000, Rates: pricingapi.Rates{Input: 2 * input, Output: 16}}},
	}}
}

func stateFiles(t *testing.T, dir string) (snapshot, audit string) {
	t.Helper()
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(raw)
	}
	return read(snapshotFile), read(auditLogFile)
}

func openVersionThree(t *testing.T) (s *Store, dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, snapshotFile), []byte(versionThree), 0o600); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	must[Project](t)(s.CreateProject("p", ProjectSettings{}, nil, byRoot, testNow))
	return s, dir
}

func TestPriceOverridesSurviveReplayAndSnapshotAndAreAudited(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _, _ := openTeam(t, dir)
	empty := s.PriceOverrides()
	first := must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("glm-3", "Qwen/Qwen4-35B", 5), nil, byRoot, testNow))
	rate := must[pricingapi.Override](t)(s.SetPriceOverride(pricingapi.Override{Account: "glm-3", PriceRate: "0.8"}, nil, byRoot, testNow))
	later := testNow.Add(time.Hour)
	second := must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("glm-3", "qwen/qwen4-35b", 6), &first.Revision, byRoot, later))
	if len(empty.All()) != 0 || first.Revision != 3 || rate.Revision != 4 || second.Revision != 5 || !second.UpdatedAt.Equal(later) {
		t.Fatalf("set %+v, %+v, %+v after %+v", first, rate, second, empty)
	}
	gone := must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", "m", 1), nil, byRoot, later))
	if err := s.DeletePriceOverride("", "M", &gone.Revision, byRoot, later); err != nil {
		t.Fatal(err)
	}
	want := []pricingapi.Override{rate, second}
	state := s.PriceOverrides()
	must[Project](t)(s.CreateProject("other", ProjectSettings{}, nil, byRoot, later))
	if s.PriceOverrides() != state || !reflect.DeepEqual(state.All(), want) {
		t.Fatalf("published %+v, want %+v", state.All(), want)
	}
	var ops []string
	for _, ev := range auditLines(t, dir) {
		op := ev["op"].(string)
		if !strings.Contains(op, "price") {
			continue
		}
		next, _ := ev["price_override"].(map[string]any)
		before, _ := ev["price_override_before"].(map[string]any)
		ops = append(ops, fmt.Sprint(op, " ", next["upstream_model"], " ", before["upstream_model"], " ", before["revision"]))
		if ev["at"] == nil || ev["actor"].(map[string]any)["user_id"] != "usr_root" {
			t.Fatalf("incomplete audit record %v", ev)
		}
	}
	if got := strings.Join(ops, "; "); got != "set_price_override Qwen/Qwen4-35B <nil> <nil>; set_price_override <nil> <nil> <nil>; set_price_override qwen/qwen4-35b Qwen/Qwen4-35B 3; set_price_override m <nil> <nil>; delete_price_override <nil> m 6" {
		t.Fatalf("audited %s", got)
	}
	s.sinceSnapshot = 1
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{auditLogFile, snapshotFile} {
		alone := t.TempDir()
		raw := must[[]byte](t)(os.ReadFile(filepath.Join(dir, name))) //nolint:gosec
		if err := os.WriteFile(filepath.Join(alone, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		reopened := must[*Store](t)(Open(alone))
		if got := reopened.PriceOverrides().All(); !reflect.DeepEqual(got, want) {
			t.Fatalf("from %s:\n got %+v\nwant %+v", name, got, want)
		}
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARefusedPriceChangesNeitherFile(t *testing.T) {
	t.Parallel()
	s, dir := openVersionThree(t)
	revoked := errors.New("session revoked")
	recheck := byRoot
	recheck.Recheck = func(User, *TokenMeta) error { return revoked }
	huge := priceOf("", strings.Repeat("m", maxAuditLineBytes), 1)
	set := func(o pricingapi.Override, expected *uint64, actor AuditActor) error {
		_, err := s.SetPriceOverride(o, expected, actor, testNow)
		return err
	}
	for name, tc := range map[string]struct {
		write func() error
		want  error
	}{
		"set, revision of a missing price": {func() error { return set(priceOf("a", "m", 1), ptr(uint64(7)), byRoot) }, ErrRevisionConflict},
		"set, session revoked":             {func() error { return set(priceOf("a", "m", 1), nil, recheck) }, revoked},
		"set, event too large":             {func() error { return set(huge, nil, byRoot) }, ErrAuditEventTooLarge},
		"delete, no such price":            {func() error { return s.DeletePriceOverride("a", "m", nil, byRoot, testNow) }, ErrPriceOverrideNotFound},
		"set, store degraded": {func() error {
			s.writeBlocked = true
			defer func() { s.writeBlocked = false }()
			return set(priceOf("a", "m", 1), nil, byRoot)
		}, ErrAuditLogDegraded},
	} {
		snapshot, audit := stateFiles(t, dir)
		prices, seq := s.PriceOverrides(), s.seq
		err := tc.write()
		if nextSnapshot, nextAudit := stateFiles(t, dir); !errors.Is(err, tc.want) || nextSnapshot != snapshot || nextAudit != audit || s.PriceOverrides() != prices || s.seq != seq {
			t.Errorf("%s: %v, want %v; snapshot changed %v, audit log changed %v", name, err, tc.want, nextSnapshot != snapshot, nextAudit != audit)
		}
	}
	kept := must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("a", "m", 1), nil, byRoot, testNow))
	snapshot, audit := stateFiles(t, dir)
	for name, err := range map[string]error{
		"set, seen as missing":    set(priceOf("a", "M", 2), nil, byRoot),
		"set, older revision":     set(priceOf("a", "m", 2), ptr(kept.Revision-1), byRoot),
		"set, newer revision":     set(priceOf("a", "m", 2), ptr(kept.Revision+1), byRoot),
		"delete, seen as missing": s.DeletePriceOverride("a", "m", nil, byRoot, testNow),
		"delete, older revision":  s.DeletePriceOverride("a", "m", ptr(kept.Revision-1), byRoot, testNow),
		"delete, newer revision":  s.DeletePriceOverride("a", "m", ptr(kept.Revision+1), byRoot, testNow),
	} {
		if !errors.Is(err, ErrRevisionConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if nextSnapshot, nextAudit := stateFiles(t, dir); nextSnapshot != snapshot || nextAudit != audit {
		t.Error("a revision conflict changed a file")
	}
	if err := s.DeletePriceOverride("a", "m", &kept.Revision, byRoot, testNow); err != nil {
		t.Fatal(err)
	}
	if err := set(priceOf("a", "m", 3), &kept.Revision, byRoot); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("recreate with deleted revision: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPriceOverridesAreLimited(t *testing.T) {
	t.Parallel()
	s := OpenMemory()
	var last pricingapi.Override
	for i := range MaxPriceOverrides {
		last = must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", fmt.Sprint("m", i), 1), nil, AuditActor{}, testNow))
	}
	if _, err := s.SetPriceOverride(priceOf("", "one-more", 1), nil, AuditActor{}, testNow); !errors.Is(err, ErrTooManyPriceOverrides) {
		t.Fatalf("price %d: %v", MaxPriceOverrides+1, err)
	}
	last = must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", last.UpstreamModel, 2), &last.Revision, AuditActor{}, testNow))
	if err := s.DeletePriceOverride("", last.UpstreamModel, &last.Revision, AuditActor{}, testNow); err != nil {
		t.Fatal(err)
	}
	must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", "one-more", 1), nil, AuditActor{}, testNow))
}

func TestTheSnapshotIsRaisedBeforeTheFirstPrice(t *testing.T) {
	t.Parallel()
	t.Run("raised, then appended", func(t *testing.T) {
		t.Parallel()
		s, dir := openVersionThree(t)
		_, audit := stateFiles(t, dir)
		s.writeFile = func(f *os.File, b []byte) (int, error) {
			if doc := snapshotOnDisk(t, dir); doc.Version != 4 || doc.Seq != 8 || len(doc.Projects) != 1 || len(doc.PriceOverrides) != 0 {
				t.Errorf("snapshot at the append %+v", doc)
			}
			return f.Write(b)
		}
		must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", "m", 1), nil, byRoot, testNow))
		s.writeFile = nil
		snapshot, longer := stateFiles(t, dir)
		must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", "n", 1), nil, byRoot, testNow))
		if again, _ := stateFiles(t, dir); again != snapshot || !strings.HasPrefix(longer, audit) || len(longer) == len(audit) {
			t.Error("the second price wrote a snapshot, or the first rewrote the audit log")
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("not raised", func(t *testing.T) {
		t.Parallel()
		s, dir := openVersionThree(t)
		path := filepath.Join(dir, snapshotFile)
		snapshot, audit := stateFiles(t, dir)
		if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
		prices, seq := s.PriceOverrides(), s.seq
		_, err := s.SetPriceOverride(priceOf("", "m", 1), nil, byRoot, testNow)
		if err := errors.Join(os.Remove(path), os.WriteFile(path, []byte(snapshot), 0o600)); err != nil {
			t.Fatal(err)
		}
		if _, after := stateFiles(t, dir); err == nil || after != audit || s.PriceOverrides() != prices || s.seq != seq {
			t.Fatalf("err %v, audit log changed %v, %+v at %d", err, after != audit, s.PriceOverrides(), s.seq)
		}
		must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("", "m", 1), nil, byRoot, testNow))
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("raised, not appended", func(t *testing.T) {
		t.Parallel()
		s, dir := openVersionThree(t)
		_, audit := stateFiles(t, dir)
		prices, seq := s.PriceOverrides(), s.seq
		s.writeFile = func(f *os.File, b []byte) (int, error) {
			n, _ := f.Write(b[:len(b)/2])
			return n, errors.New("disk full")
		}
		_, err := s.SetPriceOverride(priceOf("", "m", 1), nil, byRoot, testNow)
		s.writeFile = nil
		if _, after := stateFiles(t, dir); err == nil || after != audit || s.PriceOverrides() != prices || s.seq != seq || snapshotOnDisk(t, dir).Version != 4 {
			t.Fatalf("err %v, audit log changed %v, %+v at %d", err, after != audit, s.PriceOverrides(), s.seq)
		}
		budgets, projects := s.StoredBudgets(), s.ListProjects()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = must[*Store](t)(Open(dir))
		if !reflect.DeepEqual(s.StoredBudgets(), budgets) || !reflect.DeepEqual(s.ListProjects(), projects) || len(s.PriceOverrides().All()) != 0 || s.seq != seq {
			t.Fatalf("reopened %+v %+v %+v at %d", s.StoredBudgets(), s.ListProjects(), s.PriceOverrides(), s.seq)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestOtherWritesStillAppendBeforeTheSnapshot(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		write func(*Store) error
		after int
	}{
		"budget": {func(s *Store) error { return s.ResetBudget("config-rule", true, budgetAdmin, testNow) }, 4},
		"user": {func(s *Store) error {
			_, err := s.SetUserOverrides("usr_root", UserOverrides{}, byRoot, testNow)
			return err
		}, 3},
	} {
		s, dir := openVersionThree(t)
		s.writeFile = func(f *os.File, b []byte) (int, error) {
			if doc := snapshotOnDisk(t, dir); doc.Version != 3 {
				t.Errorf("%s: snapshot version %d before the event was on disk", name, doc.Version)
			}
			return f.Write(b)
		}
		if err := tc.write(s); err != nil {
			t.Fatal(err)
		}
		if got := snapshotOnDisk(t, dir).Version; got != tc.after {
			t.Errorf("%s: snapshot version %d afterwards, want %d", name, got, tc.after)
		}
		if raw, _ := stateFiles(t, dir); strings.Contains(raw, `"price_overrides"`) {
			t.Errorf("%s: empty price_overrides appeared in snapshot json", name)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPriceOverridesCloneAndSerializeConcurrentWrites(t *testing.T) {
	t.Parallel()
	s := OpenMemory()
	in := priceOf("a", "m", 5)
	got := must[pricingapi.Override](t)(s.SetPriceOverride(in, nil, AuditActor{}, testNow))
	in.Price.Input = 999
	in.Price.Tiers[0].Input = 999
	got.Price.Input = 888
	got.Price.Tiers[0].Input = 888
	listed := s.PriceOverrides().All()
	listed[0].Price.Input = 777
	listed[0].Price.Tiers[0].Input = 777
	must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("a", "other", 1), nil, AuditActor{}, testNow))
	var again pricingapi.Override
	var found bool
	for _, o := range s.PriceOverrides().All() {
		if o.Account == "a" && o.UpstreamModel == "m" {
			again, found = o, true
			break
		}
	}
	if !found || again.Price.Input != 5 || again.Price.Tiers[0].Input != 10 {
		t.Fatalf("stored price mutated through caller/return alias: found=%v price=%+v", found, again.Price)
	}

	rev := got.Revision
	const workers = 24
	for cycle := range 4 {
		if cycle > 0 {
			reseeded := must[pricingapi.Override](t)(s.SetPriceOverride(priceOf("a", "m", int64(5+cycle)), nil, AuditActor{}, testNow))
			rev = reseeded.Revision
		}
		for round := range 2 {
			var wins, conflicts atomic.Int32
			var nextRev atomic.Uint64
			start := make(chan struct{})
			var ready, wg sync.WaitGroup
			ready.Add(workers)
			wg.Add(workers)
			for i := range workers {
				go func(i int) {
					defer wg.Done()
					ready.Done()
					<-start
					if round == 0 {
						out, err := s.SetPriceOverride(priceOf("a", "m", int64(10+i)), &rev, AuditActor{}, testNow)
						if err == nil {
							wins.Add(1)
							nextRev.Store(out.Revision)
						} else if errors.Is(err, ErrRevisionConflict) {
							conflicts.Add(1)
						} else {
							t.Errorf("set worker %d: %v", i, err)
						}
						return
					}
					err := s.DeletePriceOverride("a", "m", &rev, AuditActor{}, testNow)
					if err == nil {
						wins.Add(1)
					} else if errors.Is(err, ErrPriceOverrideNotFound) || errors.Is(err, ErrRevisionConflict) {
						conflicts.Add(1)
					} else {
						t.Errorf("delete worker %d: %v", i, err)
					}
				}(i)
			}
			ready.Wait()
			close(start)
			wg.Wait()
			if wins.Load() != 1 || conflicts.Load() != workers-1 {
				t.Fatalf("cycle %d round %d: wins=%d conflicts=%d", cycle, round, wins.Load(), conflicts.Load())
			}
			if round == 0 {
				rev = nextRev.Load()
			}
		}
	}
}
