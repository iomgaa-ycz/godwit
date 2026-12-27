package main

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type gatedHijacker struct {
	http.ResponseWriter
	entered chan<- struct{}
	resume  <-chan struct{}
}

func (w gatedHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil {
		close(w.entered)
		<-w.resume
	}
	return conn, rw, err //nolint:wrapcheck
}

func TestInterceptCloseWaitsForHijackedHandler(t *testing.T) {
	p, _, err := newIntercept()
	if err != nil {
		t.Fatal(err)
	}
	p.server.Close()
	entered, resume, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		p.connect(gatedHijacker{w, entered, resume}, r)
	}))
	t.Cleanup(p.close)
	t.Cleanup(unblock)
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", strings.TrimPrefix(p.server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	if _, err := fmt.Fprint(conn, "CONNECT dashscope.aliyuncs.com:443 HTTP/1.1\r\nHost: dashscope.aliyuncs.com:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("Hijack did not run")
	}
	closed := make(chan struct{})
	go func() { p.close(); close(closed) }()
	select {
	case <-closed:
		t.Error("close returned while an admitted handler was paused after Hijack")
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
		t.Errorf("closing proxy accepted late tunnel: %q", line)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("proxy close did not finish")
	}
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("admitted handler did not finish")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.conns) != 0 {
		t.Errorf("connections remain after close: %d", len(p.conns))
	}
}
