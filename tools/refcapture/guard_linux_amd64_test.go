//go:build linux && amd64

package main

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestReferenceGuardChild(t *testing.T) {
	address := os.Getenv("REFCAPTURE_GUARD_TEST")
	if address == "" {
		return
	}
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("REFCAPTURE_GUARD_HOLD") == "1" {
		timer := time.NewTimer(time.Hour)
		defer timer.Stop()
		<-timer.C
		return
	}
	for _, address := range []string{"192.0.2.1:1", "127.0.0.1:1"} {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", address)
		if err == nil {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
			t.Fatal("forbidden connect was allowed")
		}
		if !errors.Is(err, syscall.EACCES) {
			t.Fatalf("connect was not blocked before execution: %v", err)
		}
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err == nil {
		if err := syscall.Close(fd); err != nil {
			t.Error(err)
		}
		t.Fatal("UDP socket was allowed")
	}
	if !errors.Is(err, syscall.EACCES) {
		t.Fatalf("UDP did not fail closed: %v", err)
	}
}

func guardTestProcess(t *testing.T, hold string) *referenceProcess {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := append(runtimeEnv(t.TempDir(), "/not-used", "http://127.0.0.1:1", server.Listener.Addr().String()), "REFCAPTURE_GUARD_TEST="+server.Listener.Addr().String(), "REFCAPTURE_GUARD_HOLD="+hold)
	process, err := startReference(t.Context(), binary, t.TempDir(), env, []string{"-test.run=^TestReferenceGuardChild$"}, map[uint16]bool{uint16(n): true})
	if err != nil {
		t.Fatal(err)
	}
	return process
}

func TestReferenceNetworkGuard(t *testing.T) {
	process := guardTestProcess(t, "")
	if err := process.wait(); err != nil {
		t.Fatal(err)
	}
	if process.blocked.Load() < 3 {
		t.Fatalf("missing guard denials: %d", process.blocked.Load())
	}
}

func TestReferenceGuardCancellation(t *testing.T) {
	process := guardTestProcess(t, "1")
	if err := process.stop(); err != nil {
		t.Fatal(err)
	}
}
