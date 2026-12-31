package anthropicmessages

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

func frame(name string, raw []byte) []byte {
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
	w http.ResponseWriter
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
	return &streamWriter{w: w}, nil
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
	return write(s.w, frame(eventName(ev.Raw), ev.Raw))
}

func eventName(raw []byte) string {
	t := gjson.GetBytes(raw, "type")
	if t.Type != gjson.String || strings.ContainsAny(t.Str, "\r\n") {
		return ""
	}
	return t.Str
}

func (s *streamWriter) Fail(_ context.Context, o contract.Outcome) error {
	body, err := errorBody(o, true)
	if err != nil {
		return err
	}
	return write(s.w, frame("error", body))
}

func errorType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusPaymentRequired:
		return "billing_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusConflict:
		return "conflict_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return "timeout_error"
	case 529:
		return "overloaded_error"
	}
	if status >= http.StatusInternalServerError {
		return "api_error"
	}
	return "invalid_request_error"
}

func errorBody(o contract.Outcome, inStream bool) ([]byte, error) {
	if o.Protocol == Protocol && len(o.Raw) > 0 && gjson.ValidBytes(o.Raw) {
		if e := gjson.GetBytes(o.Raw, "error"); !inStream || e.IsObject() && len(e.Map()) > 0 {
			return o.Raw, nil
		}
	}
	status := o.StatusCode()
	code, fallback := reason.Of(o)
	if code == "" {
		code = o.Code
	}
	msg := strings.TrimSpace(o.Message)
	if msg == "" {
		msg = fallback
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	detail := map[string]any{"type": errorType(status), "message": msg}
	if code != "" {
		detail["details"] = map[string]any{"error_code": code}
	}
	b, err := json.Marshal(map[string]any{"type": "error", "error": detail})
	if err != nil {
		return nil, fmt.Errorf("%s: encode error body: %w", ID, err)
	}
	return b, nil
}

func retryAfter(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

func (ingress) WriteOutcome(_ context.Context, w http.ResponseWriter, o contract.Outcome) error {
	body, err := errorBody(o, false)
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
