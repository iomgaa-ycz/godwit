package httpsend_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/typesafe"
)

func adapters(t *testing.T) map[string]contract.Upstream {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt, err := pluginrt.New(contract.Registered(), hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	entries := []pluginrt.Entry{{ID: "openai-compat"}, {ID: "anthropic"}, {ID: "typesafe"}}
	if err := rt.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	set, release := rt.Acquire()
	t.Cleanup(func() {
		release()
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	out := make(map[string]contract.Upstream)
	for _, entry := range entries {
		part, ok := set.Upstream(entry.ID)
		if !ok {
			t.Fatalf("missing adapter %s", entry.ID)
		}
		out[entry.ID] = part.Impl
	}
	return out
}

func sendProxy(ctx context.Context, t *testing.T, up contract.Upstream, value string, stream bool) (contract.Reply, error) {
	t.Helper()
	settings, err := up.ParseAccount(json.RawMessage(`{"base_url":"http://upstream-only.invalid"}`))
	if err != nil {
		t.Fatal(err)
	}
	acct := contract.UpstreamAccount{ID: "a", Credential: contract.NewCredential([]byte("upstream-test-credential")), Settings: settings, Proxy: value}
	return up.Send(ctx, &contract.Call{Stream: stream}, &contract.Attempt{Target: contract.Target{Model: "m"}, Request: contract.AttemptRequest{Body: []byte(`{"model":"m"}`)}}, acct) //nolint:wrapcheck
}

func assertClean(t *testing.T, text string, pieces ...string) {
	t.Helper()
	for _, piece := range pieces {
		if piece != "" && strings.Contains(text, piece) {
			t.Errorf("output contains proxy material %q", piece)
		}
	}
}

func TestAdaptersProxyOutputBoundary(t *testing.T) {
	child := os.Getenv("GODWIT_TEST_ADAPTER_PROXY")
	if child != "" {
		exerciseProxyOutputs(t, child, true)
		return
	}
	for _, environment := range []bool{false, true} {
		t.Run(map[bool]string{false: "explicit", true: "environment"}[environment], func(t *testing.T) {
			exerciseProxyOutputs(t, "", environment)
		})
	}
}

func exerciseProxyOutputs(t *testing.T, inherited string, environment bool) {
	t.Helper()
	var proxy *url.URL
	var server *httptest.Server
	if inherited == "" {
		ready := make(chan struct{})
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-ready
			material := proxy.Host + " " + proxy.Hostname() + " proxy-user proxy-secret upstream-test-credential"
			w.Header().Set("X-Request-ID", material)
			if r.URL.Path == "/success" {
				_, _ = io.WriteString(w, `{"answer":"`+proxy.Host+`"}`)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/stream") || r.URL.Path == "/v1/messages" {
				w.Header().Set("Content-Type", "text/event-stream")
				body, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"message": material, "type": material, "code": material, "param": material}})
				_, _ = io.WriteString(w, "event: error\ndata: "+string(body)+"\n\n")
				return
			}
			w.WriteHeader(400)
			body, _ := json.Marshal(map[string]any{"error": map[string]string{"message": material, "type": material, "code": material, "param": material}, "detail": map[string]string{"message": material, "error_type": material}})
			_, _ = w.Write(body)
		}))
		defer server.Close()
		proxy, _ = url.Parse(server.URL)
		proxy.User = url.UserPassword("proxy-user", "proxy-secret")
		close(ready)
		if environment {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestAdaptersProxyOutputBoundary$", "-test.v") //nolint:gosec
			cmd.Env = append(os.Environ(), "GODWIT_TEST_ADAPTER_PROXY="+proxy.String(), "HTTP_PROXY="+proxy.String(), "http_proxy=", "NO_PROXY=", "no_proxy=", "REQUEST_METHOD=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("environment child: %s: %v", out, err)
			}
			return
		}
	} else {
		proxy, _ = url.Parse(inherited)
	}
	value := proxy.String()
	if environment {
		value = ""
	}
	for name, up := range adapters(t) {
		t.Run(name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				if name == "typesafe" && stream {
					continue
				}
				settings, err := up.ParseAccount(json.RawMessage(`{"base_url":"http://upstream-only.invalid"}`))
				if err != nil {
					t.Fatal(err)
				}

				if stream && name == "openai-compat" {
					settings, err = up.ParseAccount(json.RawMessage(`{"base_url":"http://upstream-only.invalid/stream"}`))
					if err != nil {
						t.Fatal(err)
					}
				}
				acct := contract.UpstreamAccount{ID: "a", Settings: settings, Proxy: value, Credential: contract.NewCredential([]byte("upstream-test-credential"))}
				reply, err := up.Send(t.Context(), &contract.Call{Stream: stream}, &contract.Attempt{Target: contract.Target{Model: "m"}, Request: contract.AttemptRequest{Body: []byte(`{"model":"m"}`)}}, acct)
				if reply.Stream != nil {
					ev, e := reply.Stream.Next()
					if e != nil {
						t.Fatal(e)
					}
					err = ev.Err
					_ = reply.Stream.Close()
				}
				var failure *contract.Failure
				if !errors.As(err, &failure) {
					t.Fatalf("wanted failure: %v", err)
				}
				for _, text := range []string{failure.Message, failure.Type, failure.Code, failure.Param, string(failure.Raw), failure.Header.Get("X-Request-ID"), reply.Header.Get("X-Request-ID")} {
					assertClean(t, text, proxy.Host, proxy.Hostname(), "proxy-user", "proxy-secret", "upstream-test-credential")
				}
			}
		})
	}
}

