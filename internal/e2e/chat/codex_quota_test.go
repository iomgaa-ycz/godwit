package chat_test

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

func TestCodexPartialQuotaAndFailedQueryKeepWindows(t *testing.T) {
	dir := t.TempDir()
	s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
		if r.URL.Path == "/wham/usage" {
			jsonReply(w, 200, `{"rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":18000},"secondary_window":{"limit_window_seconds":604800}}}`)
			return
		}
		w.Header().Set("x-codex-primary-used-percent", "95")
		w.Header().Set("x-codex-primary-window-minutes", "300")
		sse(w, codexText)
	})
	a := codexAccount(t, dir, s.URL+"/codex", true)
	w := newWorld(t, codexOptions(t, dir, a))
	observed := time.Now().Add(-time.Second)
	secondary := contract.QuotaWindow{Name: "7 days", Used: 20, Span: 7 * 24 * time.Hour}
	w.acct.Restore(contract.State{Quotas: []contract.QuotaRecord{{AccountID: a.ID, ObservedAt: observed, Windows: []contract.QuotaWindow{secondary}}}}, time.Now())
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal(got.status)
	}
	before := w.acct.Snapshot(time.Now()).Quotas
	if len(before) != 1 || len(before[0].Windows) != 2 {
		t.Fatal("partial quota erased another window")
	}
	found := false
	for _, win := range before[0].Windows {
		if win.Name == secondary.Name {
			found = reflect.DeepEqual(win, secondary)
		}
	}
	if !found {
		t.Fatal("secondary changed")
	}
	set, release := w.rt.Acquire()
	part, ok := set.Upstream(codex.ID)
	if !ok {
		release()
		t.Fatal("missing Codex")
	}
	settings, err := part.Impl.ParseAccount(a.Settings)
	if err != nil {
		release()
		t.Fatal(err)
	}
	sig, err := part.Impl.(contract.QuotaQuerier).QueryQuota(context.Background(), contract.UpstreamAccount{ID: a.ID, Settings: settings, Credential: a.Credential, Proxy: "direct"})
	release()
	if err == nil || len(sig.Windows) != 0 {
		t.Fatal("invalid complete query produced a usable signal")
	}
	after := w.acct.Snapshot(time.Now()).Quotas
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed query changed account windows")
	}
	w.wantFailures()
}
