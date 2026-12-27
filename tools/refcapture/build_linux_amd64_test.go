//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExportDrainsArchivePadding(t *testing.T) {
	scratch, _ := buildStandins(t)

	git := filepath.Join(scratch, "bin", "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\nexec /usr/bin/tar -b 4096 -cf - --files-from /dev/null\n"), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := export(ctx, "unused-local-reference", t.TempDir()); err != nil {
		t.Fatalf("export must drain trailing archive padding before waiting: %v", err)
	}
}

func TestBuildCancellationStopsDescendantsBeforeCleanup(t *testing.T) {
	requireBuildScope(t)
	scratch, marker := buildStandins(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, "unused-local-reference", filepath.Join(scratch, "samples"), true) }()
	child, parent, tmp := waitForCompiler(t, marker, done)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled build succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("canceled build did not return")
	}
	assertBuildCleaned(t, child, parent, tmp)
}

func TestBuildSignalsStopDescendantsBeforeCleanup(t *testing.T) {
	requireBuildScope(t)
	binary := filepath.Join(t.TempDir(), "refcapture")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".") //nolint:gosec
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build refcapture: %v\n%s", err, out)
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			scratch, marker := buildStandins(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "-reference", "unused-local-reference", "-out", filepath.Join(scratch, "samples"), "-check") //nolint:gosec

			cmd.WaitDelay = time.Second
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			child, parent, tmp := waitForCompiler(t, marker, done)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 1 {
					t.Errorf("signal must return a capture failure after cleanup: %v\n%s", err, &output)
				}
			case <-ctx.Done():
				t.Fatal("signaled capture did not return")
			}
			assertBuildCleaned(t, child, parent, tmp)
		})
	}
}

func requireBuildScope(t *testing.T) {
	t.Helper()
	for _, binary := range []string{"systemd-run", "systemctl"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("reference build integration requires %s: %v", binary, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	probe := exec.CommandContext(ctx, "systemd-run", "--user", "--scope", "-q", "-p", "MemoryMax=8G", "-p", "MemorySwapMax=0", "true")
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("reference build integration requires a usable user systemd scope (prerequisite probe): %v: %s", err, out)
	}
}

func buildStandins(t *testing.T) (scratch, marker string) {
	t.Helper()
	scratch = t.TempDir()
	bin := filepath.Join(scratch, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(scratch, "started")
	for name, script := range map[string]string{
		"git": "#!/bin/sh\nexec /usr/bin/tar cf - --files-from /dev/null\n",
		"go":  "#!/bin/sh\nsleep 600 &\nprintf '%s\\n%s\\n%s\\n' \"$!\" \"$$\" \"$PWD\" > \"$REFCAPTURE_TEST_MARKER\"\nwait\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil { //nolint:gosec
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("REFCAPTURE_TEST_MARKER", marker)
	t.Setenv("TMPDIR", scratch)
	return scratch, marker
}

func waitForCompiler(t *testing.T, marker string, done <-chan error) (child, parent int, tmp string) {
	t.Helper()
	var fields []string
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
ready:
	for {
		select {
		case err := <-done:
			t.Fatalf("build did not start: %v", err)
		case <-timer.C:
			t.Fatal("timed out waiting for compiler stand-in")
		case <-tick.C:
			b, err := os.ReadFile(marker) //nolint:gosec
			if err == nil {
				fields = strings.Fields(string(b))
				if len(fields) == 3 {
					break ready
				}
			}
		}
	}
	child, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	parent, err = strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}
	cg, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(child), "cgroup"))
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Base(strings.TrimSpace(string(cg)))
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(cleanupCtx, "systemctl", "--user", "stop", unit).CombinedOutput(); err != nil && compilerRunning(child) { //nolint:gosec
			t.Errorf("stop own test scope: %v %s", err, out)
		}
		for _, pid := range []int{child, parent} {
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
				t.Error(err)
			}
		}
	})
	return child, parent, filepath.Dir(fields[2])
}

func assertBuildCleaned(t *testing.T, child, parent int, tmp string) {
	t.Helper()
	if compilerRunning(child) || compilerRunning(parent) {
		t.Error("build descendant remains live after run returned")
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("temporary directory was not cleaned up: %v", err)
	}
}

func compilerRunning(pid int) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		return true
	}

	_, tail, ok := strings.Cut(string(b), ") ")
	return !ok || !strings.HasPrefix(tail, "Z ")
}
