package openaicompat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type keptRequests struct {
	sent   []*http.Request
	broken bool
}

func (k *keptRequests) RoundTrip(r *http.Request) (*http.Response, error) {
	k.sent = append(k.sent, r)
	if _, err := r.GetBody(); err != nil {
		return nil, fmt.Errorf("replay the sent body: %w", err)
	}
	if k.broken {
		return nil, errors.New("the connection broke")
	}
	return &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"no"}}`)), Request: r}, nil
}

func TestSendLetsTheSentBodyGo(t *testing.T) {
	for _, tc := range []struct{ stream, broken bool }{{false, false}, {true, false}, {false, true}} {
		a := newAdapter()
		kept := &keptRequests{broken: tc.broken}
		a.client.Transport = kept
		if _, err := a.Send(context.Background(), call(tc.stream), attempt(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`, "m"), account("http://upstream.test/v1")); err == nil || strings.Contains(err.Error(), "let go") {
			t.Fatalf("%+v: Send returned %v, want the upstream failure", tc, err)
		}
		if len(kept.sent) == 0 {
			t.Fatal("nothing was sent")
		}
		for _, r := range kept.sent {
			if _, err := r.GetBody(); err == nil {
				t.Fatalf("%+v: the sent body can still be read after Send returned", tc)
			}
		}
	}
}
