package openaicompat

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
					acct := account(srv.URL)

					acct.Proxy = strings.Replace(srv.URL, "http://", "http://local-proxy-user:local-proxy-pass@", 1)
					rep, err := a.Send(t.Context(), call(shape != "whole"), attempt(`{"model":"m","messages":[]}`, "m"), acct)
					if err == nil && rep.Stream != nil {
						evs := drain(t, rep.Stream)
						err = evs[len(evs)-1].Err
					}
					f := failureOf(t, err)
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

func TestMiniMaxNestedErrorQuotaAndReset(t *testing.T) {
	for _, status := range []int{200, 429} {
		shapes := []string{"whole", "frame", "bare"}
		if status != 200 {
			shapes = []string{"whole", "bare"}
		}
		for _, shape := range shapes {
			t.Run(fmt.Sprintf("%d/%s", status, shape), func(t *testing.T) {
				body := `{"type":"response.failed","response":{"error":{"type":"server_error","message":"retry later"}},"base_resp":{"status_code":9999,"status_msg":"quota exhausted (resets in 2h)"}}`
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
				before := time.Now()
				rep, err := a.Send(t.Context(), call(shape != "whole"), attempt(`{"model":"m","messages":[]}`, "m"), account(srv.URL))
				if err == nil && rep.Stream != nil {
					evs := drain(t, rep.Stream)
					err = evs[len(evs)-1].Err
				}
				after := time.Now()
				f := failureOf(t, err)
				if f.Status != 429 || f.Category != contract.SourceDead || f.Pushback || f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownAccount || f.Cooldown.Reason != "quota" || f.Code != "9999" {
					t.Fatalf("mixed error lost MiniMax quota: %+v", f)
				}
				if f.Cooldown.Until.Before(before.Add(2*time.Hour)) || f.Cooldown.Until.After(after.Add(2*time.Hour)) {
					t.Fatalf("mixed error lost reset time: %+v", f.Cooldown)
				}
			})
		}
	}
}
