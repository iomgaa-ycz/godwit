package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	upstreamsse "github.com/iomgaa-ycz/godwit/internal/upstreamkit/sse"
)

const doneMarker = "[DONE]"

type stream struct {
	ctx     context.Context
	body    io.ReadCloser
	model   string
	key     contract.Credential
	proxies []*url.URL
	rd      *upstreamsse.Reader
	dec     decoder

	pending []contract.Event
	done    bool

	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func newStream(ctx context.Context, res *http.Response, model string, key contract.Credential, proxies ...*url.URL) *stream {
	return &stream{ctx: ctx, body: res.Body, model: model, key: key, proxies: proxies, rd: upstreamsse.NewReader(res.Body)}
}

var _ contract.EventStream = (*stream)(nil)

func (s *stream) Next() (contract.Event, error) {
	if s.closed.Load() {
		return contract.Event{}, io.EOF
	}
	if len(s.pending) > 0 {
		ev := s.pending[0]
		s.pending = s.pending[1:]
		return ev, nil
	}
	if s.done {
		return contract.Event{}, io.EOF
	}
	evs, err := s.read()
	if s.closed.Load() {
		return contract.Event{}, io.EOF
	}
	if err != nil {
		return contract.Event{}, err
	}
	for _, ev := range evs {
		if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
			s.done = true
		}
	}
	s.pending = evs[1:]
	return evs[0], nil
}

func (s *stream) read() ([]contract.Event, error) {
	event, data, err := s.rd.Next()
	if err != nil {
		if cerr := s.ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("%s: stream: %w", ID, cerr)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return []contract.Event{s.eof()}, nil
		}
		return []contract.Event{s.fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "reading the upstream stream failed",
			Err:      httpsend.RedactErr(err, s.key, s.proxies...),
		})}, nil
	}
	payload := []byte(data)
	if s.rd.Bare() {

		status, ok := dataError(payload, event)
		if !json.Valid(payload) || !ok {
			return []contract.Event{s.fail(&contract.Failure{
				Category: contract.Transient,
				Status:   http.StatusBadGateway,
				Message:  "upstream answered a stream request with a body that is not an event stream",
			})}, nil
		}
		return []contract.Event{s.fail(classifyFrame(status, payload, s.model, time.Now()))}, nil
	}
	if isDone(data) {
		return []contract.Event{s.dec.end()}, nil
	}
	if !json.Valid(payload) {
		return []contract.Event{s.fail(&contract.Failure{
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "upstream stream ended with incomplete SSE data frame",
		})}, nil
	}
	if status, ok := dataError(payload, event); ok {
		return []contract.Event{s.fail(classifyFrame(status, payload, s.model, time.Now()))}, nil
	}
	evs, err := s.dec.frame(payload)
	if err != nil {
		return []contract.Event{s.fail(&contract.Failure{ //nolint:nilerr
			Category: contract.Transient,
			Status:   http.StatusBadGateway,
			Message:  "upstream stream sent an unreadable chunk",
			Err:      err,
		})}, nil
	}
	return evs, nil
}

func (s *stream) eof() contract.Event {
	if s.dec.sawFinish && s.dec.usageAfter {
		return s.dec.end()
	}
	return s.fail(&contract.Failure{
		Category: contract.Transient,
		Status:   http.StatusBadGateway,
		Message:  "upstream stream closed before [DONE]",
	})
}

func (s *stream) fail(f *contract.Failure) contract.Event {
	httpsend.RedactFailure(f, s.key, s.proxies...)
	f.Raw = httpsend.ErrorFrame(f.Raw)
	if len(f.Raw) == 0 {
		f.Protocol = ""
	}
	return contract.Event{Class: contract.EventError, Err: f}
}

func (*stream) Quota() *contract.QuotaSignal { return nil }

func (s *stream) Close() error {
	s.closed.Store(true)
	s.closeOnce.Do(func() {
		if err := s.body.Close(); err != nil {
			s.closeErr = fmt.Errorf("%s: close the upstream stream: %w", ID, err)
		}
	})
	return s.closeErr
}
