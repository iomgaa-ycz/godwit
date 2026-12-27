package codex

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func quotaHeader() http.Header {
	return http.Header{"X-Codex-Primary-Used-Percent": {"95"}, "X-Codex-Primary-Window-Minutes": {"300"}, "X-Codex-Primary-Reset-At": {"2000000000"}, "X-Codex-Primary-Reset-After-Seconds": {"60"}, "X-Codex-Secondary-Used-Percent": {"20"}, "X-Codex-Secondary-Window-Minutes": {"10080"}}
}

func TestHeaderQuotaAtomicValidation(t *testing.T) {
	now := time.Unix(1900000000, 0)
	a := &adapter{}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	q := a.headerQuota(context.Background(), quotaHeader(), quotaHeader(), now)
	if q == nil || q.Complete || !q.ObservedAt.Equal(now) || len(q.Windows) != 2 || q.Windows[0].Name != "5 hours" || q.Windows[1].Name != "7 days" || q.Windows[0].Used != 95 || q.Windows[0].Resets.Unix() != 2000000000 {
		t.Fatal(q)
	}
	for _, tc := range []struct {
		field, value string
		remove       bool
	}{
		{"Used-Percent", "", true}, {"Used-Percent", "-1", false}, {"Used-Percent", "NaN", false}, {"Used-Percent", "+Inf", false}, {"Used-Percent", "bad", false}, {"Window-Minutes", "0", false}, {"Window-Minutes", "-1", false}, {"Window-Minutes", "1.5", false}, {"Window-Minutes", "9223372036854775807", false}, {"Reset-At", "1.5", false}, {"Reset-After-Seconds", "bad", false},
	} {
		h := quotaHeader()
		k := "X-Codex-Secondary-" + tc.field
		if tc.remove {
			h.Del(k)
		} else {
			h.Set(k, tc.value)
		}
		if sig := a.headerQuota(context.Background(), h, h, now); sig != nil {
			t.Fatalf("accepted bad secondary %s %q", tc.field, tc.value)
		}
	}
	if a.invalidQuota.Load() != 11 || !strings.Contains(logs.String(), "invalid codex response quota") {
		t.Fatal(a.invalidQuota.Load(), logs.String())
	}
	h := http.Header{}
	if a.headerQuota(context.Background(), h, h, now) != nil {
		t.Fatal("missing header became signal")
	}
	h.Set("x-codex-primary-used-percent", "10")
	h.Set("x-codex-primary-window-minutes", "7")
	h.Set("x-codex-primary-reset-at", "0")
	h.Set("x-codex-primary-reset-after-seconds", "60")
	q = a.headerQuota(context.Background(), h, h, now)
	if q == nil || q.Windows[0].Name != "7 minutes" || !q.Windows[0].Resets.Equal(now.Add(time.Minute)) {
		t.Fatal(q)
	}
	h.Set("x-codex-primary-reset-after-seconds", "-1")
	q = a.headerQuota(context.Background(), h, h, now)
	if q == nil || !q.Windows[0].Resets.IsZero() {
		t.Fatal(q)
	}
}

func TestQuotaQueryBody(t *testing.T) {
	now := time.Unix(1900000000, 0)
	for _, tc := range []struct {
		body  string
		valid bool
		count int
	}{
		{`{"rate_limit":{"primary_window":{"used_percent":95,"limit_window_seconds":18000,"reset_at":2000000000,"reset_after_seconds":60},"secondary_window":{"used_percent":1,"limit_window_seconds":604800,"reset_after_seconds":60}}}`, true, 2},
		{`{"rate_limit":{"primary_window":null,"secondary_window":{"used_percent":0,"limit_window_seconds":60}}}`, true, 1},
		{`{"rate_limit":{"primary_window":{"used_percent":0,"limit_window_seconds":60}}}`, true, 1},
		{`{"rate_limit":{}}`, false, 0},
		{`{}`, false, 0},
		{`not JSON`, false, 0},
		{`{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":18000},"secondary_window":{"limit_window_seconds":604800}}}`, false, 0},
		{`{"rate_limit":{"primary_window":{"used_percent":-1,"limit_window_seconds":60}}}`, false, 0},
		{`{"rate_limit":{"primary_window":{"used_percent":null,"limit_window_seconds":60}}}`, false, 0},
		{`{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":0}}}`, false, 0},
		{`{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":60,"reset_at":1.5}}}`, false, 0},
		{`{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":60,"reset_after_seconds":null}}}`, false, 0},
	} {
		q, err := quotaBody([]byte(tc.body), now)
		if tc.valid {
			if err != nil || !q.Complete || !q.ObservedAt.Equal(now) || len(q.Windows) != tc.count {
				t.Fatal(tc.body, q, err)
			}
		} else if err == nil {
			t.Fatal("accepted " + tc.body)
		}
	}
}

