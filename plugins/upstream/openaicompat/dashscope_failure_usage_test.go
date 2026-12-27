package openaicompat

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type singleDashFrame struct {
	frame  []byte
	reads  int
	closed bool
}

func (b *singleDashFrame) Read(p []byte) (int, error) {
	b.reads++
	if b.reads > 1 {
		return 0, io.ErrNoProgress
	}
	return copy(p, b.frame), nil
}
func (b *singleDashFrame) Close() error { b.closed = true; return nil }

func TestDashScopeCollectorFailureKeepsSameFrameUsageWithoutReading(t *testing.T) {
	body := &singleDashFrame{frame: []byte(sse(`{"choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":"stop"},{"index":1,"delta":{"content":42}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12,"prompt_tokens_details":{"cached_tokens":3}}}`))}
	stream := newStream(context.Background(), &http.Response{Body: body}, "m", contract.NewCredential([]byte("test-key")))
	rep, err := collectDashScope(stream, http.Header{"X-Request-Id": []string{"same-frame"}})
	f := failureOf(t, err)
	if rep.Result != nil || f.Category != contract.Transient || usageOf(f.Usage) != [4]int{7, 2, 3, 0} || f.Header.Get("X-Request-Id") != "same-frame" {
		t.Fatalf("lost controlled failure or measured cache partition: %+v %+v", rep, f)
	}
	if body.reads != 1 || !body.closed {
		t.Fatalf("collector read after failure or leaked body: reads=%d closed=%t", body.reads, body.closed)
	}
}
