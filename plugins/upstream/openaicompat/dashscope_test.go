package openaicompat

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	"github.com/tidwall/gjson"
)

func TestDashScopeHost(t *testing.T) {
	for _, base := range []string{
		"https://dashscope.aliyuncs.com/compatible-mode/v1", "https://dashscope-intl.aliyuncs.com/v1",
		"https://DASHSCOPE.aliyuncs.com/v1", "https://token-plan.cn-beijing.maas.aliyuncs.com/v1",
		"https://maas.qianwenaiapi.com/v1", "https://token-plan.maas.qianwenaiapi.com/v1",
	} {
		if !dashScope(base) {
			t.Errorf("did not recognize %s", base)
		}
	}
	for _, base := range []string{
		"http://dashscope.aliyuncs.com/v1", "https://dashscope.aliyuncs.com.evil/v1",
		"https://evildashscope.aliyuncs.com/v1", "https://maas.aliyuncs.com/v1",
		"https://evilmaas.qianwenaiapi.com/v1", "https://maas.qianwenaiapi.com.evil/v1",
		"https://example.com/dashscope.aliyuncs.com", ":bad", "",
	} {
		if dashScope(base) {
			t.Errorf("misidentified %s", base)
		}
	}
}

func localDashAdapter(t *testing.T, handler http.HandlerFunc) (*adapter, *tracked) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig.ServerName = "example.com"
	tr.DialContext = func(ctx context.Context, network, _ string) (netConn net.Conn, err error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	t.Cleanup(tr.CloseIdleConnections)
	track := &tracked{inner: tr}
	return &adapter{client: &http.Client{Transport: track}}, track
}

func TestDashScopeCollectFailures(t *testing.T) {
	prefix := `{"id":"x","model":"m","choices":[{"index":0,"delta":{"content":"partial"}}],"usage":{"prompt_tokens":7,"completion_tokens":2}}`
	for _, tc := range []struct {
		name, tail string
		category   contract.Category
	}{
		{"cut", "", contract.Transient},
		{"malformed", "data: {broken}\n\n", contract.Transient},
		{"error", `data: {"error":{"message":"Incorrect API key provided. ` + testKey + `","type":"invalid_request_error","code":"invalid_api_key"}}` + "\n\n", contract.RequestRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, track := localDashAdapter(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("X-Request-Id", "synthetic-request")
				io.WriteString(w, sse(prefix)+tc.tail) //nolint:errcheck,gosec
			})
			rep, err := a.Send(context.Background(), call(false), attempt(`{"model":"m","messages":[],"stream":false}`, "m"), account("https://dashscope.aliyuncs.com/v1"))
			f := failureOf(t, err)
			if rep.Result != nil || f.Category != tc.category || f.Header.Get("X-Request-Id") != "synthetic-request" || usageOf(f.Usage) != [4]int{7, 2, 0, 0} {
				t.Fatalf("partial reply or lost failure metadata: %+v, %+v", rep, f)
			}
			if track.opened.Load() != track.closed.Load() {
				t.Fatal("body leaked")
			}
		})
	}
}

func TestDashScopeLeavesOtherRequestsAlone(t *testing.T) {
	for _, tc := range []struct {
		host   string
		stream bool
	}{
		{"other.example", false}, {"dashscope.aliyuncs.com", true},
	} {
		t.Run(tc.host, func(t *testing.T) {
			a, _ := localDashAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				if gjson.GetBytes(b, "stream").Bool() != tc.stream || gjson.GetBytes(b, "enable_thinking").Bool() || gjson.GetBytes(b, "top_p").Float() != 0.123 {
					t.Errorf("request changed: %s", b)
				}
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, sse(`{"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`, "[DONE]")) //nolint:errcheck,gosec
				} else {
					io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`) //nolint:errcheck,gosec
				}
			})
			body := `{"model":"m","messages":[],"stream":` + fmt.Sprint(tc.stream) + `,"enable_thinking":false,"top_p":0.123}`
			rep, err := a.Send(context.Background(), call(tc.stream), attempt(body, "m"), account("https://"+tc.host+"/v1"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.stream {
				drain(t, rep.Stream)
			} else if string(rep.Result.Raw) == "" {
				t.Fatal("non-DashScope reply no longer relayed")
			}
		})
	}
}

func TestDashScopeMeasuredErrorShapes(t *testing.T) {
	for _, tc := range []struct {
		status        int
		code, message string
		category      contract.Category
	}{
		{401, "invalid_api_key", "Incorrect API key provided.", contract.SourceDead},
		{404, "model_not_found", "Model not exist.", contract.SourceDead},
	} {
		t.Run(tc.code, func(t *testing.T) {
			a, _ := localDashAdapter(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, `{"error":{"message":"`+tc.message+`","type":"invalid_request_error","param":null,"code":"`+tc.code+`"},"request_id":"synthetic"}`) //nolint:errcheck,gosec
			})
			_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m","messages":[]}`, "m"), account("https://dashscope.aliyuncs.com/v1"))
			if f := failureOf(t, err); f.Category != tc.category || f.Status != tc.status {
				t.Fatalf("%+v", f)
			}
		})
	}
}

func TestDashScopeCollectionLimit(t *testing.T) {
	frame := `{"choices":[{"index":0,"delta":{"content":"` + strings.Repeat("x", httpsend.ReplyBodyMost/2) + `"}}]}`
	a, _ := localDashAdapter(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, sse(frame, frame, frame, "[DONE]")) //nolint:errcheck,gosec
	})
	_, err := a.Send(context.Background(), call(false), attempt(`{"model":"m","messages":[]}`, "m"), account("https://dashscope.aliyuncs.com/v1"))
	if f := failureOf(t, err); f.Category != contract.Transient {
		t.Fatalf("%+v", f)
	}
}
