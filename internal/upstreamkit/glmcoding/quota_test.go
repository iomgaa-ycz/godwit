package glmcoding

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestResponseConversion(t *testing.T) {
	at := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, item, want string
		span             time.Duration
	}{
		{"hours", `"type":"TOKENS_LIMIT","unit":3,"number":5`, "5 hours", 5 * time.Hour},
		{"zero hours", `"unit":3,"number":0`, "5 hours", 5 * time.Hour},
		{"negative hours", `"unit":3,"number":-2`, "5 hours", 5 * time.Hour},
		{"missing hours", `"unit":3`, "5 hours", 5 * time.Hour},
		{"week", `"unit":6,"number":7`, "7 days", 7 * 24 * time.Hour},
		{"other", `"unit":9,"number":4`, "unit 9 number 4", 0},
		{"missing unit", `"number":2`, "unit 0 number 2", 0},
		{"credit", `"type":"CREDIT_LIMIT","unit":3`, "5 hours", 5 * time.Hour},
		{"empty type", `"type":"","unit":6`, "7 days", 7 * 24 * time.Hour},
		{"unknown type only", `"type":"FUTURE_LIMIT","unit":6`, "7 days", 7 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := convert([]byte(`{"success":true,"data":{"limits":[{`+tc.item+`,"percentage":95,"nextResetTime":1794355200000}]}}`), at)
			if err != nil {
				t.Fatal(err)
			}
			if len(q.Windows) != 1 || q.Windows[0].Name != tc.want || q.Windows[0].Span != tc.span || q.Windows[0].Used != 95 || !q.Windows[0].Resets.Equal(time.UnixMilli(1794355200000)) || !q.Complete || !q.ObservedAt.Equal(at) {
				t.Fatalf("signal %+v", q)
			}
		})
	}
	q, err := convert([]byte(`{"data":{"limits":[{"type":"TIME_LIMIT","percentage":99},{"type":"time_limit","percentage":99},{"unit":6},{"unit":3,"percentage":12,"nextResetTime":0},{"type":"NEW","unit":6,"percentage":34}]}}`), at)
	if err != nil || len(q.Windows) != 2 || q.Windows[0].Name != "5 hours" || !q.Windows[0].Resets.IsZero() || q.Windows[1].Name != "7 days" {
		t.Fatalf("mixed signal %+v, %v", q, err)
	}
	for _, raw := range []string{
		`{"success":false,"code":1001,"data":{"limits":[{"percentage":1}]}}`,
		`{"success":false,"code":1302,"data":{"limits":[{"percentage":1}]}}`,
		`{}`, `{"data":{}}`, `{"data":{"limits":null}}`, `{"data":{"limits":[]}}`,
		`{"data":{"limits":[{"type":"TIME_LIMIT","percentage":1}]}}`,
		`{"data":{"limits":[{"unit":3}]}}`, `not JSON`,
		`{"data":{"limits":[{"unit":3,"number":9223372036854775807,"percentage":1}]}}`,
	} {
		if _, err := convert([]byte(raw), at); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	dup, err := convert([]byte(`{"data":{"limits":[{"unit":6,"percentage":1},{"unit":6,"percentage":2}]}}`), at)
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.ValidateQuota(dup); err == nil {
		t.Fatal("duplicate window names accepted")
	}
	old := []contract.QuotaWindow{{Name: "old", Used: 30}}
	got, _, err := contract.ApplyQuota(old, at, dup)
	if err == nil || len(got) != 1 || got[0].Name != "old" || got[0].Used != 30 {
		t.Fatalf("invalid signal partially applied: %+v %v", got, err)
	}
}

type quotaTransport func(*http.Request) (*http.Response, error)

func (f quotaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type countedBody struct{ remaining, read int }

func (b *countedBody) Read(p []byte) (int, error) {
	if b.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p), b.remaining)
	for i := range p[:n] {
		p[i] = ' '
	}
	b.remaining -= n
	b.read += n
	return n, nil
}
func (*countedBody) Close() error { return nil }

func TestQueryDoesNotFollowRedirect(t *testing.T) {
	for _, tc := range []struct {
		plan Plan
		base string
	}{{"glm-coding", "https://api.z.ai"}, {"minimax-token", "https://api.minimax.io"}, {"deepseek", "https://api.deepseek.com/v1"}} {
		n := 0
		client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
			n++
			if n != 1 {
				t.Fatal("query followed a redirect with its key")
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://untrusted.invalid/quota"}}, Body: io.NopCloser(strings.NewReader("redirect")), Request: r}, nil
		})}
		_, err := Query(t.Context(), client, tc.plan, tc.base, contract.UpstreamAccount{Credential: contract.NewCredential([]byte("redirect-test-key")), Proxy: "direct"})
		if err == nil || n != 1 {
			t.Fatalf("redirect accepted: calls=%d err=%v", n, err)
		}
	}
}

func TestQueryLimitsAndRedactsErrors(t *testing.T) {
	key := "test-query-secret"
	acct := contract.UpstreamAccount{Credential: contract.NewCredential([]byte(key)), Proxy: "direct"}
	for _, plan := range []Plan{"glm-coding", "minimax-token", "deepseek"} {
		base := "https://api.z.ai"
		if plan == "minimax-token" {
			base = "https://api.minimax.io"
		}
		if plan == "deepseek" {
			base = "https://api.deepseek.com/v1"
		}
		for _, status := range []int{200, 201, 302, 400, 500} {
			b := &countedBody{remaining: 2 << 20}
			client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Body: b, Header: make(http.Header), Request: r}, nil
			})}
			if _, err := Query(t.Context(), client, plan, base, acct); err == nil {
				t.Fatalf("status %d: expected error", status)
			}
			if b.read != 1<<20 {
				t.Fatalf("read %d bytes", b.read)
			}
		}
	}
	client := &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection echoed " + key) })}
	_, err := Query(context.Background(), client, "glm-coding", "https://api.z.ai", acct)
	if err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("unredacted error: %v", err)
	}
	client.Transport = quotaTransport(func(*http.Request) (*http.Response, error) { t.Fatal("ordinary account queried"); return nil, nil })
	if _, err := Query(t.Context(), client, "", "https://api.z.ai", acct); err == nil {
		t.Fatal("ordinary account accepted")
	}
}
