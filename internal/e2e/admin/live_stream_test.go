package admin_test

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func (w *callsWorld) browsing(t *testing.T, method, path, cookie, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, w.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = http.Header{"Origin": {w.server.URL}, "Sec-Fetch-Site": {"same-origin"}, "Content-Type": {"application/json"}}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	return req
}

func (w *callsWorld) answer(t *testing.T, req *http.Request) (status int, header http.Header, body string) {
	t.Helper()
	res, err := w.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(res.Body)
	if err := errors.Join(err, res.Body.Close()); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, string(raw)
}

func (w *callsWorld) watch(t *testing.T, path, cookie string) (await func(want ...string)) {
	t.Helper()
	res, err := w.server.Client().Do(w.browsing(t, http.MethodGet, path, cookie, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	lines := bufio.NewScanner(res.Body)
	return func(want ...string) {
		t.Helper()
		limit := time.AfterFunc(15*time.Second, func() { _ = res.Body.Close() })
		defer limit.Stop()
		for lines.Scan() {
			if strings.Contains(lines.Text(), "key_id") {
				t.Fatalf("a call with a key nobody owns is in the stream of a user: %s", lines.Text())
			}
			if !slices.ContainsFunc(want, func(part string) bool { return !strings.Contains(lines.Text(), part) }) {
				return
			}
		}
		t.Fatalf("%s: %s ended without %v", path, res.Status, want)
	}
}

func TestLiveStreamOfARunningGateway(t *testing.T) {
	w := newCallsWorld(t, true)
	status, header, _ := w.answer(t, w.browsing(t, http.MethodPost, "/admin/v1/sign-in", "", `{"username":"admin","password":"test-password-1"}`))
	cookie, _, _ := strings.Cut(header.Get("Set-Cookie"), ";")
	if status != http.StatusOK || cookie == "" {
		t.Fatalf("sign-in: %d", status)
	}
	all, mine := w.watch(t, "/admin/v1/live/stream", cookie), w.watch(t, "/admin/v1/my/live/stream", cookie)
	held := w.startCall(t)
	all(`"in_flight":1`, `"flows":[{"project":null,"model":"m","account":"a","attempting":1`)
	w.finish(t, held)
	for range 3 {
		w.finish(t, w.startCall(t))
	}
	refused := w.browsing(t, http.MethodPost, "/v1/chat/completions", "", `{"model":"unknown","messages":[{"role":"user","content":"hi"}]}`)
	refused.Header = http.Header{"Authorization": {"Bearer " + callsCallerKey}}
	if status, _, body := w.answer(t, refused); status != http.StatusNotFound {
		t.Fatalf("a call for an unknown model: %d %s", status, body)
	}
	all(`"in_flight":0`, `"ended":4,"recovered":0,"not_recovered":0},"flows"`)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, body := w.get(t, "/admin/v1/calls/stats?period=all")
		if total := objectAt(t, body["total"]); total["calls"] == 5.0 {
			if segments := objectAt(t, total["segments"]); segments["first_try"] != 4.0 || objectAt(t, total["outcomes"])["refused"] != 1.0 {
				t.Fatalf("the ledger counts otherwise: %v", total)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the calls never reached the ledger: %v", body)
		}
	}
	if status, _, body := w.answer(t, w.browsing(t, http.MethodPost, "/admin/v1/sign-out", cookie, "")); status >= http.StatusBadRequest {
		t.Fatalf("sign-out: %d %s", status, body)
	}
	all(`data: {"reason":"session_ended"}`)
	mine(`data: {"reason":"session_ended"}`)
}
