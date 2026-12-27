package reload_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	chatkind "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	"github.com/iomgaa-ycz/godwit/plugins/store/file"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
)

const (
	childModeEnv = "GODWIT_RELOAD_TEST_CHILD"
	childDirEnv  = "GODWIT_RELOAD_TEST_DIR"
	childTimeout = 30 * time.Second

	callerKey = "sk-caller-reload-e2e"
	upKey     = "sk-upstream-reload-e2e"
	chatBody  = `{"model":"test-model","messages":[{"role":"user","content":"hi"}]}`
	chatReply = `{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"ok","role":"assistant"}}],` +
		`"created":1,"id":"x","model":"test-model","object":"chat.completion",` +
		`"usage":{"completion_tokens":1,"prompt_tokens":2,"total_tokens":3}}`
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(childModeEnv); mode != "" {
		os.Exit(runChild(mode, os.Getenv(childDirEnv)))
	}
	os.Exit(m.Run())
}

func runChild(mode, dir string) int {
	release, err := filekit.Lock(filepath.Join(dir, "state.json"))
	if err != nil {
		say("failed: " + err.Error())
		return 1
	}
	say("locked")
	if mode == "hold" {
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			say("failed: " + err.Error())
			return 1
		}
	}
	if err := release(); err != nil {
		say("failed: " + err.Error())
		return 1
	}
	return 0
}

