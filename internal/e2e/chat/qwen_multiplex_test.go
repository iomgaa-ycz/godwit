package chat_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func qwenWorld(t *testing.T, host string, handler http.HandlerFunc) *world {
	t.Helper()
	up := httptest.NewTLSServer(handler)
	t.Cleanup(up.Close)
	original := http.DefaultTransport
	tr := original.(*http.Transport).Clone()
	pool := x509.NewCertPool()
	pool.AddCert(up.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != host+":443" {
			return nil, errors.New("nonlocal Qwen test dial refused")
		}
		return (&net.Dialer{}).DialContext(ctx, network, up.Listener.Addr().String())
	}
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = original; tr.CloseIdleConnections() })
	return newWorld(t, options{accounts: []account.Account{{
		ID: "qwen-test", Adapter: "openai-compat", Models: []string{"qwen3.6-plus"}, Proxy: "direct",
		Credential: contract.NewCredential([]byte("test-ref-key")),
		Settings:   json.RawMessage(`{"base_url":"https://` + host + `/compatible-mode/v1"}`),
	}}})
}

func TestQwenCollectedParallelChoicesAndTools(t *testing.T) {
	w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body["n"] != float64(2) || body["stream"] != true || body["parallel_tool_calls"] != true {
			t.Errorf("request changed: %+v", body)
		}
		sse(rw,
			`data: {"id":"x","model":"qwen3.6-plus","choices":[{"index":1,"delta":{"content":"other "}},{"index":0,"delta":{"role":"assistant","reasoning_content":"thought ","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{"}},{"index":1,"id":"call_b","type":"function","function":{"name":"lookup","arguments":"{"}}]}}]}`+"\n\n",
			`data: {"choices":[{"index":0,"delta":{"reasoning_content":"done","tool_calls":[{"index":0,"function":{"arguments":"}"}},{"index":1,"function":{"arguments":"}"}}]}},{"index":1,"delta":{"content":"answer"},"finish_reason":"stop"}]}`+"\n\n",
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":40,"completion_tokens":5,"total_tokens":45}}`+"\n\n",
			"data: [DONE]\n\n",
		)
	})
	rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}],"n":2,"parallel_tool_calls":true,"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`)
	if rep.status != 200 {
		t.Fatalf("lost successful answer: %d %s", rep.status, rep.body)
	}
	if gjson.GetBytes(rep.body, "choices.#").Int() != 2 {
		t.Fatalf("lost choices: %s", rep.body)
	}
	compareQwenJSON(t, gjson.GetBytes(rep.body, "choices.0").Raw, `{"index":0,"message":{"role":"assistant","content":null,"reasoning_content":"thought done","tool_calls":[{"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{}"}},{"id":"call_b","type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"tool_calls"}`)
	compareQwenJSON(t, gjson.GetBytes(rep.body, "choices.1").Raw, `{"index":1,"message":{"role":"assistant","content":"other answer"},"finish_reason":"stop"}`)
	compareQwenJSON(t, gjson.GetBytes(rep.body, "usage").Raw, `{"prompt_tokens":40,"completion_tokens":5,"total_tokens":45}`)
	wantTokens(t, w.settledOnce(), tokens{in: 40, out: 5})
}
