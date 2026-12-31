package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
)

var (
	budgetCatalog = BudgetCatalog{ConfiguresProject: func(name string) bool { return name == "eval" }, ConfiguresKey: func(id string) bool { return id == "team-a" }}
	budgetAdmin   = BudgetActor{AuditActor: byRoot}
	budgetAlice   = BudgetActor{AuditActor: AuditActor{UserID: "usr_alice", AuthMethod: AuthSession}, MemberOnly: true}
)

func requestsBudget(change func(*budgetsapi.Rule)) budgetsapi.Rule {
	r := budgetsapi.Rule{Metric: budgetsapi.MetricRequests, Cap: 5, Cycle: budgetsapi.CycleDay, Enforce: true}
	if change != nil {
		change(&r)
	}
	return r
}

func onKey(id string) budgetsapi.Rule {
	return requestsBudget(func(r *budgetsapi.Rule) { r.KeyID = id })
}

func auditLines(t *testing.T, dir string) []map[string]any {
	t.Helper()
	raw := must[[]byte](t)(fs.ReadFile(os.DirFS(dir), auditLogFile))
	var out []map[string]any
	for line := range bytes.Lines(raw) {
		var ev map[string]any
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

func snapshotOnDisk(t *testing.T, dir string) (doc snapshotDoc) {
	t.Helper()
	raw := must[[]byte](t)(fs.ReadFile(os.DirFS(dir), snapshotFile))
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestBudgetsSurviveReplayAndSnapshotAndAreAudited(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _, alice := openTeam(t, dir)
	_, key := newKey(t, s, alice, "", KeyAccess{})
	_, child := newKey(t, s, alice, key.ID, KeyAccess{})
	before := s.StoredBudgets()
	kept := must[budgetsapi.Rule](t)(s.CreateBudget(requestsBudget(func(r *budgetsapi.Rule) {
		r.UserID, r.Project, r.ModelPattern, r.Metric, r.CapCurrency, r.Note = alice.ID, "eval", "re:a|b", budgetsapi.MetricListCost, "USD", "n"
	}), budgetCatalog, budgetAdmin, testNow))
	own := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(child.ID), BudgetCatalog{}, budgetAlice, testNow))
	gone := must[budgetsapi.Rule](t)(s.CreateBudget(onKey("team-a"), budgetCatalog, budgetAdmin, testNow))
	if len(before.Rules) != 0 || !strings.HasPrefix(kept.ID, "bud_") || len(kept.ID) != 20 || kept.ManagedBy != "admin" || own.ManagedBy != "member" || kept.Origin != "store" || !kept.CreatedAt.Equal(testNow) {
		t.Fatalf("created %+v and %+v after %+v", kept, own, before)
	}
	later := testNow.Add(time.Hour)
	changed := must[budgetsapi.Rule](t)(s.UpdateBudget(own.ID, BudgetChange{Cap: ptr(int64(9)), Enforce: ptr(false), Note: ptr("quiet")}, budgetAdmin, later))
	want := own
	want.Cap, want.Enforce, want.Note, want.UpdatedAt = 9, false, "quiet", later
	if changed != want {
		t.Fatalf("updated to %+v, want %+v", changed, want)
	}
	if same := must[budgetsapi.Rule](t)(s.UpdateBudget(own.ID, BudgetChange{Cap: ptr(int64(9))}, budgetAlice, later.Add(time.Hour))); same != want {
		t.Fatalf("writing the value in force gives %+v", same)
	}
	if err := errors.Join(s.ResetBudget(own.ID, false, budgetAlice, later), s.ResetBudget("config-rule", true, budgetAdmin, later), s.ResetBudget(gone.ID, false, budgetAdmin, later), s.DeleteBudget(gone.ID, budgetAdmin, later)); err != nil {
		t.Fatal(err)
	}
	state := s.StoredBudgets()
	if s.StoredBudgets() != state || len(state.Rules) != 2 || !reflect.DeepEqual(state.Resets, map[string]time.Time{own.ID: later, "config-rule": later}) {
		t.Fatalf("stored %+v", state)
	}
	must[Project](t)(s.CreateProject("other", ProjectSettings{}, nil, byRoot, later))
	if s.StoredBudgets() != state {
		t.Fatal("a change that is not about budgets published new budgets")
	}
	var ops []string
	for _, ev := range auditLines(t, dir) {
		op := ev["op"].(string)
		if !strings.Contains(op, "budget") {
			continue
		}
		ops = append(ops, op)
		if ev["at"] == nil || ev["actor"].(map[string]any)["user_id"] == "" || ev["actor"].(map[string]any)["auth_method"] == "" {
			t.Fatalf("incomplete audit record %v", ev)
		}
		if op == "update_budget" && (ev["budget_before"].(map[string]any)["cap"] != 5.0 || ev["budget"].(map[string]any)["cap"] != 9.0) || op == "delete_budget" && (ev["budget_before"].(map[string]any)["key_id"] != "team-a" || ev["delete_budget_id"] != gone.ID) {
			t.Fatalf("audit record without the old and new value: %v", ev)
		}
	}
	if got := strings.Join(ops, " "); got != "create_budget create_my_budget create_budget update_budget update_my_budget reset_my_budget reset_budget reset_budget delete_budget" {
		t.Fatalf("audited %s", got)
	}
	check := func(stage string) {
		t.Helper()
		if got := s.StoredBudgets(); !reflect.DeepEqual(got, state) {
			t.Fatalf("%s:\n got %+v\nwant %+v", stage, got, state)
		}
		if parent, user, ok := s.KeyLineage(child.ID); parent != key.ID || user != alice.ID || !ok {
			t.Fatalf("%s: lineage %q %q %v", stage, parent, user, ok)
		}
	}
	s.sinceSnapshot = 0
	if err := errors.Join(s.Close(), os.Remove(filepath.Join(dir, snapshotFile))); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	check("audit log replay")
	s.sinceSnapshot = 1
	if err := errors.Join(s.Close(), os.Remove(filepath.Join(dir, auditLogFile))); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	defer func() { _ = s.Close() }()
	check("snapshot")
	if _, _, ok := s.KeyLineage("team-a"); ok {
		t.Fatal("a configured key has a lineage")
	}
}

func TestTheFirstBudgetRaisesTheSnapshotVersionAtOnce(t *testing.T) {
	t.Parallel()
	for name, write := range map[string]func(*Store) error{
		"rule": func(s *Store) error {
			_, err := s.CreateBudget(requestsBudget(nil), budgetCatalog, budgetAdmin, testNow)
			return err
		},
		"reset": func(s *Store) error { return s.ResetBudget("config-rule", true, budgetAdmin, testNow) },
	} {
		for _, old := range []string{"", `{"version":2,"seq":1,"users":[{"id":"usr_root","username":"root","role":"admin","status":"active"}],"tokens":[]}`} {
			dir := t.TempDir()
			if old != "" {
				if err := os.WriteFile(filepath.Join(dir, snapshotFile), []byte(old), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := must[*Store](t)(Open(dir))
			must[Project](t)(s.CreateProject("p", ProjectSettings{}, nil, byRoot, testNow))
			if old != "" && snapshotOnDisk(t, dir).Version != 2 {
				t.Fatal("a change that is not about budgets raised the version")
			}
			if err := write(s); err != nil {
				t.Fatal(err)
			}
			if doc := snapshotOnDisk(t, dir); doc.Version != 3 || len(doc.Projects) != 1 || len(doc.Budgets)+len(doc.BudgetResets) != 1 {
				t.Fatalf("%s: snapshot %+v", name, doc)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBudgetTargetsAreCheckedInTheCommit(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	bob := seedUser(t, s, "bob", RoleMember)
	carol := seedUser(t, s, "carol", RoleMember)
	_, open := newKey(t, s, alice, "", KeyAccess{})
	_, parent := newKey(t, s, alice, "", KeyAccess{})
	_, child := newKey(t, s, alice, parent.ID, KeyAccess{})
	_, expired := newKey(t, s, alice, "", KeyAccess{ExpiresAt: ptr(testNow.Add(time.Hour))})
	_, foreign := newKey(t, s, bob, "", KeyAccess{})
	atChild := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(child.ID), budgetCatalog, budgetAlice, testNow))
	atExpired := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(expired.ID), budgetCatalog, budgetAlice, testNow))
	budgetBob := BudgetActor{AuditActor: AuditActor{UserID: bob.ID, AuthMethod: AuthSession}, MemberOnly: true}
	atForeign := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(foreign.ID), budgetCatalog, budgetBob, testNow))
	byAdmin := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(open.ID), budgetCatalog, budgetAdmin, testNow))
	must[KeyMeta](t)(s.DisableKey(alice.ID, parent.ID, byRoot, testNow))
	must[User](t)(s.DisableUser(carol.ID, byRoot, testNow))
	later := testNow.Add(2 * time.Hour)
	inScope := func(project, user, key string) budgetsapi.Rule {
		return requestsBudget(func(r *budgetsapi.Rule) { r.Project, r.UserID, r.KeyID = project, user, key })
	}
	priced := inScope("", "", child.ID)
	priced.Metric = budgetsapi.MetricListCost
	for name, tc := range map[string]struct {
		rule  budgetsapi.Rule
		actor BudgetActor
		want  error
	}{
		"configured project":           {inScope("eval", "", ""), budgetAdmin, nil},
		"stored project and user":      {inScope("p1", alice.ID, ""), budgetAdmin, nil},
		"personal project":             {inScope("~alice", "", ""), budgetAdmin, nil},
		"unknown project":              {inScope("none", "", ""), budgetAdmin, ErrProjectNotFound},
		"unknown personal project":     {inScope("~none", "", ""), budgetAdmin, ErrProjectNotFound},
		"unknown user":                 {inScope("", "usr_none", ""), budgetAdmin, ErrUserNotFound},
		"disabled user":                {inScope("", carol.ID, ""), budgetAdmin, ErrUserNotFound},
		"configured key":               {inScope("", "", "team-a"), budgetAdmin, nil},
		"unknown key":                  {inScope("", "", "key_none"), budgetAdmin, ErrKeyNotFound},
		"disabled parent before price": {priced, budgetAdmin, ErrKeyNotActive},
		"expired key":                  {onKey(expired.ID), budgetAdmin, ErrKeyNotActive},
		"cost without a currency":      {requestsBudget(func(r *budgetsapi.Rule) { r.Metric = budgetsapi.MetricListCost }), budgetAdmin, ErrBudgetPricingMissing},
		"member, own key":              {onKey(open.ID), budgetAlice, nil},
		"member, no key":               {inScope("p1", alice.ID, ""), budgetAlice, ErrKeyNotFound},
		"member, configured key":       {onKey("team-a"), budgetAlice, ErrKeyNotFound},
		"member, key of another":       {onKey(foreign.ID), budgetAlice, ErrKeyNotFound},
		"member, disabled parent":      {onKey(child.ID), budgetAlice, ErrKeyNotActive},
	} {
		got, err := s.CreateBudget(tc.rule, budgetCatalog, tc.actor, later)
		if !errors.Is(err, tc.want) || tc.want == nil && (got.KeyID != tc.rule.KeyID || got.Project != tc.rule.Project || got.UserID != tc.rule.UserID) {
			t.Errorf("%s: %+v %v, want %v", name, got, err, tc.want)
		}
	}
	for _, row := range []struct {
		name, id string
		actor    BudgetActor
		count    error
		remove   error
	}{
		{"unknown", "bud_none", budgetAdmin, ErrBudgetNotFound, ErrBudgetNotFound},
		{"rule of an administrator", byAdmin.ID, budgetAlice, ErrBudgetNotFound, ErrBudgetNotFound},
		{"rule of another member", atForeign.ID, budgetAlice, ErrBudgetNotFound, ErrBudgetNotFound},
		{"disabled key", atChild.ID, budgetAlice, ErrKeyNotActive, nil},
		{"expired key", atExpired.ID, budgetAlice, ErrKeyNotActive, nil},
		{"any rule for an administrator", byAdmin.ID, budgetAdmin, nil, nil},
	} {
		_, updated := s.UpdateBudget(row.id, BudgetChange{Cap: ptr(int64(1))}, row.actor, later)
		reset := s.ResetBudget(row.id, false, row.actor, later)
		if removed := s.DeleteBudget(row.id, row.actor, later); !errors.Is(updated, row.count) || !errors.Is(reset, row.count) || !errors.Is(removed, row.remove) {
			t.Errorf("%s: update %v, reset %v, delete %v", row.name, updated, reset, removed)
		}
	}
	if err := s.ResetBudget("config-rule", true, budgetAlice, later); !errors.Is(err, ErrBudgetNotFound) {
		t.Errorf("a member resets a configured rule: %v", err)
	}
}

