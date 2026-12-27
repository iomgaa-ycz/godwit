package chat_test

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

func TestCodexQuotaDiagnosticGzip(t *testing.T) {
	var models, quotas atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "gzip" {
			t.Error("relay transport did not negotiate gzip")
		}
		body := codexText
		switch r.URL.Path {
		case "/codex/responses":
			models.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Codex-Primary-Used-Percent", "27")
			w.Header().Set("X-Codex-Primary-Window-Minutes", "10080")
		case "/wham/usage":
			quotas.Add(1)
			w.Header().Set("Content-Type", "application/json")
			body = `{"rate_limit":{"primary_window":{"used_percent":27,"limit_window_seconds":604800},"secondary_window":null},"outside":"private-gzip-body"}`
		default:
			t.Error("unexpected gzip upstream route")
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		compressed := gzip.NewWriter(w)
		if _, err := io.WriteString(compressed, body); err != nil {
			t.Error("compress fake upstream body failed")
		}
		if err := compressed.Close(); err != nil {
			t.Error("finish fake gzip body failed")
		}
	}))
	defer upstream.Close()
	d := &codexQuotaDiagnostic{proxy: "direct"}
	relay := d.relay(upstream.URL)
	defer relay.Close()
	dir := t.TempDir()
	a := codexAccount(t, dir, relay.URL+"/codex", true)
	world := newWorld(t, codexOptions(t, dir, a))
	got := world.call(request(true, ""))
	if got.status != http.StatusOK || !strings.Contains(string(got.body), `"content":"Hello!"`) || !strings.HasSuffix(string(got.body), "data: [DONE]\n\n") {
		t.Error("compressed model response did not reach Chat intact")
	}
	set, release := world.rt.Acquire()
	defer release()
	part, ok := set.Upstream(codex.ID)
	if !ok {
		t.Fatal("local gzip adapter missing")
	}
	parsed, err := part.Impl.ParseAccount(a.Settings)
	if err != nil {
		t.Fatal("local gzip settings rejected")
	}
	q, err := part.Impl.(contract.QuotaQuerier).QueryQuota(t.Context(), contract.UpstreamAccount{ID: a.ID, Settings: parsed, Credential: a.Credential, Proxy: "direct"})
	if err != nil || !q.Complete || len(q.Windows) != 1 || contract.ValidateQuota(q) != nil {
		t.Error("compressed quota response did not yield a valid complete signal")
	}
	report, err := d.report()
	if err != nil || strings.Contains(string(report), "private-gzip-body") {
		t.Fatal("gzip report failed or exposed unrelated body content")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.replies) != 2 {
		t.Fatal("gzip observations missing")
	}
	m, quota := d.replies[0], d.replies[1]
	if m.Route != "model" || m.Status != 200 || m.Headers["x-codex-primary-window-minutes"] != "10080" || quota.Route != "quota" || quota.Status != 200 || quota.MediaType != "application/json" || !slices.Contains(quota.RateFields, "primary_window") || quota.WindowValue["primary_window.used_percent"] != "27" || quota.WindowValue["secondary_window"] != "type:null" {
		t.Error("gzip diagnostic lost allowed headers or JSON window fields")
	}
	if models.Load() != 1 || quotas.Load() != 1 || d.models.Load() != 1 || d.quotas.Load() != 1 || d.blocked.Load() != 0 {
		t.Error("gzip changed actual request counts or triggered a replay")
	}
}
