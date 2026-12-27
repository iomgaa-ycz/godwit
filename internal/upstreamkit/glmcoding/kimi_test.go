package glmcoding

import (
	"errors"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const kimiProbeUsage = `{"usage":{"limit":"100","used":"64","remaining":"36","resetTime":"2026-12-17T11:34:03.372289Z"},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","used":"14","remaining":"86","resetTime":"2026-12-11T10:34:03.372289Z"}}],"usages":{"limit_5h":{"used_ratio":0.1394,"reset_time":"2026-12-11T10:34:03Z"},"limit_7d":{"used_ratio":0.6441,"reset_time":"2026-12-17T11:34:03Z"}}}`

func TestKimiCodeEndpointAndPlan(t *testing.T) {
	if got := Plan("kimi-code").Interval(); got != time.Minute {
		t.Errorf("interval %v, want a minute", got)
	}
	var p Plan
	if err := p.UnmarshalJSON([]byte(`"kimi-code"`)); err != nil || p != "kimi-code" {
		t.Errorf("plan %q, %v", p, err)
	}
	for _, bad := range []string{`""`, `null`, `42`, `false`, `"other"`, `{}`, `[]`} {
		var q Plan
		err := q.UnmarshalJSON([]byte(bad))
		if err == nil {
			t.Errorf("accepted plan %s", bad)
		} else if !strings.Contains(err.Error(), "kimi-code") {
			t.Errorf("plan error %q does not name kimi-code", err)
		}
	}
	for base, want := range map[string]string{
		"https://api.kimi.com/coding/v1":    "https://api.kimi.com/coding/v1/usages",
		"https://api.kimi.com/coding/v1/":   "https://api.kimi.com/coding/v1/usages",
		"https://api.kimi.com/coding/v1//":  "https://api.kimi.com/coding/v1/usages",
		"https://api.kimi.com/coding/v1///": "https://api.kimi.com/coding/v1/usages",
		"https://api.kimi.ai/coding/v1":     "https://api.kimi.ai/coding/v1/usages",
		"https://api.kimi.ai/coding/v1//":   "https://api.kimi.ai/coding/v1/usages",
	} {
		if err := Check("kimi-code", base, "/api/coding/paas/v4"); err != nil {
			t.Errorf("Check(%s): %v", base, err)
		}
		if got, err := planEndpoint("kimi-code", base); err != nil || got != want {
			t.Errorf("planEndpoint(%s) = %q, %v", base, got, err)
		}
	}
	for _, base := range []string{
		"http://api.kimi.com/coding/v1",
		"https://api.kimi.com:443/coding/v1",
		"https://local-user:local-secret@api.kimi.com/coding/v1",
		"https://api.kimi.com/coding/v1?k=1",
		"https://api.kimi.com/coding/v1#frag",
		"https://api.kimi.com.evil.example/coding/v1",
		"https://api.moonshot.cn/v1",
	} {
		err := Check("kimi-code", base, "/api/coding/paas/v4")
		if err == nil {
			t.Errorf("Check accepted %s", base)
			continue
		}
		if strings.Contains(err.Error(), "local-secret") || strings.Contains(err.Error(), "local-user") {
			t.Errorf("error leaked a secret: %v", err)
		}
	}
	for _, base := range []string{
		"https://api.kimi.com/coding",
		"https://api.kimi.com/v1",
		"https://api.kimi.com/coding/v1/x",
		"https://api.kimi.com",
	} {
		err := Check("kimi-code", base, "/api/coding/paas/v4")
		if err == nil {
			t.Errorf("Check accepted %s", base)
		} else if !strings.Contains(err.Error(), "/coding/v1") {
			t.Errorf("error %q does not name the required path", err)
		}
	}
	if err := Check("kimi-code", "https://api.kimi.com/coding/v1", "/api/anthropic"); err == nil {
		t.Error("the anthropic adapter accepted the kimi-code plan")
	}
	if err := Check("", "https://api.kimi.com/coding/v1", "/api/coding/paas/v4"); err != nil {
		t.Errorf("an account without a plan was refused: %v", err)
	}
}

func TestKimiCodeConversion(t *testing.T) {
	at := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	q, err := convertKimiCode([]byte(kimiProbeUsage), at)
	if err != nil {
		t.Fatal(err)
	}
	want := []contract.QuotaWindow{
		{Name: "5 hours", Used: 14, Span: 5 * time.Hour, Resets: time.Date(2026, 12, 11, 10, 34, 3, 372289000, time.UTC)},
		{Name: "7 days", Used: 64, Span: 7 * 24 * time.Hour, Resets: time.Date(2026, 12, 17, 11, 34, 3, 372289000, time.UTC)},
	}
	if len(q.Windows) != len(want) || !q.Complete || !q.ObservedAt.Equal(at) || len(q.Balances) != 0 {
		t.Fatalf("signal %+v, %v", q, err)
	}
	for i, w := range want {
		got := q.Windows[i]
		if got.Name != w.Name || got.Span != w.Span || !got.Resets.Equal(w.Resets) || math.Abs(got.Used-w.Used) > 1e-9 {
			t.Errorf("window %d: got %+v, want %+v", i, got, w)
		}
	}
	if err := contract.ValidateQuota(q); err != nil {
		t.Fatalf("ValidateQuota: %v", err)
	}
	week := 7 * 24 * time.Hour
	for name, tc := range map[string]struct {
		body string
		want []contract.QuotaWindow
	}{
		"numbers not strings": {
			`{"usage":{"limit":100,"used":25}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 25, Span: week}},
		},
		"used from remaining": {
			`{"usage":{"limit":"100","remaining":"75"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 25, Span: week}},
		},
		"white space in a number": {
			`{"usage":{"limit":" 100 ","used":" 25 "}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 25, Span: week}},
		},
		"detail missing uses the window": {
			`{"limits":[{"window":{"duration":60,"timeUnit":"TIME_UNIT_MINUTE","limit":"10","used":"5"}}]}`,
			[]contract.QuotaWindow{{Name: "1 hours", Used: 50, Span: time.Hour}},
		},
		"exactly a day": {
			`{"limits":[{"window":{"duration":1440,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"10","used":"1"}}]}`,
			[]contract.QuotaWindow{{Name: "1 days", Used: 10, Span: 24 * time.Hour}},
		},
		"whole hours": {
			`{"limits":[{"window":{"duration":5,"timeUnit":"TIME_UNIT_HOUR"},"detail":{"limit":"10","used":"1"}}]}`,
			[]contract.QuotaWindow{{Name: "5 hours", Used: 10, Span: 5 * time.Hour}},
		},
		"whole days": {
			`{"limits":[{"window":{"duration":2,"timeUnit":"TIME_UNIT_DAY"},"detail":{"limit":"10","used":"1"}}]}`,
			[]contract.QuotaWindow{{Name: "2 days", Used: 10, Span: 48 * time.Hour}},
		},
		"other positive span": {
			`{"limits":[{"window":{"duration":90,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"10","used":"1"}}]}`,
			[]contract.QuotaWindow{{Name: "90 minutes", Used: 10, Span: 90 * time.Minute}},
		},
		"unknown unit": {
			`{"limits":[{"window":{"duration":3,"timeUnit":"TIME_UNIT_WEEK"},"detail":{"limit":"10","used":"1"}}]}`,
			[]contract.QuotaWindow{{Name: "Allowance", Used: 10}},
		},
		"null unit": {
			`{"limits":[{"window":{"duration":3,"timeUnit":null},"detail":{"limit":"10","used":"1"}}]}`,
			[]contract.QuotaWindow{{Name: "Allowance", Used: 10}},
		},
		"zero limit is skipped": {
			`{"usage":{"limit":"0","used":"5"},"limits":[{"window":{"duration":60,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"10","used":"5"}}]}`,
			[]contract.QuotaWindow{{Name: "1 hours", Used: 50, Span: time.Hour}},
		},
		"negative limit is skipped": {
			`{"usage":{"limit":"-1","used":"5"}}`,
			nil,
		},
		"no used and no remaining": {
			`{"usage":{"limit":"100"}}`,
			nil,
		},
		"limits null": {
			`{"usage":{"limit":"100","used":"50"},"limits":null}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 50, Span: week}},
		},
		"used clamped": {
			`{"usage":{"limit":"10","used":"99"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 100, Span: week}},
		},
		"reset keys in order": {
			`{"usage":{"limit":"10","used":"1","resetTime":"bad","resetAt":"2026-01-02T03:04:05Z"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 10, Span: week, Resets: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}},
		},
		"reset_time fallback": {
			`{"usage":{"limit":"10","used":"1","reset_time":"2026-01-02T03:04:05Z"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 10, Span: week, Resets: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}},
		},
		"reset_at fallback": {
			`{"usage":{"limit":"10","used":"1","reset_at":"2026-01-02T03:04:05Z"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 10, Span: week, Resets: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}},
		},
		"broken reset is zero": {
			`{"usage":{"limit":"10","used":"1","resetTime":"not a time"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 10, Span: week}},
		},
		"year out of range is zero": {
			`{"usage":{"limit":"10","used":"1","resetTime":"10000-01-02T03:04:05Z"}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 10, Span: week}},
		},
		"non string reset is zero": {
			`{"usage":{"limit":"10","used":"1","resetTime":12345}}`,
			[]contract.QuotaWindow{{Name: "7 days", Used: 10, Span: week}},
		},
		"same name twice": {
			`{"limits":[{"window":{"duration":5,"timeUnit":"TIME_UNIT_HOUR"},"detail":{"limit":"10","used":"1"}},{"window":{"duration":5,"timeUnit":"TIME_UNIT_HOUR"},"detail":{"limit":"10","used":"2"}},{"window":{"duration":5,"timeUnit":"TIME_UNIT_HOUR"},"detail":{"limit":"10","used":"3"}}]}`,
			[]contract.QuotaWindow{
				{Name: "5 hours", Used: 10, Span: 5 * time.Hour},
				{Name: "5 hours (2)", Used: 20, Span: 5 * time.Hour},
				{Name: "5 hours (3)", Used: 30, Span: 5 * time.Hour},
			},
		},
		"order is limits then usage": {
			`{"usage":{"limit":"10","used":"1"},"limits":[{"window":{"duration":60,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"10","used":"5"}}]}`,
			[]contract.QuotaWindow{
				{Name: "1 hours", Used: 50, Span: time.Hour},
				{Name: "7 days", Used: 10, Span: week},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := convertKimiCode([]byte(tc.body), at)
			if len(tc.want) == 0 {
				if err == nil {
					t.Fatalf("accepted %s: %+v", tc.body, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("convertKimiCode(%s): %v", tc.body, err)
			}
			if !reflect.DeepEqual(got.Windows, tc.want) {
				t.Errorf("windows\n got %+v\nwant %+v", got.Windows, tc.want)
			}
			if err := contract.ValidateQuota(got); err != nil {
				t.Errorf("ValidateQuota: %v", err)
			}
		})
	}
	for name, body := range map[string]string{
		"not JSON":            `not JSON`,
		"an array":            `[]`,
		"a string":            `"usage"`,
		"limits is a string":  `{"limits":"none"}`,
		"usage is a string":   `{"usage":"none"}`,
		"limit is a boolean":  `{"usage":{"limit":true,"used":"1"}}`,
		"limit is an object":  `{"usage":{"limit":{},"used":"1"}}`,
		"used is an array":    `{"usage":{"limit":"1","used":[]}}`,
		"limit out of range":  `{"usage":{"limit":"1e999","used":"1"}}`,
		"used out of range":   `{"usage":{"limit":"1","used":"1e999"}}`,
		"duration is a bool":  `{"limits":[{"window":{"duration":true,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"1","used":"1"}}]}`,
		"span out of range":   `{"limits":[{"window":{"duration":1e300,"timeUnit":"TIME_UNIT_DAY"},"detail":{"limit":"1","used":"1"}}]}`,
		"negative duration":   `{"limits":[{"window":{"duration":-5,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"1","used":"1"}}]}`,
		"limit is not a text": `{"usage":{"limit":"abc","used":"1"}}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			if got, err := convertKimiCode([]byte(body), at); err == nil {
				t.Errorf("accepted %s: %+v", body, got)
			}
		})
	}
}

func TestKimiCodeRejectsWrongTimeUnitType(t *testing.T) {
	at := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	for name, body := range map[string]string{
		"number": `{"limits":[{"window":{"duration":5,"timeUnit":7},"detail":{"limit":100,"used":20}}]}`,
		"bool":   `{"limits":[{"window":{"duration":5,"timeUnit":true},"detail":{"limit":100,"used":20}}]}`,
		"array":  `{"limits":[{"window":{"duration":5,"timeUnit":[]},"detail":{"limit":100,"used":20}}]}`,
		"object": `{"limits":[{"window":{"duration":5,"timeUnit":{}},"detail":{"limit":100,"used":20}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			sig, err := convertKimiCode([]byte(body), at)
			if err == nil {
				t.Fatalf("convertKimiCode(%s) = %+v, want an error", body, sig)
			}
			if sig.Complete || len(sig.Windows) != 0 {
				t.Errorf("convertKimiCode(%s) = %+v, want no signal", body, sig)
			}
			for _, leak := range []string{"100", "20", "5"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("the error leaks %q: %v", leak, err)
				}
			}
		})
	}
}

