package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const testKey = "not-a-real-key-not-a-real-key"

var chatMeasures = []contract.Measure{
	{Name: measureInput, Unit: contract.UnitToken},
	{Name: measureOutput, Unit: contract.UnitToken},
	{Name: measureCacheRead, Unit: contract.UnitToken},
	{Name: measureCacheWrite, Unit: contract.UnitToken},
	{Name: measureCacheWrite1h, Unit: contract.UnitToken},
}

type tracked struct {
	inner  http.RoundTripper
	opened atomic.Int32
	closed atomic.Int32
}

type trackedBody struct {
	io.ReadCloser
	t    *tracked
	once sync.Once
}

func (b *trackedBody) Close() error {
	b.once.Do(func() { b.t.closed.Add(1) })
	return b.ReadCloser.Close() //nolint:wrapcheck
}

func (t *tracked) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.inner.RoundTrip(r)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	t.opened.Add(1)
	res.Body = &trackedBody{ReadCloser: res.Body, t: t}
	return res, nil
}

func testAdapter() (*adapter, *tracked) {
	a := newAdapter()
	tr := &tracked{inner: a.client.Transport}
	a.client.Transport = tr
	return a, tr
}

func parsed(baseURL string) any {
	raw, err := json.Marshal(map[string]string{"base_url": baseURL})
	if err != nil {
		panic(err)
	}
	s, err := (&adapter{}).ParseAccount(raw)
	if err != nil {
		panic(err)
	}
	return s
}

func account(baseURL string) contract.UpstreamAccount {
	return contract.UpstreamAccount{ID: "a1", Adapter: Name, Credential: contract.NewCredential([]byte(testKey)), Settings: parsed(baseURL)}
}

func attempt(body, model string) *contract.Attempt {
	return &contract.Attempt{
		CallID: "1", Seq: 1,
		Target:  contract.Target{AccountID: "a1", Adapter: Name, Model: model},
		Request: contract.AttemptRequest{Body: []byte(body), Protocol: Protocol},
	}
}

func call(stream bool) *contract.Call {
	return &contract.Call{ID: "1", Kind: "chat", Protocol: Protocol, Model: "m", Stream: stream}
}

func streamServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, body) //nolint:errcheck,gosec
	}))
	t.Cleanup(srv.Close)
	return srv
}

func replyServer(t *testing.T, status int, h http.Header, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for k, vs := range h {
			w.Header()[k] = vs
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck,gosec
	}))
	t.Cleanup(srv.Close)
	return srv
}

func openStream(t *testing.T, srv *httptest.Server) (contract.EventStream, *tracked) {
	t.Helper()
	a, tr := testAdapter()
	rep, err := a.Send(context.Background(), call(true), attempt(`{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true}`, "m"), account(srv.URL))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if rep.Stream == nil || rep.Result != nil {
		t.Fatalf("Send gave %+v, want a stream", rep)
	}
	return contract.CheckStream(rep.Stream), tr
}

func drain(t *testing.T, s contract.EventStream) []contract.Event {
	t.Helper()
	var evs []contract.Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			ev, err := s.Next()
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				t.Errorf("Next: %v", err)
				return
			}
			evs = append(evs, ev)
			if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("stream did not end")
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	for _, ev := range evs {
		var ie *contract.InternalError
		if errors.As(ev.Err, &ie) {
			t.Fatalf("stream broke a rule: %v", ie)
		}
	}
	return evs
}

func classes(evs []contract.Event) string {
	var b strings.Builder
	for i, ev := range evs {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(string(ev.Class))
	}
	return b.String()
}

func sse(frames ...string) string {
	var b strings.Builder
	for _, f := range frames {
		b.WriteString("data: ")
		b.WriteString(f)
		b.WriteString("\n\n")
	}
	return b.String()
}

func failureOf(t *testing.T, err error) *contract.Failure {
	t.Helper()
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v (%T) is not a *contract.Failure", err, err)
	}
	if verr := f.Validate(); verr != nil {
		t.Fatalf("failure %v does not validate: %v", f, verr)
	}
	if strings.Contains(f.Error(), testKey) {
		t.Fatalf("failure text holds the key")
	}

	for name, v := range map[string]string{"Raw": string(f.Raw), "Type": f.Type, "Code": f.Code, "Param": f.Param, "Header": fmt.Sprint(f.Header)} {
		if strings.Contains(v, testKey) {
			t.Fatalf("failure %s holds the key", name)
		}
	}
	return f
}

func usageOf(u contract.Usage) [4]int {
	return [4]int{int(u[measureInput].Value), int(u[measureOutput].Value), int(u[measureCacheRead].Value), int(u[measureCacheWrite].Value)}
}
