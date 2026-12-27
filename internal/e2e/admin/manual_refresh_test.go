package admin_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type manualRefreshView struct {
	Accounts []struct {
		ID               string `json:"id"`
		CredentialLocked bool   `json:"credential_locked"`
		Discovery        struct {
			AttemptedAt *string `json:"attempted_at"`
		} `json:"discovery"`
	} `json:"accounts"`
}

func manualRefreshAccount(t *testing.T, w *world, id string) (locked bool, attempted string) {
	t.Helper()
	_, body := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	var view manualRefreshView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	for _, a := range view.Accounts {
		if a.ID != id {
			continue
		}
		attempted = "nil"
		if a.Discovery.AttemptedAt != nil {
			attempted = *a.Discovery.AttemptedAt
		}
		return a.CredentialLocked, attempted
	}
	t.Fatalf("account %s missing: %s", id, body)
	return false, ""
}

func TestManualRefreshIgnoresCredentialLockAndCountsAsLatestDiscovery(t *testing.T) {
	w := newWorld(t)
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, first := manualRefreshAccount(t, w, "a")
		if first != "nil" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first background discovery did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, a := range w.table.AdminStatuses() {
		if a.ID != "a" {
			continue
		}
		err := w.table.Fail("a", a.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, time.Now())
		if err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(1100 * time.Millisecond)
	began := time.Now()
	status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"a"}`, w.adminKey)
	if status != 200 || !strings.Contains(body, `"result":"succeeded"`) {
		t.Fatalf("locked account: %d %s", status, body)
	}
	locked, attempted := manualRefreshAccount(t, w, "a")
	_, before := manualRefreshAccount(t, w, "b")
	if !locked || attempted <= before || attempted < began.UTC().Format("2006-01-02T15:04:05Z") {
		t.Fatalf("locked=%v attempted_at=%s (b, untouched by the manual refresh: %s)", locked, attempted, before)
	}
}

func TestDiscoveryFailureTextStaysOutOfTheAdminAnswers(t *testing.T) {
	w := newWorld(t)
	const marker = "upstream-secret-marker"
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(502)
		_, _ = io.WriteString(rw, marker)
	}))
	t.Cleanup(srv.Close)
	put(t, filepath.Join(w.dir, "accounts", "x.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m"],"credential":%q,"settings":{"base_url":%q}}`, w.upKey, srv.URL))
	w.reload(t)
	status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"x"}`, w.adminKey)
	if status != 200 || strings.Contains(body, marker) {
		t.Fatalf("refresh answer leaked the upstream text: %d %s", status, body)
	}
	if !strings.Contains(body, `"last_error":"http_status"`) || !strings.Contains(body, `"last_error_status":502`) {
		t.Fatalf("refresh answer lacks the failure classification: %s", body)
	}
	_, view := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	if strings.Contains(view, marker) || !strings.Contains(view, `"last_error":"http_status"`) {
		t.Fatalf("account view leaked the upstream text or lost the classification: %s", view)
	}
}

func TestManualRefreshTakesNoBackgroundSlot(t *testing.T) {
	w := newWorld(t)
	var hits atomic.Int32
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(func() { close(stop); srv.Close() })
	for _, id := range []string{"h1", "h2", "h3", "h4"} {
		put(t, filepath.Join(w.dir, "accounts", id+".json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m"],"credential":%q,"settings":{"base_url":%q}}`, w.upKey, srv.URL))
	}
	w.reload(t)
	deadline := time.Now().Add(20 * time.Second)
	for hits.Load() != 4 {
		if time.Now().After(deadline) {
			t.Fatalf("background pulls started: %d, want 4 hanging ones", hits.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	put(t, filepath.Join(w.dir, "accounts", "m.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m"],"credential":%q,"settings":{"base_url":%q}}`, w.upKey, w.upURL))
	w.reload(t)
	time.Sleep(300 * time.Millisecond)
	if _, attempted := manualRefreshAccount(t, w, "m"); attempted != "nil" {
		t.Fatalf("the background discovery of m ran although all slots are taken: %s", attempted)
	}
	began := time.Now()
	status, body := w.request(t, "POST", "/admin/v1/accounts/refresh-models", `{"account":"m"}`, w.adminKey)
	if status != 200 || !strings.Contains(body, `"result":"succeeded"`) || time.Since(began) > 3*time.Second {
		t.Fatalf("manual refresh waited for a background slot: %d %s after %s", status, body, time.Since(began))
	}
}

func TestAccountViewDoesNotReachTheUpstream(t *testing.T) {
	w := newWorld(t)
	w.waitForDiscovery(t)
	if w.lists.Load() == 0 {
		t.Fatal("the model list endpoint was not observed")
	}
	lists, sends := w.lists.Load(), w.sends.Load()
	status, body := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	if status != 200 || !strings.Contains(body, `"discovery":{`) {
		t.Fatal(status, body)
	}
	if w.lists.Load() != lists || w.sends.Load() != sends {
		t.Fatal("reading the account view reached the upstream")
	}
}

func TestManualRefreshJoinsInFlightPull(t *testing.T) {
	w := newWorld(t)
	var hits atomic.Int32
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		<-release
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"object":"list","data":[{"id":"m"}]}`)
	}))
	t.Cleanup(func() { releaseOnce(); srv.Close() })
	put(t, filepath.Join(w.dir, "accounts", "j.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["m"],"credential":%q,"settings":{"base_url":%q}}`, w.upKey, srv.URL))
	w.reload(t)
	deadline := time.Now().Add(20 * time.Second)
	for hits.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the background discovery did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	type reply struct {
		status int
		body   string
	}
	done := make(chan reply, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, w.server.URL+"/admin/v1/accounts/refresh-models", strings.NewReader(`{"account":"j"}`))
		if err != nil {
			done <- reply{0, err.Error()}
			return
		}
		req.Header.Set("Authorization", "Bearer "+w.adminKey)
		res, err := w.server.Client().Do(req)
		if err != nil {
			done <- reply{0, err.Error()}
			return
		}
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			done <- reply{0, err.Error()}
			return
		}
		if err := res.Body.Close(); err != nil {
			done <- reply{0, err.Error()}
			return
		}
		done <- reply{res.StatusCode, string(raw)}
	}()
	time.Sleep(300 * time.Millisecond)
	if hits.Load() != 1 {
		t.Fatal("the manual refresh started a second pull", hits.Load())
	}
	releaseOnce()
	got := <-done
	if got.status != 200 || !strings.Contains(got.body, `"result":"succeeded"`) {
		t.Fatal(got.status, got.body)
	}
	if hits.Load() != 1 {
		t.Fatal("the joined pull issued another request", hits.Load())
	}
}
