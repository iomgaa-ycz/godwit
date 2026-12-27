package httpsend

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func proxyURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func proxyClient(t *testing.T, server *httptest.Server) (*http.Client, *proxyTransports) {
	t.Helper()
	c := NewClient()
	p := c.Transport.(*proxyTransports)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	p.base.TLSClientConfig = &tls.Config{RootCAs: pool}
	t.Cleanup(c.CloseIdleConnections)
	return c, p
}

func tunnelProxy(t *testing.T, secure bool, count *atomic.Int32, offers chan<- []string) *httptest.Server {
	t.Helper()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		count.Add(1)
		target := r.Host
		if host, port, err := net.SplitHostPort(target); err == nil && host == "proxy-upstream.invalid" {
			target = net.JoinHostPort("127.0.0.1", port)
		}
		up, err := (&net.Dialer{}).DialContext(r.Context(), "tcp", target)
		if err != nil {
			http.Error(w, "local dial failed", http.StatusBadGateway)
			return
		}
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			_ = up.Close()
			return
		}
		_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { _, _ = io.Copy(up, client); _ = up.Close() }()
		_, _ = io.Copy(client, up)
		_ = client.Close()
	})
	s := httptest.NewUnstartedServer(h)
	if secure {
		s.EnableHTTP2 = true
		s.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if offers != nil {
				offers <- slices.Clone(hello.SupportedProtos)
			}
			return nil, nil
		}}
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return s
}

func getProxy(t *testing.T, c *http.Client, target, value string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(WithProxy(req, value)) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

func TestProxyPoolsAndHTTPSALPN(t *testing.T) {
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			http.Error(w, "expected HTTP/2", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "HTTP/2.0")
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	defer up.Close()
	var n1, n2 atomic.Int32
	offers := make(chan []string, 8)
	one := tunnelProxy(t, true, &n1, offers)
	two := tunnelProxy(t, false, &n2, nil)
	c, p := proxyClient(t, up)

	for _, value := range []string{one.URL, two.URL, one.URL, two.URL} {
		res := getProxy(t, c, up.URL, value)
		body, err := io.ReadAll(res.Body)
		if err != nil || string(body) != "HTTP/2.0" {
			t.Fatalf("tunnel upstream protocol %s: %v", body, err)
		}
		_ = res.Body.Close()
	}
	if n1.Load() != 1 || n2.Load() != 1 {
		t.Fatalf("CONNECT counts %d, %d", n1.Load(), n2.Load())
	}
	if got := <-offers; !slices.Equal(got, []string{"http/1.1"}) {
		t.Fatalf("explicit ALPN %v", got)
	}
	first := p.transport(one.URL)
	if first != p.transport(one.URL) || first == p.transport(two.URL) {
		t.Fatal("pool identity")
	}

	p.environment = func(r *http.Request) (*url.URL, error) {
		if r.URL.Path == "/direct" {
			return nil, nil
		}
		return proxyURL(t, one.URL), nil
	}
	res := getProxy(t, c, up.URL, "")
	_ = res.Body.Close()
	if got := <-offers; !slices.Equal(got, []string{"http/1.1"}) {
		t.Fatalf("environment ALPN %v", got)
	}
	res = getProxy(t, c, up.URL+"/direct", "")
	if res.ProtoMajor != 2 {
		t.Fatalf("environment bypass protocol %s", res.Proto)
	}
	_ = res.Body.Close()
	res = getProxy(t, c, up.URL, "direct")
	if res.ProtoMajor != 2 {
		t.Fatalf("direct protocol %s", res.Proto)
	}
	_ = res.Body.Close()
}

func TestProxyCacheBoundAndIdleClose(t *testing.T) {
	closed := make(chan struct{}, 1)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	s.Start()
	defer s.Close()
	c := NewClient()
	defer c.CloseIdleConnections()
	p := c.Transport.(*proxyTransports)
	res := getProxy(t, c, "http://local-upstream.test", s.URL)
	_, _ = io.ReadAll(res.Body)
	_ = res.Body.Close()
	first := p.transport(s.URL)
	if first.ResponseHeaderTimeout != 10*time.Minute || first.IdleConnTimeout != 90*time.Second {
		t.Fatal("default timeouts changed")
	}
	for i := 1; i <= 32; i++ {
		p.transport(fmt.Sprintf("http://proxy.test:%d", i))
	}
	if len(p.cache) != 1 {
		t.Fatalf("cache has %d entries", len(p.cache))
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("eviction did not close idle connection")
	}
}

func TestProxyFailureTypes(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(407) }))
	defer refused.Close()
	badTLS := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer badTLS.Close()
	var count atomic.Int32
	tunnel := tunnelProxy(t, false, &count, nil)
	for _, tc := range []struct {
		name, target, value string
		unreached           bool
	}{
		{"proxy TCP", "https://unused.test", "http://" + addr, true},
		{"proxy TLS", "https://unused.test", badTLS.URL, true},
		{"CONNECT 407", "https://unused.test", refused.URL, true},
		{"direct TCP", "http://" + addr, "direct", false},
		{"upstream TLS", badTLS.URL, tunnel.URL, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient()
			defer c.CloseIdleConnections()
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.target, nil)
			req = WithProxy(req, tc.value)
			res, err := c.Do(req)
			if res != nil {
				_ = res.Body.Close()
			}
			if err == nil {
				t.Fatal("wanted failure")
			}
			f := ConnectionFailure(err, key(), Proxies(req)...)
			if f.Category != contract.Transient || f.Unreached != tc.unreached || strings.Contains(f.Message, addr) {
				t.Fatalf("failure %+v", f)
			}
		})
	}

	err = &net.OpError{Op: "proxyconnect", Err: errors.New(testKey)}
	f := ConnectionFailure(fmt.Errorf("wrapped: %w", err), key())
	if !f.Unreached || strings.Contains(f.Err.Error(), testKey) {
		t.Fatal("classification after redaction")
	}
	if ConnectionFailure(errors.New("proxyconnect: socks connect"), key()).Unreached {
		t.Fatal("matched error text")
	}
}