func TestBudgetCountsAreLimitedApart(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	at := func(i int) time.Time { return testNow.Add(time.Duration(i) * BudgetWriteWindow) }
	var keys []KeyMeta
	for range 5 {
		_, k := newKey(t, s, alice, "", KeyAccess{})
		keys = append(keys, k)
	}
	var managed budgetsapi.Rule
	for i := range MaxAdminBudgets {
		managed = must[budgetsapi.Rule](t)(s.CreateBudget(onKey(keys[0].ID), budgetCatalog, budgetAdmin, at(i)))
	}
	if _, err := s.CreateBudget(requestsBudget(nil), budgetCatalog, budgetAdmin, testNow); !errors.Is(err, ErrTooManyBudgets) {
		t.Fatalf("budget %d of the administrators: %v", MaxAdminBudgets+1, err)
	}
	var last budgetsapi.Rule
	for i := range MaxMemberBudgetsPerUser {
		if i > 0 && i%MaxMemberBudgetsPerKey == 0 {
			if _, err := s.CreateBudget(onKey(keys[i/MaxMemberBudgetsPerKey-1].ID), budgetCatalog, budgetAlice, at(i)); !errors.Is(err, ErrTooManyBudgets) {
				t.Fatalf("budget %d on one key: %v", MaxMemberBudgetsPerKey+1, err)
			}
		}
		last = must[budgetsapi.Rule](t)(s.CreateBudget(onKey(keys[i/MaxMemberBudgetsPerKey].ID), budgetCatalog, budgetAlice, at(i)))
	}
	if _, err := s.CreateBudget(onKey(keys[4].ID), budgetCatalog, budgetAlice, at(99)); !errors.Is(err, ErrTooManyBudgets) {
		t.Fatalf("budget %d of one member: %v", MaxMemberBudgetsPerUser+1, err)
	}
	if err := errors.Join(s.DeleteBudget(managed.ID, budgetAdmin, at(99)), s.DeleteBudget(last.ID, budgetAlice, at(99))); err != nil {
		t.Fatal(err)
	}
	must[budgetsapi.Rule](t)(s.CreateBudget(onKey(keys[0].ID), budgetCatalog, budgetAdmin, at(99)))
	must[budgetsapi.Rule](t)(s.CreateBudget(onKey(keys[4].ID), budgetCatalog, budgetAlice, at(99)))
}

