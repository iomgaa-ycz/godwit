package glmcoding

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestMiniMaxConversion(t *testing.T) {
	at := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		name, fields, window string
		used                 float64
		span                 time.Duration
		reset                int64
	}{
		{"seconds", `"start_time":1800000000,"end_time":1800018000,"current_interval_remaining_percent":75`, "5 hours", 25, 5 * time.Hour, 1800018000},
		{"milliseconds", `"start_time":1800000000000,"end_time":1800018000000,"current_interval_remaining_percent":75`, "5 hours", 25, 5 * time.Hour, 1800018000},
		{"mixed units", `"start_time":1800000000,"end_time":1800018000000,"current_interval_remaining_percent":75`, "5 hours", 25, 5 * time.Hour, 1800018000},
		{"fractional hours", `"start_time":1800000000,"end_time":1800005400,"current_interval_remaining_percent":100`, "1 hours", 0, 90 * time.Minute, 1800005400},
		{"short", `"start_time":1800000000,"end_time":1800001800,"current_interval_remaining_percent":80`, "interval", 20, 30 * time.Minute, 1800001800},
		{"missing times", `"current_interval_remaining_percent":100`, "interval", 0, 0, 0},
		{"upper clamp", `"current_interval_remaining_percent":-25`, "interval", 100, 0, 0},
		{"lower clamp", `"current_interval_remaining_percent":125`, "interval", 0, 0, 0},
		{"exhausted", `"current_interval_status":2,"current_interval_remaining_percent":90`, "interval", 100, 0, 0},
		{"exhausted without percent", `"current_interval_status":2`, "interval", 100, 0, 0},
		{"weekly fallback", `"current_weekly_status":2`, "7 days", 100, 7 * 24 * time.Hour, 0},
		{"weekly times", `"weekly_start_time":1800000000,"weekly_end_time":1800604800,"current_weekly_remaining_percent":60`, "7 days", 40, 7 * 24 * time.Hour, 1800604800},
		{"weekly end only", `"weekly_end_time":1800604800,"current_weekly_remaining_percent":60`, "7 days", 40, 7 * 24 * time.Hour, 1800604800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := `"current_weekly_status":3,`
			if tc.window == "7 days" {
				other = `"current_interval_status":3,`
			}
			q, err := convertMiniMax([]byte(`{"base_resp":{"status_code":0},"model_remains":[{"model_name":"video","current_interval_status":2,"current_weekly_status":2},{"model_name":"general",`+other+tc.fields+`}]}`), at)
			if err != nil || !q.Complete || q.ObservedAt != at || len(q.Windows) != 1 {
				t.Fatalf("signal %+v, error %v", q, err)
			}
			w := q.Windows[0]
			if w.Name != tc.window || w.Used != tc.used || w.Span != tc.span || (tc.reset == 0 && !w.Resets.IsZero()) || (tc.reset != 0 && !w.Resets.Equal(time.Unix(tc.reset, 0))) {
				t.Fatalf("window %+v", w)
			}
		})
	}
	q, err := convertMiniMax([]byte(`{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_status":3,"current_weekly_status":3},{"model_name":"video","current_interval_status":2}]}`), at)
	if err != nil || !q.Complete || len(q.Windows) != 0 || q.ObservedAt != at {
		t.Fatalf("unlimited general must clear windows: %+v %v", q, err)
	}
	q, err = convertMiniMax([]byte(`{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_remaining_percent":70,"current_weekly_remaining_percent":40}]}`), at)
	if err != nil || len(q.Windows) != 2 || q.Windows[0].Used != 30 || q.Windows[1].Used != 60 {
		t.Fatalf("two windows: %+v %v", q, err)
	}
	for _, raw := range []string{
		`not JSON`, `{}`, `{"base_resp":null}`, `{"base_resp":{}}`,
		`{"base_resp":{"status_code":null}}`, `{"base_resp":{"status_code":"0"}}`,
		`{"base_resp":{"status_code":1004,"status_msg":"login fail"}}`,
		`{"base_resp":{"status_code":0}}`, `{"base_resp":{"status_code":0},"model_remains":null}`,
		`{"base_resp":{"status_code":0},"model_remains":[]}`,
		`{"base_resp":{"status_code":0},"model_remains":[{"model_name":"video"}]}`,
	} {
		if _, err := convertMiniMax([]byte(raw), at); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestMiniMaxQueryRedactsBodyAndTransport(t *testing.T) {
	for _, text := range []string{`{"base_resp":{"status_code":1004,"status_msg":"local-query-key"}}`, `{"base_resp":{"status_code":"local-query-key"}}`} {
		client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(text)), Header: make(http.Header), Request: r}, nil
		})}
		_, err := Query(t.Context(), client, "minimax-token", "https://api.minimax.io/v1", contract.UpstreamAccount{Credential: contract.NewCredential([]byte("local-query-key")), Proxy: "direct"})
		if err == nil || strings.Contains(err.Error(), "local-query-key") {
			t.Fatalf("unredacted query error: %v", err)
		}
	}
	client := &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("local-query-key") })}
	_, err := Query(t.Context(), client, "minimax-token", "https://api.minimax.io/v1", contract.UpstreamAccount{Credential: contract.NewCredential([]byte("local-query-key")), Proxy: "direct"})
	if err == nil || strings.Contains(err.Error(), "local-query-key") {
		t.Fatalf("transport error leaked: %v", err)
	}
}