func say(line string) {
	if _, err := os.Stdout.WriteString(line + "\n"); err != nil {
		os.Exit(3)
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

func canLock(t *testing.T, dir string) (bool, string) {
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

func holdInChild(t *testing.T, dir string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), childTimeout)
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
		if err := stdin.Close(); err != nil {
			t.Errorf("close the child's input: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("the child did not end well: %v", err)
		}
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("the child said %q (%v), want \"locked\"", line, err)
	}
}

type world struct {
	t     *testing.T
	rt    *pluginrt.Runtime
	eng   *engine.Engine
	saver *persist.Saver
	opts  engine.Options
	dir   string
}

func entries(t *testing.T, dir string) []pluginrt.Entry {
	t.Helper()
	cfg := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return []pluginrt.Entry{
		{ID: openaichat.ID},
		{ID: statickeys.ID, Config: cfg(map[string]any{"keys": []map[string]string{{"id": "lab", "key": callerKey}}})},
		{ID: chatkind.ID},
		{ID: openaicompat.ID},
		{ID: file.ID, Config: cfg(map[string]string{"dir": dir})},
	}
}

func newWorld(t *testing.T, dir string) *world {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+upKey {
			t.Errorf("the fake upstream got the authorization %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, chatReply); err != nil {
			t.Errorf("the fake upstream: %v", err)
		}
	}))
	t.Cleanup(up.Close)

	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	rt, err := pluginrt.New(contract.Registered(), g, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := rt.Stop(ctx); err != nil {
			t.Errorf("stop the runtime: %v", err)
		}
	})
	es := entries(t, dir)
	if err := rt.Reconcile(es); err != nil {
		t.Fatal(err)
	}
	if err := rt.CheckActive(es); err != nil {
		t.Fatal(err)
	}
	table, err := account.New([]account.Account{{
		ID: "a1", Adapter: openaicompat.Name, Models: []string{"test-model"},
		Credential: contract.NewCredential([]byte(upKey)),
		Settings:   json.RawMessage(`{"base_url":"` + up.URL + `"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	saver := persist.NewSaver(rt, table, g, log)
	if _, err := saver.Restore(context.Background(), false, time.Now()); err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(rt, table, saver, g, log, engine.Options{}, es)
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, rt: rt, eng: eng, saver: saver, dir: dir}
}

func (w *world) call() int {
	w.t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, openaichat.Path, strings.NewReader(chatBody))
	r.Header.Set("Authorization", "Bearer "+callerKey)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.eng.ServeHTTP(rec, r)
	return rec.Code
}

func (w *world) reload(dir string) error {
	return w.eng.Reload(context.Background(), engine.ReplaceConfig(entries(w.t, dir), w.opts)) //nolint:wrapcheck
}

func (w *world) gen() uint64 {
	set, release := w.rt.Acquire()
	defer release()
	return set.Gen()
}

func (w *world) retired() {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		for _, s := range w.rt.Statuses() {
			busy = busy || len(s.Retiring) > 0
		}
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatal("an old plugin instance is still not cleaned up after 10 seconds")
}

func wantLocked(t *testing.T, dir, when string) {
	t.Helper()
	if ok, out := canLock(t, dir); ok {
		t.Errorf("%s: another process took the lock on %s (%q)", when, dir, out)
	}
}

func TestReloadToADirectoryAnotherProcessHolds(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	w := newWorld(t, dirA)
	holdInChild(t, dirB)
	gen := w.gen()

	err := w.reload(dirB)
	if err == nil {
		t.Fatal("Reload took a directory another process holds")
	}
	realB, evalErr := filepath.EvalSymlinks(dirB)
	if evalErr != nil {
		t.Fatal(evalErr)
	}
	for _, want := range []string{`plugin "file" rolled back`, "another Godwit process is using the state directory", realB} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q: %v", want, err)
		}
	}
	if got := w.gen(); got != gen {
		t.Errorf("the plugin set is generation %d, want %d", got, gen)
	}
	if status := w.call(); status != http.StatusOK {
		t.Errorf("a call after the refusal: status %d", status)
	}
	wantLocked(t, dirA, "after the refusal")

	if err := w.saver.Final(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dirA, "state.json")); err != nil {
		t.Errorf("the old store did not write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something was written in the directory another process holds: %v", err)
	}
}

func TestReloadToADirectoryThatDoesNotWork(t *testing.T) {
	tmp := t.TempDir()
	unwritable := filepath.Join(tmp, "unwritable")
	if err := os.Mkdir(unwritable, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(unwritable, 0o700); err != nil { //nolint:gosec
			t.Error(err)
		}
	})
	for _, tc := range []struct {
		name, dir string
		root      bool
	}{
		{"not there", filepath.Join(tmp, "missing"), false},
		{"takes no files", unwritable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.root && os.Geteuid() == 0 {
				t.Skip("root writes to a directory with no write permission")
			}
			w := newWorld(t, t.TempDir())
			gen := w.gen()
			err := w.reload(tc.dir)
			if err == nil || !strings.Contains(err.Error(), `plugin "file" rolled back`) || !strings.Contains(err.Error(), tc.dir) {
				t.Fatalf("Reload = %v, want the file plugin's rollback naming %s", err, tc.dir)
			}
			if got := w.gen(); got != gen {
				t.Errorf("the plugin set is generation %d, want %d", got, gen)
			}
			if status := w.call(); status != http.StatusOK {
				t.Errorf("a call after the refusal: status %d", status)
			}
			if err := w.reload(w.dir); err != nil {
				t.Errorf("a Reload that changes nothing after the refusal: %v", err)
			}
		})
	}
}

func TestReloadToTheSameDirectorySpelledAnotherWay(t *testing.T) {
	for _, spell := range []struct {
		name  string
		write func(t *testing.T, dir string) string
	}{
		{"a slash at the end", func(_ *testing.T, dir string) string { return dir + "/" }},
		{"a symbolic link", func(t *testing.T, dir string) string {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(dir, link); err != nil {
				t.Fatal(err)
			}
			return link
		}},
	} {
		t.Run(spell.name, func(t *testing.T) {
			dir := t.TempDir()
			w := newWorld(t, dir)
			wantLocked(t, dir, "before the Reload")
			gen := w.gen()

			if err := w.reload(spell.write(t, dir)); err != nil {
				t.Fatalf("Reload: %v", err)
			}
			if got := w.gen(); got != gen+1 {
				t.Errorf("the plugin set is generation %d, want %d: the file plugin is a new instance", got, gen+1)
			}
			wantLocked(t, dir, "after the Reload, with the old instance still there")
			w.retired()
			wantLocked(t, dir, "after the old instance was cleaned up")
			if status := w.call(); status != http.StatusOK {
				t.Errorf("a call after the Reload: status %d", status)
			}
			if _, err := os.Stat(filepath.Join(dir, "state.json")); err != nil {
				t.Errorf("the state was not saved into the new instance: %v", err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := w.rt.Stop(ctx); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if ok, out := canLock(t, dir); !ok {
				t.Errorf("the lock is still held after both instances were cleaned up: %q", out)
			}
		})
	}
}
