package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInterceptCloseStopsRegisteredTunnel(t *testing.T) {
	p, _, err := newIntercept()
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", strings.TrimPrefix(p.server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() //nolint:errcheck
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "CONNECT dashscope.aliyuncs.com:443 HTTP/1.1\r\nHost: dashscope.aliyuncs.com:443\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReader(conn)
	if line, err := rd.ReadString('\n'); err != nil || !strings.Contains(line, "200 Connection Established") {
		t.Fatalf("CONNECT: %q %v", line, err)
	}
	if _, err := rd.ReadString('\n'); err != nil {
		t.Fatal(err)
	}

	p.close()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.conns) != 0 {
		t.Errorf("registered connections remain after close: %d", len(p.conns))
	}
}

func TestInterceptRejectsAfterClose(t *testing.T) {
	p, _, err := newIntercept()
	if err != nil {
		t.Fatal(err)
	}
	p.close()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodConnect, "http://dashscope.aliyuncs.com:443", nil)
	req.Host = "dashscope.aliyuncs.com:443"
	p.connect(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("closed proxy admitted handler: %d", rec.Code)
	}
}
