package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
)

func resetPut(t *testing.T, path string, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func resetBad(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("{not valid"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func resetReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func resetAside(t *testing.T, path string, want int) {
	t.Helper()
	files, err := filepath.Glob(path + ".bad-*")
	if err != nil || len(files) != want {
		t.Fatal(files, err)
	}
	for _, f := range files {
		if string(resetReadFile(t, f)) != "{not valid" {
			t.Fatal("bad content not preserved")
		}
		resetMode(t, f)
	}
}

func resetMode(t *testing.T, path string) {
	t.Helper()
	s, err := os.Stat(path)
	if err != nil || s.Mode().Perm() != 0o600 {
		t.Fatal("not 0600", path, err)
	}
}

type resetApplyCtx struct {
	contract.Ctx
	dir      string
	cleanups []func()
	registry resetApplyRegistry
}
type resetApplyRegistry struct {
	contract.Registry
	upstream contract.Upstream
}

func (r *resetApplyRegistry) Upstream(_ string, a contract.Upstream) (contract.Undo, error) {
	r.upstream = a
	return func() {}, nil
}

func (c *resetApplyCtx) Config() json.RawMessage {
	b, _ := json.Marshal(map[string]string{"dir": c.dir})
	return b
}
func (c *resetApplyCtx) Registry() contract.Registry { return &c.registry }
func (c *resetApplyCtx) OnDispose(f func())          { c.cleanups = append(c.cleanups, f) }
func (c *resetApplyCtx) close() {
	for i := len(c.cleanups) - 1; i >= 0; i-- {
		c.cleanups[i]()
	}
	c.cleanups = nil
}

func TestResetApplyLoadsOnceAndCopiesActiveDirectories(t *testing.T) {
	f := newResetFixture(t)
	first, second := t.TempDir(), t.TempDir()
	now := f.clock.now()
	record := resetSpent{Until: now.Add(48 * time.Hour), At: now.Add(-time.Hour), Result: contract.RestoreResult{Restored: true}}
	resetPut(t, filepath.Join(first, resetAutouseFile), resetRecords{Spent: map[string]resetSpent{"a": record}})
	resetPut(t, filepath.Join(first, resetHistoryFile), []resetUse{{"a", now.Add(-time.Hour), "week", 2}})
	old := resetProcess
	resetProcess = f.state
	t.Cleanup(func() { resetProcess = old })
	f.state.dirs = codexauth.ActiveDirs
	one := &resetApplyCtx{dir: first}
	t.Cleanup(one.close)
	if err := apply(one); err != nil {
		t.Fatal(err)
	}
	if !f.state.loaded || !reflect.DeepEqual(f.state.spent["a"], record) || len(f.state.uses) != 1 {
		t.Fatal("Apply did not load records")
	}
	if _, ok := one.registry.upstream.(contract.QuotaRestorer); !ok {
		t.Fatal("restorer not registered")
	}
	f.state.weekNext["a"] = now.Add(10 * time.Minute)
	f.state.expiryNext["a"] = now.Add(6 * time.Hour)

	resetPut(t, filepath.Join(second, resetAutouseFile), resetRecords{Spent: map[string]resetSpent{}})
	resetPut(t, filepath.Join(second, resetHistoryFile), []resetUse{})
	two := &resetApplyCtx{dir: second}
	t.Cleanup(two.close)
	if err := apply(two); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.state.spent["a"], record) || len(f.state.uses) != 1 || !f.state.weekNext["a"].Equal(now.Add(10*time.Minute)) || !f.state.expiryNext["a"].Equal(now.Add(6*time.Hour)) {
		t.Fatal("replacement changed process state")
	}
	for _, name := range []string{resetAutouseFile, resetHistoryFile} {
		if !bytes.Equal(resetReadFile(t, filepath.Join(first, name)), resetReadFile(t, filepath.Join(second, name))) {
			t.Fatal("new directory not copied", name)
		}
		resetMode(t, filepath.Join(first, name))
		resetMode(t, filepath.Join(second, name))
	}
	f.state.note("b", "expiring", 1)
	for _, dir := range []string{first, second} {
		us, err := decodeResetHistory(resetReadFile(t, filepath.Join(dir, resetHistoryFile)))
		if err != nil || len(us) != 2 || us[1].AccountID != "b" {
			t.Fatal(us, err)
		}
	}
	one.close()
	if got := codexauth.ActiveDirs(); len(got) != 1 || got[0] != second {
		t.Fatal("closed directory still active", got)
	}
	f.state.note("c", "week", 2)
	us, err := decodeResetHistory(resetReadFile(t, filepath.Join(first, resetHistoryFile)))
	if err != nil || len(us) != 2 {
		t.Fatal("wrote closed directory", us, err)
	}
}

func TestResetWeeklyCorruptionRebuildsFromHistory(t *testing.T) {
	f := newResetFixture(t)
	now := f.clock.now()
	dir := f.state.dirs()[0]
	weekPath, historyPath := filepath.Join(dir, resetAutouseFile), filepath.Join(dir, resetHistoryFile)
	resetBad(t, weekPath)
	resetPut(t, historyPath, []resetUse{
		{"a", now.Add(-2 * time.Hour), "week", 1},
		{"a", now.Add(-time.Hour), "week", 2},
		{"old", now.Add(-8 * 24 * time.Hour), "week", 1},
		{"expiring", now.Add(-time.Hour), "expiring", 1},
	})
	f.state.apply([]string{dir})
	s := f.state.spent["a"]
	if len(f.state.spent) != 1 || !s.At.Equal(now.Add(-time.Hour)) || !s.Until.Equal(now.Add(resetWeek-time.Hour)) || !s.Result.Restored {
		t.Fatal(f.state.spent)
	}
	resetAside(t, weekPath, 1)
	if _, err := decodeResetWeeks(resetReadFile(t, weekPath)); err != nil {
		t.Fatal(err)
	}
	if f.restore(t, contract.RestoreNoCandidate).Restored || f.consumes != 0 {
		t.Fatal("rebuilt record allowed another weekly card")
	}

	restarted := newResetState()
	restarted.now = f.clock.now
	restarted.dirs = f.state.dirs
	restarted.apply([]string{dir})
	if !restarted.spent["a"].Until.Equal(s.Until) {
		t.Fatal("not persisted")
	}
}

func TestResetBothCorruptPauseSevenDaysPersists(t *testing.T) {
	f := newResetFixture(t)
	now := f.clock.now()
	dir := f.state.dirs()[0]
	for _, name := range []string{resetAutouseFile, resetHistoryFile} {
		resetBad(t, filepath.Join(dir, name))
	}
	f.state.apply([]string{dir})
	if !f.state.blockedUntil.Equal(now.Add(resetWeek)) {
		t.Fatal("no seven day stop")
	}
	for _, name := range []string{resetAutouseFile, resetHistoryFile} {
		resetAside(t, filepath.Join(dir, name), 1)
	}
	if f.restore(t, contract.RestoreNoCandidate).Restored || f.reads != 0 {
		t.Fatal("paused account queried")
	}
	f.clock.add(6 * 24 * time.Hour)
	restarted := newResetState()
	restarted.now = f.clock.now
	restarted.dirs = f.state.dirs
	restarted.apply([]string{dir})
	f.a.resets = restarted
	if !restarted.blockedUntil.Equal(now.Add(resetWeek)) {
		t.Fatal("restart moved/forgot stop")
	}
	if f.restore(t, contract.RestoreNoCandidate).Restored || f.reads != 0 {
		t.Fatal("restart bypassed stop")
	}
	f.state = restarted
	f.clock.add(24 * time.Hour)
	f.usage = resetUsage(100, resetWeek, f.clock.now().Add(48*time.Hour), "2")
	if !f.restore(t, contract.RestoreNoCandidate).Restored {
		t.Fatal("did not resume at seven days")
	}
}

func TestResetPreservationFailureNeverOverwrites(t *testing.T) {
	for _, name := range []string{resetAutouseFile, resetHistoryFile} {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture(t)
			dir := f.state.dirs()[0]
			path := filepath.Join(dir, name)
			resetBad(t, path)

			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(path, "evidence")
			resetBad(t, marker)
			f.state.apply([]string{dir})
			f.state.note("a", "week", 2)
			if !bytes.Equal(resetReadFile(t, marker), []byte("{not valid")) {
				t.Fatal("unreadable original overwritten")
			}
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				t.Fatal("file overwritten", err)
			}
		})
	}
}

