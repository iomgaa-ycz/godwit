package admin_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func decoded(t *testing.T, status int, raw string) map[string]any {
	t.Helper()
	var out map[string]any
	if status != 200 || json.Unmarshal([]byte(raw), &out) != nil {
		t.Fatal(status, raw)
	}
	return out
}

func TestResetBreakerReleasesAnAccountThatRecovered(t *testing.T) {
	w := newWorld(t)
	var down atomic.Bool
	var sends atomic.Int32
	down.Store(true)
	up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(rw, r)
			return
		}
		sends.Add(1)
		rw.Header().Set("Content-Type", "application/json")
		if down.Load() {
			rw.WriteHeader(500)
			_, _ = io.WriteString(rw, `{"error":{"message":"down"}}`)
			return
		}
		_, _ = io.WriteString(rw, `{"id":"x","object":"chat.completion","created":1,"model":"solo","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(up.Close)
	put(t, filepath.Join(w.dir, "accounts", "c.json"), fmt.Sprintf(`{"adapter":"openai-compat","models":["solo"],"credential":%q,"settings":{"base_url":%q}}`, w.upKey, up.URL))
	put(t, w.path, w.source+"policies:\n  brief: {base: standard, retry_budget: 0, round_wait_max: 1s}\nmodels:\n  solo: {policy: brief}\n")
	w.reload(t)

	post := func(path, body, key string) (int, string) { return w.request(t, "POST", path, body, key) }
	chat := func() int {
		status, _ := post("/v1/chat/completions", `{"model":"solo","messages":[{"role":"user","content":"hi"}]}`, w.callerKey)
		return status
	}
	shown := func() (state string, end time.Time, breaker map[string]any) {
		status, raw := w.request(t, "GET", "/admin/v1/accounts/c", "", w.adminKey)
		item := decoded(t, status, raw)
		if at, ok := item["recovers_at"].(string); ok {
			end, _ = time.Parse(time.RFC3339Nano, at)
		}
		return item["state"].(string), end, item["breaker"].(map[string]any)
	}
	reset := func(want bool) {
		status, raw := post("/admin/v1/accounts/reset-breaker", `{"account":"c"}`, w.adminKey)
		_, _, breaker := shown()
		if got := decoded(t, status, raw); !reflect.DeepEqual(got, map[string]any{"account": "c", "reset": want, "breaker": breaker}) {
			t.Fatal("the answer differs from the account page", got, breaker)
		}
	}

	began := time.Now()
	for range 5 {
		if status := chat(); status == 200 {
			t.Fatal("the upstream is down")
		}
	}
	if status := chat(); status != 503 || sends.Load() != 5 {
		t.Fatal("an open account was called", status, sends.Load())
	}
	state, end, breaker := shown()
	if state != "breaker_open" || breaker["state"] != "open" || end.Before(began.Add(14*time.Second)) || end.After(time.Now().Add(15*time.Second)) {
		t.Fatal("with no other account the end is 15 seconds after the opening", state, end, breaker)
	}

	down.Store(false)
	reset(true)
	if state, _, breaker := shown(); state == "breaker_open" || breaker["state"] != "open" || sends.Load() != 5 {
		t.Fatal("a reset opens the way for one probe and sends nothing itself", state, breaker, sends.Load())
	}
	if status := chat(); status != 200 || sends.Load() != 6 {
		t.Fatal("the next call is the probe", status, sends.Load())
	}
	if state, _, breaker := shown(); state != "normal" || breaker["state"] != "closed" {
		t.Fatal("a good probe closes the breaker", state, breaker)
	}
	reset(false)
	if status, raw := post("/admin/v1/accounts/reset-breaker", `{"account":"gone"}`, w.adminKey); status != 404 || !strings.Contains(raw, "account_not_found") {
		t.Fatal(status, raw)
	}
	if status, _ := post("/admin/v1/accounts/reset-breaker", `{"account":"c"}`, w.callerKey); status != 401 {
		t.Fatal("a caller key reset a breaker", status)
	}
}