func TestMiniMaxMissingReadingsPreserveQuota(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		unlimited    bool
	}{
		{"absent", ``, false},
		{"missing both", `,"current_interval_status":1,"current_weekly_status":1`, false},
		{"missing interval", `,"current_interval_status":1,"current_weekly_remaining_percent":40`, false},
		{"missing week", `,"current_interval_remaining_percent":50,"current_weekly_status":1`, false},
		{"null interval", `,"current_interval_remaining_percent":null,"current_weekly_status":2`, false},
		{"null week", `,"current_interval_status":2,"current_weekly_remaining_percent":null`, false},
		{"only interval unlimited", `,"current_interval_status":3`, false},
		{"only week unlimited", `,"current_weekly_status":3`, false},
		{"unlimited", `,"current_interval_status":3,"current_weekly_status":3`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tb, err := account.New([]account.Account{{ID: "local-quota", Adapter: "openai-compat", Models: []string{"m"}}})
			if err != nil {
				t.Fatal(err)
			}
			gen := tb.QuotaAccounts()[0].Generation
			at := time.Now().Add(-time.Minute)
			old := contract.QuotaSignal{ObservedAt: at, Complete: true, Windows: []contract.QuotaWindow{
				{Name: "5 hours", Used: 100, Span: 5 * time.Hour, Resets: at.Add(2 * time.Hour)},
				{Name: "7 days", Used: 99, Span: 7 * 24 * time.Hour, Resets: at.Add(24 * time.Hour)},
			}}
			if err := tb.Quota("local-quota", gen, old); err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
				body := `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general"` + tc.fields + `}]}`
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			sig, queryErr := Query(t.Context(), client, "minimax-token", "https://api.minimax.io/v1", contract.UpstreamAccount{Credential: contract.NewCredential([]byte("local-quota-placeholder")), Proxy: "direct"})
			if queryErr == nil {
				if err := tb.Quota("local-quota", gen, sig); err != nil {
					t.Fatal(err)
				}
			}
			got := tb.Snapshot(time.Now()).Quotas
			if len(got) != 1 {
				t.Fatalf("lost quota record: %+v", got)
			}
			if tc.unlimited {
				if queryErr != nil || !sig.Complete || len(got[0].Windows) != 0 {
					t.Fatalf("explicit unlimited did not clear windows: %+v %v", sig, queryErr)
				}
			} else if queryErr == nil || !reflect.DeepEqual(sig, contract.QuotaSignal{}) || !reflect.DeepEqual(got[0].Windows, old.Windows) || !got[0].ObservedAt.Equal(at) {
				t.Fatalf("incomplete reading did not preserve quota: %+v %+v %v", sig, got, queryErr)
			}
		})
	}
}

func TestMiniMaxQueryUsesAccountHost(t *testing.T) {
	for _, host := range []string{"api.minimax.cn", "api.minimaxi.com", "api.minimax.io"} {
		t.Run(host, func(t *testing.T) {
			var gotURL, gotAuth, gotAccept string
			client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
				gotURL = r.URL.String()
				gotAuth = r.Header.Get("Authorization")
				gotAccept = r.Header.Get("Accept")
				body := `{"base_resp":{"status_code":0},"model_remains":[{"model_name":"general","current_interval_status":1,"current_interval_remaining_percent":75,"current_weekly_status":3}]}`
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			sig, err := Query(t.Context(), client, "minimax-token", "https://"+host+"/v1", contract.UpstreamAccount{Credential: contract.NewCredential([]byte("local-query-key")), Proxy: "direct"})
			if err != nil {
				t.Fatal(err)
			}
			if gotURL != "https://"+host+"/v1/token_plan/remains" || gotAuth != "Bearer local-query-key" || gotAccept != "application/json" {
				t.Fatalf("unexpected request: url=%q auth=%q accept=%q", gotURL, gotAuth, gotAccept)
			}
			if !sig.Complete || len(sig.Windows) != 1 || sig.Windows[0].Used != 25 {
				t.Fatalf("unexpected signal: %+v", sig)
			}
		})
	}
}
