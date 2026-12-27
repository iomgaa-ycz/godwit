package anthropic

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestMiniMaxErrorShapes(t *testing.T) {
	for _, status := range []int{200, 400} {
		for _, code := range []int{1004, 2049} {
			shapes := []string{"whole", "frame", "bare"}
			if status != 200 {
				shapes = []string{"whole", "bare"}
			}
			for _, shape := range shapes {
				t.Run(fmt.Sprintf("%d/%d/%s", status, code, shape), func(t *testing.T) {
					body := fmt.Sprintf(`{"base_resp":{"status_code":%d,"status_msg":"login fail `+testKey+` local-proxy-user local-proxy-pass 127.0.0.1"}}`, code)
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						if shape == "frame" {
							w.Header().Set("Content-Type", "text/event-stream")
							body = "data: " + body + "\n\n"
						}
						w.WriteHeader(status)
						_, _ = io.WriteString(w, body)
					}))
					defer srv.Close()
					a := newAdapter()
					defer a.client.CloseIdleConnections()
					acct := account(t, srv.URL)

					acct.Proxy = strings.Replace(srv.URL, "http://", "http://local-proxy-user:local-proxy-pass@", 1)
					rep, err := a.Send(t.Context(), testCall(shape != "whole"), attempt(`{"model":"m","messages":[]}`, "m"), acct)
					if err == nil && rep.Stream != nil {
						evs := drain(t, rep.Stream)
						err = evs[len(evs)-1].Err
					}
					f := failure(t, err)
					wantStatus := 401
					wantCategory := contract.SourceDead
					if status == 400 {
						wantStatus = 400
						wantCategory = contract.RequestRejected
					}
					if f.Status != wantStatus || f.Category != wantCategory || f.Code != fmt.Sprint(code) || !strings.Contains(f.Message, "login fail") {
						t.Fatalf("wrong failure: %+v", f)
					}
					for _, secret := range []string{testKey, "local-proxy-user", "local-proxy-pass", "127.0.0.1"} {
						if strings.Contains(fmt.Sprint(f.Message, f.Type, f.Code, f.Param, string(f.Raw), f.Header), secret) {
							t.Fatal("failure leaked redaction material")
						}
					}
				})
			}
		}
	}
}

func TestMiniMaxCodesDoNotUseZhipuOverrides(t *testing.T) {
	for _, tc := range []struct {
		code     int
		message  string
		status   int
		category contract.Category
	}{
		{1313, "insufficient balance", 402, contract.SourceDead},
		{1311, "unexpected problem", 502, contract.Transient},
	} {
		body := []byte(fmt.Sprintf(`{"base_resp":{"status_code":%d,"status_msg":%q}}`, tc.code, tc.message))
		for _, frame := range []bool{false, true} {
			var f *contract.Failure
			if frame {
				f = classifyFrame(body, "m", time.Now())
			} else {
				f = classify(200, nil, body, "m", time.Now())
			}
			if f.Status != tc.status || f.Category != tc.category || f.Pushback || f.Cooldown != nil || f.Code != fmt.Sprint(tc.code) {
				t.Fatalf("MiniMax code %d frame=%t used another vendor's rule: %+v", tc.code, frame, f)
			}
		}
	}
}
