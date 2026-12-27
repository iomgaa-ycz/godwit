package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/failclass"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	upstreamsse "github.com/iomgaa-ycz/godwit/internal/upstreamkit/sse"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func classify(status int, h http.Header, body []byte, model string) *contract.Failure {
	original := body
	if e := gjson.GetBytes(body, "response.error"); e.IsObject() {
		body = []byte(`{"error":` + e.Raw + `}`)
	}
	var f *contract.Failure
	if note, ok := failclass.PolicyRefusal(body); ok {
		f = &contract.Failure{Category: contract.ResultInvalid, Status: status, Message: note, Refused: true}
	} else {
		f = failclass.Classify(status, h, body, model, time.Now())
		f.Message = errorMessage(body, status)
	}
	f.Type, f.Code, f.Param = failclass.ErrorFields(body)
	if raw := httpsend.ErrorBody(original); raw != nil {
		f.Raw, f.Protocol = raw, Protocol
	}
	return f
}

func errorMessage(body []byte, status int) string {
	for _, path := range []string{"error.message", "error", "detail", "message"} {
		if v := gjson.GetBytes(body, path); v.Type == gjson.String && v.String() != "" {
			return v.String()
		}
	}
	return http.StatusText(status)
}

func httpFailure(ctx context.Context, res *http.Response, model string, q *contract.QuotaSignal, hdr http.Header) *contract.Failure {
	defer httpsend.CloseBody(ID, res.Body)
	b, err := io.ReadAll(io.LimitReader(res.Body, httpsend.ErrorBodyMost))
	f := classify(res.StatusCode, res.Header, b, model)
	if err != nil {

		if res.StatusCode == http.StatusUnauthorized {
			f = classify(res.StatusCode, res.Header, nil, model)
		} else {
			f = &contract.Failure{Category: contract.Transient, Status: res.StatusCode}
		}
		f.Message, f.Err = "reading the upstream error failed", err
		if ctx.Err() != nil {
			f.Err = ctx.Err()
		}
	}
	f.Quota, f.Header = q, hdr
	return f
}

type stream struct {
	ctx       context.Context
	body      io.ReadCloser
	rd        *upstreamsse.Reader
	model     string
	keys      []contract.Credential
	proxies   []*url.URL
	dec       decoder
	pass      bool
	gather    bool
	items     []gjson.Result
	completed []byte
	quota     *contract.QuotaSignal
	pending   []contract.Event
	done      bool
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func newStream(ctx context.Context, res *http.Response, model string, keys []contract.Credential, back map[string]string, q *contract.QuotaSignal, proxies ...*url.URL) *stream {
	return &stream{ctx: ctx, body: res.Body, rd: upstreamsse.NewReader(res.Body), model: model, keys: keys, proxies: proxies, dec: decoder{back: back}, quota: q}
}

func (s *stream) Next() (contract.Event, error) {
	if s.closed.Load() {
		return contract.Event{}, io.EOF
	}
	for len(s.pending) == 0 {
		if s.done {
			return contract.Event{}, io.EOF
		}
		name, data, err := s.rd.Next()
		if s.closed.Load() {
			return contract.Event{}, io.EOF
		}
		if err != nil {
			if s.ctx.Err() != nil {
				return contract.Event{}, fmt.Errorf("codex stream: %w", s.ctx.Err())
			}
			s.pending = []contract.Event{s.fail(&contract.Failure{Category: contract.Transient, Status: 502, Message: "upstream stream closed before its end event", Err: err})}
			s.done = true
			break
		}
		b := []byte(data)
		if !gjson.ValidBytes(b) || !gjson.ParseBytes(b).IsObject() || s.rd.Bare() {
			s.pending = []contract.Event{s.fail(&contract.Failure{Category: contract.Transient, Status: 502, Message: "unreadable Responses stream frame"})}
			s.done = true
			break
		}
		v := gjson.ParseBytes(b)
		if status, ok := failclass.DataError(b, name); ok {
			if u := v.Get("response.usage"); u.Exists() {
				ev := event(ir.Event{Kind: ir.KUsage, Usage: usage(u)})
				if s.pass {
					ev.Protocol = Protocol
				}
				s.pending = append(s.pending, ev)
			}
			s.pending = append(s.pending, s.fail(classify(status, nil, b, s.model)))
			s.done = true
			break
		}
		s.pending = s.dec.frame(v)
		if s.pass {
			for i := range s.pending {
				s.pending[i].Protocol = Protocol
			}
			switch v.Get("type").String() {
			case "response.completed", "response.incomplete":
				s.completed = []byte(v.Get("response").Raw)
			case "response.output_item.done":
				if s.gather {
					s.items = append(s.items, v)
				}
			}
			carrier := contract.Event{Class: contract.EventMetadata, Protocol: Protocol, Raw: b, Payload: ir.Event{Kind: ir.KPass}}
			s.pending = append([]contract.Event{carrier}, s.pending...)
		}
		for _, ev := range s.pending {
			if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
				s.done = true
			}
		}
	}
	ev := s.pending[0]
	s.pending = s.pending[1:]
	return ev, nil
}

