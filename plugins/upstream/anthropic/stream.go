package anthropic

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

	"github.com/tidwall/gjson"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/failclass"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	upstreamsse "github.com/iomgaa-ycz/godwit/internal/upstreamkit/sse"
)

type stream struct {
	ctx     context.Context
	body    io.ReadCloser
	model   string
	key     contract.Credential
	proxies []*url.URL
	rd      *upstreamsse.Reader
	dec     decoder

	said  bool
	usage ir.Usage

	pending []contract.Event
	done    bool

	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func newStream(ctx context.Context, res *http.Response, model string, pass bool, key contract.Credential, proxies ...*url.URL) *stream {
	return &stream{ctx: ctx, body: res.Body, model: model, key: key, proxies: proxies, rd: upstreamsse.NewReader(res.Body), dec: decoder{pass: pass}}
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
	for {
		event, data, err := s.rd.Next()
		if err != nil {
			if cerr := s.ctx.Err(); cerr != nil {
				return nil, fmt.Errorf("%s: stream: %w", ID, cerr)
			}
			message := "reading the upstream stream failed"
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				message = "upstream stream closed before its end marker"
			}
			return []contract.Event{s.fail(&contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: message, Err: httpsend.RedactErr(err, s.key, s.proxies...)})}, nil
		}
		payload := []byte(data)
		if !json.Valid(payload) {
			return []contract.Event{s.fail(&contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "upstream stream sent an unreadable frame"})}, nil
		}
		_, _, miniMaxError := failclass.MiniMaxError(payload)
		carried := gjson.GetBytes(payload, "error")
		if miniMaxError || event == "error" || gjson.GetBytes(payload, "type").String() == "error" || (carried.Exists() && carried.Raw != "null") {
			return []contract.Event{s.fail(classifyFrame(payload, s.model, time.Now()))}, nil
		}
		if s.rd.Bare() {
			return []contract.Event{s.fail(&contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "upstream answered a stream request with a body that is not an event stream"})}, nil
		}
		evs, err := s.dec.frame(payload)
		if err != nil {
			return []contract.Event{s.fail(&contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway, Message: "upstream stream sent an unreadable chunk", Err: httpsend.RedactErr(err, s.key, s.proxies...)})}, nil
		}
		if s.dec.pass {
			s.judgeEmpty(evs)
			carrier := contract.Event{Class: contract.EventMetadata, Protocol: Protocol, Raw: payload, Payload: ir.Event{Kind: ir.KPass}}
			return append([]contract.Event{carrier}, evs...), nil
		}
		if len(evs) > 0 {
			s.judgeEmpty(evs)
			return evs, nil
		}
	}
}

func (s *stream) judgeEmpty(events []contract.Event) {
	for i, ev := range events {
		p := ev.Payload.(ir.Event)
		s.usage.Add(p.Usage)
		if (p.Kind == ir.KText && p.Text != "") || p.Kind == ir.KToolStart {
			s.said = true
		}
		if ev.Class == contract.EventEnd && !s.said &&
			s.usage.Input+s.usage.Output+s.usage.CacheRead+s.usage.CacheWrite == 0 &&
			p.Stop != "length" && p.Stop != "filter" {
			events[i] = s.fail(&contract.Failure{
				Category:   contract.Transient,
				Status:     http.StatusBadGateway,
				Message:    "an empty reply (the model answered nothing; try again)",
				EmptyReply: true,
			})
		}
	}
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
