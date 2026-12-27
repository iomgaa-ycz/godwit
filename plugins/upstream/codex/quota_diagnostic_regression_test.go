package codex

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestQuotaDiagnosticsKeepRawNumbers(t *testing.T) {
	for _, userinfo := range []string{"300:proxy-password", "proxy-user:300", "95:proxy-password", "proxy-user:2000000000"} {
		t.Run(userinfo, func(t *testing.T) {
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Proxy-Authorization") == "" {
					t.Error("test proxy authentication missing")
				}
				w.Header().Set("X-Codex-Primary-Used-Percent", "95")
				w.Header().Set("X-Codex-Primary-Window-Minutes", "300")
				w.Header().Set("X-Codex-Primary-Reset-At", "2000000000")
				_, _ = io.WriteString(w, textReply)
			}))
			defer proxy.Close()
			a, acct := newTestAdapter(t, proxy, &fakeTokens{})
			acct.Proxy = strings.Replace(proxy.URL, "http://", "http://"+userinfo+"@", 1)
			acct.Settings = settings{BaseURL: "http://quota-test.invalid/codex", Instructions: "empty"}
			reply, err := a.Send(t.Context(), &contract.Call{}, attempt(), acct)
			if err != nil || reply.Result == nil || reply.Result.Quota == nil {
				t.Fatal("valid quota was lost after redaction")
			}
			q := reply.Result.Quota
			if len(q.Windows) != 1 || q.Windows[0].Used != 95 || q.Windows[0].Span != 5*time.Hour || q.Windows[0].Resets.Unix() != 2000000000 || a.invalidQuota.Load() != 0 {
				t.Fatal("proxy credential changed quota semantics")
			}
		})
	}
}

func TestQuotaQueryDiagnosticRedactsNumericProxy(t *testing.T) {
	for _, tc := range []struct {
		name, credential, field string
		username                bool
	}{
		{"short-password", "12345", "limit_window_seconds", false},
		{"at-bound", strings.Repeat("12345678", 8), "limit_window_seconds", false},
		{"over-bound", strings.Repeat("12345678", 8) + "9", "limit_window_seconds", false},
		{"long-password", strings.Repeat("123456789", 8), "reset_at", false},
		{"long-username", strings.Repeat("123456789", 8), "reset_after_seconds", true},
		{"long-float-overflow", "1" + strings.Repeat("0", 399), "used_percent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureQuotaLogs(t)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Proxy-Authorization") == "" {
					t.Error("test proxy authentication missing")
				}
				fields := map[string]json.RawMessage{"used_percent": []byte("95"), "limit_window_seconds": []byte("18000"), "reset_at": []byte("0")}
				fields[tc.field] = []byte("-" + tc.credential)
				if err := json.NewEncoder(w).Encode(map[string]any{"rate_limit": map[string]any{"primary_window": fields}}); err != nil {
					t.Error("fake quota response failed")
				}
			}))
			defer proxy.Close()
			a, acct := newTestAdapter(t, proxy, &fakeTokens{})
			userinfo := "proxy-user:" + tc.credential
			if tc.username {
				userinfo = tc.credential + ":proxy-password"
			}
			acct.Proxy = strings.Replace(proxy.URL, "http://", "http://"+userinfo+"@", 1)
			acct.Settings = settings{BaseURL: "http://quota-test.invalid/codex", Instructions: "empty"}
			q, err := a.QueryQuota(t.Context(), acct)
			if err == nil || len(q.Windows) != 0 {
				t.Fatal("invalid query produced a quota signal")
			}

			slog.Warn("quota query failed", "err", err)
			prefix := tc.credential
			if len(prefix) > 32 {
				prefix = prefix[:32]
			}
			if strings.Contains(err.Error(), prefix) || strings.Contains(logs.String(), prefix) {
				t.Fatal("query diagnostic exposed proxy credential prefix")
			}
			for _, want := range []string{"window=primary_window", "field=" + tc.field, "status 200", "number=-[key redacted]"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatal("query diagnostic lost safe field/status/number evidence")
				}
			}
		})
	}
}

func TestQuotaQueryDiagnosticBoundsNonSecretNumber(t *testing.T) {
	value := strings.Repeat("9", 100)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"rate_limit":{"primary_window":{"used_percent":95,"limit_window_seconds":`+value+`}}}`)
	}))
	defer s.Close()
	a, acct := newTestAdapter(t, s, &fakeTokens{})
	acct.Settings = settings{BaseURL: s.URL + "/codex"}
	_, err := a.QueryQuota(t.Context(), acct)
	if err == nil {
		t.Fatal("overflowing quota accepted")
	}
	_, number, ok := strings.Cut(err.Error(), "number=")
	if !ok || number != strings.Repeat("9", 64) {
		t.Fatal("non-secret numeric diagnostic lost its 64-byte bound")
	}
}

func TestQuotaDiagnosticUTF8OutputBound(t *testing.T) {
	logs := captureQuotaLogs(t)
	for _, value := range []string{strings.Repeat("a", 63) + "界", strings.Repeat("a", 64) + "界", strings.Repeat("a", 62) + "界", strings.Repeat("a", 63) + "\xff\xff"} {
		logs.Reset()
		h := quotaHeader()
		h.Set("X-Codex-Primary-Used-Percent", value)
		if (&adapter{}).headerQuota(context.Background(), h, h, time.Now()) != nil {
			t.Fatal("invalid quota accepted")
		}
		var event map[string]any
		if json.Unmarshal(logs.Bytes(), &event) != nil {
			t.Fatal("invalid diagnostic JSON")
		}
		got, ok := event["used-percent"].(string)
		if !ok || len(got) > 64 || !utf8.ValidString(got) {
			t.Fatal("serialized diagnostic exceeds UTF-8 byte bound")
		}
	}
}
