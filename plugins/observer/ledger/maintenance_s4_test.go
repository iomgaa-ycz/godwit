package ledger

import (
	"errors"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func archivedDayWithLateRecord(t *testing.T, s *store, id string, daysAgo int) (string, time.Time) {
	t.Helper()
	at := time.Now().Truncate(time.Hour).AddDate(0, 0, -daysAgo)
	day := at.Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt(id+"-archived", at))
	if err := s.compressDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(t.Context(), recordAt(id+"-late", at.Add(time.Second)))
	return day, at
}

func TestDeleteDayBlocksOnItsReservationBeforeAnyFileEffect(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	day, _ := archivedDayWithLateRecord(t, s, "a", 3)
	s.pipe.commandSlots = 1
	tok, err := s.reserveCommand(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.releaseToken(tok)
	result := make(chan error, 1)
	go func() { result <- s.deleteDay(t.Context(), day) }()
	waitFor(t, "deleteDay to wait for a command slot", func() bool {
		_, commands := s.waiterCounts()
		return commands == 1
	})
	s.stop()
	if err := <-result; err == nil {
		t.Fatal("deleteDay succeeded after the pipeline was sealed")
	}
	for _, name := range []string{day + ".jsonl.gz", day + ".jsonl"} {
		if _, err := os.Stat(filepath.Join(s.dir, name)); err != nil {
			t.Fatalf("deleteDay touched %s before its reservation: %v", name, err)
		}
	}
}

func TestDeleteDayAppendsExactlyOneCommandOnSuccessAndOnFailure(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	rawDay, _ := archivedDayWithLateRecord(t, s, "r", 7)
	archiveDay, _ := archivedDayWithLateRecord(t, s, "g", 6)
	unpublishedDay, _ := archivedDayWithLateRecord(t, s, "u", 5)
	unpublished, err := s.stageDay(t.Context(), unpublishedDay)
	if err != nil {
		t.Fatal(err)
	}
	publishedDay, _ := archivedDayWithLateRecord(t, s, "q", 4)
	published, err := s.stageDay(t.Context(), publishedDay)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.finishPublish(publishedDay, published, 1, true, errors.New("sync")); err == nil {
		t.Fatal("finishPublish dropped the publish error")
	}
	passing, _ := archivedDayWithLateRecord(t, s, "p", 3)
	orphan := "2001-02-03"
	if err := os.WriteFile(filepath.Join(s.dir, orphan+".jsonl.gz"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	failing := map[string]string{
		rawDay:         rawDay + ".jsonl",
		archiveDay:     archiveDay + ".jsonl.gz",
		unpublishedDay: unpublished.source,
		publishedDay:   published.source,
	}
	var restores []func()
	for _, name := range failing {
		restores = append(restores, obstructRawRemoval(t, filepath.Join(s.dir, name)))
	}
	attempt := func(day string, wantErr bool) {
		t.Helper()
		before, _ := s.sequences()
		if err := s.deleteDay(t.Context(), day); (err != nil) != wantErr {
			t.Fatalf("deleteDay(%s) error %v", day, err)
		}
		if after, _ := s.sequences(); after != before+1 {
			t.Fatalf("deleteDay(%s) appended %d commands", day, after-before)
		}
	}
	for day := range failing {
		attempt(day, true)
	}
	attempt(passing, false)
	attempt(orphan, false)
	s.flush()
	x := owned(t, s)
	for _, day := range []string{rawDay, archiveDay, unpublishedDay, publishedDay, passing, orphan} {
		if _, ok := x.dates[day]; ok != (failing[day] != "") {
			t.Fatalf("day state of %s present=%v", day, ok)
		}
	}
	if _, err := os.Stat(filepath.Join(s.dir, orphan+".jsonl.gz")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the archive of an unknown day remains: %v", err)
	}
	for _, restore := range restores {
		restore()
	}
	for day := range failing {
		attempt(day, false)
	}
}

func TestSameDayRecordsInsideTheDeletionWindowAreDeletedWithTheDay(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	day, at := archivedDayWithLateRecord(t, s, "old", 3)
	s.ObserveRecord(t.Context(), recordAt("keep", time.Now()))
	tok, err := s.reserveCommand(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	func() {
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		defer s.releaseToken(tok)
		if err := s.removeArchives(tok, day); err != nil {
			t.Fatal(err)
		}
		s.ObserveRecord(t.Context(), recordAt("window", at.Add(2*time.Second)))
		s.ObserveRecord(t.Context(), contract.Record{Kind: contract.RecordAccountChange, At: at.Add(2 * time.Second), AccountID: "window", AccountChange: &contract.AccountChange{Order: 1}})
		s.ioMu.Lock()
		booked := s.days[day].rawSize
		s.ioMu.Unlock()
		info, err := os.Stat(filepath.Join(s.dir, day+".jsonl"))
		if err != nil || booked != info.Size() {
			t.Fatalf("raw size bookkeeping %d against the file %v (%v)", booked, info, err)
		}
		if err := s.removeRaw(tok, day); err != nil {
			t.Fatal(err)
		}
	}()
	s.ObserveRecord(t.Context(), recordAt("after", at.Add(3*time.Second)))
	s.flush()
	assertRetainedRecords(t, s, []string{"keep", "after"}, 0)
}

func TestCompressionAndDeletionRunAgainstWritersOfTheSameAndOtherDays(t *testing.T) {
	s := newStore(t, t.TempDir(), 100000)
	scanned(t, s)
	now := time.Now()
	base := time.Date(now.Year(), now.Month(), now.Day()-2, 12, 0, 0, 0, time.Local)
	day := base.Format(dayLayout)
	for i := range 500 {
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("seed-%04d", i), base.Add(time.Duration(i)*time.Millisecond)))
	}
	var finished atomic.Bool
	var writers sync.WaitGroup
	t.Cleanup(func() {
		finished.Store(true)
		writers.Wait()
	})
	for w := range 4 {
		writers.Go(func() {
			for i := 0; !finished.Load(); i++ {
				s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("same-%d-%05d", w, i), base.Add(time.Hour).Add(time.Duration(i)*time.Millisecond)))
				s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("today-%d-%05d", w, i), time.Now()))
				time.Sleep(20 * time.Microsecond)
			}
		})
	}
	recreated := func() bool {
		s.ioMu.Lock()
		defer s.ioMu.Unlock()
		return s.days[day] != nil
	}
	for _, step := range []func() error{
		func() error { return s.compressDay(t.Context(), day) },
		func() error { return s.deleteDay(t.Context(), day) },
		func() error {
			waitFor(t, "a same-day writer to recreate the day", recreated)
			return s.compressDay(t.Context(), day)
		},
	} {
		if err := step(); err != nil {
			t.Error(err)
		}
	}
	finished.Store(true)
	writers.Wait()
	s.flush()
	s.ioMu.Lock()
	for name, d := range s.days {
		info, err := os.Stat(filepath.Join(s.dir, name+".jsonl"))
		if err == nil && info.Size() != d.rawSize {
			t.Errorf("raw size bookkeeping of %s is %d against the file %d", name, d.rawSize, info.Size())
		}
	}
	s.ioMu.Unlock()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, s) != visibleIdentity(t, rebuilt) {
		t.Fatal("the online index and a rescan of the final directory disagree")
	}
}

