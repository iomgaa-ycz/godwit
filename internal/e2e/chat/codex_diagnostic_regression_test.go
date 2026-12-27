package chat_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

func diagnosticStatus(t *testing.T, relay *httptest.Server, path string) (int, bool) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, relay.URL+path, nil)
	if err != nil {
		t.Fatal("build local diagnostic request failed")
	}
	res, err := relay.Client().Do(req)
	if err != nil {
		t.Fatal("local diagnostic request failed")
	}
	_, readErr := io.Copy(io.Discard, res.Body)
	if err := res.Body.Close(); err != nil {
		t.Error("close local diagnostic response failed")
	}
	return res.StatusCode, readErr != nil
}

func TestCodexQuotaDiagnosticNoImplicitReplay(t *testing.T) {
	var actual atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if actual.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error("disconnect fake upstream failed")
			return
		}
		if err := conn.Close(); err != nil {
			t.Error("close fake upstream connection failed")
		}
	}))
	defer upstream.Close()
	d := &codexQuotaDiagnostic{proxy: "direct"}
	relay := d.relay(upstream.URL)
	defer relay.Close()
	if status, _ := diagnosticStatus(t, relay, "/wham/usage"); status != 401 {
		t.Fatal("first upstream status changed")
	}
	if status, _ := diagnosticStatus(t, relay, "/wham/usage"); status != 502 {
		t.Fatal("failed network attempt was replayed or hidden")
	}
	if status, _ := diagnosticStatus(t, relay, "/wham/usage"); status != 429 || actual.Load() != 2 || d.quotas.Load() != 2 {
		t.Fatal("actual requests and reported budget diverged")
	}
}

func TestCodexQuotaDiagnosticPartialResponse(t *testing.T) {
	for _, status := range []int{200, 401} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", "500")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"rate_limit":`)
			}))
			defer upstream.Close()
			d := &codexQuotaDiagnostic{proxy: "direct"}
			relay := d.relay(upstream.URL)
			defer relay.Close()
			got, readFailed := diagnosticStatus(t, relay, "/wham/usage")
			if got != status || !readFailed || len(d.replies) != 1 || d.replies[0].Status != status || d.replies[0].MediaType != "application/json" {
				t.Fatal("partial response lost its status, media type, or read failure")
			}
		})
	}
}

