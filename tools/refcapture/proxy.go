package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

var allowedHosts = []string{"dashscope.aliyuncs.com", "token-plan.maas.qianwenaiapi.com", "token-plan.cn-beijing.maas.aliyuncs.com"}

type intercept struct {
	server   *httptest.Server
	cert     tls.Certificate
	mu       sync.Mutex
	requests []wireRequest
	denied   []string
	answer   string
	conns    map[net.Conn]bool
	closing  bool
	wg       sync.WaitGroup
}

func newIntercept() (*intercept, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate temporary CA: %w", err)
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "refcapture temporary CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, root, root, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("sign temporary CA: %w", err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate interception key: %w", err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: allowedHosts, NotBefore: root.NotBefore, NotAfter: root.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, root, &leafKey.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("sign interception certificate: %w", err)
	}
	p := &intercept{cert: tls.Certificate{Certificate: [][]byte{cert}, PrivateKey: leafKey}, conns: make(map[net.Conn]bool)}
	p.server = httptest.NewServer(http.HandlerFunc(p.connect))
	return p, ca, nil
}

func allowed(host string) bool {
	for _, h := range allowedHosts {
		if host == h {
			return true
		}
	}
	return false
}

func (p *intercept) reject(w http.ResponseWriter, target string) {
	p.mu.Lock()
	p.denied = append(p.denied, target)
	p.mu.Unlock()
	http.Error(w, "refcapture: target refused", http.StatusForbidden)
}

func (p *intercept) connect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || r.Method != http.MethodConnect || port != "443" || !allowed(host) {
		p.reject(w, r.Method+" "+r.Host)
		return
	}

	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		http.Error(w, "refcapture: proxy closing", http.StatusServiceUnavailable)
		return
	}
	p.wg.Add(1)
	p.mu.Unlock()
	defer p.wg.Done()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		p.reject(w, "hijack failed")
		return
	}
	defer func() {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			p.mu.Lock()
			p.denied = append(p.denied, "connection close failed")
			p.mu.Unlock()
		}
		p.mu.Lock()
		delete(p.conns, conn)
		p.mu.Unlock()
	}()
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return
	}
	p.conns[conn] = true
	p.mu.Unlock()
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{p.cert}, MinVersion: tls.VersionTLS12})
	if err := secure.HandshakeContext(r.Context()); err != nil {
		return
	}
	request, err := http.ReadRequest(bufio.NewReader(secure))
	if err != nil {
		return
	}
	rec := httptest.NewRecorder()
	p.respond(rec, request, host)
	res := rec.Result()
	res.Close = true
	defer res.Body.Close() //nolint:errcheck
	if err := res.Write(secure); err != nil {
		return
	}
}

func (p *intercept) respond(w http.ResponseWriter, r *http.Request, tunnelHost string) {
	defer r.Body.Close() //nolint:errcheck
	if r.Host != tunnelHost || !allowed(tunnelHost) {
		p.reject(w, "tunnel host mismatch")
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/compatible-mode/v1/models" {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"object":"list","data":[{"id":"qwen3.6-plus","object":"model"}]}`); err != nil {
			return
		}
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/compatible-mode/v1/chat/completions" {
		p.reject(w, r.Method+" "+tunnelHost+r.URL.Path)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || !json.Valid(b) {
		http.Error(w, "invalid synthetic request", 400)
		return
	}
	matches := r.Header.Get("Authorization") == "Bearer "+syntheticKey
	if !matches {
		http.Error(w, "unexpected synthetic credential", http.StatusUnauthorized)
		return
	}
	p.mu.Lock()
	p.requests = append(p.requests, wireRequest{Method: r.Method, Host: tunnelHost, Path: r.URL.Path, BearerMatches: matches, ContentType: r.Header.Get("Content-Type"), Accept: r.Header.Get("Accept"), Body: json.RawMessage(b)})
	answer := p.answer
	p.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	if _, err := io.Copy(w, strings.NewReader(answer)); err != nil {
		return
	}
}

func (p *intercept) close() {
	p.mu.Lock()
	p.closing = true
	p.mu.Unlock()
	p.server.Close()
	p.mu.Lock()
	for conn := range p.conns {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			p.denied = append(p.denied, "cleanup close failed")
		}
	}
	p.mu.Unlock()
	p.wg.Wait()
}
