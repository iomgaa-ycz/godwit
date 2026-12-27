package main

import (
	"archive/tar"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInterceptAllowsOnlyLocalAnswers(t *testing.T) {
	p, ca, err := newIntercept()
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	p.answer = "data: [DONE]\n\n"
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("invalid temporary CA")
	}
	proxyURL, err := url.Parse(p.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for _, host := range allowedHosts {
		req, err := http.NewRequestWithContext(t.Context(), "POST", "https://"+host+"/compatible-mode/v1/chat/completions", strings.NewReader(`{"stream":true}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+syntheticKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		if closeErr := res.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || res.StatusCode != 200 || string(body) != p.answer {
			t.Fatalf("local answer: %d %s %v", res.StatusCode, body, err)
		}
	}
	for _, target := range []string{
		"https://models.dev/api.json", "https://dashscope.aliyuncs.com.evil/chat/completions",
		"https://dashscope.aliyuncs.com:444/compatible-mode/v1/chat/completions",
		"http://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
		"https://dashscope.aliyuncs.com/apps/anthropic/models",
	} {
		req, err := http.NewRequestWithContext(t.Context(), "GET", target, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)

		if err == nil {
			if err := res.Body.Close(); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("target escaped denial: %s", target)
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 3 || len(p.denied) != 5 {
		t.Fatalf("requests %d denials %v", len(p.requests), p.denied)
	}
	for _, r := range p.requests {
		if !r.BearerMatches || r.ContentType != "application/json" || r.Accept != "text/event-stream" {
			t.Fatalf("capture mismatch: %+v", r)
		}
	}
}

func TestSampleProvenanceAndComparison(t *testing.T) {
	out := t.TempDir()
	samples := scenarios()[:1]
	samples[0].Source = source{Project: "magpie", Commit: revision, Command: captureCommand, GeneratedAt: "2026-11-20T00:00:00Z"}
	if err := saveSamples(samples, out, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "S1.json")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	var actual sample
	if err := json.Unmarshal(b, &actual); err != nil {
		t.Fatal(err)
	}
	if actual.Source != samples[0].Source {
		t.Fatalf("lost source: %+v", actual.Source)
	}
	samples[0].Source.GeneratedAt = "2026-11-21T00:00:00Z"
	if err := saveSamples(samples, out, true); err != nil {
		t.Fatal(err)
	}
	samples[0].Source.Commit = "different-reference"
	if err := saveSamples(samples, out, true); err == nil {
		t.Fatal("ignored changed reference identity")
	}
	after, err := os.ReadFile(filepath.Join(out, "S1.json")) //nolint:gosec
	if err != nil || !bytes.Equal(b, after) {
		t.Fatal("comparison rewrote fixture")
	}
}

func TestExportRejectsUnsafeEntries(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind byte
	}{
		{"../escape", tar.TypeReg}, {"/absolute", tar.TypeReg}, {".env", tar.TypeReg}, {"nested/.env.local", tar.TypeReg}, {"link", tar.TypeSymlink},
	} {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		if err := tw.WriteHeader(&tar.Header{Name: tc.name, Mode: 0o600, Typeflag: tc.kind, Linkname: "/tmp/escape"}); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := extract(tar.NewReader(&b), t.TempDir()); err == nil {
			t.Fatalf("accepted unsafe entry %s", tc.name)
		}
	}
}

func TestRuntimeEnvironmentIsIsolated(t *testing.T) {
	t.Setenv("TEST_REAL_CREDENTIAL", "never-inherit-this")
	t.Setenv("NO_PROXY", "*")
	env := strings.Join(runtimeEnv("/tmp/isolated", "/tmp/isolated/ca", "http://127.0.0.1:1234", "127.0.0.1:2345"), "\n")
	if strings.Contains(env, "TEST_REAL_CREDENTIAL") || strings.Contains(env, "NO_PROXY=*") {
		t.Fatal("runtime inherited ambient configuration")
	}
	for _, expected := range []string{"HOME=/tmp/isolated", "NO_PROXY=\n", "MAGPIE_NO_ACCOUNTS=1", "SSL_CERT_FILE=/tmp/isolated/ca", "HTTPS_PROXY=http://127.0.0.1:1234"} {
		if !strings.Contains(env, expected) {
			t.Fatalf("missing isolation setting %s", expected)
		}
	}
}
