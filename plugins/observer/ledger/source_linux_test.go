//go:build linux && amd64

package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func withDeniedSyscall(t *testing.T, number uint32, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		filter := []unix.SockFilter{
			{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
			{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: number},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EACCES)},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
		}
		program := unix.SockFprog{Len: 4, Filter: &filter[0]}
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			t.Error(err)
			return
		}
		_, _, errno := unix.Syscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program))) //nolint:gosec
		runtime.KeepAlive(filter)
		if errno != 0 {
			t.Error(errno)
			return
		}
		run()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("filesystem failure injection did not finish")
	}
}

func TestSourceRenameFailurePreservesRaw(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	at := time.Now().AddDate(0, 0, -1)
	day := at.Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt("rename-failed", at))
	withDeniedSyscall(t, unix.SYS_RENAMEAT, func() {
		if err := s.compressDay(t.Context(), day); !errors.Is(err, unix.EACCES) {
			t.Errorf("rename error: %v", err)
		}
	})
	if _, err := os.Stat(filepath.Join(s.dir, day+".jsonl")); err != nil {
		t.Fatal(err)
	}
	assertRetainedRecords(t, s, []string{"rename-failed"}, 0)
	if err := s.compressDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	assertRetainedRecords(t, s, []string{"rename-failed"}, 0)
}

func TestPublishedSourceRemovalFailureAndRestart(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	at := time.Now().AddDate(0, 0, -1)
	day := at.Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt("published", at))
	staged, err := s.stageDay(t.Context(), day)
	if err != nil {
		t.Fatal(err)
	}
	withDeniedSyscall(t, unix.SYS_UNLINKAT, func() {
		if err := s.compressDay(t.Context(), day); !errors.Is(err, unix.EACCES) {
			t.Errorf("remove error: %v", err)
		}
	})
	if !s.days[day].sourcePacked {
		t.Fatal("archive was not published")
	}
	if _, err := os.Stat(filepath.Join(s.dir, staged.source)); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(t.Context(), recordAt("late", at.Add(time.Second)))
	s.stop()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, rebuilt)
	assertRetainedRecords(t, rebuilt, []string{"published", "late"}, 0)
	for range 2 {
		if err := rebuilt.compressDay(t.Context(), day); err != nil {
			t.Fatal(err)
		}
	}
	assertRetainedRecords(t, rebuilt, []string{"published", "late"}, 0)
	if _, err := os.Stat(filepath.Join(s.dir, staged.source)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source remains: %v", err)
	}
	if status := query(t, rebuilt, ledgerapi.Request{Kind: "status"}).Status; status.SkippedLines != 0 {
		t.Fatalf("status: %+v", status)
	}
}
