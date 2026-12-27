package ledger

import (
	"context"
	"encoding/json"
	"go/ast"
	gotoken "go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestEveryReserveCallSiteReleasesWithDefer(t *testing.T) {
	sites := 0
	for _, file := range productionFiles(t) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			reserves := 0
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "reserveEntry", "reserveCommand":
							reserves++
						}
					}
				}
				return true
			})
			if reserves == 0 {
				continue
			}
			sites += reserves
			released := false
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				statement, ok := node.(*ast.DeferStmt)
				if !ok {
					return true
				}
				if call, ok := statement.Call.Fun.(*ast.SelectorExpr); ok && call.Sel.Name == "releaseToken" {
					released = true
				}
				return true
			})
			if !released {
				t.Fatalf("%s reserves a token without a deferred release", fn.Name.Name)
			}
		}
	}
	if sites == 0 {
		t.Fatal("no reserve call sites were found")
	}
}

func TestActivateHoldsMuAcrossVersionCompareUpdateAndAppend(t *testing.T) {
	found := false
	for _, file := range productionFiles(t) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "activate" || fn.Body == nil {
				continue
			}
			found = true
			reserveAt, lockAt, unlockAt, compareAt, updateAt, submitAt := -1, -1, -1, -1, -1, -1
			locks, unlocks := 0, 0
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				switch typed := node.(type) {
				case *ast.CallExpr:
					if sel, ok := typed.Fun.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "reserveCommand":
							if reserveAt < 0 {
								reserveAt = int(typed.Pos())
							}
						case "Lock":
							locks++
							if lockAt < 0 {
								lockAt = int(typed.Pos())
							}
						case "Unlock":
							unlocks++
							if pos := int(typed.Pos()); pos > unlockAt {
								unlockAt = pos
							}
						case "submit":
							submitAt = int(typed.Pos())
						}
					}
				case *ast.BinaryExpr:
					if typed.Op == gotoken.LSS || typed.Op == gotoken.LEQ {
						if compareAt < 0 {
							compareAt = int(typed.Pos())
						}
					}
				case *ast.AssignStmt:
					for _, left := range typed.Lhs {
						if sel, ok := left.(*ast.SelectorExpr); ok && sel.Sel.Name == "cfg" {
							if updateAt < 0 {
								updateAt = int(typed.Pos())
							}
						}
					}
				}
				return true
			})
			if locks != 1 {
				t.Fatalf("activate takes mu %d times, expected exactly one hold", locks)
			}
			if unlocks < 1 {
				t.Fatal("activate never releases mu")
			}
			if reserveAt < 0 || lockAt < 0 || unlockAt < 0 || compareAt < 0 || updateAt < 0 || submitAt < 0 {
				t.Fatalf("activate is missing one of the required statements: %d %d %d %d %d %d", reserveAt, lockAt, unlockAt, compareAt, updateAt, submitAt)
			}
			if reserveAt >= lockAt {
				t.Fatal("activate reserves after taking mu")
			}
			if lockAt >= compareAt || compareAt >= updateAt || updateAt >= submitAt || submitAt >= unlockAt {
				t.Fatalf("activate order reserve=%d lock=%d compare=%d update=%d submit=%d unlock=%d", reserveAt, lockAt, compareAt, updateAt, submitAt, unlockAt)
			}
		}
	}
	if !found {
		t.Fatal("activate was not found")
	}
}

