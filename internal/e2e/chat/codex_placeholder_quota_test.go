package chat_test

import (
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCodexUnderflowQuotaPreservesAccount(t *testing.T) {
	for _, kind := range []string{"primary", "secondary"} {
		for _, used := range []string{"1e-999", "-1e-999", "2e-324", "0x1ep-9999"} {
			t.Run(kind+"/"+used, func(t *testing.T) {
				logs := &logBuf{}
				old := slog.Default()
				slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
				defer slog.SetDefault(old)
				dir := t.TempDir()
				s, _ := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) {
					other := "primary"
					if kind == other {
						other = "secondary"
					}
					w.Header().Set("x-codex-"+other+"-used-percent", "27")
					w.Header().Set("x-codex-"+other+"-window-minutes", "10080")
					w.Header().Set("x-codex-"+kind+"-used-percent", used)
					w.Header().Set("x-codex-"+kind+"-window-minutes", "0")
					w.Header().Set("x-codex-"+kind+"-reset-after-seconds", "0")
					sse(w, codexText)
				})
				a := codexAccount(t, dir, s.URL+"/codex", true)
				w := newWorld(t, codexOptions(t, dir, a))
				now := time.Now()
				w.acct.Restore(contract.State{Quotas: []contract.QuotaRecord{{AccountID: a.ID, ObservedAt: now.Add(-time.Second), Windows: []contract.QuotaWindow{{Name: "7 days", Used: 95, Span: 7 * 24 * time.Hour}, {Name: "5 hours", Used: 80, Span: 5 * time.Hour}}}}}, now)
				before := w.acct.Snapshot(now).Quotas
				if w.call(request(false, "")).status != 200 {
					t.Fatal("model call failed")
				}
				if !reflect.DeepEqual(before, w.acct.Snapshot(time.Now()).Quotas) {
					t.Fatal("invalid underflow quota changed existing windows or observation time")
				}
				if !strings.Contains(logs.String(), "invalid codex response quota") || !strings.Contains(logs.String(), `"count":1`) {
					t.Fatal("invalid underflow quota did not warn and count")
				}
				w.wantFailures()
			})
		}
	}
}

func TestCodexPlaceholderQuotaApplication(t *testing.T) {
	logs := &logBuf{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	defer slog.SetDefault(old)
	dir := t.TempDir()
	s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
		if r.URL.Path == "/wham/usage" {
			jsonReply(w, 200, `{"rate_limit":{"primary_window":{"used_percent":42,"limit_window_seconds":604800},"secondary_window":{"used_percent":0,"limit_window_seconds":0,"reset_at":0,"reset_after_seconds":0}}}`)
			return
		}
		w.Header().Set("x-codex-primary-used-percent", "27")
		w.Header().Set("x-codex-primary-window-minutes", "10080")
		w.Header().Set("x-codex-secondary-used-percent", "0")
		w.Header().Set("x-codex-secondary-window-minutes", "0")
		w.Header().Set("x-codex-secondary-reset-at", "")
		w.Header().Set("x-codex-secondary-reset-after-seconds", "0")
		sse(w, codexText)
	})
	a := codexAccount(t, dir, s.URL+"/codex", true)
	w := newWorld(t, codexOptions(t, dir, a))
	w.acct.Restore(contract.State{Quotas: []contract.QuotaRecord{{AccountID: a.ID, ObservedAt: time.Now().Add(-time.Second), Windows: []contract.QuotaWindow{{Name: "5 hours", Used: 5, Span: 5 * time.Hour}}}}}, time.Now())
	if w.call(request(false, "")).status != 200 {
		t.Fatal("model call failed")
	}
	partial := w.acct.Snapshot(time.Now()).Quotas
	if len(partial) != 1 || len(partial[0].Windows) != 2 {
		t.Fatal("partial signal erased existing quota or lost weekly window")
	}
	found := false
	for _, window := range partial[0].Windows {
		if window.Name == "7 days" && window.Used == 27 {
			found = true
		}
	}
	if !found {
		t.Fatal("weekly response header signal did not reach account table")
	}
	scheduler := w.eng.StartQuotaQueries(t.Context())
	defer scheduler.Stop()
	deadline := time.Now().Add(3 * time.Second)
	complete := false
	for time.Now().Before(deadline) {
		q := w.acct.Snapshot(time.Now()).Quotas
		if len(q) == 1 && len(q[0].Windows) == 1 && q[0].Windows[0].Name == "7 days" && q[0].Windows[0].Used == 42 {
			complete = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	scheduler.Stop()
	if !complete {
		t.Fatal("complete query did not replace obsolete windows")
	}
	if strings.Contains(logs.String(), "invalid codex response quota") || strings.Contains(w.logs.String(), "quota query failed") {
		t.Fatal("placeholder caused a quota warning")
	}
	w.wantFailures()
}
