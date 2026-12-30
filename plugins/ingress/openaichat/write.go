package openaichat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/reason"
	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func flush(w http.ResponseWriter) error {
	err := http.NewResponseController(w).Flush()
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("%s: flush: %w", ID, err)
	}
	return nil
}

func write(w http.ResponseWriter, b []byte) error {
	if _, err := w.Write(b); err != nil {
		return fmt.Errorf("%s: write: %w", ID, err)
	}
	return flush(w)
}

type streamWriter struct {
	w    http.ResponseWriter
	call *contract.Call

	id       string
	created  int64
	model    string
	started  bool
	tool     int
	finished bool
	usage    chat.Usage
}

var _ contract.StreamWriter = (*streamWriter)(nil)

func (*ingress) OpenStream(_ context.Context, w http.ResponseWriter, call *contract.Call) (contract.StreamWriter, error) {
	if call == nil {
		return nil, fmt.Errorf("%s: no call", ID)
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := flush(w); err != nil {
		return nil, err
	}
	return &streamWriter{w: w, call: call, model: call.Model, tool: -1}, nil
}

func (s *streamWriter) KeepAlive(context.Context) error {
	if _, err := io.WriteString(s.w, ": keepalive\n"); err != nil {
		return fmt.Errorf("%s: write keepalive: %w", ID, err)
	}
	return flush(s.w)
}

func (s *streamWriter) Close() {
	s.w, s.call = nil, nil
}

func payloadEvent(p any) (chat.Event, bool) {
	switch e := p.(type) {
	case chat.Event:
		return e, true
	case *chat.Event:
		if e != nil {
			return *e, true
		}
	}
	return chat.Event{}, false
}

func wantsUsage(call *contract.Call) (bool, error) {
	r, err := requestOf(call.IR)
	if err != nil {
		return false, err
	}
	return r.IncludeUsage, nil
}

func (s *streamWriter) Event(_ context.Context, ev contract.Event) error {
	if ev.Class == contract.EventError {
		return fmt.Errorf("%s: an error event is written by Fail", ID)
	}
	if ev.Class == contract.EventUsage {
		want, err := wantsUsage(s.call)
		if err != nil {
			return fmt.Errorf("%s: %w", ID, err)
		}
		if !want {
			return nil
		}
	}
	switch {
	case ev.Protocol == Protocol && len(ev.Raw) > 0:
		return write(s.w, frame(ev.Raw))
	case ev.Protocol == Protocol:
		return nil
	case ev.Protocol == "":
		return s.encode(ev)
	}
	return fmt.Errorf("%s: an event in protocol %q, which this ingress does not forward", ID, ev.Protocol)
}

func frame(raw []byte) []byte {
	lines := strings.Split(string(raw), "\n")
	var b strings.Builder
	b.Grow(len(raw) + 8*len(lines) + 1)
	for _, l := range lines {
		b.WriteString("data: ")
		b.WriteString(l)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

func errorBody(o contract.Outcome) ([]byte, error) {
	if o.Protocol == Protocol && len(o.Raw) > 0 {
		return o.Raw, nil
	}
	status := o.StatusCode()
	gateway, fallback := reason.Of(o)
	msg := o.Message
	if strings.TrimSpace(msg) == "" {
		msg = fallback
		if msg == "" {
			msg = http.StatusText(status)
		}
	}
	typ, code := "invalid_request_error", ""
	switch status {
	case http.StatusUnauthorized:
		typ, code = "authentication_error", "invalid_api_key"
	case http.StatusForbidden:
		typ, code = "permission_error", "insufficient_quota"
	case http.StatusTooManyRequests:
		typ, code = "rate_limit_error", "rate_limit_exceeded"
	case http.StatusNotFound:
		typ, code = "invalid_request_error", "model_not_found"
	case http.StatusRequestTimeout:
		typ, code = "server_error", "request_timeout"
	default:
		if status >= http.StatusInternalServerError {
			typ, code = "server_error", "internal_server_error"
		}
	}
	if o.Type != "" {
		typ = o.Type
	}
	if o.Code != "" {
		code = o.Code
	}
	if gateway != "" {
		code = gateway
	}
	detail := map[string]any{"message": msg, "type": typ}
	if code != "" {
		detail["code"] = code
	}
	if o.Param != "" {
		detail["param"] = o.Param
	}
	return marshal(map[string]any{"error": detail})
}

func retryAfter(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

func (*ingress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	status := o.StatusCode()
	body, err := errorBody(o)
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if o.RetryAfter > 0 {
		h.Set("Retry-After", retryAfter(o.RetryAfter))
	}
	reason.SetRetryAdvice(h, o)
	w.WriteHeader(status)
	return write(w, body)
}

func (s *streamWriter) Fail(_ context.Context, o contract.Outcome) error {
	body, err := errorBody(o)
	if err != nil {
		return err
	}
	return write(s.w, frame(body))
}

func (*ingress) WriteResult(_ context.Context, w http.ResponseWriter, call *contract.Call, res *contract.Result) error {
	if res == nil {
		return fmt.Errorf("%s: no result", ID)
	}
	model := ""
	if call != nil {
		model = call.Model
	}
	var body []byte
	if res.Protocol != Protocol || len(res.Raw) == 0 {
		if res.Protocol != "" && res.Protocol != Protocol {
			return fmt.Errorf("%s: a result in protocol %q, which this ingress does not forward", ID, res.Protocol)
		}
		var r chat.Result
		switch p := res.Payload.(type) {
		case chat.Result:
			r = p
		case *chat.Result:
			if p == nil {
				return fmt.Errorf("%s: the result's payload is a nil *chat.Result", ID)
			}
			r = *p
		default:
			return fmt.Errorf("%s: the result's payload is a %T, not a chat result", ID, res.Payload)
		}
		var err error
		if body, err = renderChat(r, model); err != nil {
			return err
		}
	} else {
		body = res.Raw
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return write(w, body)
}

var idSeq atomic.Uint64

func newID() string {
	return fmt.Sprintf("%x%08x", time.Now().UnixNano(), idSeq.Add(1))
}
