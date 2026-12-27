package httpsend

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"sync/atomic"
	"testing"
)

func TestHTTPSProxyEnvironment(t *testing.T) {
	if target := os.Getenv("GODWIT_TEST_HTTPS_TARGET"); target != "" {

		cert := httptest.NewTLSServer(http.NotFoundHandler())
		defer cert.Close()
		client, p := proxyClient(t, cert)
		p.base.TLSClientConfig.ServerName = "example.com"
		for _, address := range []string{target, os.Getenv("GODWIT_TEST_DIRECT_TARGET")} {
			res := getProxy(t, client, address, "")
			body, err := io.ReadAll(res.Body)
			_ = res.Body.Close()
			if err != nil || string(body) != "HTTP/2.0" {
				t.Fatalf("environment h2 result %s: %v", body, err)
			}
		}
		return
	}
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			http.Error(w, "expected HTTP/2", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "HTTP/2.0")
	}))
	up.EnableHTTP2 = true
	up.StartTLS()
	defer up.Close()
	var count atomic.Int32
	offers := make(chan []string, 4)
	proxy := tunnelProxy(t, true, &count, offers)
	_, port, err := net.SplitHostPort(up.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestHTTPSProxyEnvironment$", "-test.v") //nolint:gosec
	cmd.Env = append(os.Environ(), "GODWIT_TEST_HTTPS_TARGET=https://proxy-upstream.invalid:"+port, "GODWIT_TEST_DIRECT_TARGET="+up.URL, "HTTPS_PROXY="+proxy.URL, "https_proxy=", "NO_PROXY=", "no_proxy=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("https environment child: %s: %v", out, err)
	}
	if count.Load() != 1 {
		t.Fatalf("environment CONNECT count %d", count.Load())
	}
	if got := <-offers; !slices.Equal(got, []string{"http/1.1"}) {
		t.Fatalf("environment proxy ALPN %v", got)
	}
}
