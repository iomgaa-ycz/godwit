package httpsend

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestNewClientReusesConnectionsAfterABurst(t *testing.T) {
	for name, mk := range map[string]func() *http.Client{"NewClient": NewClient, "NewHTTP1Client": NewHTTP1Client} {
		t.Run(name, func(t *testing.T) { burstsReuse(t, mk()) })
	}
}

func burstsReuse(t *testing.T, c *http.Client) {
	const n = 160
	var opened atomic.Int32
	var gate atomic.Pointer[sync.WaitGroup]
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		g := gate.Load()
		g.Done()
		g.Wait()
		_, _ = io.WriteString(w, "ok")
	}))
	s.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			opened.Add(1)
		}
	}
	s.Start()
	defer s.Close()
	defer c.CloseIdleConnections()
	burst := func() {
		g := &sync.WaitGroup{}
		g.Add(n)
		gate.Store(g)
		var done sync.WaitGroup
		for range n {
			done.Go(func() {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL, nil)
				if err != nil {
					t.Error(err)
					return
				}
				res, err := c.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
			})
		}
		done.Wait()
	}
	burst()
	first := opened.Load()
	burst()
	if again := opened.Load() - first; first != n || again != 0 {
		t.Fatalf("first burst of %d opened %d connections, the second opened %d more; want %d and 0", n, first, again, n)
	}
}