func (s *stream) fail(f *contract.Failure) contract.Event {
	redact(f, s.keys, s.proxies...)
	return contract.Event{Class: contract.EventError, Err: f}
}
func (s *stream) Quota() *contract.QuotaSignal { return s.quota }
func (s *stream) Close() error {
	s.closed.Store(true)
	s.closeOnce.Do(func() {
		if err := s.body.Close(); err != nil {
			s.closeErr = errors.New("close codex stream failed")
		}
	})
	return s.closeErr
}

func whole(s *stream, hdr http.Header, q *contract.QuotaSignal) (contract.Reply, error) {
	defer httpsend.CloseBody(ID, s)
	var col ir.Collector
	var use contract.Usage
	for {
		ev, err := s.Next()
		if err != nil {
			return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: 502, Message: "collecting the Codex stream failed", Err: err, Header: hdr, Quota: q, Usage: use}
		}
		if ev.Class == contract.EventError {
			var f *contract.Failure
			if errors.As(ev.Err, &f) {
				f.Header, f.Quota, f.Usage = hdr, q, use
			}
			return contract.Reply{}, ev.Err
		}
		col.Add(ev.Payload.(ir.Event))
		use = contract.MergeUsage(use, ev.Usage)
		if ev.Class == contract.EventEnd {
			r := col.Finish()
			res := &contract.Result{Payload: r, Usage: use, FinishReason: r.FinishRaw, Quota: q}
			if s.pass {
				if !gjson.ValidBytes(s.completed) || !gjson.ParseBytes(s.completed).IsObject() {
					return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: 502, Message: "the Codex stream ended without a complete response object", Header: hdr, Quota: q, Usage: use}
				}
				res.Raw, res.Protocol = withItems(s.completed, s.items), Protocol
			}
			return contract.Reply{Result: res, Header: hdr}, nil
		}
	}
}

func withItems(resp []byte, done []gjson.Result) []byte {
	if out := gjson.GetBytes(resp, "output"); len(done) == 0 || out.IsArray() && out.Get("0").Exists() {
		return resp
	}
	at := map[int64]string{}
	var loose []string
	for _, f := range done {
		item := f.Get("item")
		if !item.IsObject() {
			continue
		}
		if i := f.Get("output_index"); i.Exists() {
			at[i.Int()] = item.Raw
		} else {
			loose = append(loose, item.Raw)
		}
	}
	list := make([]string, 0, len(at)+len(loose))
	for _, i := range slices.Sorted(maps.Keys(at)) {
		list = append(list, at[i])
	}
	list = append(list, loose...)
	if len(list) == 0 {
		return resp
	}
	b, err := sjson.SetRawBytes(resp, "output", []byte("["+strings.Join(list, ",")+"]"))
	if err != nil {
		return resp
	}
	return b
}