func TestAdaptersProxyFailureAndCancellation(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	value := "http://" + ln.Addr().String()
	_ = ln.Close()
	for name, up := range adapters(t) {
		t.Run(name, func(t *testing.T) {
			_, err := sendProxy(t.Context(), t, up, value, false)
			var failure *contract.Failure
			if !errors.As(err, &failure) || !failure.Unreached || failure.Category != contract.Transient {
				t.Fatalf("proxy failure %v", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err = sendProxy(ctx, t, up, value, false)
			if !errors.Is(err, context.Canceled) || errors.As(err, &failure) {
				t.Fatalf("cancellation %v", err)
			}
		})
	}
}

func TestAdaptersProxyErrorJSON(t *testing.T) {
	const message = "bad request u t f 1 error long-proxy-credential"
	const raw = `{"type":"error","error":{"message":"` + message + `","type":"invalid_request_error","param":null,"code":null},"detail":{"message":"` + message + `"},"extra":[null,true,false,123]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages" || strings.HasPrefix(r.URL.Path, "/stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: error\ndata: "+raw+"\n\n")
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, raw)
	}))
	defer server.Close()
	for name, up := range adapters(t) {
		t.Run(name, func(t *testing.T) {
			for _, user := range []string{"u", "t", "f", "1", "error", "long-proxy-credential"} {
				t.Run(user, func(t *testing.T) {
					proxy, _ := url.Parse(server.URL)
					proxy.User = url.User(user)
					for _, stream := range []bool{false, true} {
						if name == "typesafe" && stream {
							continue
						}
						base := "http://upstream-only.invalid"
						if stream && name == "openai-compat" {
							base += "/stream"
						}
						settings, err := up.ParseAccount(json.RawMessage(`{"base_url":"` + base + `"}`))
						if err != nil {
							t.Fatal(err)
						}
						reply, err := up.Send(t.Context(), &contract.Call{Stream: stream}, &contract.Attempt{Target: contract.Target{Model: "m"}, Request: contract.AttemptRequest{Body: []byte(`{"model":"m"}`)}}, contract.UpstreamAccount{ID: "a", Settings: settings, Proxy: proxy.String(), Credential: contract.NewCredential([]byte("upstream-test-credential"))})
						if reply.Stream != nil {
							ev, e := reply.Stream.Next()
							if e != nil {
								t.Fatal(e)
							}
							err = ev.Err
							_ = reply.Stream.Close()
						}
						var f *contract.Failure
						if !errors.As(err, &f) {
							t.Fatalf("stream=%v: wanted Failure, got %v", stream, err)
						}
						if len(f.Raw) != 0 {
							if !json.Valid(f.Raw) {
								t.Fatalf("stream=%v: invalid error JSON: %s", stream, f.Raw)
							}
							if stream || name == "anthropic" {
								var payload map[string]json.RawMessage
								var carried map[string]json.RawMessage
								if json.Unmarshal(f.Raw, &payload) != nil || json.Unmarshal(payload["error"], &carried) != nil || len(carried) == 0 {
									t.Fatalf("stream=%v: missing nonempty top-level error: %s", stream, f.Raw)
								}
							}
						}
						if user == "long-proxy-credential" && len(f.Raw) == 0 {
							t.Fatal("valid long-credential Raw was discarded")
						}
						if f.Message == "" || f.Message == message {
							t.Fatalf("stream=%v: missing or unredacted fallback message %q", stream, f.Message)
						}
					}
				})
			}
		})
	}
}

func TestProxySuccessBodyUnchanged(t *testing.T) {
	const host = "127.0.0.1"
	const answer = `{"answer":"` + host + `"}`
	const chat = `{"choices":[{"message":{"content":"` + host + `"},"finish_reason":"stop"}]}`
	const messages = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg\",\"model\":\"m\",\"usage\":{\"input_tokens\":1}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"" + host + "\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := chat
		switch r.URL.Path {
		case "/systemone":
			body = answer
		case "/v1/messages":
			body = messages
			w.Header().Set("Content-Type", "text/event-stream")
		}
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	for name, up := range adapters(t) {
		t.Run(name, func(t *testing.T) {
			expected := chat
			if name == "typesafe" {
				expected = answer
			}
			if name == "anthropic" {
				expected = ""
			}
			reply, err := sendProxy(t.Context(), t, up, server.URL, false)
			if err != nil {
				t.Fatal(err)
			}
			if string(reply.Result.Raw) != expected {
				t.Fatal("success Raw rewritten")
			}
			var expectedPayload any = ir.Result{Parts: []ir.Part{{Kind: ir.Text, Text: host}}, Stop: "stop", FinishRaw: "stop"}
			if name == "typesafe" {
				expectedPayload = []byte(answer)
			}
			if name == "anthropic" {
				expectedPayload = ir.Result{ID: "msg", Model: "m", Parts: []ir.Part{{Kind: ir.Text, Text: host}}, Stop: "stop", FinishRaw: "end_turn", Usage: ir.Usage{Input: 1, Output: 1}}
			}
			if !reflect.DeepEqual(reply.Result.Payload, expectedPayload) {
				t.Fatalf("success Payload changed: got %#v, want %#v", reply.Result.Payload, expectedPayload)
			}
		})
	}
}