func TestCodexQuotaDiagnosticRotationAnd401(t *testing.T) {
	for _, mode := range []string{"forced", "cached", "unpersisted"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			a := codexAccount(t, dir, "http://unused.invalid/codex", false)
			seed, err := codexauth.ParseSeed(a.Credential.Reveal())
			if err != nil {
				t.Fatal("invalid fake seed")
			}
			path := filepath.Join(dir, codexauth.Fingerprint(a.Credential.Reveal())+".token")
			var rotations atomic.Int32
			fakeCodexAuth(t, func(w http.ResponseWriter, _ *http.Request) {
				if mode == "unpersisted" && rotations.Load() == 0 {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Error("block fake token persistence failed")
					}
				}
				n := strconv.Itoa(int(rotations.Add(1)))
				_, _ = io.WriteString(w, `{"access_token":"rotated-access-`+n+`","refresh_token":"rotated-refresh-`+n+`","id_token":"rotated-id-`+n+`"}`)
			})
			if mode == "cached" {
				current := seed
				current.AccessToken = contract.NewCredential([]byte("cached-access-marker"))
				current.RefreshToken = contract.NewCredential([]byte("cached-refresh-marker"))
				current.IDToken = contract.NewCredential([]byte("cached-id-marker"))
				data, err := current.AuthJSON()
				if err != nil || os.WriteFile(path, data, 0o600) != nil {
					t.Fatal("write fake cached record failed")
				}
			}
			var queries atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				keys := codexauth.CachedTokens(a.Credential.Reveal())
				if len(keys) != 3 {
					t.Error("actual tokens were not loaded")
					return
				}
				if r.URL.Path == "/codex/responses" {
					w.Header().Set("X-Codex-Primary-Used-Percent", string(keys[0].Reveal()))
					w.Header().Set("X-Codex-Primary-Window-Minutes", string(keys[1].Reveal()))
					w.Header().Set("X-Codex-Primary-Reset-At", string(keys[2].Reveal()))
					sse(w, codexText)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if queries.Add(1) == 1 {
					w.Header().Set("Content-Length", "500")
					w.WriteHeader(401)
					_, _ = io.WriteString(w, `{"error":`)
					return
				}
				_, _ = io.WriteString(w, `{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":300}}}`)
			}))
			defer upstream.Close()
			d := &codexQuotaDiagnostic{keys: []contract.Credential{seed.AccessToken, seed.RefreshToken, seed.IDToken}, credential: a.Credential, proxy: "direct"}
			relay := d.relay(upstream.URL)
			defer relay.Close()
			a.Settings, _ = json.Marshal(map[string]string{"base_url": relay.URL + "/codex", "instructions": "empty"})
			world := newWorld(t, codexOptions(t, dir, a))
			if got := world.call(request(true, "")); got.status != 200 {
				t.Fatal("local diagnostic model failed")
			}
			set, release := world.rt.Acquire()
			defer release()
			part, _ := set.Upstream(codex.ID)
			parsed, err := part.Impl.ParseAccount(a.Settings)
			if err != nil {
				t.Fatal("local diagnostic settings rejected")
			}
			q, err := part.Impl.(contract.QuotaQuerier).QueryQuota(t.Context(), contract.UpstreamAccount{ID: a.ID, Settings: parsed, Credential: a.Credential, Proxy: "direct"})
			if err != nil || len(q.Windows) != 1 || queries.Load() != 2 || d.quotas.Load() != 2 || d.models.Load() != 1 {
				t.Fatal("truncated 401 recovery or actual budget changed")
			}
			report, err := d.report()
			if err != nil || !strings.Contains(string(report), `"status":401`) {
				t.Fatal("truncated 401 evidence missing")
			}
			for _, key := range append([]contract.Credential{seed.AccessToken, seed.RefreshToken, seed.IDToken}, codexauth.CachedTokens(a.Credential.Reveal())...) {
				text := diagnosticQuotaError(errors.New("status=200: "+string(key.Reveal())), a.Credential)
				if text != "status=200: [key redacted]" {
					t.Fatal("quota failure text lost status or exposed seed/current credentials")
				}
			}
			for _, marker := range []string{"rotated-access-", "rotated-refresh-", "rotated-id-", "cached-access-marker", "cached-refresh-marker", "cached-id-marker", "access-e2e-", "refresh-e2e-", "id-e2e-"} {
				if strings.Contains(string(report), marker) {
					t.Fatal("diagnostic exposed a seed or current credential")
				}
			}
		})
	}
}

func TestCodexQuotaDiagnosticProxyAndUTF8(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") == "" {
			t.Error("test proxy authentication missing")
		}
		w.Header().Set("X-Codex-Primary-Used-Percent", "diagnostic-proxy-user")
		w.Header().Set("X-Codex-Primary-Window-Minutes", "diagnostic-proxy-password")
		sse(w, codexText)
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	proxyURL.User = url.UserPassword("diagnostic-proxy-user", "diagnostic-proxy-password")
	d := &codexQuotaDiagnostic{proxy: proxyURL.String()}
	relay := d.relay("http://diagnostic.invalid")
	defer relay.Close()
	if status, _ := diagnosticStatus(t, relay, "/codex/responses"); status != 200 {
		t.Fatal("local proxy request failed")
	}
	for _, value := range []string{strings.Repeat("a", 63) + "界", strings.Repeat("a", 64) + "界", strings.Repeat("a", 63) + "\xff"} {
		h := http.Header{}
		h.Set("X-Codex-Primary-Used-Percent", value)
		d.observe("model", &http.Response{StatusCode: 200, Header: h}, nil, nil)
	}
	report, err := d.report()
	if err != nil || strings.Contains(string(report), "diagnostic-proxy-") {
		t.Fatal("proxy credentials exposed in diagnostic")
	}
	for _, reply := range d.replies {
		for _, value := range reply.Headers {
			if !utf8.ValidString(value) || len(value) > 64 {
				t.Fatal("serialized diagnostic value exceeds UTF-8 bound")
			}
		}
	}
}

func TestCodexQuotaDiagnosticCredentialsFailClosed(t *testing.T) {
	var actual atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { actual.Add(1) }))
	defer upstream.Close()
	d := &codexQuotaDiagnostic{credential: contract.NewCredential([]byte("unloaded-seed-marker")), proxy: "direct"}
	relay := d.relay(upstream.URL)
	defer relay.Close()
	if status, _ := diagnosticStatus(t, relay, "/codex/responses"); status != 502 || d.models.Load() != 0 || actual.Load() != 0 || len(d.replies) != 0 {
		t.Fatal("diagnostic sent or observed a request without complete redaction material")
	}
}
