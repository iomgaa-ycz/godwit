package anthropic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSendLetsTheSentBodyGo(t *testing.T) {
	for _, broken := range []bool{false, true} {
		a := newAdapter()
		var kept []*http.Request
		a.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			kept = append(kept, r)
			if _, err := r.GetBody(); err != nil {
				return nil, fmt.Errorf("replay the sent body: %w", err)
			}
			if broken {
				return nil, errors.New("the connection broke")
			}
			return &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"api_error","message":"no"}}`)), Request: r}, nil
		})
		if _, err := a.Send(context.Background(), testCall(true), attempt(`{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`, "m"), account(t, "http://upstream.test")); err == nil || strings.Contains(err.Error(), "let go") {
			t.Fatalf("broken %v: Send returned %v, want the upstream failure", broken, err)
		}
		if len(kept) == 0 {
			t.Fatal("nothing was sent")
		}
		for _, r := range kept {
			if _, err := r.GetBody(); err == nil {
				t.Fatalf("broken %v: the sent body can still be read after Send returned", broken)
			}
		}
	}
}