func TestPublishedWithErrorKeepsTheSourceAndRecordsThePublication(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	stage := func(id string, daysAgo int) (string, dayFile) {
		at := time.Now().Truncate(time.Hour).AddDate(0, 0, -daysAgo)
		day := at.Local().Format(dayLayout)
		s.ObserveRecord(t.Context(), recordAt(id, at))
		staged, err := s.stageDay(t.Context(), day)
		if err != nil {
			t.Fatal(err)
		}
		return day, staged
	}
	publishErr := errors.New("sync directory failed")
	day, staged := stage("published", 3)
	if err := s.finishPublish(day, staged, 77, true, publishErr); !errors.Is(err, publishErr) {
		t.Fatalf("finishPublish error %v", err)
	}
	got := *s.days[day]
	if !got.sourcePacked || got.packedSize != 77 || got.lastSource != staged.source || got.source != staged.source || got.unpackedSize != staged.sourceSize {
		t.Fatalf("bookkeeping after a published publish error %+v", got)
	}
	day, staged = stage("unpublished", 2)
	if err := s.finishPublish(day, staged, 77, false, publishErr); !errors.Is(err, publishErr) {
		t.Fatalf("finishPublish error %v", err)
	}
	if got := *s.days[day]; got.sourcePacked || got.packedSize != 0 || got.source != staged.source {
		t.Fatalf("bookkeeping after an unpublished publish error %+v", got)
	}
	if _, err := os.Stat(filepath.Join(s.dir, staged.source)); err != nil {
		t.Fatalf("the source of an unpublished archive was removed: %v", err)
	}
}

