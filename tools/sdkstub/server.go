package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"
)

const connectionLimit = 30 * time.Second

type received struct {
	method string
	target string
	header http.Header
	body   []byte
}

type run struct {
	scenario scenario
	baseURL  string
	closers  []io.Closer
	active   sync.WaitGroup

	mu       sync.Mutex
	requests []received
	failures []string
}

func startRun(ctx context.Context, item scenario) (*run, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	started := &run{scenario: item, closers: []io.Closer{listener}}
	address := listener.Addr().String()
	if item.Refuse {
		held, err := new(net.Dialer).DialContext(ctx, "tcp", address)
		if err != nil {
			_ = listener.Close()
			return nil, fmt.Errorf("hold a port nobody listens on: %w", err)
		}
		started.closers = append(started.closers, held)
		address = held.LocalAddr().String()
	} else {
		started.active.Go(func() { started.accept(listener) })
	}
	started.baseURL = "http://" + address
	return started, nil
}

func (r *run) stop() {
	for _, closer := range r.closers {
		_ = closer.Close()
	}
	r.active.Wait()
}

func (r *run) accept(listener net.Listener) {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		r.active.Go(func() {
			defer func() { _ = connection.Close() }()
			if err := r.serve(connection); err != nil {
				r.fail(err.Error())
			}
		})
	}
}

func (r *run) fail(message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, message)
}

func (r *run) serve(connection net.Conn) error {
	if err := connection.SetDeadline(time.Now().Add(connectionLimit)); err != nil {
		return fmt.Errorf("limit the connection: %w", err)
	}
	reader := bufio.NewReader(connection)
	if _, err := reader.Peek(1); err != nil {
		return nil //nolint:nilerr
	}
	request, err := readRequest(reader)
	if err != nil {
		return err
	}
	r.mu.Lock()
	index := len(r.requests)
	r.requests = append(r.requests, request)
	r.mu.Unlock()
	if index >= len(r.scenario.Server) {
		return nil
	}
	return r.scenario.Server[index].answer(connection)
}

func readRequest(reader *bufio.Reader) (received, error) {
	request, err := http.ReadRequest(reader)
	if err != nil {
		return received{}, fmt.Errorf("the request is not valid HTTP: %w", err)
	}
	defer func() { _ = request.Body.Close() }()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return received{}, fmt.Errorf("the request body is incomplete: %w", err)
	}
	header := request.Header.Clone()
	header.Set("Host", request.Host)
	return received{request.Method, request.RequestURI, header, body}, nil
}

func (s step) answer(connection net.Conn) error {
	time.Sleep(time.Duration(s.DelayHeadersMS) * time.Millisecond)
	switch s.Fault {
	case faultCloseBeforeResponse:
		return nil
	case faultResetBeforeResponse:
		return reset(connection)
	case faultTornHeaders:
		return write(connection, []byte("HTTP/1.1 200 OK\r\nContent-Le"))
	}
	content := s.content()
	if err := write(connection, s.head(len(content))); err != nil {
		return err
	}
	half := len(content) / 2
	if s.Fault == faultTornChunk {
		return write(connection, fmt.Appendf(nil, "%x\r\n%s\r\n", half, content[:half]))
	}
	if err := write(connection, content[:half]); err != nil {
		return err
	}
	time.Sleep(time.Duration(s.DelayBodyMS) * time.Millisecond)
	switch s.Fault {
	case faultTornBody:
		return nil
	case faultResetBody:
		return reset(connection)
	}
	return write(connection, content[half:])
}

func (s step) head(length int) []byte {
	header := http.Header{}
	for name, value := range s.Headers {
		header.Set(name, value)
	}
	if s.RetryAfterDateS != nil {
		when := time.Now().Add(time.Duration(*s.RetryAfterDateS) * time.Second)
		header.Set("Retry-After", when.UTC().Format(http.TimeFormat))
	}
	if s.Body != nil && header.Get("Content-Type") == "" {
		header.Set("Content-Type", "application/json")
	}
	switch {
	case s.Fault == faultTornChunk:
		header.Set("Transfer-Encoding", "chunked")
	case s.Status != http.StatusNoContent && s.Status != http.StatusNotModified:
		header.Set("Content-Length", strconv.Itoa(length))
	}
	header.Set("Connection", "close")
	var head bytes.Buffer
	fmt.Fprintf(&head, "HTTP/1.1 %d %s\r\n", s.Status, http.StatusText(s.Status))
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(&head, "%s: %s\r\n", name, header.Get(name))
	}
	head.WriteString("\r\n")
	return head.Bytes()
}

func write(connection net.Conn, content []byte) error {
	if _, err := connection.Write(content); err != nil {
		return fmt.Errorf("write the response: %w", err)
	}
	return nil
}

func reset(connection net.Conn) error {
	tcp, ok := connection.(*net.TCPConn)
	if !ok {
		return errors.New("only TCP connections can be reset")
	}
	if err := tcp.SetLinger(0); err != nil {
		return fmt.Errorf("reset the connection: %w", err)
	}
	return nil
}
