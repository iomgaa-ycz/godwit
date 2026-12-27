package file

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	childModeEnv = "GODWIT_FILE_TEST_CHILD"
	childDirEnv  = "GODWIT_FILE_TEST_DIR"

	childTimeout = 30 * time.Second
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(childModeEnv); mode != "" {
		os.Exit(runChild(mode, os.Getenv(childDirEnv)))
	}
	os.Exit(m.Run())
}

func runChild(mode, dir string) int {
	cfg, err := json.Marshal(map[string]string{"dir": dir})
	if err != nil {
		say("failed: " + err.Error())
		return 1
	}
	c := &fakeCtx{cfg: cfg, reg: &fakeRegistry{}}
	if err := apply(c); err != nil {
		say("failed: " + err.Error())
		return 1
	}
	say("applied")
	if mode == "hold" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			say("failed: " + err.Error())
			return 1
		}
	}
	return 0
}

func say(line string) {
	if _, err := os.Stdout.WriteString(line + "\n"); err != nil {
		os.Exit(3)
	}
}

func setMode(t *testing.T, dir string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

func childCommand(ctx context.Context, t *testing.T, mode, dir string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe) //nolint:gosec

	cmd.Env = append(os.Environ(), childModeEnv+"="+mode, childDirEnv+"="+dir,
		"GORACE="+strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func tryInChild(t *testing.T, dir string) (bool, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), childTimeout)
	defer cancel()
	b, err := childCommand(ctx, t, "try", dir).CombinedOutput()
	out := strings.TrimSpace(string(b))
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true, out
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return false, out
	default:
		t.Fatalf("child on %s: %v, output %q", dir, err, out)
		return false, ""
	}
}

func holdInChild(t *testing.T, dir string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), childTimeout)
	t.Cleanup(cancel)
	cmd := childCommand(ctx, t, "hold", dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Errorf("close the child's input: %v", err)
		}
		killChild(t, cmd)
	})
	line := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Scan()
		line <- sc.Text()
	}()
	select {
	case got := <-line:
		if got != "applied" {
			t.Fatalf("child said %q, want \"applied\"", got)
		}
	case <-time.After(childTimeout):
		t.Fatal("the child did not take the lock in time")
	}
	return cmd
}

func killChild(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if cmd.ProcessState != nil {
		return
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("kill the child: %v", err)
	}
	var ee *exec.ExitError
	if err := cmd.Wait(); err != nil && !errors.As(err, &ee) {
		t.Errorf("wait for the child: %v", err)
	}
}

func applyOn(t *testing.T, dir string) (*fakeCtx, error) {
	t.Helper()
	cfg, err := json.Marshal(map[string]string{"dir": dir})
	if err != nil {
		t.Fatal(err)
	}
	c, err := applyConfig(string(cfg))
	t.Cleanup(c.dispose)
	return c, err
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func realPath(t *testing.T, dir string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSecondProcessIsRefused(t *testing.T) {
	dir := t.TempDir()
	if _, err := applyOn(t, dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	ok, out := tryInChild(t, dir)
	if ok {
		t.Fatalf("a second process applied on a locked directory: %q", out)
	}
	lockFile := filepath.Join(realPath(t, dir), "state.json.lock")
	for _, want := range []string{"another Godwit process is using the state directory", lockFile} {
		if !strings.Contains(out, want) {
			t.Errorf("the child's error %q lacks %q", out, want)
		}
	}

	if got := dirNames(t, dir); !slices.Equal(got, []string{"state.json.lock"}) {
		t.Errorf("directory holds %v, want only state.json.lock", got)
	}
}

func TestLockIsFreeAfterACrash(t *testing.T) {
	dir := t.TempDir()
	child := holdInChild(t, dir)
	if _, err := applyOn(t, dir); err == nil || !strings.Contains(err.Error(), "another Godwit process") {
		t.Fatalf("Apply while the child holds the lock: error %v, want one saying another process holds it", err)
	}
	killChild(t, child)
	if _, err := applyOn(t, dir); err != nil {
		t.Fatalf("Apply after the child was killed: %v", err)
	}
}

func TestInstancesInOneProcessShareTheLock(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	first, err := applyOn(t, dir)
	if err != nil {
		t.Fatalf("Apply on the path: %v", err)
	}
	second, err := applyOn(t, link)
	if err != nil {
		t.Fatalf("Apply on the link, while the first holds the lock: %v", err)
	}
	if ok, out := tryInChild(t, dir); ok {
		t.Fatalf("another process applied while two instances held the lock: %q", out)
	}
	first.dispose()
	if ok, out := tryInChild(t, dir); ok {
		t.Fatalf("another process applied after one of two instances was cleaned up: %q", out)
	}
	second.dispose()
	if ok, out := tryInChild(t, dir); !ok {
		t.Fatalf("another process could not apply after both instances were cleaned up: %s", out)
	}
}

func TestApplyOnAnUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root is not stopped by a read-only directory")
	}
	for name, c := range map[string]struct {
		lockFileThere bool
		wants         []string
		files         []string
		cleanups      int
	}{
		"no lock file": {
			false, []string{"lock the state directory", "state.json.lock", "permission denied"}, nil, 0,
		},
		"with lock file": {
			true, []string{"write a probe file in", "create", "permission denied"}, []string{"state.json.lock"}, 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if c.lockFileThere {
				writeFile(t, filepath.Join(dir, "state.json.lock"), nil)
			}
			setMode(t, dir, 0o500)
			t.Cleanup(func() { setMode(t, dir, 0o700) })
			if err := os.WriteFile(filepath.Join(dir, "try"), nil, 0o600); err == nil {
				t.Skip("the filesystem does not enforce the read-only directory")
			}

			ctx, err := applyOn(t, dir)
			if err == nil {
				t.Fatal("Apply succeeded on a read-only directory")
			}
			for _, want := range append(c.wants, realPath(t, dir)) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if ctx.reg.store != nil {
				t.Error("a store was registered")
			}
			if len(ctx.disposed) != c.cleanups {
				t.Fatalf("%d cleanups registered, want %d", len(ctx.disposed), c.cleanups)
			}
			if got := dirNames(t, dir); !slices.Equal(got, c.files) && (len(got) != 0 || len(c.files) != 0) {
				t.Errorf("directory holds %v after the failure, want %v", got, c.files)
			}
			if c.lockFileThere {
				if ok, out := tryInChild(t, dir); ok {
					t.Fatalf("another process applied before the cleanup ran: %q", out)
				}
			}
			ctx.dispose()
			setMode(t, dir, 0o700)
			if ok, out := tryInChild(t, dir); !ok {
				t.Errorf("another process could not apply after the cleanup: %s", out)
			}
		})
	}
}

func TestProbeLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := applyOn(t, dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := dirNames(t, dir); !slices.Equal(got, []string{"state.json.lock"}) {
		t.Errorf("directory holds %v, want only state.json.lock", got)
	}
}

func TestLinkMovedWhileRunningKeepsTheLockedDirectory(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "current")
	if err := os.Symlink(a, link); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	c, err := applyOn(t, link)
	if err != nil {
		t.Fatalf("Apply on the link to a: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}

	s := c.reg.store
	if err := s.Save(t.Context(), sampleState()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := dirNames(t, a); !slices.Equal(got, []string{"state.json", "state.json.lock"}) {
		t.Errorf("a, the directory locked, holds %v, want state.json and state.json.lock", got)
	}
	if got := dirNames(t, b); len(got) != 0 {
		t.Errorf("b, the directory the link points to now, holds %v, want nothing", got)
	}
	got, err := s.Load(t.Context())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sameState(t, got, sampleState())
}
