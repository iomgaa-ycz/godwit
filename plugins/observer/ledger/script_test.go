package ledger

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type scriptOp struct {
	kind string
	day  int
	id   string
	max  int
}

func newScriptStore(t *testing.T) *store {
	t.Helper()
	s, err := openStore(config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	s.pipe.commandSlots = 1024
	scanned(t, s)
	return s
}

func runScript(t *testing.T, s *store, base time.Time, ops []scriptOp, batch bool) []string {
	t.Helper()
	var failures []string
	g := newGate(t, s)
	if batch {
		g.hold()
	}
	var replies []<-chan error
	version := uint64(100)
	for _, op := range ops {
		day := base.AddDate(0, 0, op.day).Local().Format(dayLayout)
		switch op.kind {
		case "write":
			s.ObserveRecord(context.Background(), recordAt(op.id, base.AddDate(0, 0, op.day)))
		case "stage":
			if _, err := s.stageDay(t.Context(), day); err != nil {
				failures = append(failures, "stage: "+err.Error())
			}
		case "compress":
			if err := s.compressDay(t.Context(), day); err != nil {
				failures = append(failures, "compress: "+err.Error())
			}
		case "delete":
			if err := s.deleteDay(t.Context(), day); err != nil {
				failures = append(failures, "delete: "+err.Error())
			}
		case "hot":
			version++
			s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: op.max, MaxLineMiB: 2}, version)
		case "pending":
			raw := filepath.Join(s.dir, day+".jsonl")
			previous, readErr := os.ReadFile(raw) //nolint:gosec
			if readErr == nil {
				if err := os.Remove(raw); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(raw, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(raw, "keep"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := s.deleteDay(t.Context(), day); err != nil {
				failures = append(failures, "pending")
			}
			if err := os.RemoveAll(raw); err != nil {
				t.Fatal(err)
			}
			if readErr == nil {
				if err := os.WriteFile(raw, previous, 0o600); err != nil { //nolint:gosec
					t.Fatal(err)
				}
			}
		case "maintain":
			s.mu.Lock()
			before := s.maintenanceFailures
			s.mu.Unlock()
			s.maintain(t.Context(), base.AddDate(0, 0, op.day))
			s.mu.Lock()
			after := s.maintenanceFailures
			s.mu.Unlock()
			if after != before {
				failures = append(failures, "maintain")
			}
		case "retry":
			broken := filepath.Join(s.dir, day+".jsonl.gz")
			previous, readErr := os.ReadFile(broken) //nolint:gosec
			if err := os.WriteFile(broken, []byte("broken gzip"), 0o600); err != nil {
				t.Fatal(err)
			}
			initials, err := s.scanBoundary(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.replay(t.Context(), initials); err != nil {
				failures = append(failures, "retry")
			}
			if readErr != nil {
				if err := os.Remove(broken); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(broken, previous, 0o600); err != nil { //nolint:gosec
				t.Fatal(err)
			}
			initials, err = s.scanBoundary(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			history, results, err := s.replay(t.Context(), initials)
			if err != nil {
				failures = append(failures, "retry-second")
				continue
			}
			s.commitLayout(results)
			reply, err := s.submitInstall(t.Context(), history)
			if err != nil {
				t.Fatal(err)
			}
			replies = append(replies, reply)
		case "rebuild":
			initials, err := s.scanBoundary(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			history, results, err := s.replay(t.Context(), initials)
			if err != nil {
				failures = append(failures, "replay: "+err.Error())
				continue
			}
			s.commitLayout(results)
			reply, err := s.submitInstall(t.Context(), history)
			if err != nil {
				t.Fatal(err)
			}
			replies = append(replies, reply)
		default:
			t.Fatalf("unknown script operation %q", op.kind)
		}
		if !batch {
			s.flush()
		}
	}
	if batch {
		g.open()
	}
	s.flush()
	for _, reply := range replies {
		select {
		case err := <-reply:
			if err != nil {
				t.Fatalf("install reply: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("install reply did not arrive")
		}
	}
	return failures
}

func handwrittenScripts() [][]scriptOp {
	return [][]scriptOp{
		{
			{kind: "write", day: -2, id: "e1"},
			{kind: "write", day: 0, id: "k1"},
			{kind: "stage", day: -2},
			{kind: "compress", day: -2},
			{kind: "delete", day: -2},
			{kind: "write", day: -2, id: "e2"},
			{kind: "hot", max: 1},
			{kind: "hot", max: 1000},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -1, id: "t1"},
			{kind: "write", day: -1, id: "t2"},
			{kind: "write", day: -1, id: "t3"},
			{kind: "hot", max: 2},
			{kind: "write", day: -1, id: "t4"},
			{kind: "hot", max: 1000},
			{kind: "stage", day: -1},
			{kind: "compress", day: -1},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -3, id: "r1"},
			{kind: "stage", day: -3},
			{kind: "write", day: -3, id: "r2"},
			{kind: "stage", day: -3},
			{kind: "compress", day: -3},
			{kind: "delete", day: -3},
			{kind: "write", day: -3, id: "r3"},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -1, id: "c1"},
			{kind: "write", day: -1, id: "c2"},
			{kind: "write", day: -1, id: "c3"},
			{kind: "write", day: -1, id: "c4"},
			{kind: "hot", max: 2},
			{kind: "write", day: -1, id: "c5"},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -40, id: "x1"},
			{kind: "write", day: 0, id: "y1"},
			{kind: "maintain", day: 0},
			{kind: "write", day: -40, id: "x2"},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -2, id: "d1"},
			{kind: "stage", day: -2},
			{kind: "compress", day: -2},
			{kind: "retry", day: -2},
			{kind: "write", day: -2, id: "d2"},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -1, id: "h1"},
			{kind: "hot", max: 1},
			{kind: "write", day: -1, id: "h2"},
			{kind: "hot", max: 1000},
			{kind: "stage", day: -1},
			{kind: "write", day: -1, id: "h3"},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -2, id: "q1"},
			{kind: "stage", day: -2},
			{kind: "compress", day: -2},
			{kind: "pending", day: -2},
			{kind: "write", day: -2, id: "q2"},
			{kind: "rebuild"},
		},
		{
			{kind: "write", day: -2, id: "p1"},
			{kind: "stage", day: -2},
			{kind: "compress", day: -2},
			{kind: "delete", day: -2},
			{kind: "write", day: -2, id: "p2"},
			{kind: "stage", day: -2},
			{kind: "delete", day: -2},
			{kind: "write", day: -2, id: "p3"},
			{kind: "retry", day: -2},
			{kind: "rebuild"},
		},
	}
}

func randomScripts(count int) [][]scriptOp {
	rng := rand.New(rand.NewSource(20261211)) //nolint:gosec
	kinds := []string{"write", "write", "write", "stage", "compress", "delete", "hot", "rebuild", "maintain", "retry"}
	scripts := make([][]scriptOp, 0, count)
	for range count {
		ops := make([]scriptOp, 0, 8)
		for range 3 + rng.Intn(6) {
			ops = append(ops, scriptOp{
				kind: kinds[rng.Intn(len(kinds))],
				day:  -2 + rng.Intn(3),
				id:   "r" + strconv.Itoa(rng.Intn(1000)),
				max:  1 + rng.Intn(50),
			})
		}
		scripts = append(scripts, ops)
	}
	return scripts
}

func TestScriptOrderIsIndependentOfExecutionSchedule(t *testing.T) {
	base := time.Now().Truncate(time.Hour)
	scripts := append(handwrittenScripts(), randomScripts(200)...)
	for i, ops := range scripts {
		batch := newScriptStore(t)
		step := newScriptStore(t)
		batchFailures := runScript(t, batch, base, ops, true)
		stepFailures := runScript(t, step, base, ops, false)
		if fmt.Sprint(batchFailures) != fmt.Sprint(stepFailures) {
			t.Fatalf("script %d produced different operation failures: %v and %v", i, batchFailures, stepFailures)
		}
		if dumpIndex(t, batch) != dumpIndex(t, step) {
			t.Fatalf("script %d diverged between batched and stepped execution: %+v", i, ops)
		}
	}
}

func TestConcurrentRunMatchesARescanOfTheFinalDirectory(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	base := time.Now().Truncate(time.Hour).AddDate(0, 0, -1)
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 250 {
				s.ObserveRecord(context.Background(), recordAt(fmt.Sprintf("w%d-%03d", w, i), base.Add(time.Duration(i)*time.Millisecond)))
			}
		}()
	}
	wg.Wait()
	s.maintain(t.Context(), time.Now())
	s.flush()
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if status.CallsTrimmed || status.CallsTrimmedCount != 0 {
		t.Fatalf("fixture trimmed the index: %+v", status)
	}
	online := visibleIdentity(t, s)
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if got := visibleIdentity(t, rebuilt); got != online {
		t.Fatalf("online index and a rescan of the final directory disagree")
	}
}
