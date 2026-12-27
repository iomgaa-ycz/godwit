package chat_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCodexQuotaDiagnosticOutputAllowlist(t *testing.T) {
	keys := []contract.Credential{contract.NewCredential([]byte("access-marker")), contract.NewCredential([]byte("refresh-marker")), contract.NewCredential([]byte("id-marker"))}
	d := &codexQuotaDiagnostic{}
	res := &http.Response{StatusCode: 200, Header: http.Header{}}
	res.Header.Set("X-Codex-Primary-Used-Percent", "95")
	res.Header.Set("X-Codex-Primary-Window-Minutes", "0")
	res.Header.Set("X-Codex-Primary-Reset-At", "2000000000")
	res.Header.Set("X-Codex-Primary-Reset-After-Seconds", "access-marker")
	res.Header.Set("X-Codex-Secondary-Used-Percent", "0")
	res.Header.Set("X-Codex-Secondary-Window-Minutes", strings.Repeat("9", 100))
	res.Header.Set("X-Codex-Other", "other-header-value-marker")
	res.Header.Set("Authorization", "Bearer access-marker")
	res.Header.Set("Set-Cookie", "cookie-marker")
	d.observe("model", res, []byte("model-body-marker"), keys)
	res.Header.Set("Content-Type", "application/json; charset=utf-8")
	d.observe("quota", res, []byte(`{"rate_limit":{"allowed":true,"access-marker":"other-body-marker","primary_window":{"used_percent":95,"limit_window_seconds":0,"reset_at":2000000000,"reset_after_seconds":60,"other":"other-body-marker"},"secondary_window":{"used_percent":"refresh-marker","limit_window_seconds":["id-marker"],"reset_at":null}},"outside":"outside-body-marker"}`), keys)
	b, err := d.report()
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"access-marker", "refresh-marker", "id-marker", "other-header-value-marker", "cookie-marker", "model-body-marker", "other-body-marker", "outside-body-marker", "Authorization", "Set-Cookie"} {
		if strings.Contains(string(b), forbidden) {
			t.Fatalf("diagnostic disclosed %s", forbidden)
		}
	}
	var report struct {
		Replies []codexQuotaObservation `json:"replies"`
	}
	if json.Unmarshal(b, &report) != nil || len(report.Replies) != 2 {
		t.Fatal("bad diagnostic report")
	}
	m, q := report.Replies[0], report.Replies[1]
	if len(m.Headers) != 8 || m.Headers["x-codex-primary-used-percent"] != "95" || m.Headers["x-codex-primary-window-minutes"] != "0" || m.Headers["x-codex-primary-reset-at"] != "2000000000" || len(m.Headers["x-codex-secondary-window-minutes"]) != 64 || len(m.OtherNames) != 1 || m.OtherNames[0] != "x-codex-other" {
		t.Fatal("wrong allowed header observations")
	}
	if q.Status != 200 || q.MediaType != "application/json" || len(q.RateFields) != 4 || q.WindowValue["primary_window.limit_window_seconds"] != "0" || q.WindowValue["primary_window.reset_after_seconds"] != "60" || q.WindowValue["secondary_window.used_percent"] != "type:string" || q.WindowValue["secondary_window.limit_window_seconds"] != "type:array" || q.WindowValue["secondary_window.reset_after_seconds"] != "missing" {
		t.Fatal("wrong allowed quota body observations")
	}
}

func TestCodexQuotaDiagnosticOverlappingMaterials(t *testing.T) {
	for _, size := range []int{18, 72, 400} {
		value := "12345678" + strings.Repeat("98765432", size/8)
		value = value[:size]
		keys := []contract.Credential{contract.NewCredential([]byte(value[:8])), contract.NewCredential([]byte(value))}
		proxy := &url.URL{User: url.UserPassword("9123", value)}
		res := &http.Response{StatusCode: 200, Header: http.Header{"X-Codex-Primary-Used-Percent": {"-9" + value}}}
		d := &codexQuotaDiagnostic{}
		d.observe("model", res, nil, keys, proxy)
		d.observe("quota", res, []byte(`{"rate_limit":{"primary_window":{"used_percent":-9`+value+`}}}`), keys, proxy)
		b, err := d.report()
		if err != nil || strings.Contains(string(b), value[8:]) {
			t.Fatal("diagnostic report retained overlapping credential fragment")
		}
		if d.replies[0].Headers["x-codex-primary-used-percent"] != "-[key redacted]" || d.replies[1].WindowValue["primary_window.used_percent"] != "-[key redacted]" {
			t.Fatal("diagnostic report lost safe numeric placeholder")
		}
	}
}

func TestCodexQuotaDiagnosticRelayBudget(t *testing.T) {
	var models, quotas atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex/responses":
			models.Add(1)
			w.Header().Set("X-Codex-Primary-Window-Minutes", "0")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case "/wham/usage":
			w.Header().Set("Content-Type", "application/json")
			if quotas.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"private-body-marker"}`)
				return
			}
			_, _ = io.WriteString(w, `{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":0}}}`)
		default:
			t.Error("unexpected forwarded route")
		}
	}))
	defer upstream.Close()
	d := &codexQuotaDiagnostic{}
	relay := d.relay(upstream.URL)
	defer relay.Close()
	call := func(path string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, relay.URL+path, nil)
		if err != nil {
			t.Error("create fake diagnostic relay request failed")
			return 0
		}
		res, err := relay.Client().Do(req)
		if err != nil {
			t.Error("fake diagnostic relay request failed")
			return 0
		}
		_, _ = io.Copy(io.Discard, res.Body)
		if err := res.Body.Close(); err != nil {
			t.Error("close fake relay response failed")
		}
		return res.StatusCode
	}
	if call("/wham/usage") != 401 || call("/wham/usage") != 200 || call("/wham/usage") != 429 || call("/other") != 400 {
		t.Fatal("quota replay or route budget is wrong")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			status := call("/codex/responses")
			if status != 200 && status != 429 {
				t.Error("unexpected model relay status")
			}
		})
	}
	wg.Wait()
	if models.Load() != 1 || quotas.Load() != 2 || d.models.Load() != 1 || d.quotas.Load() != 2 || d.blocked.Load() != 8 {
		t.Fatal("relay exceeded hard outbound budget or counts are inaccurate")
	}
	b, err := d.report()
	if err != nil || strings.Contains(string(b), "private-body-marker") || !strings.Contains(string(b), `"status":401`) || !strings.Contains(string(b), `"model_network_attempts":1`) || !strings.Contains(string(b), `"quota_network_attempts":2`) {
		t.Fatal("failed query or outbound counts are missing from report")
	}
}
