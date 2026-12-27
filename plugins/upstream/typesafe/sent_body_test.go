package typesafe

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
	return &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"no"}`)), Request: r}, nil
}

func TestSendLetsTheSentBodyGo(t *testing.T) {
	for _, broken := range []bool{false, true} {
		a := newAdapter()
		kept := &keptRequests{broken: broken}
		a.client.Transport = kept
		if _, err := a.Send(context.Background(), call(), attempt(`{"model":"jev-latest","input":"hi"}`, "jev-latest"), account(t, "http://upstream.test")); err == nil || strings.Contains(err.Error(), "let go") {
			t.Fatalf("broken %v: Send returned %v, want the upstream failure", broken, err)
		}
		if len(kept.sent) == 0 {
			t.Fatal("nothing was sent")
		}
		for _, r := range kept.sent {
			if _, err := r.GetBody(); err == nil {
				t.Fatalf("broken %v: the sent body can still be read after Send returned", broken)
			}
		}
	}
}
