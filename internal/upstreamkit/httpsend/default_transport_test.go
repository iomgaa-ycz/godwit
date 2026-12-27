package httpsend

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type replacedDefaultTransport struct{ calls int }

func (r *replacedDefaultTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.calls++
	return nil, errors.New("replacement must not receive a routed request")
}

func TestNewClientWithReplacedDefaultTransport(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	replacement := &replacedDefaultTransport{}
	var nilTransport *http.Transport
	var upstreamCalls, proxyCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("X-Route", "direct")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		if r.URL.Scheme != "http" || r.URL.Host == "" {
			t.Error("explicit proxy did not receive an absolute target")
		}
		w.Header().Set("X-Route", "proxy")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closed.Close()
	for _, tc := range []struct {
		name      string
		transport http.RoundTripper
	}{{"custom", replacement}, {"nil", nil}, {"typed-nil", nilTransport}} {
		t.Run(tc.name, func(t *testing.T) {
			http.DefaultTransport = tc.transport
			client := NewClient()
			http.DefaultTransport = original
			defer client.CloseIdleConnections()
			for _, value := range []string{"", "direct", proxy.URL} {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, upstream.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := client.Do(WithProxy(req, value))
				if err != nil {
					t.Fatalf("replacement prevented a valid route: %v", err)
				}
				if err := res.Body.Close(); err != nil {
					t.Fatal(err)
				}
				want := "direct"
				if value == proxy.URL {
					want = "proxy"
				}
				if res.StatusCode != http.StatusNoContent || res.Header.Get("X-Route") != want {
					t.Fatal("replacement changed the selected route")
				}
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, upstream.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := client.Do(WithProxy(req, closed.URL))
			if res != nil {
				_ = res.Body.Close()
			}
			failure := ConnectionFailure(err, contract.Credential{})
			if err == nil || failure.Category != contract.Transient || !failure.Unreached || failure.Validate() != nil {
				t.Fatal("actual proxy refusal lost its Unreached classification")
			}
		})
	}
	if replacement.calls != 0 || upstreamCalls.Load() != 6 || proxyCalls.Load() != 3 {
		t.Fatal("replacement bypassed a proxy or received a routed request")
	}
}
