package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestSignedRequestsRefuseRedirects(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		for _, destination := range []string{"same origin", "other host", "HTTP downgrade"} {
			for _, quota := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d/%s/quota=%t", status, destination, quota), func(t *testing.T) {
					var reached, initial atomic.Int32
					ok := func(w http.ResponseWriter, _ *http.Request) {
						reached.Add(1)
						if quota {
							_, _ = io.WriteString(w, `{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":300}}}`)
						} else {
							_, _ = io.WriteString(w, textReply)
						}
					}
					target := httptest.NewServer(http.HandlerFunc(ok))
					defer target.Close()
					location := target.URL + "/redirected"
					switch destination {
					case "same origin":
						location = "/redirected"
					case "other host":
						location = strings.Replace(location, "127.0.0.1", "localhost", 1)
					}
					source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path == "/redirected" {
							ok(w, r)
							return
						}
						initial.Add(1)
						if r.Header.Get("Authorization") != "Bearer access-marker" || r.Header.Get("chatgpt-account-id") != "account-test" {
							t.Error("initial request lacks the expected signed identity")
						}
						w.Header().Set("Location", location)
						w.WriteHeader(status)
					}))
					defer source.Close()
					old := http.DefaultTransport
					http.DefaultTransport = source.Client().Transport
					t.Cleanup(func() { http.DefaultTransport = old })
					tokens := &fakeTokens{}
					a, acct := newTestAdapter(t, source, tokens)
					var err error
					if quota {
						acct.Settings = settings{BaseURL: source.URL + "/codex"}
						_, err = a.QueryQuota(context.Background(), acct)
					} else {
						_, err = a.Send(context.Background(), &contract.Call{}, attempt(), acct)
						var f *contract.Failure
						if !errors.As(err, &f) || f.Status != status {
							t.Error("redirect was not returned as the original HTTP failure")
						}
					}
					if err == nil || initial.Load() != 1 || reached.Load() != 0 || tokens.recovers != 0 {
						t.Fatalf("signed redirect reached a target or retried: error=%t initial=%d redirected=%d recoveries=%d", err != nil, initial.Load(), reached.Load(), tokens.recovers)
					}
				})
			}
		}
	}
}
