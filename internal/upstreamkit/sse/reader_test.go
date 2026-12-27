package sse

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type cutReader struct {
	text string
	err  error
}

func (r *cutReader) Read(p []byte) (int, error) {
	if r.text == "" {
		return 0, r.err
	}
	n := copy(p, r.text)
	r.text = r.text[n:]
	return n, nil
}

func TestSSELastFrameBeforeReadError(t *testing.T) {
	boom := errors.New("connection reset")
	rd := NewReader(&cutReader{text: `data: {"choices":[]}` + "\n", err: boom})
	ev, data, err := rd.Next()
	if err != nil || ev != "" || data != `{"choices":[]}` {
		t.Fatalf("first next: %q, %q, %v; want the frame", ev, data, err)
	}
	if _, _, err := rd.Next(); !errors.Is(err, boom) {
		t.Fatalf("second next: %v; want the read error", err)
	}
	if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("third next: %v; want io.EOF", err)
	}
}

func TestSSEPartialLineDroppedOnReadError(t *testing.T) {
	for name, partial := range map[string]string{
		"half of [DONE]":         "data: [DO",
		"field name and a space": "data: ",
		"field name only":        "data:",
	} {
		t.Run(name, func(t *testing.T) {
			boom := errors.New("connection reset")
			rd := NewReader(&cutReader{text: "data: {\"a\":1}\n\n" + partial, err: boom})
			ev, data, err := rd.Next()
			if err != nil || ev != "" || data != `{"a":1}` {
				t.Fatalf("first next: %q, %q, %v; want the frame {\"a\":1}", ev, data, err)
			}
			ev, data, err = rd.Next()
			if !errors.Is(err, boom) || ev != "" || data != "" {
				t.Fatalf("second next: %q, %q, %v; want the read error and no frame", ev, data, err)
			}
			if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("third next: %v; want io.EOF", err)
			}
		})
	}
}

func TestSSEOpenFrameBeforePartialLine(t *testing.T) {
	boom := errors.New("connection reset")
	rd := NewReader(&cutReader{text: "data: {\"a\":1}\ndata: [DO", err: boom})
	if _, data, err := rd.Next(); err != nil || data != `{"a":1}` {
		t.Fatalf("first next: %q, %v; want the frame {\"a\":1}", data, err)
	}
	if _, _, err := rd.Next(); !errors.Is(err, boom) {
		t.Fatalf("second next: %v; want the read error", err)
	}
	if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("third next: %v; want io.EOF", err)
	}
}

func TestSSELastLineWithoutNewlineAtEOF(t *testing.T) {
	rd := NewReader(&cutReader{text: "data: [DONE]", err: io.EOF})
	if _, data, err := rd.Next(); err != nil || data != "[DONE]" {
		t.Fatalf("first next: %q, %v; want %s", data, err, "[DONE]")
	}
	if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("second next: %v; want io.EOF", err)
	}
}

func TestSSECompleteLineKeptOnReadError(t *testing.T) {
	for name, text := range map[string]string{
		"lf":   "data: {\"a\":1}\n",
		"crlf": "data: {\"a\":1}\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			boom := errors.New("connection reset")
			rd := NewReader(&cutReader{text: text, err: boom})
			if _, data, err := rd.Next(); err != nil || data != `{"a":1}` {
				t.Fatalf("first next: %q, %v; want the frame {\"a\":1}", data, err)
			}
			if _, _, err := rd.Next(); !errors.Is(err, boom) {
				t.Fatalf("second next: %v; want the read error", err)
			}
		})
	}
}

type sameReadReader struct {
	text string
	err  error
	done bool
}

func (r *sameReadReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, r.err
	}
	r.done = true
	return copy(p, r.text), r.err
}

func TestSSECompleteLinesKeptWhenErrorComesWithData(t *testing.T) {
	for name, text := range map[string]string{
		"frame closed":           "data: {\"a\":1}\n\n",
		"frame closed, then [DO": "data: {\"a\":1}\n\ndata: [DO",
		"frame not closed":       "data: {\"a\":1}\n",
		"frame not closed, [DO":  "data: {\"a\":1}\ndata: [DO",
	} {
		t.Run(name, func(t *testing.T) {
			boom := errors.New("connection reset")
			rd := NewReader(&sameReadReader{text: text, err: boom})
			ev, data, err := rd.Next()
			if err != nil || ev != "" || data != `{"a":1}` {
				t.Fatalf("first next: %q, %q, %v; want the frame {\"a\":1}", ev, data, err)
			}
			ev, data, err = rd.Next()
			if !errors.Is(err, boom) || ev != "" || data != "" {
				t.Fatalf("second next: %q, %q, %v; want the read error and no frame", ev, data, err)
			}
			if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("third next: %v; want io.EOF", err)
			}
		})
	}
}

func TestSSEFrames(t *testing.T) {
	rd := NewReader(strings.NewReader(": keepalive\r\n\r\nevent: discarded\r\n\r\n" +
		"event: update\r\ndata: first\r\ndata:  second\r\nid: ignored\r\n\r\n" +
		"data: [DONE]\n\ndata: after marker\n\ndata:\n\n"))
	for i, want := range []struct{ event, data string }{
		{"update", "first\n second"}, {"", "[DONE]"}, {"", "after marker"}, {"", ""},
	} {
		event, data, err := rd.Next()
		if err != nil || event != want.event || data != want.data || rd.Bare() {
			t.Fatalf("frame %d: event=%q data=%q err=%v bare=%v", i, event, data, err, rd.Bare())
		}
	}
	if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after frames: %v; want io.EOF", err)
	}
}

func TestSSEBareJSON(t *testing.T) {
	for name, body := range map[string]string{
		"object": "{\n  \"error\": {}\n}",
		"array":  "[\n  {}\n]",
	} {
		t.Run(name, func(t *testing.T) {
			rd := NewReader(strings.NewReader(body))
			if rd.Bare() {
				t.Fatal("bare before reading")
			}
			event, data, err := rd.Next()
			if err != nil || event != "" || data != body || !rd.Bare() {
				t.Fatalf("bare body: event=%q data=%q err=%v bare=%v", event, data, err, rd.Bare())
			}
			if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("after body: %v; want io.EOF", err)
			}
		})
	}
}

func TestSSEBareJSONReadLimit(t *testing.T) {
	line := strings.Repeat("x", httpsend.ErrorBodyMost)
	rd := NewReader(strings.NewReader("{\n" + line + "\nnot read\n"))
	event, data, err := rd.Next()
	if err != nil || event != "" || data != "{\n"+line || !rd.Bare() {
		t.Fatalf("bounded body: event=%q length=%d err=%v bare=%v", event, len(data), err, rd.Bare())
	}
	if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after bounded body: %v; want io.EOF", err)
	}
}

func TestSSEBareJSONReadError(t *testing.T) {
	boom := errors.New("connection reset")
	rd := NewReader(&cutReader{text: "{\n", err: boom})
	event, data, err := rd.Next()
	if !errors.Is(err, boom) || event != "" || data != "" || !rd.Bare() {
		t.Fatalf("read error: event=%q length=%d err=%v bare=%v", event, len(data), err, rd.Bare())
	}
	if _, _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after read error: %v; want io.EOF", err)
	}
}