func TestQuotaQueryHTTPAndProxy(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		valid      bool
	}{{"ok", `{"rate_limit":{"primary_window":{"used_percent":95,"limit_window_seconds":18000}}}`, 200, true}, {"non JSON", "not JSON", 200, false}, {"HTTP", `{}`, 500, false}, {"oversize", strings.Repeat(" ", 1<<20) + `{}`, 200, false}} {
		t.Run(tc.name, func(t *testing.T) {
			seen := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen++
				if r.Method != "GET" || r.URL.Path != "/api/wham/usage" || r.Header.Get("Accept") != "application/json" || r.Header.Get("Authorization") != "Bearer access-marker" || r.Header.Get("chatgpt-account-id") != "account-test" || r.Header.Get("originator") != "codex_cli_rs" || r.Header.Get("version") != "" || r.UserAgent() == "" {
					t.Error("query identity")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer s.Close()
			tokens := &fakeTokens{}
			a, acct := newTestAdapter(t, s, tokens)
			acct.Settings = settings{BaseURL: "http://upstream.invalid/api/codex"}
			acct.Proxy = s.URL
			if a.QuotaInterval(acct) != 5*time.Minute {
				t.Fatal("interval")
			}
			q, err := a.QueryQuota(context.Background(), acct)
			if tc.valid {
				if err != nil || !q.Complete || q.Windows[0].Used != 95 {
					t.Fatal(q, err)
				}
			} else if err == nil {
				t.Fatal("query accepted")
			}
			if seen != 1 || tokens.gets != 1 {
				t.Fatal(seen, tokens.gets)
			}
			acct.Settings = settings{BaseURL: s.URL}
			if a.QuotaInterval(acct) != 0 {
				t.Fatal("custom query interval")
			}
			if _, err := a.QueryQuota(context.Background(), acct); err == nil {
				t.Fatal("query with no known endpoint")
			}
		})
	}
}

func TestModelRequestProxy(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Host != "upstream.invalid" || r.URL.Path != "/responses" {
			t.Error(r.URL)
		}
		_, _ = io.WriteString(w, textReply)
	}))
	defer s.Close()
	a, acct := newTestAdapter(t, s, &fakeTokens{})
	acct.Settings = settings{BaseURL: "http://upstream.invalid", Instructions: "empty"}
	acct.Proxy = s.URL
	if _, err := a.Send(context.Background(), &contract.Call{}, attempt(), acct); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestQuery401Once(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprint(again), func(t *testing.T) {
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 || again {
					w.WriteHeader(401)
					return
				}
				if r.Header.Get("Authorization") != "Bearer new-access-marker" {
					t.Error("new token missing")
				}
				_, _ = io.WriteString(w, `{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":300}}}`)
			}))
			defer s.Close()
			tokens := &fakeTokens{}
			a, acct := newTestAdapter(t, s, tokens)
			acct.Settings = settings{BaseURL: s.URL + "/codex"}
			_, err := a.QueryQuota(context.Background(), acct)
			if (err != nil) != again || calls != 2 || tokens.recovers != 1 {
				t.Fatal(err, calls, tokens.recovers)
			}
		})
	}
}
