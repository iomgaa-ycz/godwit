package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
)

func pipedInput(t *testing.T, text string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	write(t, path, text)
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func offlineDeployment(t *testing.T) (config, stateDir string) {
	t.Helper()
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile("http://127.0.0.1:1")})
	stateDir = t.TempDir()
	write(t, d.config, readFile(t, d.config)+adminStateYAML(stateDir))
	return d.config, stateDir
}

func offline(t *testing.T, input string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, diagnostics bytes.Buffer
	code = adminOfflineCLI(t.Context(), args, pipedInput(t, input), &out, &diagnostics)
	return code, out.String(), diagnostics.String()
}

func openState(t *testing.T, dir string, check func(*store.Store)) {
	t.Helper()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	check(st)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOfflineInitCreatesTheFirstAdministratorOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		input string
	}{
		"username flag":     {[]string{"-username", "root"}, " pass word-1 \n"},
		"username on stdin": {nil, "root\r\n pass word-1 \r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			config, dir := offlineDeployment(t)
			args := append([]string{"init", "-config", config}, tc.args...)
			code, out, diagnostics := offline(t, tc.input, args...)
			if code != 0 || !strings.Contains(out, "administrator root created") || diagnostics != "" {
				t.Fatal(code, out, diagnostics)
			}
			openState(t, dir, func(st *store.Store) {
				user, ok := st.UserByUsername("root")
				match, err := store.VerifyPassword(" pass word-1 ", user.PasswordHash)
				if !ok || user.Role != store.RoleAdmin || user.MustChangePassword || !match || err != nil {
					t.Fatalf("user %+v match=%t err=%v", user.Actor(), match, err)
				}
			})
			code, out, diagnostics = offline(t, tc.input, args...)
			if code != exitFailure || out != "" || !strings.Contains(diagnostics, "already initialized") {
				t.Fatal("second init", code, out, diagnostics)
			}
			audit, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range audit {
				if strings.Contains(readFile(t, filepath.Join(dir, entry.Name())), "pass word-1") {
					t.Fatal("the password is stored in", entry.Name())
				}
			}
		})
	}
}

func TestOfflineResetPasswordRevokesTokensAndForcesAChange(t *testing.T) {
	config, dir := offlineDeployment(t)
	var token string
	openState(t, dir, func(st *store.Store) { token = issueAdminToken(t, st) })
	code, out, diagnostics := offline(t, "temporary-1\n", "reset-password", "-config", config, "-username", testAdminName)
	if code != 0 || !strings.Contains(out, "password of admin reset") || diagnostics != "" || strings.Contains(out, "temporary-1") {
		t.Fatal(code, out, diagnostics)
	}
	openState(t, dir, func(st *store.Store) {
		user, _ := st.UserByUsername(testAdminName)
		match, err := store.VerifyPassword("temporary-1", user.PasswordHash)
		if err != nil || !match || !user.MustChangePassword || user.AuthEpoch != 2 {
			t.Fatal(match, user.MustChangePassword, user.AuthEpoch, err)
		}
		if found := st.LookupToken(token, time.Now()); !found.Known || found.Active {
			t.Fatal("the reset kept a token")
		}
	})
	if code, _, diagnostics := offline(t, "temporary-1\n", "reset-password", "-config", config, "-username", "nobody"); code != exitFailure || !strings.Contains(diagnostics, "user not found") {
		t.Fatal(code, diagnostics)
	}
}