func TestUnappendedReservationsAreAlwaysReturned(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	day := at.Local().Format(dayLayout)
	cases := []struct {
		name  string
		setup func(t *testing.T, s *store)
		run   func(t *testing.T, s *store, i int)
	}{
		{"stageDayNeedsNoStagingAfterASuccessfulStage", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
			if _, err := s.stageDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.flush()
		}, func(t *testing.T, s *store, _ int) {
			if _, err := s.stageDay(t.Context(), day); err != nil {
				t.Fatalf("a second stage of an already staged day failed: %v", err)
			}
		}},
		{"stageDayLstatFailure", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
			occupied := filepath.Join(s.dir, sourcePrefix+day+"-a")
			if err := os.WriteFile(occupied, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, s *store, _ int) {
			if _, err := s.stageDay(t.Context(), day); err == nil {
				t.Fatal("staging onto an existing compression source unexpectedly succeeded")
			}
		}},
		{"stageDayRejectsAnUnknownDay", nil, func(t *testing.T, s *store, _ int) {
			if _, err := s.stageDay(t.Context(), day); err == nil {
				t.Fatal("staging a day that was never written unexpectedly succeeded")
			}
		}},
		{"stageDayStatFailure", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
			raw := filepath.Join(s.dir, day+".jsonl")
			if err := os.Remove(raw); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, s *store, _ int) {
			if _, err := s.stageDay(t.Context(), day); err == nil {
				t.Fatal("staging a day whose raw file vanished unexpectedly succeeded")
			}
		}},
		{"stageDayRejectsANonRegularRaw", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
			raw := filepath.Join(s.dir, day+".jsonl")
			if err := os.Remove(raw); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(raw, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(raw, "keep"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, s *store, _ int) {
			if _, err := s.stageDay(t.Context(), day); err == nil {
				t.Fatal("staging a non-empty directory named like the raw file unexpectedly succeeded")
			}
		}},
		{"stageDayRenameFailure", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
		}, func(t *testing.T, s *store, _ int) {
			if os.Geteuid() == 0 {
				t.Skip("a read-only directory does not stop root")
			}
			if err := os.Chmod(s.dir, 0o500); err != nil { //nolint:gosec
				t.Fatal(err)
			}
			defer func() {
				if err := os.Chmod(s.dir, 0o700); err != nil { //nolint:gosec
					t.Fatal(err)
				}
			}()
			if _, err := s.stageDay(t.Context(), day); err == nil {
				t.Fatal("staging into a read-only directory unexpectedly succeeded")
			}
		}},
		{"deleteDayFirstFileFailure", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
			packed := filepath.Join(s.dir, day+".jsonl.gz")
			if err := os.Mkdir(packed, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(packed, "keep"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, s *store, _ int) {
			if err := s.deleteDay(t.Context(), day); err == nil {
				t.Fatal("deleting a day whose archive is a non-empty directory unexpectedly succeeded")
			}
		}},
		{"deleteDayRawRemovalFailure", func(t *testing.T, s *store) {
			s.ObserveRecord(t.Context(), recordAt("seed", at))
			s.flush()
			raw := filepath.Join(s.dir, day+".jsonl")
			if err := os.Remove(raw); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(raw, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(raw, "keep"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, s *store, _ int) {
			if err := s.deleteDay(t.Context(), day); err == nil {
				t.Fatal("deleting a non-empty directory named like the raw file unexpectedly succeeded")
			}
		}},

		{"activateWithStaleVersion", func(t *testing.T, s *store) {
			s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 5}, 100)
			s.flush()
		}, func(t *testing.T, s *store, _ int) {
			s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 6}, 1)
		}},
		{"observeRecordCancelled", nil, func(t *testing.T, s *store, i int) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			s.ObserveRecord(ctx, recordAt("cancelled-"+strconv.Itoa(i), at))
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			s := newStore(t, t.TempDir(), 2000)
			scanned(t, s)
			if testCase.setup != nil {
				testCase.setup(t, s)
			}
			for i := range 8 {
				testCase.run(t, s, i)
				s.flush()
				items, weight := s.pendingItems()
				if items != 0 || weight != 0 {
					t.Fatalf("iteration %d left occupancy items=%d weight=%d", i, items, weight)
				}
			}
			if _, err := s.reserveCommand(t.Context()); err != nil {
				t.Fatalf("reservations stopped working after the failure paths: %v", err)
			}
		})
	}
}

func TestCycleAppendsTheInstallBeforeTheDeletion(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 100000)
	scanned(t, s)
	at := time.Now().Truncate(time.Hour)
	expired := at.AddDate(0, 0, -40)
	s.ObserveRecord(t.Context(), recordAt("old", expired))
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	s.flush()
	appendCommand(t, s, &item{kind: itemReset})
	s.flush()
	g := newGate(t, s)
	g.hold()
	done := make(chan struct{})
	go func() {
		s.cycle(t.Context(), at)
		close(done)
	}()
	waitFor(t, "the rebuild to queue its commands", func() bool {
		s.pipe.qmu.Lock()
		defer s.pipe.qmu.Unlock()
		return s.pipe.appended-s.pipe.applied == 2
	})
	s.pipe.qmu.Lock()
	queued := s.pipe.appended - s.pipe.applied
	s.pipe.qmu.Unlock()
	if queued != 2 {
		t.Fatalf("the rebuild and the maintenance queued %d commands before the gate opened, expected only the reset and the install", queued)
	}
	g.open()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cycle did not return")
	}
	s.flush()
	if _, err := os.Stat(filepath.Join(dir, expired.Local().Format(dayLayout)+".jsonl")); !os.IsNotExist(err) {
		t.Fatal("the expired day was not deleted")
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; !status.Ready {
		t.Fatal("cycle did not recover the index")
	}
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, rebuilt) != visibleIdentity(t, s) {
		t.Fatal("the recovered index and a rescan of the final directory disagree")
	}
}