func chain(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return chain(e.X) + "." + e.Sel.Name
	}
	return ""
}

func TestFileEffectsOutsideTheIoLockStayOutsideEveryHold(t *testing.T) {
	forbidden := []string{"publishArchive", "syncDirectory", "removeFile", "os.Remove", "os.Rename"}
	for _, name := range []string{"compressDay", "finishPublish", "deleteDay", "removeArchives", "abortDelete"} {
		body := findFunc(t, name).Body
		flow := lockFlowOf(body)
		ast.Inspect(body, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && slices.Contains(forbidden, chain(call.Fun)) && flow.held(call.Pos(), "ioMu", false) {
				t.Errorf("%s calls %s inside an ioMu hold", name, chain(call.Fun))
			}
			return true
		})
	}
	body := findFunc(t, "removeRaw").Body
	flow := lockFlowOf(body)
	if n := flow.locks("ioMu"); n != 1 {
		t.Fatalf("removeRaw takes ioMu %d times", n)
	}
	seen := map[string]int{}
	ast.Inspect(body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if name := chain(call.Fun); slices.Contains([]string{"os.Remove", "delete", "s.submit"}, name) && flow.held(call.Pos(), "ioMu", false) {
				seen[name]++
			}
		}
		return true
	})
	if seen["os.Remove"] != 1 || seen["delete"] != 1 || seen["s.submit"] < 1 {
		t.Fatalf("removeRaw holds %v inside its single ioMu hold", seen)
	}
}

func TestDayBookkeepingAndCommandsStayInsideIoHolds(t *testing.T) {
	owners := map[string]string{"removeArchives": "d", "finishPublish": "current", "abortDelete": "", "removeRaw": ""}
	fields := []string{"archiveBase", "packedSize", "unpackedSize", "source", "sourceSize", "sourcePacked", "lastSource", "deletePending"}
	for name, owner := range owners {
		body := findFunc(t, name).Body
		flow := lockFlowOf(body)
		ast.Inspect(body, func(node ast.Node) bool {
			what := ""
			switch n := node.(type) {
			case *ast.SelectorExpr:
				if chain(n) == "s.days" || (owner != "" && chain(n.X) == owner && slices.Contains(fields, n.Sel.Name)) {
					what = chain(n)
				}
			case *ast.CallExpr:
				if c := chain(n.Fun); c == "s.submit" || c == "s.dayCommandLocked" {
					what = c
				}
			}
			if what != "" && !flow.held(node.Pos(), "ioMu", true) {
				t.Errorf("%s uses %s outside an ioMu hold", name, what)
			}
			return true
		})
	}
}

func TestDeleteStepsNeverTouchTheWriterOwnedFields(t *testing.T) {
	for _, name := range []string{"removeArchives", "abortDelete", "removeRaw", "finishPublish"} {
		ast.Inspect(findFunc(t, name).Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.SelectorExpr:
				if n.Sel.Name == "rawSize" {
					t.Errorf("%s selects rawSize", name)
				}
			case *ast.StarExpr:
				t.Errorf("%s copies a day record", name)
			}
			return true
		})
	}
	last := findFunc(t, "compressDay").Body.List
	ret, ok := last[len(last)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		t.Fatal("compressDay does not end by returning the publish tail")
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || chain(call.Fun) != "s.finishPublish" || len(call.Args) != 5 || chain(call.Args[3]) != "published" || chain(call.Args[4]) != "err" {
		t.Fatal("compressDay does not hand the publish result to finishPublish")
	}
}