func TestResetBadBytesPreservationFailure(t *testing.T) {
	for _, name := range []string{resetAutouseFile, resetHistoryFile} {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture(t)
			dir := f.state.dirs()[0]
			path := filepath.Join(dir, name)
			resetBad(t, path)

			stamp := path + ".bad-" + f.clock.now().Format("20060102-150405")
			for i := 1; i < 1000; i++ {
				p := stamp
				if i > 1 {
					p = fmt.Sprintf("%s-%d", stamp, i)
				}
				if err := os.Mkdir(p, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			f.state.apply([]string{dir})
			f.state.note("a", "week", 2)
			if string(resetReadFile(t, path)) != "{not valid" {
				t.Fatal("unpreserved bad file replaced")
			}
		})
	}
}

func TestResetHistoryDamageDuringAppend(t *testing.T) {
	f := newResetFixture(t)
	dir := f.state.dirs()[0]
	path := filepath.Join(dir, resetHistoryFile)
	f.state.note("old", "week", 1)
	resetBad(t, path)
	f.state.note("new", "expiring", 2)
	resetAside(t, path, 1)
	us, err := decodeResetHistory(resetReadFile(t, path))
	if err != nil || len(us) != 1 || us[0].AccountID != "new" {
		t.Fatal(us, err)
	}
}

