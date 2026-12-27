package httpsend

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
)

func http2Server(t *testing.T, h http.HandlerFunc) (*httptest.Server, *http.Client) {
	t.Helper()
	s := httptest.NewUnstartedServer(h)
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	c := NewClient()
	c.Transport.(*proxyTransports).base.TLSClientConfig = s.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	t.Cleanup(c.CloseIdleConnections)
	return s, c
}

type seen struct {
	length  int64
	header  string
	chunked bool
	body    []byte
}

func recordingServer(t *testing.T, got chan<- seen) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{length: r.ContentLength, header: r.Header.Get("Content-Length"), chunked: len(r.TransferEncoding) > 0, body: b}
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(s.Close)
	return s
}

func send(t *testing.T, c *http.Client, req *http.Request) {
	t.Helper()
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
}

func TestNewRequestSendsWhatBytesReaderSends(t *testing.T) {
	got := make(chan seen, 2)
	s := recordingServer(t, got)
	c := NewClient()
	defer c.CloseIdleConnections()
	body := bytes.Repeat([]byte(`{"k":"v"},`), 30000)
	old, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	send(t, c, old)
	req, release, err := NewRequest(t.Context(), http.MethodPost, s.URL, body)
	if err != nil {
		t.Fatal(err)
	}
	send(t, c, req)
	release()
	before, after := <-got, <-got
	if before.length != after.length || before.header != after.header || before.chunked != after.chunked || !bytes.Equal(before.body, after.body) {
		t.Fatalf("sent length %d header %q chunked %v, bytes.Reader sent length %d header %q chunked %v; same bytes %v",
			after.length, after.header, after.chunked, before.length, before.header, before.chunked, bytes.Equal(before.body, after.body))
	}
	if after.length != int64(len(body)) || after.chunked {
		t.Fatalf("sent length %d chunked %v, want %d unchunked", after.length, after.chunked, len(body))
	}
}

func TestNewRequestEmptyBodyIsNoBody(t *testing.T) {
	req, release, err := NewRequest(t.Context(), http.MethodPost, "http://upstream.test/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if req.Body != http.NoBody || req.ContentLength != 0 {
		t.Fatalf("empty body: %T length %d", req.Body, req.ContentLength)
	}
}

func TestNewRequestBodyGoesAgainOnRedirect(t *testing.T) {
	got := make(chan seen, 1)
	target := recordingServer(t, got)
	hop := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer hop.Close()
	c := NewClient()
	defer c.CloseIdleConnections()
	body := []byte(`{"model":"m","messages":[]}`)
	req, release, err := NewRequest(t.Context(), http.MethodPost, hop.URL, body)
	if err != nil {
		t.Fatal(err)
	}
	send(t, c, req)
	release()
	select {
	case s := <-got:
		if !bytes.Equal(s.body, body) {
			t.Fatalf("redirected body %q, want %q", s.body, body)
		}
	default:
		t.Fatal("the request was not sent again after a 307")
	}
}

func watchedRequest(t *testing.T, url string, gone chan struct{}) (*http.Request, func()) {
	t.Helper()
	body := bytes.Repeat([]byte("x"), 1<<20)
	runtime.AddCleanup(&body[0], func(ch chan struct{}) { close(ch) }, gone)
	req, release, err := NewRequest(context.Background(), http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	return req, release
}

func TestNewRequestLetsTheBodyGoWhileTheReplyIsOpen(t *testing.T) {
	hold := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	}))
	defer s.Close()
	defer close(hold)
	c := NewClient()
	defer c.CloseIdleConnections()
	gone := make(chan struct{})
	req, release := watchedRequest(t, s.URL, gone)
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	release()
	first := make([]byte, 5)
	if _, err := io.ReadFull(res.Body, first); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		runtime.GC()
		select {
		case <-gone:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the sent body is still held while the reply is open")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNewRequestHTTP2StopsMidBody(t *testing.T) {
	s, c := http2Server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Early") != "" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
	})
	body := bytes.Repeat([]byte("y"), 4<<20)
	for i := range 40 {
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(1+i%5)*time.Millisecond)
		req, release, err := NewRequest(ctx, http.MethodPost, s.URL, body)
		if err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			req.Header.Set("X-Early", "1")
		}
		res, err := c.Do(req)
		release()
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
		cancel()
	}
}

func TestNewRequestLetsTheBodyGoWhileTheHTTP2ReplyIsOpen(t *testing.T) {
	hold := make(chan struct{})
	s, c := http2Server(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	})
	defer close(hold)
	gone := make(chan struct{})
	req, release := watchedRequest(t, s.URL, gone)
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	release()
	if res.ProtoMajor != 2 {
		t.Fatalf("sent over HTTP/%d, want 2", res.ProtoMajor)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		runtime.GC()
		select {
		case <-gone:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the sent body is still held while the HTTP/2 reply is open")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNewRequestCloseLetsAHalfReadBodyGo(t *testing.T) {
	gone := make(chan struct{})
	req, release := watchedRequest(t, "http://upstream.test/x", gone)
	if _, err := req.Body.Read(make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	_ = req.Body.Close()
	release()
	deadline := time.Now().Add(5 * time.Second)
	for {
		runtime.GC()
		select {
		case <-gone:
			runtime.KeepAlive(req)
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("a closed, half-read body is still held")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
