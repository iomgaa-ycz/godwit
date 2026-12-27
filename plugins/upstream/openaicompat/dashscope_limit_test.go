package openaicompat

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type endlessDashBody struct {
	prefix io.Reader
	line   string
	count  int
	closed bool
}

func (b *endlessDashBody) Read(p []byte) (int, error) {
	if b.prefix != nil {
		n, err := b.prefix.Read(p)
		b.count += n
		if err == io.EOF {
			b.prefix = nil
		}
		if n > 0 || err != io.EOF {
			return n, err //nolint:wrapcheck
		}
	}

	line := b.line
	if line == "" {
		line = "data:                 \n"
	}
	for i := range p {
		p[i] = line[(b.count+i)%len(line)]
	}
	b.count += len(p)
	return len(p), nil
}
func (b *endlessDashBody) Close() error { b.closed = true; return nil }

func TestDashScopeBoundsMultilineReads(t *testing.T) {
	for _, tc := range []struct{ name, tail, line string }{
		{"unclosed JSON", "data: {\n", "data:                 \n"},
		{"unclosed DONE", "data: [DONE]\n", ": pad\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := sse(`{"choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`) + tc.tail
			body := &endlessDashBody{prefix: strings.NewReader(prefix), line: tc.line}
			stream := newStream(context.Background(), &http.Response{Body: body}, "m", contract.NewCredential([]byte(testKey)))
			rep, err := collectDashScope(stream, http.Header{"X-Request-Id": []string{"bounded"}})
			f := failureOf(t, err)
			if rep.Result != nil || f.Category != contract.Transient || usageOf(f.Usage) != [4]int{7, 2, 0, 0} || f.Header.Get("X-Request-Id") != "bounded" {
				t.Fatalf("lost controlled failure/usage/header: %+v %+v", rep, f)
			}
			if body.count > httpsend.ReplyBodyMost+1 || !body.closed {
				t.Fatalf("unbounded read or leaked body: bytes=%d closed=%v", body.count, body.closed)
			}
		})
	}
}

func TestDashScopeRetainsPendingUsageAtLimit(t *testing.T) {
	frame := sse(`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`)
	pad := ":" + strings.Repeat(" ", httpsend.ReplyBodyMost-len(frame)-1) + "\n"
	body := &endlessDashBody{prefix: strings.NewReader(pad + frame), line: ": pad\n"}
	stream := newStream(context.Background(), &http.Response{Body: body}, "m", contract.NewCredential([]byte(testKey)))
	rep, err := collectDashScope(stream, http.Header{"X-Request-Id": []string{"bounded"}})
	f := failureOf(t, err)
	if rep.Result != nil || usageOf(f.Usage) != [4]int{7, 2, 0, 0} || f.Header.Get("X-Request-Id") != "bounded" {
		t.Fatalf("lost pending measured usage/header: %+v %+v", rep, f)
	}
	if body.count > httpsend.ReplyBodyMost+1 || !body.closed {
		t.Fatalf("unbounded read or leaked body: bytes=%d closed=%v", body.count, body.closed)
	}
}