func maintenanceFailuresOf(s *store) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maintenanceFailures
}

func TestCycleReturnsWhenTheRebuildRetryIsCancelled(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	s.flush()
	broken := filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl.gz")
	if err := os.WriteFile(broken, []byte("broken gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendPoisoned(t, s)
	s.flush()
	before := maintenanceFailuresOf(s)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		s.cycle(ctx, time.Now())
		close(done)
	}()
	waitFor(t, "the first failed rebuild attempt", func() bool {
		return maintenanceFailuresOf(s) > before
	})
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cycle did not return after the cancellation")
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready {
		t.Fatal("a cancelled rebuild left the index ready")
	}
}

func TestFirstCycleAfterStartDoesNotRebuild(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 2000)
	at := time.Now().Truncate(time.Hour)
	expired := at.AddDate(0, 0, -40)
	s.ObserveRecord(t.Context(), recordAt("old", expired))
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	s.flush()
	s.start(t.Context())
	ready(t, s)
	s.ioMu.Lock()
	afterScan := s.scanAttempts
	s.ioMu.Unlock()
	expiredFile := filepath.Join(dir, expired.Local().Format(dayLayout)+".jsonl")
	waitFor(t, "the first cycle to delete the expired day", func() bool {
		_, err := os.Stat(expiredFile)
		return os.IsNotExist(err)
	})
	s.flush()
	s.ioMu.Lock()
	afterCycle := s.scanAttempts
	s.ioMu.Unlock()
	if afterScan != 1 || afterCycle != 1 {
		t.Fatalf("the start scan and its first cycle ran %d then %d scans, expected exactly one", afterScan, afterCycle)
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; !status.Ready {
		t.Fatal("the index is not ready after the first cycle")
	}
}

func TestProductionScanInterleavesWithHotReloadWritesAndCancel(t *testing.T) {
	s := newStore(t, t.TempDir(), 100000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 200 {
			s.ObserveRecord(context.Background(), recordAt("w-"+strconv.Itoa(i), at))
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 50 {
			s.activate(context.Background(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 100000 - i}, uint64(2+i))
		}
	}()
	go func() {
		defer wg.Done()
		for range 5 {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			_ = s.scan(ctx)
			cancel()
		}
	}()
	wg.Wait()
	if err := s.scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.flush()
	items, weight := s.pendingItems()
	if items != 0 || weight != 0 {
		t.Fatalf("occupancy after the interleave items=%d weight=%d", items, weight)
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; !status.Ready {
		t.Fatal("the index is not ready after the interleave")
	}
}

func TestRebuildWithWritesAcrossTheBoundaryMatchesARescan(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	at := time.Now().Truncate(time.Hour).AddDate(0, 0, -1)
	day := at.Local().Format(dayLayout)
	g := newGate(t, s)
	g.hold()
	for i := range 8 {
		s.ObserveRecord(t.Context(), recordAt("before-"+strconv.Itoa(i), at))
	}
	g.awaitReached(t)
	initials, err := s.scanBoundary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	history, results, err := s.replay(t.Context(), initials)
	if err != nil {
		t.Fatal(err)
	}
	s.commitLayout(results)
	reply, err := s.submitInstall(t.Context(), history)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		s.ObserveRecord(t.Context(), recordAt("after-"+strconv.Itoa(i), at.Add(time.Second)))
	}
	g.open()
	select {
	case err := <-reply:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the install reply did not arrive")
	}
	s.flush()
	rows := allCalls(t, s)
	if len(rows) != 16 {
		t.Fatalf("rows across the boundary %d", len(rows))
	}
	seen := map[string]int{}
	for _, row := range rows {
		seen[row.Record.CallID]++
	}
	for i := range 8 {
		for _, prefix := range []string{"before-", "after-"} {
			id := prefix + strconv.Itoa(i)
			if seen[id] != 1 {
				t.Fatalf("record %s appears %d times", id, seen[id])
			}
		}
	}
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, rebuilt) != visibleIdentity(t, s) {
		t.Fatal("the rebuilt index and a rescan of the final directory disagree")
	}
	positions := absolutePositions(t, s, day)
	rescanned := absolutePositions(t, rebuilt, day)
	if len(positions) != 16 || len(rescanned) != 16 {
		t.Fatalf("absolute positions %d and %d", len(positions), len(rescanned))
	}
	for id, offset := range positions {
		if rescanned[id] != offset {
			t.Fatalf("record %s moved from %d to %d", id, offset, rescanned[id])
		}
	}
}

func deepSize(v reflect.Value, seen map[uintptr]bool) int64 {
	switch v.Kind() {
	case reflect.String:
		return 16 + int64(v.Len())
	case reflect.Pointer:
		if v.IsNil() {
			return 0
		}
		if seen[v.Pointer()] {
			return 0
		}
		seen[v.Pointer()] = true
		return 8 + deepSize(v.Elem(), seen)
	case reflect.Slice:
		if v.IsNil() {
			return 0
		}
		total := 24 + int64(v.Len())*int64(v.Type().Elem().Size()) //nolint:gosec
		for i := range v.Len() {
			total += deepSize(v.Index(i), seen)
		}
		return total
	case reflect.Map:
		if v.IsNil() {
			return 0
		}
		total := int64(8)
		for _, key := range v.MapKeys() {
			total += deepSize(key, seen) + deepSize(v.MapIndex(key), seen)
		}
		return total
	case reflect.Struct:
		var total int64
		for i := range v.NumField() {
			if v.Type().Field(i).PkgPath != "" {
				continue
			}
			total += deepSize(v.Field(i), seen)
		}
		return total
	case reflect.Interface:
		if v.IsNil() {
			return 16
		}
		return 16 + deepSize(v.Elem(), seen)
	default:
		return int64(v.Type().Size()) //nolint:gosec
	}
}

func measuredRatio(t *testing.T, r contract.Record, day string) float64 {
	t.Helper()
	loc := ledgerapi.Summary{Day: day}
	entry := deriveEntry(r, loc, dayState{generation: 1})
	encoded, err := json.Marshal(envelope{Version: 1, Record: r})
	if err != nil {
		t.Fatal(err)
	}
	line := int64(len(encoded)) + 1
	var derived reflect.Value
	switch {
	case entry.summary != nil:
		derived = reflect.ValueOf(*entry.summary)
	case entry.event != nil:
		derived = reflect.ValueOf(*entry.event)
	default:
		t.Fatal("the record derived neither a summary nor an event")
	}
	size := deepSize(derived, map[uintptr]bool{})
	return float64(size) / float64(line)
}

const frozenMemoryRatioGuard = 3

var frozenShapeRatios = map[string]float64{
	"long-model": 0.999,
	"wide":       1.226,
	"dense":      1.620,
	"small":      0.969,
}

func TestDerivedEntryMemoryRatioStaysUnderTheFrozenGuard(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	day := at.Local().Format(dayLayout)
	long := strings.Repeat("m", 64<<10)
	wide := recordAt("wide", at)
	wide.Call.Model = long
	for range 64 {
		wide.Call.Attempts = append(wide.Call.Attempts, contract.AttemptRecord{
			Account: long[:16], Marks: []contract.FailureMark{contract.FailureMark(long[16:32])}, Usage: contract.Usage{"in": {Value: 1}, "out": {Value: 2}},
		})
	}
	dense := recordAt("dense", at)
	dense.Usage = contract.Usage{}
	for i := range 512 {
		dense.Usage["k"+strconv.Itoa(i)] = contract.Quantity{Value: float64(i)}
		dense.Call.Attempts = append(dense.Call.Attempts, contract.AttemptRecord{Account: "a" + strconv.Itoa(i)})
	}
	small := recordAt("small", at)
	shapes := []struct {
		name   string
		record contract.Record
	}{
		{"long-model", func() contract.Record { r := recordAt("long", at); r.Call.Model = long; return r }()},
		{"wide", wide},
		{"dense", dense},
		{"small", small},
	}
	var worst float64
	var violations []string
	for _, shape := range shapes {
		ratio := measuredRatio(t, shape.record, day)
		if ratio > worst {
			worst = ratio
		}
		frozen, ok := frozenShapeRatios[shape.name]
		if !ok {
			violations = append(violations, "shape "+shape.name+" has no frozen ratio")
			continue
		}
		if ratio > 1.5*frozen {
			violations = append(violations, shape.name+" ratio "+strconv.FormatFloat(ratio, 'f', 3, 64)+" exceeds its frozen guard "+strconv.FormatFloat(1.5*frozen, 'f', 3, 64))
		}
		t.Logf("%s ratio %.3f guard %.3f", shape.name, ratio, 1.5*frozen)
	}
	if len(violations) > 0 {
		t.Fatalf("per-shape memory guards exceeded; re-freeze and report: %v", violations)
	}
	if worst > 8 {
		t.Fatalf("the measured ratio %.3f exceeds the reporting threshold 8", worst)
	}
	if worst > frozenMemoryRatioGuard {
		t.Fatalf("the measured ratio %.3f exceeds the frozen global guard k=%d; re-freeze the guard and report it", worst, frozenMemoryRatioGuard)
	}
}
