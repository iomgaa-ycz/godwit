package openairesponses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/reason"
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

func frame(raw []byte) []byte {
	name := gjson.GetBytes(raw, "type").Str
	if strings.ContainsAny(name, "\r\n") {
		name = ""
	}
	text := string(raw)
	if strings.Contains(text, "\r") {
		text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	}
	lines := strings.Split(text, "\n")
	var b strings.Builder
	b.Grow(len(raw) + len(name) + 9 + 7*len(lines))
	if name != "" {
		b.WriteString("event: ")
		b.WriteString(name)
		b.WriteByte('\n')
	}
	for _, line := range lines {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

type streamWriter struct {
	w   http.ResponseWriter
	seq int64
}

func (ingress) OpenStream(_ context.Context, w http.ResponseWriter, call *contract.Call) (contract.StreamWriter, error) {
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
	return &streamWriter{w: w, seq: -1}, nil
}

func (s *streamWriter) KeepAlive(context.Context) error {
	if _, err := io.WriteString(s.w, ": keepalive\n"); err != nil {
		return fmt.Errorf("%s: write keepalive: %w", ID, err)
	}
	return flush(s.w)
}

func (s *streamWriter) Close() { s.w = nil }

func (s *streamWriter) Event(_ context.Context, ev contract.Event) error {
	if ev.Class == contract.EventError {
		return fmt.Errorf("%s: an error event is written by Fail", ID)
	}
	if ev.Protocol != Protocol {
		return fmt.Errorf("%s: an event in protocol %q, which this ingress does not forward", ID, ev.Protocol)
	}
	if len(ev.Raw) == 0 {
		return nil
	}
	if n := gjson.GetBytes(ev.Raw, "sequence_number"); n.Type == gjson.Number {
		s.seq = max(s.seq, n.Int())
	}
	return write(s.w, frame(ev.Raw))
}

func (s *streamWriter) Fail(_ context.Context, o contract.Outcome) error {
	if o.Protocol == Protocol && gjson.ValidBytes(o.Raw) && gjson.GetBytes(o.Raw, "type").String() == "response.failed" {
		return write(s.w, frame(o.Raw))
	}
	code, msg := detail(o)
	e := map[string]any{"message": msg}
	if code != "" {
		e["code"] = code
	}
	b, err := json.Marshal(map[string]any{"type": "response.failed", "sequence_number": s.seq + 1, "response": map[string]any{"status": "failed", "error": e}})
	if err != nil {
		return fmt.Errorf("%s: encode stream failure: %w", ID, err)
	}
	return write(s.w, frame(b))
}

func detail(o contract.Outcome) (code, msg string) {
	code, fallback := reason.Of(o)
	if code == "" {
		code = o.Code
	}
	msg = strings.TrimSpace(o.Message)
	if msg == "" {
		msg = fallback
	}
	if msg == "" {
		msg = http.StatusText(o.StatusCode())
	}
	return code, msg
}

func errorType(o contract.Outcome) string {
	if o.Type != "" {
		return o.Type
	}
	switch status := o.StatusCode(); {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status == http.StatusRequestTimeout, status >= http.StatusInternalServerError:
		return "server_error"
	}
	return "invalid_request_error"
}

func errorBody(o contract.Outcome) ([]byte, error) {
	if o.Protocol == Protocol && len(o.Raw) > 0 && gjson.ValidBytes(o.Raw) {
		return o.Raw, nil
	}
	code, msg := detail(o)
	e := map[string]any{"message": msg, "type": errorType(o)}
	if code != "" {
		e["code"] = code
	}
	b, err := json.Marshal(map[string]any{"error": e})
	if err != nil {
		return nil, fmt.Errorf("%s: encode error body: %w", ID, err)
	}
	return b, nil
}

func retryAfter(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

func (ingress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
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
	w.WriteHeader(o.StatusCode())
	return write(w, body)
}

func (ingress) WriteResult(_ context.Context, w http.ResponseWriter, _ *contract.Call, res *contract.Result) error {
	if res == nil {
		return fmt.Errorf("%s: no result", ID)
	}
	if res.Protocol != Protocol || len(res.Raw) == 0 {
		return fmt.Errorf("%s: a result in protocol %q with %d raw bytes; this ingress writes only a raw body in its own protocol", ID, res.Protocol, len(res.Raw))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return write(w, res.Raw)
}