func TestMemberBudgetWritesAreRateLimitedTogether(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _, alice := openTeam(t, dir)
	_, key := newKey(t, s, alice, "", KeyAccess{})
	at := func(seconds int) time.Time { return testNow.Add(time.Duration(seconds) * time.Second) }
	rule := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(key.ID), budgetCatalog, budgetAlice, at(0)))
	other := must[budgetsapi.Rule](t)(s.CreateBudget(onKey(key.ID), budgetCatalog, budgetAlice, at(1)))
	if _, err := s.UpdateBudget("bud_none", BudgetChange{}, budgetAlice, at(1)); !errors.Is(err, ErrBudgetNotFound) {
		t.Fatal(err)
	}
	if err := s.DeleteBudget(other.ID, budgetAlice, at(2)); err != nil {
		t.Fatal(err)
	}
	for i := 3; i < BudgetWriteLimit; i++ {
		if err := s.ResetBudget(rule.ID, false, budgetAlice, at(i)); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(stage string, now time.Time) {
		t.Helper()
		_, created := s.CreateBudget(onKey(key.ID), budgetCatalog, budgetAlice, now)
		_, updated := s.UpdateBudget(rule.ID, BudgetChange{Cap: ptr(int64(7))}, budgetAlice, now)
		for name, err := range map[string]error{"create": created, "update": updated, "reset": s.ResetBudget(rule.ID, false, budgetAlice, now), "delete": s.DeleteBudget(rule.ID, budgetAlice, now)} {
			if !errors.Is(err, ErrBudgetRateLimited) {
				t.Errorf("%s: %s: %v", stage, name, err)
			}
		}
	}
	refused("write 11", at(59))
	must[budgetsapi.Rule](t)(s.UpdateBudget(rule.ID, BudgetChange{Cap: ptr(int64(8))}, budgetAdmin, at(59)))
	s.sinceSnapshot = 1
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = must[*Store](t)(Open(dir))
	defer func() { _ = s.Close() }()
	refused("after a restart", at(59))
	must[budgetsapi.Rule](t)(s.UpdateBudget(rule.ID, BudgetChange{Cap: ptr(int64(7))}, budgetAlice, at(60)))
	refused("one write left the window", at(60))
	s.writeFile = func(*os.File, []byte) (int, error) { return 0, errors.New("disk full") }
	if _, err := s.UpdateBudget(rule.ID, BudgetChange{Cap: ptr(int64(1))}, budgetAlice, at(200)); err == nil || s.StoredBudgets().Rules[0].Cap != 7 || len(s.budgetWrites[alice.ID]) != BudgetWriteLimit {
		t.Fatalf("a write that was not persisted counted: %v %+v", err, s.StoredBudgets())
	}
	revoked := errors.New("session revoked")
	actor := budgetAdmin
	actor.Recheck = func(User, *TokenMeta) error { return revoked }
	if err := s.DeleteBudget(rule.ID, actor, at(200)); !errors.Is(err, revoked) || len(s.StoredBudgets().Rules) != 1 {
		t.Fatalf("a revoked session deletes: %v", err)
	}
}

func TestConcurrentBudgetWritesKeepTheLimits(t *testing.T) {
	t.Parallel()
	s, alice := keyStore(t)
	_, key := newKey(t, s, alice, "", KeyAccess{})
	var created, full atomic.Int64
	var group sync.WaitGroup
	for i := range 40 {
		group.Go(func() {
			_, err := s.CreateBudget(onKey(key.ID), budgetCatalog, budgetAlice, testNow.Add(time.Duration(i)*BudgetWriteWindow))
			switch {
			case err == nil:
				created.Add(1)
			case errors.Is(err, ErrTooManyBudgets):
				full.Add(1)
			default:
				t.Error(fmt.Errorf("create: %w", err))
			}
			_, _, _ = s.KeyLineage(key.ID)
			_ = s.StoredBudgets().Rules
		})
	}
	group.Wait()
	if created.Load() != MaxMemberBudgetsPerKey || full.Load() != 40-MaxMemberBudgetsPerKey || len(s.StoredBudgets().Rules) != MaxMemberBudgetsPerKey {
		t.Fatalf("%d budgets created, %d refused", created.Load(), full.Load())
	}
}