func TestOfflineCommandsRefuseBadInputWithoutEchoingIt(t *testing.T) {
	config, dir := offlineDeployment(t)
	const private = "private-looking-password"
	for name, tc := range map[string]struct {
		input string
		args  []string
		code  int
		want  string
	}{
		"no command":           {"", nil, exitUsage, "Usage of godwit"},
		"unknown command":      {"", []string{private}, exitUsage, "Usage of godwit"},
		"no config":            {"", []string{"init"}, exitUsage, "-config is required"},
		"no username":          {"", []string{"reset-password", "-config", config}, exitUsage, "-username is required"},
		"password argument":    {"", []string{"init", "-config", config, private}, exitUsage, "standard input only"},
		"password flag":        {"", []string{"init", "-config", config, "-password=" + private}, exitUsage, "unknown parameter"},
		"empty":                {"", []string{"init", "-config", config, "-username", "root"}, exitFailure, "password must be"},
		"short":                {"1234567\n", []string{"init", "-config", config, "-username", "root"}, exitFailure, "password must be"},
		"long":                 {strings.Repeat(private, 6), []string{"init", "-config", config, "-username", "root"}, exitFailure, "password must be"},
		"two lines":            {private + "\n" + private + "\n", []string{"init", "-config", config, "-username", "root"}, exitFailure, "exactly the password"},
		"only a password":      {private + "\n", []string{"init", "-config", config}, exitFailure, "exactly the password"},
		"reserved name":        {private + "\n", []string{"init", "-config", config, "-username", "system"}, exitFailure, "username is invalid"},
		"reset without a user": {private + "\n", []string{"reset-password", "-config", config, "-username", "root"}, exitFailure, "user not found"},
	} {
		t.Run(name, func(t *testing.T) {
			code, out, diagnostics := offline(t, tc.input, tc.args...)
			if code != tc.code || out != "" || !strings.Contains(diagnostics, tc.want) || strings.Contains(diagnostics, private) {
				t.Fatal(code, out, diagnostics)
			}
		})
	}
	openState(t, dir, func(st *store.Store) {
		if st.Initialized() {
			t.Fatal("a refused command created an administrator")
		}
	})
	plain := deploy(t, "127.0.0.1:0", allPlugins, nil)
	if code, _, diagnostics := offline(t, "x", "init", "-config", plain.config, "-username", "root"); code != exitFailure || !strings.Contains(diagnostics, "no admin section") {
		t.Fatal(code, diagnostics)
	}
}

const offlineHelperEnv = "GODWIT_TEST_OFFLINE_HELPER"

func TestOfflineHelperProcess(t *testing.T) {
	if os.Getenv(offlineHelperEnv) == "" {
		t.Skip("runs only as the child of the lock test")
	}
	if code := adminOfflineCLI(t.Context(), flag.Args(), os.Stdin, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func offlineProcess(t *testing.T, input string, args ...string) (output string, err error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestOfflineHelperProcess$", "--"}, args...)...) //nolint:gosec
	cmd.Env = append(os.Environ(), offlineHelperEnv+"=1")
	cmd.Stdin = strings.NewReader(input)
	combined, err := cmd.CombinedOutput()
	return string(combined), err
}

func TestOfflineCommandsNeedTheStoppedServer(t *testing.T) {
	config, _ := offlineDeployment(t)
	r := start(t, config)
	r.started(t)
	for _, args := range [][]string{{"init", "-config", config, "-username", "root"}, {"reset-password", "-config", config, "-username", "root"}} {
		if output, err := offlineProcess(t, "init-password-1\n", args...); err == nil || !strings.Contains(output, "stop the running server first") {
			t.Fatal(err, output)
		}
	}
	if err := r.stop(t, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if output, err := offlineProcess(t, "init-password-1\n", "init", "-config", config, "-username", "root"); err != nil {
		t.Fatal(err, output)
	}
}

func TestBootstrapNoticeIsShownAtEveryLogLevel(t *testing.T) {
	for _, level := range []string{"debug", "info", "warn", "error"} {
		t.Run(level, func(t *testing.T) {
			restoreDefaultLogger(t)
			config, dir := offlineDeployment(t)
			serve := func() string {
				t.Helper()
				stderr := &logBuf{}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if code := cli(ctx, []string{"serve", "-config", config, "-log-level", level}, io.Discard, stderr); code != 0 {
					t.Fatal(code, stderr)
				}
				return stderr.String()
			}
			output := serve()
			path := filepath.Join(dir, store.BootstrapTokenFile)
			token, expires, err := store.ReadBootstrapTokenFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatal("bootstrap token file mode", info.Mode(), err)
			}
			want := "godwit: no administrator exists yet; open /admin/ and enter the one-time token stored in " + path + " before " + expires.UTC().Format(time.RFC3339)
			if strings.Count(output, want) != 1 || strings.Contains(output, token) {
				t.Fatalf("notice missing or token shown: %s", output)
			}
			if logged := strings.Contains(output, `"msg":"management has no administrator yet"`); logged != (level == "debug" || level == "info") {
				t.Fatal("log record", output)
			}
			if code, _, diagnostics := offline(t, "init-password-1", "init", "-config", config, "-username", "root"); code != 0 {
				t.Fatal(diagnostics)
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("the bootstrap token outlived the initialization", err)
			}
			if output := serve(); strings.Contains(output, "administrator") {
				t.Fatal("notice shown for an initialized store", output)
			}
		})
	}
}
