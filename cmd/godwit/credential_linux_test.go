package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type promptNotice struct {
	ready chan struct{}
	log   *logBuf
}

func (p *promptNotice) Write(b []byte) (int, error) {
	n, err := p.log.Write(b)
	if strings.Contains(string(b), "Credential:") {
		close(p.ready)
	}
	return n, err
}

func credentialTerminal(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := master.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := slave.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Error(err)
		}
	})
	return master, slave
}

func TestCredentialTerminalEchoAndRestoration(t *testing.T) {
	master, slave := credentialTerminal(t)
	before, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	notice := &promptNotice{ready: make(chan struct{}), log: &logBuf{}}
	type answer struct {
		secret string
		err    error
	}
	done := make(chan answer, 1)
	go func() { secret, err := readAdminCredential(t.Context(), slave, notice); done <- answer{secret, err} }()
	select {
	case <-notice.ready:
	case <-time.After(time.Second):
		t.Fatal("no credential prompt")
	}
	state, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil || state.Lflag&unix.ECHO != 0 {
		t.Fatal("terminal echo stayed enabled")
	}
	if _, err := io.WriteString(master, "test-only-terminal-credential\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || got.secret != "test-only-terminal-credential" {
			t.Fatal("terminal credential read failed")
		}
	case <-time.After(time.Second):
		t.Fatal("terminal read hung")
	}
	after, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil || before.Lflag != after.Lflag {
		t.Fatal("terminal echo not restored")
	}
	if strings.Contains(notice.log.String(), "test-only-terminal-credential") {
		t.Fatal("credential in prompt output")
	}
}

func TestCredentialTerminalCancellationRestoresState(t *testing.T) {
	_, slave := credentialTerminal(t)
	fd := int(slave.Fd())
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		t.Fatal(err)
	}
	notice := &promptNotice{ready: make(chan struct{}), log: &logBuf{}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := readAdminCredential(ctx, slave, notice); done <- err }()
	select {
	case <-notice.ready:
	case <-time.After(time.Second):
		t.Fatal("missing prompt")
	}
	state, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || state.Lflag&unix.ECHO != 0 {
		t.Fatal("echo was not disabled")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("missing cancellation error", err)
		}
	case <-time.After(time.Second):
		t.Fatal("terminal reader ignored cancellation")
	}
	after, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || *before != *after {
		t.Fatal("terminal state not restored before return")
	}
	nextFlags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil || flags != nextFlags {
		t.Fatal("input flags not restored before return")
	}
}

type closingCredentialDiagnostic struct {
	bytes.Buffer
	input  *os.File
	closed bool
}

func (w *closingCredentialDiagnostic) WriteString(text string) (int, error) {
	return w.Write([]byte(text))
}

func (w *closingCredentialDiagnostic) Write(p []byte) (int, error) {
	if string(p) == "\n" {
		if err := w.input.Close(); err != nil {
			return 0, fmt.Errorf("close test terminal: %w", err)
		}
		w.closed = true
	}
	n, err := w.Buffer.Write(p)
	if err != nil {
		return n, fmt.Errorf("write test diagnostic: %w", err)
	}
	return n, nil
}

func TestAccountCLICredentialEchoRestorationFailure(t *testing.T) {
	t.Setenv("GODWIT_ADMIN_KEY", fakeAdminKey)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	t.Setenv("GODWIT_URL", server.URL)
	master, slave := credentialTerminal(t)
	if _, err := io.WriteString(master, "test-only-terminal-input\n"); err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = slave
	defer func() { os.Stdin = previous }()
	var out bytes.Buffer
	diagnostic := &closingCredentialDiagnostic{input: slave}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	code := cli(ctx, []string{"accounts", "add", "a"}, &out, diagnostic)
	if !diagnostic.closed || code != 1 || out.Len() != 0 || requests.Load() != 0 || diagnostic.String() != "Credential: \ngodwit: cannot read credential from standard input\n" {
		t.Fatal("echo restoration failure was not classified as other failure", code)
	}
}