func TestSOCKSProxyFailuresAndRemoteDNS(t *testing.T) {
	for _, scheme := range []string{"socks5", "socks5h"} {
		for _, failure := range []string{"connect", "method", "credentials"} {
			t.Run(scheme+"/"+failure, func(t *testing.T) {
				ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = ln.Close() }()
				domain := make(chan string, 1)
				go func() {
					conn, e := ln.Accept()
					if e != nil {
						return
					}
					defer func() { _ = conn.Close() }()
					greet := make([]byte, 4)
					_, _ = io.ReadFull(conn, greet)
					if failure == "method" {
						_, _ = conn.Write([]byte{5, 255})
						return
					}
					if failure == "credentials" {
						_, _ = conn.Write([]byte{5, 2})
						header := make([]byte, 2)
						_, _ = io.ReadFull(conn, header)
						user := make([]byte, int(header[1]))
						_, _ = io.ReadFull(conn, user)
						_, _ = io.ReadFull(conn, header[:1])
						password := make([]byte, int(header[0]))
						_, _ = io.ReadFull(conn, password)
						domain <- string(user) + ":" + string(password)
						_, _ = conn.Write([]byte{1, 1})
						return
					}
					_, _ = conn.Write([]byte{5, 0})
					head := make([]byte, 5)
					_, _ = io.ReadFull(conn, head)
					if head[3] != 3 {
						domain <- "not a hostname"
						return
					}
					host := make([]byte, int(head[4])+2)
					_, _ = io.ReadFull(conn, host)
					domain <- string(host[:len(host)-2])
					_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
				}()
				c := NewClient()
				defer c.CloseIdleConnections()
				u := &url.URL{Scheme: scheme, Host: ln.Addr().String(), User: url.UserPassword("user", "password")}
				req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://remote-only.invalid", nil)
				res, err := c.Do(WithProxy(req, u.String()))
				if res != nil {
					_ = res.Body.Close()
				}
				f := ConnectionFailure(err, key(), u)
				if err == nil || !f.Unreached || f.Category != contract.Transient || strings.Contains(f.Message, ln.Addr().String()) {
					t.Fatalf("SOCKS failure %v", err)
				}
				if failure == "connect" {
					if got := <-domain; got != "remote-only.invalid" {
						t.Fatalf("DNS %q", got)
					}
				}
				if failure == "credentials" {
					if got := <-domain; got != "user:password" {
						t.Fatalf("authentication payload %q", got)
					}
				}
			})
		}
	}
}

func TestProxyTLSHandshakeTimeoutAndCancel(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprint(cancel), func(t *testing.T) {
			ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			accepted := make(chan net.Conn, 1)
			go func() {
				conn, e := ln.Accept()
				if e == nil {
					accepted <- conn
				}
			}()
			c := NewClient()
			defer c.CloseIdleConnections()
			p := c.Transport.(*proxyTransports)
			p.base.TLSHandshakeTimeout = 50 * time.Millisecond
			if cancel {
				p.base.TLSHandshakeTimeout = 5 * time.Second
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://unused.test", nil)
			result := make(chan error, 1)
			go func() {
				res, e := c.Do(WithProxy(req, "https://"+ln.Addr().String()))
				if res != nil {
					_ = res.Body.Close()
				}
				result <- e
			}()
			conn := <-accepted
			defer func() { _ = conn.Close() }()
			if cancel {
				stop()
			}
			select {
			case e := <-result:
				if e == nil || (cancel && !errors.Is(e, context.Canceled)) || (!cancel && !ConnectionFailure(e, key()).Unreached) {
					t.Fatalf("handshake error %v", e)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("handshake not bounded")
			}
			if cancel {
				if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(io.Discard, conn); err != nil {
					t.Fatalf("cancel did not close handshake connection: %v", err)
				}
			}
		})
	}
}

func TestProxyEnvironment(t *testing.T) {
	if os.Getenv("GODWIT_TEST_PROXY_CHILD") == "1" {
		c := NewClient()
		defer c.CloseIdleConnections()
		res := getProxy(t, c, "http://remote-only.invalid", "")
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil || string(b) != "environment" {
			t.Fatalf("environment %s: %v", b, err)
		}
		return
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "environment") }))
	defer s.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestProxyEnvironment$", "-test.v") //nolint:gosec
	cmd.Env = append(os.Environ(), "GODWIT_TEST_PROXY_CHILD=1", "HTTP_PROXY="+s.URL, "http_proxy=", "NO_PROXY=", "no_proxy=", "REQUEST_METHOD=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %s: %v", out, err)
	}
}