func TestResetRecordRetentionAndPruning(t *testing.T) {
	f := newResetFixture(t)
	now := f.clock.now()
	dir := f.state.dirs()[0]
	f.state.spent["gone"] = resetSpent{Until: now, At: now.Add(-time.Hour), Result: contract.RestoreResult{Restored: true}}
	f.state.spent["live"] = resetSpent{Until: now.Add(time.Hour), At: now, Result: contract.RestoreResult{Restored: true}}
	f.state.saveWeeks([]string{dir})
	records, err := decodeResetWeeks(resetReadFile(t, filepath.Join(dir, resetAutouseFile)))
	if err != nil || len(records.Spent) != 1 || !records.Spent["live"].Until.Equal(now.Add(time.Hour)) {
		t.Fatal(records, err)
	}
	f.state.uses = []resetUse{{"expired", now.Add(-91 * 24 * time.Hour), "week", 1}, {"boundary", now.Add(-90 * 24 * time.Hour), "week", 1}}
	f.state.saveHistory([]string{dir})
	if len(f.state.uses) != 1 || f.state.uses[0].AccountID != "boundary" {
		t.Fatal("90 day retention")
	}
	for i := 0; i < 205; i++ {
		f.state.uses = append(f.state.uses, resetUse{fmt.Sprint(i), now.Add(-time.Duration(205-i) * time.Minute), "week", 1})
	}
	f.state.note("last", "expiring", 2)
	us, err := decodeResetHistory(resetReadFile(t, filepath.Join(dir, resetHistoryFile)))
	if err != nil || len(us) != 200 || us[0].AccountID != "6" || us[199].AccountID != "last" {
		t.Fatal("200 item retention", len(us), err)
	}
	resetMode(t, filepath.Join(dir, resetAutouseFile))
	resetMode(t, filepath.Join(dir, resetHistoryFile))
}

func TestResetRecordValidation(t *testing.T) {
	for _, b := range []string{`null`, `{}`, `{"accounts":null}`, `{"accounts":{"a":{}}}`, `[]`, `{"accounts":{}} trailing`} {
		if validResetWeeks([]byte(b)) == nil {
			t.Fatal("accepted weekly record", b)
		}
	}
	for _, b := range []string{`null`, `{}`, `[{"account_id":"a"}]`, `[{"account_id":"a","at":"2026-11-16T12:00:00Z","reason":"hand"}]`} {
		if validResetHistory([]byte(b)) == nil {
			t.Fatal("accepted history", b)
		}
	}
}
