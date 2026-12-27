package httpsend

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type requestProxy struct {
	value string
	mu    sync.Mutex
	used  []*url.URL
}
type selectedProxy struct {
	url            *url.URL
	requestContext context.Context
}

type (
	requestProxyKey  struct{}
	selectedProxyKey struct{}
)

func WithProxy(req *http.Request, value string) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), requestProxyKey{}, &requestProxy{value: value}))
}

func Proxies(req *http.Request) []*url.URL {
	p, _ := req.Context().Value(requestProxyKey{}).(*requestProxy)
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.used)
}

type proxyTransports struct {
	base        *http.Transport
	environment func(*http.Request) (*url.URL, error)
	mu          sync.Mutex
	cache       map[string]*http.Transport
}

func (p *proxyTransports) RoundTrip(req *http.Request) (*http.Response, error) {
	state, _ := req.Context().Value(requestProxyKey{}).(*requestProxy)
	value := ""
	if state != nil {
		value = state.value
	}
	var selected *url.URL
	var err error
	switch value {
	case "":
		selected, err = p.environment(req)
	case "direct":
	default:
		selected, err = url.Parse(value)
	}
	if err != nil {
		return nil, errors.New("selecting the outbound proxy failed")
	}
	if state != nil && selected != nil {
		state.mu.Lock()
		state.used = append(state.used, selected)
		state.mu.Unlock()
	}

	routed := req.WithContext(context.WithValue(req.Context(), selectedProxyKey{}, selectedProxy{url: selected, requestContext: req.Context()}))
	res, err := p.transport(value).RoundTrip(routed)
	if err != nil {
		return nil, fmt.Errorf("send upstream HTTP request: %w", err)
	}
	return res, nil
}

func (p *proxyTransports) transport(value string) *http.Transport {
	p.mu.Lock()
	defer p.mu.Unlock()
	if tr := p.cache[value]; tr != nil {
		return tr
	}
	if len(p.cache) >= 32 {
		for _, tr := range p.cache {
			tr.CloseIdleConnections()
		}
		clear(p.cache)
	}
	tr := p.base.Clone()
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		selected, _ := req.Context().Value(selectedProxyKey{}).(selectedProxy)
		return selected.url, nil
	}
	tr.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
		if res.StatusCode != http.StatusOK {
			return &connectStatusError{status: res.StatusCode}
		}
		return nil
	}
	tr.DialTLSContext = proxyTLS(tr)
	p.cache[value] = tr
	return tr
}

func (p *proxyTransports) CloseIdleConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, tr := range p.cache {
		tr.CloseIdleConnections()
	}
}

func proxyTLS(tr *http.Transport) func(context.Context, string, string) (net.Conn, error) {
	config := &tls.Config{}
	if tr.TLSClientConfig != nil {
		config = tr.TLSClientConfig.Clone()
	}
	if tr.ForceAttemptHTTP2 && !slices.Contains(config.NextProtos, "h2") {
		config.NextProtos = append([]string{"h2", "http/1.1"}, config.NextProtos...)
	}
	dial := tr.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	timeout := tr.TLSHandshakeTimeout
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		selected, _ := ctx.Value(selectedProxyKey{}).(selectedProxy)
		if selected.url != nil && selected.url.Scheme == "https" {

			dialCtx, cancel := context.WithCancel(ctx)
			stop := context.AfterFunc(selected.requestContext, cancel) //nolint:contextcheck
			defer stop()
			defer cancel()
			ctx = dialCtx
		}
		raw, err := dial(ctx, network, addr)
		if err != nil {
			return nil, fmt.Errorf("dial outbound TLS: %w", err)
		}
		cfg := config.Clone()
		if selected.url != nil && selected.url.Scheme == "https" {
			cfg.ServerName = selected.url.Hostname()
			cfg.NextProtos = []string{"http/1.1"}
		} else if cfg.ServerName == "" {
			host, _, splitErr := net.SplitHostPort(addr)
			if splitErr != nil {
				return nil, fmt.Errorf("prepare TLS server name: %w", errors.Join(splitErr, raw.Close()))
			}
			cfg.ServerName = host
		}
		conn := tls.Client(raw, cfg)
		handshakeCtx := ctx
		if timeout > 0 {
			var cancel context.CancelFunc
			handshakeCtx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		if err := conn.HandshakeContext(handshakeCtx); err != nil {
			return nil, fmt.Errorf("TLS handshake: %w", errors.Join(err, raw.Close()))
		}
		return conn, nil
	}
}

type connectStatusError struct{ status int }

func (e *connectStatusError) Error() string {
	return fmt.Sprintf("proxy CONNECT returned status %d", e.status)
}

func ConnectionFailure(err error, key contract.Credential, proxies ...*url.URL) *contract.Failure {
	return ConnectionFailureAll(err, []contract.Credential{key}, proxies...)
}

func ConnectionFailureAll(err error, keys []contract.Credential, proxies ...*url.URL) *contract.Failure {
	unreached := false
	var status *connectStatusError
	var op *net.OpError
	if errors.As(err, &status) || (errors.As(err, &op) && (op.Op == "proxyconnect" || op.Op == "socks connect")) {
		unreached = true
	}
	message := "connecting to the upstream failed"
	if unreached {
		message = "connecting through the proxy failed"
	}
	return &contract.Failure{Category: contract.Transient, Unreached: unreached, Message: message, Err: RedactErrAll(err, keys, proxies...)}
}
