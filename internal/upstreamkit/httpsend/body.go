package httpsend

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
)

var errBodyReleased = errors.New("the request body was let go after the send ended")

type sentBody struct {
	mu sync.Mutex
	b  []byte
}

func (s *sentBody) open() (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.b == nil {
		return nil, errBodyReleased
	}
	return &bodyReader{rest: s.b}, nil
}

func (s *sentBody) release() {
	s.mu.Lock()
	s.b = nil
	s.mu.Unlock()
}

type bodyReader struct {
	mu   sync.Mutex
	rest []byte
}

func (r *bodyReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.rest) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.rest)
	if r.rest = r.rest[n:]; len(r.rest) == 0 {
		r.rest = nil
	}
	return n, nil
}

func (r *bodyReader) Close() error {
	r.mu.Lock()
	r.rest = nil
	r.mu.Unlock()
	return nil
}

func NewRequest(ctx context.Context, method, url string, body []byte) (*http.Request, func(), error) {
	if len(body) == 0 {
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		return req, func() {}, err //nolint:wrapcheck
	}
	held := &sentBody{b: body}
	first, _ := held.open()
	req, err := http.NewRequestWithContext(ctx, method, url, first)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck
	}
	req.ContentLength = int64(len(body))
	req.GetBody = held.open
	return req, held.release, nil
}