func TestKimiCodeQuerySafeErrors(t *testing.T) {
	const key = "local-quota-key"
	const proxy = "http://local-proxy-user:local-proxy-pass@127.0.0.1:1" //nolint:gosec
	acct := contract.UpstreamAccount{Credential: contract.NewCredential([]byte(key)), Proxy: proxy}
	recorded := httpsend.NewClient().Transport
	for name, response := range map[string]string{
		"a conversion error": `{"usage":{"limit":"` + key + `","used":"1"}}`,
		"a status error":     `{"error":"` + key + ` local-proxy-user local-proxy-pass"}`,
	} {
		t.Run(name, func(t *testing.T) {
			status := http.StatusOK
			if name == "a status error" {
				status = http.StatusForbidden
			}
			c := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.Path != "/coding/v1/usages" || r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("Accept") != "application/json" {
					t.Errorf("wrong query: %s %s %v", r.Method, r.URL.Path, r.Header)
				}
				_, _ = recorded.RoundTrip(r)
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response)), Request: r}, nil
			})}
			_, err := Query(t.Context(), c, "kimi-code", "https://api.kimi.com/coding/v1", acct)
			if err == nil {
				t.Fatal("the query was accepted")
			}
			for _, secret := range []string{key, "local-proxy-user", "local-proxy-pass"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("query error leaked %s: %v", secret, err)
				}
			}
		})
	}
	c := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
		_, _ = recorded.RoundTrip(r)
		return nil, errors.New("connection echoed " + key + " local-proxy-user local-proxy-pass")
	})}
	if _, err := Query(t.Context(), c, "kimi-code", "https://api.kimi.com/coding/v1", acct); err == nil {
		t.Fatal("a transport error was accepted")
	} else {
		for _, secret := range []string{key, "local-proxy-user", "local-proxy-pass"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("transport error leaked %s: %v", secret, err)
			}
		}
	}
	c.Transport = quotaTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("a query without a key was sent")
		return nil, nil
	})
	if _, err := Query(t.Context(), c, "kimi-code", "https://api.kimi.com/coding/v1", contract.UpstreamAccount{Proxy: proxy}); err == nil {
		t.Fatal("a query without a key was accepted")
	}
}
