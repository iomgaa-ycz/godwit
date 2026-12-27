package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func captureQuotaLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &logs
}

func TestQuotaHeaderDiagnosticReasonsAndBounds(t *testing.T) {
	logs := captureQuotaLogs(t)
	for _, tc := range []struct {
		field, value, reason string
		missing              bool
	}{
		{"used-percent", "", "missing used-percent", true},
		{"used-percent", "-1", "invalid used-percent", false},
		{"window-minutes", "0", "invalid window-minutes", false},
		{"reset-at", "1.5", "invalid reset", false},
		{"reset-after-seconds", "9223372036854775807", "invalid reset", false},
		{"window-minutes", strings.Repeat("9", 100), "invalid window-minutes", false},
	} {
		logs.Reset()
		h := quotaHeader()
		h.Del("X-Codex-Secondary-Reset-At")
		if tc.missing {
			h.Del("X-Codex-Secondary-" + tc.field)
		} else {
			h.Set("X-Codex-Secondary-"+tc.field, tc.value)
		}
		h.Set("X-Codex-Primary-Reset-At", "0")
		h.Set("X-Codex-Secondary-Reset-After-Seconds", "60")
		if tc.field == "reset-after-seconds" {
			h.Set("X-Codex-Secondary-Reset-After-Seconds", tc.value)
		}
		a := &adapter{}
		if a.headerQuota(context.Background(), h, h, time.Now()) != nil || a.invalidQuota.Load() != 1 {
			t.Fatal("invalid reading was not atomically rejected")
		}
		var event map[string]any
		if json.Unmarshal(logs.Bytes(), &event) != nil {
			t.Fatal("diagnostic log is not a JSON event")
		}
		if event["window"] != "secondary" || event["reason"] != tc.reason {
			t.Fatalf("wrong diagnostic: %v", event)
		}
		want := tc.value
		if len(want) > 64 {
			want = want[:64]
		}
		if event[tc.field] != want || event["used-percent"] == nil || event["window-minutes"] == nil || event["reset-at"] == nil || event["reset-after-seconds"] == nil {
			t.Fatalf("missing or unbounded quota values: %v", event)
		}
	}
}

func TestQuotaDiagnosticsRedactSignedTokens(t *testing.T) {
	logs := captureQuotaLogs(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Codex-Primary-Used-Percent", "access-marker")
		w.Header().Set("X-Codex-Primary-Window-Minutes", "0")
		w.Header().Set("X-Codex-Primary-Reset-At", "id-marker")
		w.Header().Set("X-Codex-Primary-Reset-After-Seconds", "refresh-marker")
		w.Header().Set("X-Codex-Unrelated", "other-header-marker")
		w.Header().Set("Set-Cookie", "cookie-marker")
		_, _ = io.WriteString(w, textReply)
	}))
	defer s.Close()
	a, acct := newTestAdapter(t, s, &fakeTokens{})
	if _, err := a.Send(context.Background(), &contract.Call{}, attempt(), acct); err != nil {
		t.Fatal("model response failed")
	}
	got := logs.String()
	for _, forbidden := range []string{"access-marker", "refresh-marker", "id-marker", "other-header-marker", "cookie-marker", "hello", "X-Codex-Unrelated"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("diagnostic disclosed %s", forbidden)
		}
	}
	for _, want := range []string{"primary", "invalid used-percent", "[key redacted]", `"window-minutes":"0"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("diagnostic lacks %s", want)
		}
	}
}

func TestQuotaQueryDiagnosticSchemaOnly(t *testing.T) {
	for _, tc := range []struct {
		field, value, want string
	}{
		{"used_percent", "-1", "number=-1"},
		{"limit_window_seconds", "0", "number=0"},
		{"reset_at", "1.5", "number=1.5"},
		{"reset_after_seconds", "9223372036854775807", "number=9223372036854775807"},
		{"used_percent", `"access-marker"`, "type=string"},
		{"limit_window_seconds", `["refresh-marker"]`, "type=array"},
		{"reset_at", `{"id-marker":"body-marker"}`, "type=object"},
		{"reset_at", "true", "type=boolean"},
		{"reset_at", "null", "type=null"},
	} {
		t.Run(tc.field+tc.want, func(t *testing.T) {
			fields := map[string]json.RawMessage{"used_percent": []byte("95"), "limit_window_seconds": []byte("18000"), "reset_at": []byte("2000000000"), "reset_after_seconds": []byte("60")}
			fields[tc.field] = []byte(tc.value)
			if tc.field == "reset_after_seconds" {
				fields["reset_at"] = []byte("0")
			}
			b, err := json.Marshal(map[string]any{"rate_limit": map[string]any{"primary_window": fields, "access-marker": "body-marker"}, "token": "refresh-marker"})
			if err != nil {
				t.Fatal(err)
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Other", "other-header-marker")
				_, _ = w.Write(b)
			}))
			defer s.Close()
			a, acct := newTestAdapter(t, s, &fakeTokens{})
			acct.Settings = settings{BaseURL: s.URL + "/codex"}
			_, err = a.QueryQuota(context.Background(), acct)
			if err == nil {
				t.Fatal("bad quota accepted")
			}
			for _, want := range []string{"status 200", "window=primary_window", "field=" + tc.field, tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("query error lacks %s: %v", want, err)
				}
			}
			for _, forbidden := range []string{"access-marker", "refresh-marker", "id-marker", "body-marker", "other-header-marker"} {
				if strings.Contains(err.Error(), forbidden) {
					t.Fatalf("query error disclosed %s", forbidden)
				}
			}
		})
	}
}
