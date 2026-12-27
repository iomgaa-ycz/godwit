//go:build live

package chat_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
	"github.com/tidwall/gjson"
)

const (
	envCodexAccount = "GODWIT_LIVE_CODEX_ACCOUNT_FILE"
	envCodexDir     = "GODWIT_LIVE_CODEX_TOKEN_DIR"
	envCodexModel   = "GODWIT_LIVE_CODEX_MODEL"
)

func TestLiveCodexAccount(t *testing.T) {
	vars := dotenv(t, envCodexAccount, envCodexDir, envCodexModel)
	if !filepath.IsAbs(vars[envCodexAccount]) || !filepath.IsAbs(vars[envCodexDir]) {
		t.Fatal("Codex live paths must be absolute")
	}
	b, err := os.ReadFile(vars[envCodexAccount])
	if err != nil {
		t.Fatal("read Codex account failed")
	}
	var raw struct {
		Adapter    string   `json:"adapter"`
		Models     []string `json:"models"`
		Credential string   `json:"credential"`
	}
	if json.Unmarshal(b, &raw) != nil || raw.Adapter != codex.ID || raw.Credential == "" || !slices.Contains(raw.Models, vars[envCodexModel]) {
		t.Fatal("Codex account or selected model is invalid")
	}
	if info, err := os.Stat(vars[envCodexDir]); err != nil || !info.IsDir() {
		t.Fatal("dedicated token directory must already exist")
	}
	client := httpsend.NewHTTP1Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()
	var models, quotas atomic.Int32
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint := ""
		switch r.URL.Path {
		case "/codex/responses":
			if models.Add(1) > 5 {
				http.Error(w, "model request budget exhausted", 429)
				return
			}
			endpoint = "https://chatgpt.com/backend-api/codex/responses"
		case "/wham/usage":
			if quotas.Add(1) > 2 {
				http.Error(w, "quota request budget exhausted", 429)
				return
			}
			endpoint = "https://chatgpt.com/backend-api/wham/usage"
		default:
			http.Error(w, "unexpected live route", 400)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, endpoint, r.Body)
		if err != nil {
			http.Error(w, "construct live request failed", 502)
			return
		}
		req.Header = diagnosticRequestHeaders(r.Header)
		res, err := client.Do(req)
		if err != nil {
			http.Error(w, "live connection failed", 502)
			return
		}
		defer httpsend.CloseBody("codex-live", res.Body)
		for k, vs := range contract.ResponseHeaders(res.Header) {
			w.Header()[k] = slices.Clone(vs)
		}
		w.WriteHeader(res.StatusCode)

		buf := make([]byte, 16<<10)
		for {
			n, err := res.Body.Read(buf)
			if n > 0 {
				if _, we := w.Write(buf[:n]); we != nil {
					return
				}
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			if err != nil {
				return
			}
		}
	}))
	defer relay.Close()
	cfg, _ := json.Marshal(map[string]string{"base_url": relay.URL + "/codex", "instructions": "codex"})
	a := account.Account{ID: "codex-live", Adapter: codex.ID, Models: []string{vars[envCodexModel]}, Credential: contract.NewCredential([]byte(raw.Credential)), Settings: cfg}
	o := codexOptions(t, vars[envCodexDir], a)

	rounds := contract.Limit(1)
	deadline := 2 * time.Minute
	o.eng.Policies = map[string]engine.PolicyDefinition{"codex-live": {Base: "standard", Table: contract.PolicyTable{MaxRounds: &rounds, Deadline: &deadline}}}
	o.eng.Models = map[string]engine.ModelPolicy{vars[envCodexModel]: {Policy: "codex-live"}}
	w := newWorld(t, o)
	requestBody := func(streaming, tool bool) string {
		m := map[string]any{"model": vars[envCodexModel], "stream": streaming, "messages": []map[string]string{{"role": "user", "content": "Reply with exactly OK."}}}
		if streaming {
			m["stream_options"] = map[string]bool{"include_usage": true}
		}
		if tool {
			m["messages"] = []map[string]string{{"role": "user", "content": "Use the report tool to report OK."}}
			m["tools"] = []map[string]any{{"type": "function", "function": map[string]any{"name": "report", "parameters": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]string{"type": "string"}}, "required": []string{"text"}}}}}
			m["tool_choice"] = "required"
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal("encode live Chat request failed")
		}
		return string(b)
	}
	for _, tc := range []struct {
		name                string
		stream, tool, empty bool
	}{{"stream", true, false, false}, {"whole", false, false, false}, {"required-tool", false, true, false}, {"empty-instructions", false, false, true}} {
		if tc.empty {
			cfg, _ := json.Marshal(map[string]string{"base_url": relay.URL + "/codex", "instructions": "empty"})
			a.Settings = cfg
			if err := w.eng.Reload(context.Background(), engine.PutAccount(a)); err != nil {
				t.Fatal("empty instructions reload failed")
			}
		}
		got := w.call(requestBody(tc.stream, tc.tool))
		if tc.tool && (got.status == 400 || got.status == 422) {
			t.Logf("required-tool: explicit Chat request error, status=%d", got.status)
			continue
		}
		if got.status != 200 {
			t.Fatalf("%s failed, status=%d; no automatic rerun", tc.name, got.status)
		}
		if tc.stream {
			if !strings.HasSuffix(string(got.body), "data: [DONE]\n\n") || !strings.Contains(string(got.body), `"completion_tokens":`) {
				t.Fatal("stream lacks terminal marker or usage")
			}
		} else if gjson.GetBytes(got.body, "usage.completion_tokens").Int() <= 0 {
			t.Fatal("whole response lacks output usage")
		}
		if tc.tool && gjson.GetBytes(got.body, "choices.0.message.tool_calls.#").Int() == 0 {
			t.Fatal("required tool produced no call")
		}
		t.Logf("%s: success with usage", tc.name)
	}
	set, release := w.rt.Acquire()
	defer release()
	part, ok := set.Upstream(codex.ID)
	if !ok {
		t.Fatal("Codex adapter missing")
	}
	parsed, err := part.Impl.ParseAccount(a.Settings)
	if err != nil {
		t.Fatal("live quota settings rejected")
	}
	q, err := part.Impl.(contract.QuotaQuerier).QueryQuota(t.Context(), contract.UpstreamAccount{ID: a.ID, Settings: parsed, Credential: a.Credential})
	if err != nil || len(q.Windows) == 0 {
		t.Fatalf("quota query failed: %s; no automatic rerun", diagnosticQuotaError(err, a.Credential))
	}
	if err := contract.ValidateQuota(q); err != nil {
		t.Fatal("quota signal is invalid")
	}
	t.Logf("quota: %d windows; model network attempts=%d, quota attempts=%d", len(q.Windows), models.Load(), quotas.Load())
}
